package page

import (
	"errors"
	"os"
)

// PageSize 是一頁的大小。SQLite 預設 4KB，PG 8KB，InnoDB 16KB。
const PageSize = 4096

// PageID 是頁號。第 n 頁在檔案的偏移量 = n × PageSize。第 0 頁固定是 meta 頁。
type PageID uint32

var (
	ErrBadMeta     = errors.New("page: meta 頁格式不對")
	ErrInvalidPage = errors.New("page: 頁號不合法")
	ErrBufSize     = errors.New("page: buf 長度必須是 PageSize")
)

// errTODO 是暫時的錯誤，填完 TODO 後就用不到了，可以刪掉。
var errTODO = errors.New("TODO: 還沒實作")

// Pager 把一個檔案當成「一格一格的頁」來讀寫，並管理哪些頁是空的。
// 今天的 Pager 不處理併發：同一時間只能有一個 goroutine 使用（第 10 天的 buffer pool 會負責）。
type Pager struct {
	f    *os.File
	meta meta
}

// Open 打開（或建立）一個頁檔。
func Open(path string) (*Pager, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, err
	}
	p, err := open(f)
	if err != nil {
		f.Close()
		return nil, err
	}
	return p, nil
}

// open 是 Open 真正做事的地方。拆開來是為了出錯時 Open 能統一把檔案關掉。
func open(f *os.File) (*Pager, error) {
	// TODO(步驟 2)：（提示 2）
	//   1. f.Stat() 拿檔案大小
	//   2. 大小是 0（新檔案）：meta = {pageSize: PageSize, numPages: 1}，writeMeta，回傳
	//   3. 大小不是 PageSize 的倍數 → 包著 ErrBadMeta 的錯誤
	//   4. 讀第 0 頁（f.ReadAt），decodeMeta
	//   5. 檔案比 numPages × PageSize 還小 → 包著 ErrBadMeta 的錯誤（比較大沒關係，見 1.5 節）
	return nil, errTODO
}

// NumPages 回傳檔案裡總共有幾頁（含 meta 頁和 free list 裡的空頁）。
func (p *Pager) NumPages() uint32 { return p.meta.numPages }

// Root 回傳 meta 裡記的根節點頁號。0 表示還沒設定。
func (p *Pager) Root() PageID { return p.meta.root }

// SetRoot 更新 meta 裡的根節點頁號並寫回第 0 頁。
func (p *Pager) SetRoot(id PageID) error {
	p.meta.root = id
	return p.writeMeta()
}

// check 確認 id 是可以讀寫的資料頁：1 ≤ id < numPages。第 0 頁只能由 Pager 自己動。
// 不合法時回傳包著 ErrInvalidPage 的錯誤。
func (p *Pager) check(id PageID) error {
	// TODO(步驟 2)
	return errTODO
}

// offset 回傳第 id 頁在檔案裡的位置。
func offset(id PageID) int64 { return int64(id) * PageSize }

// ReadPage 把第 id 頁讀進 buf（len(buf) 必須是 PageSize，否則回傳 ErrBufSize）。
func (p *Pager) ReadPage(id PageID, buf []byte) error {
	// TODO(步驟 2)：檢查 buf 長度 → check(id) → p.f.ReadAt
	return errTODO
}

// WritePage 把 buf 寫到第 id 頁（len(buf) 必須是 PageSize，否則回傳 ErrBufSize）。
func (p *Pager) WritePage(id PageID, buf []byte) error {
	// TODO(步驟 2)：檢查 buf 長度 → check(id) → p.f.WriteAt
	return errTODO
}

// Allocate 配置一個新頁，回傳它的頁號。新頁的內容全部是 0。
// 有空頁就優先重用（從 free list 拿），沒有才把檔案變長。
func (p *Pager) Allocate() (PageID, error) {
	// TODO(步驟 4)：freeHead 不是 0 就從 free list 拿（提示 4）

	// TODO(步驟 3)：沒有空頁，把檔案變長一頁（提示 3）
	//   1. id := PageID(p.meta.numPages)
	//   2. 在 offset(id) 寫一整頁的 0（先長檔……）
	//   3. numPages++，writeMeta（……再改 meta，順序見 1.5 節）
	return 0, errTODO
}

// Free 把第 id 頁還給 free list：在這一頁的開頭寫下「原本的第一個空頁」，再把 freeHead 指向它。
// 檔案不會變小。重複 Free 同一頁會把 free list 弄壞（今天不檢查，見加分題）。
func (p *Pager) Free(id PageID) error {
	// TODO(步驟 4)：（提示 4）
	//   1. check(id)
	//   2. 準備一整頁 buf，前 4 bytes 寫 p.meta.freeHead，寫到第 id 頁
	//   3. p.meta.freeHead = id，writeMeta
	return errTODO
}

// writeMeta 把 p.meta 編碼成一整頁，寫到第 0 頁。
func (p *Pager) writeMeta() error {
	buf := make([]byte, PageSize)
	encodeMeta(p.meta, buf)
	_, err := p.f.WriteAt(buf, 0)
	return err
}

// Sync 把所有寫入 fsync 到磁碟。
func (p *Pager) Sync() error { return p.f.Sync() }

// Close 寫回 meta、fsync，再關檔。
func (p *Pager) Close() error {
	if err := p.writeMeta(); err != nil {
		p.f.Close()
		return err
	}
	if err := p.f.Sync(); err != nil {
		p.f.Close()
		return err
	}
	return p.f.Close()
}
