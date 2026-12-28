package page

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
)

// Slotted page 的格式（一整頁 PageSize bytes，全部 little-endian）：
//
//	0         4                  4+4*numSlots       freeEnd          PageSize
//	| header  | slot 0 | slot 1 | ... |   空閒空間    | ... | 紀錄1 | 紀錄0 |
//	           slot 陣列往後長 →                       ← 紀錄往前長
//
//	header：numSlots(2) freeEnd(2)
//	slot：  offset(2)   length(2)    offset = 0 表示這格已刪除
//
// numSlots 包含已刪除的 slot；freeEnd 是紀錄區的開頭，空頁時等於 PageSize。
// offset 不可能是 0（那是 header 的位置），所以拿 0 當「已刪除」的記號。
const (
	slottedHeaderSize = 4
	slotSize          = 4
)

// errTODO 是暫時的錯誤，填完 TODO 後就用不到了，可以刪掉。
var errTODO = errors.New("TODO: 還沒實作")

var (
	ErrPageFull = errors.New("page: 這一頁放不下")
	ErrBadSlot  = errors.New("page: slot 不存在或已刪除")
)

// SlottedPage 在一個 PageSize 大小的 []byte 上操作，不會複製它。
// 改動直接寫進 buf，之後把 buf 交給 Pager.WritePage 就存進檔案了。
type SlottedPage struct {
	buf []byte
}

// NewSlottedPage 把 buf 初始化成一個空的 slotted page。
func NewSlottedPage(buf []byte) *SlottedPage {
	p := &SlottedPage{buf: buf}
	p.setNumSlots(0)
	p.setFreeEnd(PageSize)
	return p
}

// LoadSlottedPage 把一個已經是 slotted page 的 buf（例如剛從 Pager 讀出來的）包起來。
func LoadSlottedPage(buf []byte) *SlottedPage {
	return &SlottedPage{buf: buf}
}

// ---- header 與 slot 的讀寫小工具 ----

func (p *SlottedPage) numSlots() int { return int(binary.LittleEndian.Uint16(p.buf[0:2])) }
func (p *SlottedPage) setNumSlots(n int) {
	binary.LittleEndian.PutUint16(p.buf[0:2], uint16(n))
}
func (p *SlottedPage) freeEnd() int     { return int(binary.LittleEndian.Uint16(p.buf[2:4])) }
func (p *SlottedPage) setFreeEnd(n int) { binary.LittleEndian.PutUint16(p.buf[2:4], uint16(n)) }

// slot 回傳第 i 個 slot 的 offset 和 length。
func (p *SlottedPage) slot(i int) (off, length int) {
	b := p.buf[slottedHeaderSize+i*slotSize:]
	return int(binary.LittleEndian.Uint16(b[0:2])), int(binary.LittleEndian.Uint16(b[2:4]))
}

func (p *SlottedPage) setSlot(i, off, length int) {
	b := p.buf[slottedHeaderSize+i*slotSize:]
	binary.LittleEndian.PutUint16(b[0:2], uint16(off))
	binary.LittleEndian.PutUint16(b[2:4], uint16(length))
}

// ---- 對外的方法 ----

// NumSlots 回傳 slot 陣列有幾格（包含已刪除的）。
func (p *SlottedPage) NumSlots() int { return p.numSlots() }

// FreeSpace 回傳 slot 陣列尾端到紀錄區開頭之間「連續」的空閒 bytes。
// 刪除留下的洞不算，要 Compact 之後才會併進來。
func (p *SlottedPage) FreeSpace() int {
	// TODO(步驟 1)：freeEnd − (header + numSlots × slotSize)
	return 0
}

// Insert 放進一筆紀錄，回傳它的 slot 編號。
// 有已刪除的 slot 就重用（省下 4 bytes）；空間不夠回傳 ErrPageFull，頁面內容不變。
func (p *SlottedPage) Insert(rec []byte) (int, error) {
	// TODO(步驟 2)：先找有沒有已刪除的 slot（offset == 0）可以重用（提示 3）

	// TODO(步驟 1)：（提示 1）
	//   1. need := len(rec) + slotSize（要一格新的 slot）
	//   2. need > FreeSpace() → return 0, ErrPageFull（這時候頁面一個 byte 都還沒改）
	//   3. off := freeEnd − len(rec)，把 rec 複製到 buf[off:]，setFreeEnd(off)
	//   4. 新 slot 的編號 = numSlots；setNumSlots(+1)，setSlot(編號, off, len(rec))
	return 0, errTODO
}

// Get 回傳第 slot 筆紀錄的「複本」。不存在或已刪除回傳 ErrBadSlot。
func (p *SlottedPage) Get(slot int) ([]byte, error) {
	// TODO(步驟 1)：
	//   1. slot 超出 0..numSlots-1 → 包著 ErrBadSlot 的錯誤：fmt.Errorf("%w: %d", ErrBadSlot, slot)
	//   2. offset == 0（已刪除）→ 同上（步驟 2 才會出現，但現在就可以先寫）
	//   3. 回傳 buf[off:off+length] 的「複本」（提示 2）
	return nil, errTODO
}

// Delete 把第 slot 筆紀錄標記成已刪除。紀錄的 bytes 先留在原地，等 Compact 才回收。
func (p *SlottedPage) Delete(slot int) error {
	// TODO(步驟 2)：範圍和已刪除的檢查跟 Get 一樣，然後 setSlot(slot, 0, 0)
	return errTODO
}

// Compact 把還活著的紀錄重新緊密排到頁尾，讓刪除留下的洞變回連續的空閒空間。
// slot 編號不變，只有 slot 裡的 offset 會改。
func (p *SlottedPage) Compact() {
	// TODO(步驟 3)：（提示 4）
	//   1. 先把每個活著的紀錄「複製」出來（bytes.Clone），記住它是第幾格
	//   2. end := PageSize，依序把每筆紀錄放回 buf[end-len : end]，end 往前移
	//   3. 更新那一格 slot 的 offset（length 不變、slot 編號不變）
	//   4. setFreeEnd(end)
}

// String 把頁面印成人看得懂的樣子（已寫好），除錯時用 t.Log(p.String()) 看看頁面裡現在長怎樣。
func (p *SlottedPage) String() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "numSlots=%d freeEnd=%d freeSpace=%d\n", p.numSlots(), p.freeEnd(), p.FreeSpace())
	for i := 0; i < p.numSlots(); i++ {
		off, length := p.slot(i)
		if off == 0 {
			fmt.Fprintf(&sb, "  [%d] (deleted)\n", i)
			continue
		}
		fmt.Fprintf(&sb, "  [%d] off=%d len=%d %q\n", i, off, length, p.buf[off:off+length])
	}
	return sb.String()
}
