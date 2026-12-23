package page

import (
	"encoding/binary"
	"fmt"
)

// 第 0 頁（meta 頁）的格式，全部 little-endian：
//
//	偏移  長度  欄位
//	   0     8  magic     "MINIDBPG"
//	   8     4  version   1
//	  12     4  pageSize  4096
//	  16     4  numPages  檔案裡總共有幾頁（含第 0 頁）
//	  20     4  freeHead  free list 的第一頁，0 表示沒有空頁
//	  24     4  root      根節點的頁號（第 11 天起給 B+ Tree 用）
//	  28     …  其餘補 0
const (
	magic       = "MINIDBPG"
	version     = 1
	metaMinSize = 28
)

// meta 是第 0 頁的內容，Pager 開檔時讀進記憶體，每次改完立刻寫回第 0 頁。
type meta struct {
	pageSize uint32
	numPages uint32
	freeHead PageID
	root     PageID
}

// encodeMeta 把 m 寫進 buf（長度至少 metaMinSize）。
func encodeMeta(m meta, buf []byte) {
	copy(buf[0:8], magic)
	binary.LittleEndian.PutUint32(buf[8:12], version)
	binary.LittleEndian.PutUint32(buf[12:16], m.pageSize)
	binary.LittleEndian.PutUint32(buf[16:20], m.numPages)
	binary.LittleEndian.PutUint32(buf[20:24], uint32(m.freeHead))
	binary.LittleEndian.PutUint32(buf[24:28], uint32(m.root))
}

// decodeMeta 從 buf 讀回 meta，並檢查 magic、version、pageSize、numPages。
// 任何一個不對都回傳包著 ErrBadMeta 的錯誤：fmt.Errorf("%w: ...", ErrBadMeta, ...)
func decodeMeta(buf []byte) (meta, error) {
	if len(buf) < metaMinSize {
		return meta{}, fmt.Errorf("%w: buffer 太短 (%d < %d)", ErrBadMeta, len(buf), metaMinSize)
	}
	if string(buf[0:8]) != magic {
		return meta{}, fmt.Errorf("%w: magic = %q", ErrBadMeta, buf[0:8])
	}
	if v := binary.LittleEndian.Uint32(buf[8:12]); v != version {
		return meta{}, fmt.Errorf("%w: version = %d", ErrBadMeta, v)
	}
	m := meta{
		pageSize: binary.LittleEndian.Uint32(buf[12:16]),
		numPages: binary.LittleEndian.Uint32(buf[16:20]),
		freeHead: PageID(binary.LittleEndian.Uint32(buf[20:24])),
		root:     PageID(binary.LittleEndian.Uint32(buf[24:28])),
	}
	if m.pageSize != PageSize {
		return meta{}, fmt.Errorf("%w: pageSize = %d", ErrBadMeta, m.pageSize)
	}
	if m.numPages == 0 {
		return meta{}, fmt.Errorf("%w: numPages = 0", ErrBadMeta)
	}
	return m, nil
}
