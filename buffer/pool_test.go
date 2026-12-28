package buffer

import (
	"encoding/binary"
	"errors"
	"math/rand"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"minidb/page"
)

// ---- 測試工具（已寫好） ----

// spyStore 包住真正的 Pager，多做兩件事：記錄讀寫了哪些頁、可以故意讓寫入失敗。
type spyStore struct {
	*page.Pager // 內嵌：沒有改寫的方法（Allocate）直接用 Pager 的
	reads       []page.PageID
	writes      []page.PageID
	syncs       int
	writeErr    error // 不是 nil 的話，WritePage 會回傳它
}

func (s *spyStore) ReadPage(id page.PageID, buf []byte) error {
	s.reads = append(s.reads, id)
	return s.Pager.ReadPage(id, buf)
}

func (s *spyStore) WritePage(id page.PageID, buf []byte) error {
	if s.writeErr != nil {
		return s.writeErr
	}
	s.writes = append(s.writes, id)
	return s.Pager.WritePage(id, buf)
}

func (s *spyStore) Sync() error {
	s.syncs++
	return s.Pager.Sync()
}

// resetLog 清掉目前為止的讀寫記錄。
func (s *spyStore) resetLog() { s.reads, s.writes, s.syncs = nil, nil, 0 }

// 測試把一個數字放在頁的開頭 8 bytes，當成這一頁的「內容」。
func setVal(data []byte, v uint64) { binary.LittleEndian.PutUint64(data, v) }
func val(data []byte) uint64       { return binary.LittleEndian.Uint64(data) }

// newTestPool 建立一個檔案，裡面有第 1～pages 頁（第 i 頁的內容是數字 i），
// 再開一個有 frames 格的 buffer pool。測試結束時會自動檢查有沒有人忘記 unpin。
func newTestPool(t *testing.T, frames, pages int) (*Pool, *spyStore) {
	t.Helper()
	pg, err := page.Open(filepath.Join(t.TempDir(), "pool.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pg.Close() })
	for i := 1; i <= pages; i++ {
		id, err := pg.Allocate()
		if err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, page.PageSize)
		setVal(buf, uint64(id))
		if err := pg.WritePage(id, buf); err != nil {
			t.Fatal(err)
		}
	}
	s := &spyStore{Pager: pg}
	p := NewPool(s, frames)
	t.Cleanup(func() {
		if ids := p.PinnedPages(); len(ids) > 0 && !t.Failed() {
			t.Errorf("測試結束時第 %v 頁還被 pin 住：有人忘記 UnpinPage", ids)
		}
	})
	return p, s
}

func mustFetch(t *testing.T, p *Pool, id page.PageID) *Frame {
	t.Helper()
	f, err := p.FetchPage(id)
	if err != nil {
		t.Fatalf("FetchPage(%d): %v", id, err)
	}
	if f.ID() != id {
		t.Fatalf("FetchPage(%d) 拿到第 %d 頁", id, f.ID())
	}
	return f
}

func mustUnpin(t *testing.T, p *Pool, id page.PageID, dirty bool) {
	t.Helper()
	if err := p.UnpinPage(id, dirty); err != nil {
		t.Fatalf("UnpinPage(%d, %v): %v", id, dirty, err)
	}
}

// readVal 透過 pool 讀第 id 頁的數字（fetch → 讀 → unpin）。
func readVal(t *testing.T, p *Pool, id page.PageID) uint64 {
	t.Helper()
	v := val(mustFetch(t, p, id).Data())
	mustUnpin(t, p, id, false)
	return v
}

// writeVal 透過 pool 改第 id 頁的數字（fetch → 改 → unpin dirty）。
func writeVal(t *testing.T, p *Pool, id page.PageID, v uint64) {
	t.Helper()
	setVal(mustFetch(t, p, id).Data(), v)
	mustUnpin(t, p, id, true)
}

// diskVal 跳過 pool，直接看磁碟上第 id 頁的數字。
func diskVal(t *testing.T, s *spyStore, id page.PageID) uint64 {
	t.Helper()
	buf := make([]byte, page.PageSize)
	if err := s.Pager.ReadPage(id, buf); err != nil {
		t.Fatalf("直接讀第 %d 頁: %v", id, err)
	}
	return val(buf)
}

func wantPages(t *testing.T, what string, got []page.PageID, want ...page.PageID) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v，預期 %v", what, got, want)
	}
}

// ---- 範例測試（已寫好） ----

// 步驟 1：替換器單獨測試，跟 pool 無關。
func TestLRU(t *testing.T) {
	l := newLRU()
	if _, ok := l.victim(); ok {
		t.Fatal("空的 lru 不應該有 victim")
	}
	l.add(0)
	l.add(1)
	l.add(2)
	l.remove(1)
	l.remove(7) // 不在裡面：什麼都不做
	l.remove(0)
	l.add(0) // 0 又用了一次，排到最後面
	for _, want := range []int{2, 0} {
		if got, ok := l.victim(); !ok || got != want {
			t.Fatalf("victim = %d, %v，預期 %d", got, ok, want)
		}
	}
	if got, ok := l.victim(); ok {
		t.Fatalf("應該空了，卻拿到 %d", got)
	}
}

// 步驟 2：第二次拿同一頁不用讀磁碟，而且拿到的是同一格。
func TestFetchHit(t *testing.T) {
	p, s := newTestPool(t, 3, 3)
	a := mustFetch(t, p, 1)
	b := mustFetch(t, p, 1)
	if a != b {
		t.Fatal("同一頁被放進兩個不同的 frame")
	}
	if v := val(a.Data()); v != 1 {
		t.Fatalf("內容 = %d，預期 1", v)
	}
	mustUnpin(t, p, 1, false)
	wantPages(t, "PinnedPages（還有一個人在用）", p.PinnedPages(), 1)
	mustUnpin(t, p, 1, false)
	wantPages(t, "PinnedPages", p.PinnedPages())
	readVal(t, p, 1)

	wantPages(t, "讀過的頁", s.reads, 1)
	if st := p.Stats(); st.Hits != 2 || st.Misses != 1 {
		t.Fatalf("Stats = %v，預期命中 2、未命中 1", st)
	}
}

// 步驟 2：unpin 太多次、unpin 不在記憶體的頁，都要回錯誤。
func TestUnpinErrors(t *testing.T) {
	p, _ := newTestPool(t, 3, 3)
	readVal(t, p, 1)
	for _, id := range []page.PageID{1, 2} {
		if err := p.UnpinPage(id, false); !errors.Is(err, ErrNotPinned) {
			t.Fatalf("UnpinPage(%d) err = %v，預期 ErrNotPinned", id, err)
		}
	}
}

// 步驟 2：讀取失敗時，frame 要還回去，而且不能把壞掉的頁登記到 table。
func TestReadFails(t *testing.T) {
	p, _ := newTestPool(t, 1, 1)
	for i := 0; i < 3; i++ { // 第 99 頁不存在。漏還 frame 的話，第 2 次就會變成 ErrNoFreeFrame
		if _, err := p.FetchPage(99); !errors.Is(err, page.ErrInvalidPage) {
			t.Fatalf("第 %d 次 FetchPage(99) err = %v，預期 ErrInvalidPage", i+1, err)
		}
	}
	if v := readVal(t, p, 1); v != 1 {
		t.Fatalf("第 1 頁 = %d，預期 1", v)
	}
}

// 步驟 3：全部都被 pin 住就拿不到新的頁；放掉一個就可以了。
func TestAllPinned(t *testing.T) {
	p, _ := newTestPool(t, 2, 3)
	mustFetch(t, p, 1)
	mustFetch(t, p, 2)
	if _, err := p.FetchPage(3); !errors.Is(err, ErrNoFreeFrame) {
		t.Fatalf("FetchPage(3) err = %v，預期 ErrNoFreeFrame", err)
	}
	mustFetch(t, p, 1) // 已經在記憶體裡的還是拿得到
	mustUnpin(t, p, 1, false)

	mustUnpin(t, p, 2, false)
	if v := readVal(t, p, 3); v != 3 {
		t.Fatalf("第 3 頁 = %d，預期 3", v)
	}
	wantPages(t, "CachedPages", p.CachedPages(), 1, 3)
	mustUnpin(t, p, 1, false)
}

// 步驟 3：兩個人用同一頁，一個改過、一個沒改。後放手的說「我沒改」，不能把 dirty 蓋掉。
func TestDirtySticky(t *testing.T) {
	p, s := newTestPool(t, 1, 2)
	f := mustFetch(t, p, 1)
	mustFetch(t, p, 1)
	setVal(f.Data(), 100)
	mustUnpin(t, p, 1, true)
	mustUnpin(t, p, 1, false)

	readVal(t, p, 2) // 只有一格，第 1 頁會被換出
	wantPages(t, "寫回的頁", s.writes, 1)
	if v := diskVal(t, s, 1); v != 100 {
		t.Fatalf("磁碟上第 1 頁 = %d，預期 100（修改不見了）", v)
	}
}

// 步驟 3：換出時寫回失敗，修改過的內容不能弄丟。
func TestEvictWriteFails(t *testing.T) {
	p, s := newTestPool(t, 1, 2)
	writeVal(t, p, 1, 100)

	diskFull := errors.New("磁碟滿了")
	s.writeErr = diskFull
	for i := 0; i < 2; i++ {
		if _, err := p.FetchPage(2); !errors.Is(err, diskFull) {
			t.Fatalf("第 %d 次 FetchPage(2) err = %v，預期「磁碟滿了」", i+1, err)
		}
	}
	if v := readVal(t, p, 1); v != 100 {
		t.Fatalf("寫回失敗後第 1 頁 = %d，預期 100", v)
	}

	s.writeErr = nil // 磁碟恢復了
	if v := readVal(t, p, 2); v != 2 {
		t.Fatalf("第 2 頁 = %d，預期 2", v)
	}
	if v := diskVal(t, s, 1); v != 100 {
		t.Fatalf("磁碟上第 1 頁 = %d，預期 100", v)
	}
}

// 步驟 4：新頁的內容全部是 0（不能看到那一格上一頁的內容）；改了之後要能存進磁碟。
func TestNewPage(t *testing.T) {
	p, s := newTestPool(t, 1, 1)
	readVal(t, p, 1) // 讓唯一的 frame 裡有東西

	f, err := p.NewPage()
	if err != nil {
		t.Fatalf("NewPage: %v", err)
	}
	if f.ID() != 2 {
		t.Fatalf("新頁是第 %d 頁，預期 2", f.ID())
	}
	for i, b := range f.Data() {
		if b != 0 {
			t.Fatalf("新頁第 %d 個 byte = %d，預期 0", i, b)
		}
	}
	setVal(f.Data(), 200)

	// 唯一的 frame 被 pin 住：NewPage 要失敗，而且不能白白配置一頁
	before := s.NumPages()
	if _, err := p.NewPage(); !errors.Is(err, ErrNoFreeFrame) {
		t.Fatalf("NewPage err = %v，預期 ErrNoFreeFrame", err)
	}
	if n := s.NumPages(); n != before {
		t.Fatalf("NewPage 失敗，檔案卻從 %d 頁變成 %d 頁", before, n)
	}

	mustUnpin(t, p, 2, true)
	readVal(t, p, 1) // 換出第 2 頁
	if v := readVal(t, p, 2); v != 200 {
		t.Fatalf("第 2 頁 = %d，預期 200", v)
	}
}

// 步驟 4：Flush 只寫 dirty 的頁，寫完就不再是 dirty，頁還留在記憶體裡。
func TestFlush(t *testing.T) {
	p, s := newTestPool(t, 4, 4)
	writeVal(t, p, 1, 101)
	writeVal(t, p, 2, 102)
	writeVal(t, p, 3, 103)
	readVal(t, p, 4)

	for i := 0; i < 2; i++ { // 第 2 次不應該再寫一次
		if err := p.FlushPage(1); err != nil {
			t.Fatalf("FlushPage(1): %v", err)
		}
	}
	if err := p.FlushPage(99); err != nil {
		t.Fatalf("FlushPage（不在記憶體的頁）= %v，預期 nil", err)
	}
	wantPages(t, "FlushPage 寫的頁", s.writes, 1)

	s.resetLog()
	if err := p.FlushAll(); err != nil {
		t.Fatalf("FlushAll: %v", err)
	}
	slices.Sort(s.writes)
	wantPages(t, "FlushAll 寫的頁", s.writes, 2, 3)
	if s.syncs != 1 {
		t.Fatalf("FlushAll 呼叫 Sync %d 次，預期 1 次", s.syncs)
	}
	for id := page.PageID(1); id <= 3; id++ {
		if v := diskVal(t, s, id); v != uint64(id)+100 {
			t.Fatalf("磁碟上第 %d 頁 = %d，預期 %d", id, v, id+100)
		}
	}
	wantPages(t, "CachedPages", p.CachedPages(), 1, 2, 3, 4)
}

// 步驟 6：8 個 goroutine 搶 8 格 frame，各自把自己的 4 頁輪流 +1。少任何一次就是更新遺失。
func TestConcurrentPool(t *testing.T) {
	const workers, perWorker, rounds = 8, 4, 500
	p, _ := newTestPool(t, workers, workers*perWorker)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for r := 0; r < rounds; r++ {
				id := page.PageID(w*perWorker + r%perWorker + 1)
				f, err := p.FetchPage(id)
				if err != nil {
					t.Errorf("FetchPage(%d): %v", id, err)
					return
				}
				setVal(f.Data(), val(f.Data())+1)
				if err := p.UnpinPage(id, true); err != nil {
					t.Errorf("UnpinPage(%d): %v", id, err)
					return
				}
			}
		}()
	}
	wg.Wait()
	if t.Failed() {
		return
	}
	for id := page.PageID(1); id <= workers*perWorker; id++ {
		want := uint64(id) + rounds/perWorker
		if v := readVal(t, p, id); v != want {
			t.Fatalf("第 %d 頁 = %d，預期 %d", id, v, want)
		}
	}
}

// ---- 你的測試 ----

func TestEvictOrder(t *testing.T) {
	p, s := newTestPool(t, 3, 5)

	writeVal(t, p, 1, 100) // lru: [1(dirty)]
	readVal(t, p, 2)       // lru: [1, 2]
	readVal(t, p, 3)       // lru: [1, 2, 3]
	readVal(t, p, 1)       // lru: [2, 3, 1]（第 1 頁變成剛用過）

	// 讀第 4 頁 → 換出最久沒用的第 2 頁（clean，不寫回）
	readVal(t, p, 4) // lru: [3, 1, 4]
	wantPages(t, "CachedPages", p.CachedPages(), 1, 3, 4)
	wantPages(t, "s.writes", s.writes)

	// 讀第 5 頁 → 換出第 3 頁（clean，不寫回）
	readVal(t, p, 5) // lru: [1, 4, 5]
	wantPages(t, "CachedPages", p.CachedPages(), 1, 4, 5)
	wantPages(t, "s.writes", s.writes)

	// 讀第 2 頁 → 換出第 1 頁（dirty！必須寫回磁碟）
	readVal(t, p, 2) // lru: [4, 5, 2]
	wantPages(t, "CachedPages", p.CachedPages(), 2, 4, 5)
	wantPages(t, "s.writes", s.writes, 1)
	if v := diskVal(t, s, 1); v != 100 {
		t.Fatalf("磁碟上第 1 頁 = %d，預期 100", v)
	}

	// 再讀第 1 頁回來，值還是 100
	if v := readVal(t, p, 1); v != 100 {
		t.Fatalf("讀回第 1 頁 = %d，預期 100", v)
	}
}

func TestForgetUnpin(t *testing.T) {
	p, _ := newTestPool(t, 3, 4)
	mustFetch(t, p, 1)
	mustFetch(t, p, 2)
	mustFetch(t, p, 3)
	wantPages(t, "PinnedPages", p.PinnedPages(), 1, 2, 3)

	if _, err := p.FetchPage(4); !errors.Is(err, ErrNoFreeFrame) {
		t.Fatalf("FetchPage(4) err = %v，預期 ErrNoFreeFrame", err)
	}

	// 補上第 2 頁的 unpin，就能換出第 2 頁來讀第 4 頁
	mustUnpin(t, p, 2, false)
	if v := readVal(t, p, 4); v != 4 {
		t.Fatalf("第 4 頁 = %d，預期 4", v)
	}
	wantPages(t, "CachedPages", p.CachedPages(), 1, 3, 4)

	// 補齊第 1、3 頁的 unpin，讓 Cleanup 的自動抓漏檢查通過
	mustUnpin(t, p, 1, false)
	mustUnpin(t, p, 3, false)
}

func TestRandomPool(t *testing.T) {
	const frames, pages, steps = 10, 100, 20_000
	p, s := newTestPool(t, frames, pages)
	rng := rand.New(rand.NewSource(1))

	model := make([]uint64, pages+1)
	for i := 1; i <= pages; i++ {
		model[i] = uint64(i)
	}

	for step := 0; step < steps; step++ {
		a := page.PageID(1 + rng.Intn(pages))
		switch r := rng.Intn(100); {
		case r < 50: // 50% 讀
			if got := readVal(t, p, a); got != model[a] {
				t.Fatalf("step %d: readVal(%d) = %d，預期 %d", step, a, got, model[a])
			}
		case r < 75: // 25% 寫
			v := rng.Uint64()
			writeVal(t, p, a, v)
			model[a] = v
		default: // 25% 同時 pin 兩頁並交換內容（a == b 也合法，同一頁 pin 兩次）
			b := page.PageID(1 + rng.Intn(pages))
			fa := mustFetch(t, p, a)
			fb := mustFetch(t, p, b)
			va, vb := val(fa.Data()), val(fb.Data())
			setVal(fa.Data(), vb)
			setVal(fb.Data(), va)
			mustUnpin(t, p, a, true)
			mustUnpin(t, p, b, true)
			model[a], model[b] = model[b], model[a]
		}
	}

	if err := p.FlushAll(); err != nil {
		t.Fatalf("FlushAll: %v", err)
	}
	for id := page.PageID(1); id <= pages; id++ {
		if got := diskVal(t, s, id); got != model[id] {
			t.Fatalf("FlushAll 後磁碟第 %d 頁 = %d，預期 %d", id, got, model[id])
		}
	}
	t.Log(p.Stats())
}
