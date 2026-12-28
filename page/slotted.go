package page

import (
	"bytes"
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
	return p.freeEnd() - (slottedHeaderSize + p.numSlots()*slotSize)
}

// Insert 放進一筆紀錄，回傳它的 slot 編號。
// 有已刪除的 slot 就重用（省下 4 bytes）；空間不夠回傳 ErrPageFull，頁面內容不變。
func (p *SlottedPage) Insert(rec []byte) (int, error) {
	n := p.numSlots()
	slot := -1
	for i := 0; i < n; i++ {
		if off, _ := p.slot(i); off == 0 {
			slot = i
			break
		}
	}
	need := len(rec)
	if slot < 0 {
		need += slotSize // 沒有舊格可重用，才要多付 4 bytes 開新格
	}
	if need > p.FreeSpace() {
		return 0, ErrPageFull
	}

	off := p.freeEnd() - len(rec)
	copy(p.buf[off:], rec)
	p.setFreeEnd(off)
	if slot < 0 {
		slot = n
		p.setNumSlots(n + 1)
	}
	p.setSlot(slot, off, len(rec))
	return slot, nil
}

// Get 回傳第 slot 筆紀錄的「複本」。不存在或已刪除回傳 ErrBadSlot。
func (p *SlottedPage) Get(slot int) ([]byte, error) {
	if slot < 0 || slot >= p.numSlots() {
		return nil, fmt.Errorf("%w: %d", ErrBadSlot, slot)
	}
	off, length := p.slot(slot)
	if off == 0 {
		return nil, fmt.Errorf("%w: %d", ErrBadSlot, slot)
	}
	return bytes.Clone(p.buf[off : off+length]), nil
}

// Delete 把第 slot 筆紀錄標記成已刪除。紀錄的 bytes 先留在原地，等 Compact 才回收。
func (p *SlottedPage) Delete(slot int) error {
	if slot < 0 || slot >= p.numSlots() {
		return fmt.Errorf("%w: %d", ErrBadSlot, slot)
	}
	if off, _ := p.slot(slot); off == 0 {
		return fmt.Errorf("%w: %d", ErrBadSlot, slot)
	}
	p.setSlot(slot, 0, 0)
	return nil
}

// Compact 把還活著的紀錄重新緊密排到頁尾，讓刪除留下的洞變回連續的空閒空間。
// slot 編號不變，只有 slot 裡的 offset 會改。
func (p *SlottedPage) Compact() {
	n := p.numSlots()
	recs := make([][]byte, n)
	live := make([]bool, n)
	for i := 0; i < n; i++ {
		if off, length := p.slot(i); off != 0 {
			recs[i] = bytes.Clone(p.buf[off : off+length])
			live[i] = true
		}
	}
	end := PageSize
	for i := 0; i < n; i++ {
		if !live[i] {
			continue
		}
		end -= len(recs[i])
		copy(p.buf[end:], recs[i])
		p.setSlot(i, end, len(recs[i]))
	}
	p.setFreeEnd(end)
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
