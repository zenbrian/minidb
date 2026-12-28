package buffer

import (
	"container/list"
	"errors"
	"fmt"
	"slices"
	"sync"

	"minidb/page"
)

var (
	ErrNoFreeFrame = errors.New("buffer: 所有 frame 都被 pin 住了")
	ErrNotPinned   = errors.New("buffer: 這一頁沒有被 pin 住")
)

// Store 是 buffer pool 底下的那一層：能讀寫頁的東西。*page.Pager 就符合。
// 用 interface 是為了測試時能換成「會記錄讀寫次數、會故意出錯」的版本。
type Store interface {
	ReadPage(id page.PageID, buf []byte) error
	WritePage(id page.PageID, buf []byte) error
	Allocate() (page.PageID, error)
	Sync() error
}

// Frame 是記憶體裡的一格，剛好放一頁。
type Frame struct {
	id    page.PageID // 現在放的是哪一頁
	pins  int         // 有幾個人正在用。> 0 就不能被換出
	dirty bool        // 記憶體裡的內容比磁碟新，換出前要寫回
	data  []byte      // 頁的內容，長度 PageSize
}

// ID 回傳這一格放的是第幾頁。
func (f *Frame) ID() page.PageID { return f.id }

// Data 回傳頁的內容（不是複本）。只有在 pin 住的期間才能讀寫，UnpinPage 之後就不能再碰。
func (f *Frame) Data() []byte { return f.data }

// Stats 是 buffer pool 的統計。
type Stats struct {
	Hits      int // FetchPage 時頁已經在記憶體
	Misses    int // FetchPage 時要從磁碟讀
	Evictions int // 換出幾頁
	Writes    int // 寫回磁碟幾次
}

// HitRate 回傳命中率（0～1）。
func (s Stats) HitRate() float64 {
	if s.Hits+s.Misses == 0 {
		return 0
	}
	return float64(s.Hits) / float64(s.Hits+s.Misses)
}

func (s Stats) String() string {
	return fmt.Sprintf("命中 %d、未命中 %d（命中率 %.1f%%）、換出 %d、寫回 %d",
		s.Hits, s.Misses, s.HitRate()*100, s.Evictions, s.Writes)
}

// ---- LRU 替換器 ----

// lru 記住「可以被換出」的 frame（pins == 0 的），依照最後使用的時間排隊。
// 最前面 = 最久沒用（下一個被換出），最後面 = 剛用完。
type lru struct {
	order *list.List            // 每個元素的 Value 是 frame 編號（int）
	pos   map[int]*list.Element // frame 編號 → 它在 order 裡的位置，拿來快速移除
}

func newLRU() *lru {
	return &lru{order: list.New(), pos: make(map[int]*list.Element)}
}

// add 把 frame 排到隊伍最後面（剛用完）。
func (l *lru) add(frame int) {
	if e, ok := l.pos[frame]; ok {
		l.order.MoveToBack(e)
		return
	}
	l.pos[frame] = l.order.PushBack(frame)
}

// remove 把 frame 從隊伍裡拿掉（又有人要用它了）。不在隊伍裡就什麼都不做。
func (l *lru) remove(frame int) {
	if e, ok := l.pos[frame]; ok {
		l.order.Remove(e)
		delete(l.pos, frame)
	}
}

// victim 選出最久沒用的 frame，並把它從隊伍裡拿掉。隊伍是空的回傳 false。
func (l *lru) victim() (int, bool) {
	front := l.order.Front()
	if front == nil {
		return 0, false
	}
	frame := front.Value.(int)
	l.remove(frame)
	return frame, true
}

// ---- Buffer Pool ----

// Pool 用固定數量的 frame 快取頁。可以給多個 goroutine 同時使用。
//
// mu 保護 Pool 自己的欄位（table、free、lru、每個 frame 的 id/pins/dirty）和對 store 的呼叫。
// 它「不」保護頁的內容：兩個 goroutine 同時改同一頁，要自己另外協調。
//
// 每個 frame 一定處在三種狀態之一：
//
//	空的：在 free 裡
//	使用中：在 table 裡，pins > 0，不在 lru 裡
//	可換出：在 table 裡，pins == 0，在 lru 裡
type Pool struct {
	mu     sync.Mutex
	store  Store
	frames []*Frame
	free   []int               // 還沒放東西的 frame 編號
	table  map[page.PageID]int // 頁號 → frame 編號（page table）
	lru    *lru
	stats  Stats
}

// NewPool 建立一個有 n 個 frame 的 buffer pool。
func NewPool(store Store, n int) *Pool {
	p := &Pool{store: store, table: make(map[page.PageID]int), lru: newLRU()}
	for i := 0; i < n; i++ {
		p.frames = append(p.frames, &Frame{data: make([]byte, page.PageSize)})
		p.free = append(p.free, i)
	}
	return p
}

// writeBack 如果 f 是 dirty，就把它寫回 store 並清掉 dirty。寫失敗時 dirty 要維持 true。
// 小寫開頭的方法都假設呼叫者已經拿著 p.mu。
func (p *Pool) writeBack(f *Frame) error {
	if !f.dirty {
		return nil // 沒改過，直接跳過
	}
	if err := p.store.WritePage(f.id, f.data); err != nil {
		return err // 寫失敗，dirty 保持 true 不能清！
	}
	f.dirty = false
	p.stats.Writes++
	return nil
}

// takeFrame 找一個可以放新頁的 frame，回傳它的編號。
// 先用空的；沒有空的就換出一頁；全部都被 pin 住回傳 ErrNoFreeFrame。
// 回傳成功時，這個 frame 已經不在 free、table、lru 任何一個裡面。
func (p *Pool) takeFrame() (int, error) {
	if n := len(p.free); n > 0 {
		i := p.free[n-1]      // 拿出最後一個空格的編號
		p.free = p.free[:n-1] // 把 p.free 縮短一格（pop 掉）
		return i, nil
	}
	i, ok := p.lru.victim()
	if !ok {
		return 0, ErrNoFreeFrame // 全部都被 pin 住了，一格都踢不掉
	}
	f := p.frames[i]
	if err := p.writeBack(f); err != nil {
		p.lru.add(i) // 寫回失敗！把這格放回 lru，不能把使用者的修改弄丟
		return 0, err
	}
	delete(p.table, f.id)
	p.stats.Evictions++
	return i, nil
}

// FetchPage 拿到第 id 頁，並把它 pin 住。用完一定要呼叫 UnpinPage。
func (p *Pool) FetchPage(id page.PageID) (*Frame, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	// 1. 命中：已經在記憶體（p.table）裡
	if i, ok := p.table[id]; ok {
		p.stats.Hits++
		p.lru.remove(i) // 有人要用它了，不准被踢
		p.frames[i].pins++
		return p.frames[i], nil
	}

	// 2. 沒命中：騰一格空間 → 從硬碟讀進來 → 登記到 table
	p.stats.Misses++
	i, err := p.takeFrame()
	if err != nil {
		return nil, err
	}
	f := p.frames[i]
	if err := p.store.ReadPage(id, f.data); err != nil {
		p.free = append(p.free, i) // 讀檔失敗，把這格還回 free！
		return nil, err
	}
	f.id = id
	f.pins = 1
	f.dirty = false
	p.table[id] = i
	return f, nil
}

// NewPage 配置一個新頁，pin 住並回傳。內容全部是 0。用完一定要呼叫 UnpinPage。
func (p *Pool) NewPage() (*Frame, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	i, err := p.takeFrame()
	if err != nil {
		return nil, err
	}
	id, err := p.store.Allocate()
	if err != nil {
		p.free = append(p.free, i) // Allocate 失敗要把格子還回 free
		return nil, err
	}
	f := p.frames[i]
	clear(f.data)
	f.id = id
	f.pins = 1
	f.dirty = false
	p.table[id] = i
	return f, nil
}

// UnpinPage 表示「我用完第 id 頁了」。有改過內容就傳 dirty = true。
// 這一頁不在記憶體、或 pins 已經是 0，回傳包著 ErrNotPinned 的錯誤。
func (p *Pool) UnpinPage(id page.PageID, dirty bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	i, ok := p.table[id]
	if !ok || p.frames[i].pins == 0 {
		return fmt.Errorf("%w: %d", ErrNotPinned, id)
	}
	f := p.frames[i]
	if dirty {
		f.dirty = true // 注意：dirty 是 false 時不能蓋成 false！
	}
	f.pins--
	if f.pins == 0 {
		p.lru.add(i) // 沒人用了，排到 LRU 隊尾！
	}
	return nil
}

// FlushPage 如果第 id 頁在記憶體而且是 dirty，就寫回 store（不 fsync）。頁還是留在記憶體裡。
// 不在記憶體裡就不用做事：磁碟上已經是最新的，回傳 nil。
func (p *Pool) FlushPage(id page.PageID) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	i, ok := p.table[id]
	if !ok {
		return nil // 不在記憶體，磁碟上已經是最新
	}
	return p.writeBack(p.frames[i])
}

// FlushAll 把所有 dirty 的頁寫回 store，最後呼叫一次 store.Sync。
func (p *Pool) FlushAll() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, i := range p.table {
		if err := p.writeBack(p.frames[i]); err != nil {
			return err
		}
	}
	return p.store.Sync()
}

// ---- 觀察用的方法（已寫好） ----

// Stats 回傳目前的統計。
func (p *Pool) Stats() Stats {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stats
}

// CachedPages 回傳現在在記憶體裡的頁號，由小到大。
func (p *Pool) CachedPages() []page.PageID {
	return p.pages(func(f *Frame) bool { return true })
}

// PinnedPages 回傳還被 pin 住的頁號，由小到大。事情都做完後還有東西，就代表有人忘記 UnpinPage。
func (p *Pool) PinnedPages() []page.PageID {
	return p.pages(func(f *Frame) bool { return f.pins > 0 })
}

func (p *Pool) pages(keep func(*Frame) bool) []page.PageID {
	p.mu.Lock()
	defer p.mu.Unlock()
	var ids []page.PageID
	for id, i := range p.table {
		if keep(p.frames[i]) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}
