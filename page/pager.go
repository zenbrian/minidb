package page

import (
	"encoding/binary"
	"errors"
	"fmt"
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
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := info.Size()

	// 新檔案：只有一個 meta 頁
	p := &Pager{f: f}
	if size == 0 {
		p.meta = meta{pageSize: PageSize, numPages: 1}
		if err := p.writeMeta(); err != nil {
			return nil, err
		}
		return p, nil
	}

	if size%PageSize != 0 {
		return nil, fmt.Errorf("%w: 檔案大小 %d 不是 %d 的倍數", ErrBadMeta, size, PageSize)
	}

	// 舊檔案：讀第 0 頁、驗證 meta
	buf := make([]byte, PageSize)
	if _, err := f.ReadAt(buf, 0); err != nil {
		return nil, err
	}
	m, err := decodeMeta(buf)
	if err != nil {
		return nil, err
	}
	// 檔案比 meta 說的小就是壞了；比較大沒關係（Allocate 長檔後、寫 meta 前當機，只是浪費一頁）
	if size < int64(m.numPages)*PageSize {
		return nil, fmt.Errorf("%w: 檔案太短 (%d < %d)", ErrBadMeta, size, int64(m.numPages)*PageSize)
	}
	p.meta = m
	return p, nil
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
	if id == 0 || uint32(id) >= p.meta.numPages {
		return fmt.Errorf("%w: %d (numPages=%d)", ErrInvalidPage, id, p.meta.numPages)
	}
	return nil
}

// offset 回傳第 id 頁在檔案裡的位置。
func offset(id PageID) int64 { return int64(id) * PageSize }

// ReadPage 把第 id 頁讀進 buf（len(buf) 必須是 PageSize，否則回傳 ErrBufSize）。
func (p *Pager) ReadPage(id PageID, buf []byte) error {
	if len(buf) != PageSize {
		return ErrBufSize
	}
	if err := p.check(id); err != nil {
		return err
	}
	_, err := p.f.ReadAt(buf, offset(id))
	return err
}

// WritePage 把 buf 寫到第 id 頁（len(buf) 必須是 PageSize，否則回傳 ErrBufSize）。
func (p *Pager) WritePage(id PageID, buf []byte) error {
	if len(buf) != PageSize {
		return ErrBufSize
	}
	if err := p.check(id); err != nil {
		return err
	}
	_, err := p.f.WriteAt(buf, offset(id))
	return err
}

// Allocate 配置一個新頁，回傳它的頁號。新頁的內容全部是 0。
// 有空頁就優先重用（從 free list 拿），沒有才把檔案變長。
func (p *Pager) Allocate() (PageID, error) {
	if id := p.meta.freeHead; id != 0 {
		buf := make([]byte, PageSize)
		if _, err := p.f.ReadAt(buf, offset(id)); err != nil {
			return 0, err
		}
		next := PageID(binary.LittleEndian.Uint32(buf[0:4]))
		p.meta.freeHead = next
		if err := p.writeMeta(); err != nil {
			return 0, err
		}
		// 把這一頁清成全 0 再交出去（不然呼叫者會看到 next 或舊資料）
		if _, err := p.f.WriteAt(make([]byte, PageSize), offset(id)); err != nil {
			return 0, err
		}
		return id, nil
	}
	id := PageID(p.meta.numPages)
	if _, err := p.f.WriteAt(make([]byte, PageSize), offset(id)); err != nil {
		return 0, err
	}
	p.meta.numPages++
	if err := p.writeMeta(); err != nil {
		return 0, err
	}
	return id, nil
}

// Free 把第 id 頁還給 free list：在這一頁的開頭寫下「原本的第一個空頁」，再把 freeHead 指向它。
// 檔案不會變小。重複 Free 同一頁會把 free list 弄壞（今天不檢查，見加分題）。
func (p *Pager) Free(id PageID) error {
	if err := p.check(id); err != nil {
		return err
	}
	buf := make([]byte, PageSize)
	binary.LittleEndian.PutUint32(buf[0:4], uint32(p.meta.freeHead)) // 1. 讓這頁指向「原本第一個空頁」
	if _, err := p.f.WriteAt(buf, offset(id)); err != nil {          // 2. 先寫進這頁（防止當機指到垃圾）
		return err
	}
	p.meta.freeHead = id // 3. 把 freeHead 改成這頁並立刻寫回第 0 頁
	return p.writeMeta()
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
