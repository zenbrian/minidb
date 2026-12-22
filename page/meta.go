package page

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
	// TODO(步驟 1)：照上面的表格把 6 個欄位寫進 buf（提示 1）
	//   magic 用 copy(buf[0:8], magic)
	//   其他用 binary.LittleEndian.PutUint32；PageID 要先轉成 uint32
}

// decodeMeta 從 buf 讀回 meta，並檢查 magic、version、pageSize、numPages。
// 任何一個不對都回傳包著 ErrBadMeta 的錯誤：fmt.Errorf("%w: ...", ErrBadMeta, ...)
func decodeMeta(buf []byte) (meta, error) {
	// TODO(步驟 1)：
	//   1. len(buf) < metaMinSize → 錯誤
	//   2. magic 不是 "MINIDBPG" → 錯誤
	//   3. version 不是 1 → 錯誤
	//   4. 讀出 4 個欄位；pageSize 不是 PageSize、numPages 是 0 → 錯誤
	return meta{}, errTODO
}
