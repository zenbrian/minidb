package btree

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"

	"minidb/page"
)

// 節點在頁裡的格式（全部 little-endian）：
//
//	0        12              12+2*nkeys
//	| header | offset 陣列    | cell 0 | cell 1 | ... | 0 0 0 ... |
//
//	header（12 bytes）：
//	  0  type(1)   1 = 內部節點，2 = 葉節點
//	  1  （保留，0）
//	  2  nkeys(2)
//	  4  next(4)   葉節點：右邊兄弟的頁號，0 = 沒有。內部節點：0
//	  8  first(4)  內部節點：最左邊子節點的頁號。葉節點：0
//
//	offset 陣列：每格 2 bytes，第 i 格是 cell i 在頁裡的位置
//
//	葉節點的 cell：  klen(2) vlen(2)  key  value
//	內部節點的 cell：klen(2) child(4) key      （child 是這個 key 右邊的子節點）
const (
	typeInternal = 1
	typeLeaf     = 2

	nodeHeaderSize   = 12
	offsetSize       = 2
	leafCellHeader   = 4 // klen + vlen
	internCellHeader = 6 // klen + child
)

var (
	ErrBadNode  = errors.New("btree: 節點格式不對")
	ErrNodeFull = errors.New("btree: 節點放不進一頁")
	errTODO     = errors.New("btree: TODO") // 全部做完後把這行刪掉
)

// le 是 binary.LittleEndian 的簡寫：le.PutUint16(buf[2:], x)、le.Uint32(buf[4:]) …
var le = binary.LittleEndian

// node 是解碼到記憶體的節點。改完之後用 encode 寫回頁裡。
//
//	葉節點：  keys[i] 對應 vals[i]
//	內部節點：len(children) == len(keys)+1，children[i] 在 keys[i] 左邊、children[i+1] 在右邊
//
// keys 一定由小到大，沒有重複。
type node struct {
	leaf     bool
	next     page.PageID // 只有葉節點用
	keys     [][]byte
	vals     [][]byte      // 只有葉節點用
	children []page.PageID // 只有內部節點用
}

// checkShape 檢查 keys、vals、children 的數量對不對得上（已寫好，encode 會用到）。
func (n *node) checkShape() error {
	if n.leaf && len(n.vals) != len(n.keys) {
		return fmt.Errorf("%w: 葉節點有 %d 個 key、%d 個 value", ErrBadNode, len(n.keys), len(n.vals))
	}
	if !n.leaf && len(n.children) != len(n.keys)+1 {
		return fmt.Errorf("%w: 內部節點有 %d 個 key、%d 個子節點", ErrBadNode, len(n.keys), len(n.children))
	}
	return nil
}

// size 回傳這個節點編碼後要幾個 bytes（header + offset 陣列 + 所有 cell）。
func (n *node) size() int {
	// TODO(步驟 1)：
	//   total 從 nodeHeaderSize 開始，每個 key 加上 offsetSize 和它的 cell 大小
	//   葉節點的 cell：  leafCellHeader + len(key) + len(value)
	//   內部節點的 cell：internCellHeader + len(key)
	return 0
}

// encode 把節點寫進 buf（一整頁）。放不下回傳 ErrNodeFull，而且 buf 一個 byte 都不改。
func (n *node) encode(buf []byte) error {
	if err := n.checkShape(); err != nil {
		return err
	}
	// TODO(步驟 2)：（提示 1）
	//   1. size() > len(buf) → ErrNodeFull（要在改 buf 之前檢查）
	//   2. clear(buf)，寫 header：type、nkeys，葉節點寫 next，內部節點寫 children[0]
	//   3. pos 從 nodeHeaderSize + nkeys*offsetSize 開始，對每個 key：
	//        把 pos 寫進 offset 陣列第 i 格
	//        寫 cell，pos 往後移 cell 的大小
	return errTODO
}

// decode 從一頁解出節點。keys 和 vals 都是複本，之後 buf 被改掉也不受影響。
// 內容不合理（type 不認識、offset 或長度超出頁面）回傳包著 ErrBadNode 的錯誤，不能 panic。
func decode(buf []byte) (*node, error) {
	// TODO(步驟 3)：（提示 2）
	//   1. len(buf) < nodeHeaderSize → ErrBadNode
	//   2. type 不是 1 也不是 2 → ErrBadNode（整頁都是 0 的頁，type 是 0，會在這裡被擋下）
	//   3. 讀 nkeys；offset 陣列的尾端超出 buf → ErrBadNode
	//   4. 內部節點先把 first 放進 children[0]；葉節點讀 next
	//   5. 對每個 i：讀 offset，檢查 cell 的 header 沒超出 buf，再讀長度，
	//      檢查 key（和 value）也沒超出 buf，最後用 bytes.Clone 複製出來（要 import "bytes"）
	return nil, errTODO
}

// search 用二分搜尋找第一個 >= key 的位置 i。keys[i] 剛好等於 key 時 found 是 true。
// 每個 key 都比 key 小（或節點是空的）時，i == len(keys)。
func (n *node) search(key []byte) (i int, found bool) {
	// TODO(步驟 4)：自己寫二分搜尋，用 bytes.Compare 比大小（提示 3）
	return 0, false
}

// childIndex 回傳要找 key 的話，該往 children 的第幾個走。只能用在內部節點。
// key 剛好等於分隔 key 時要往右邊走。
func (n *node) childIndex(key []byte) int {
	// TODO(步驟 5)：用 search 的結果，想一想 found 是 true 時要不要 +1（1.5 節的圖）
	return 0
}

// String 把節點印成人看得懂的樣子（已寫好），除錯時用 t.Log(n) 看。
func (n *node) String() string {
	var sb strings.Builder
	if n.leaf {
		sb.WriteString("葉 [")
		for i, k := range n.keys {
			if i > 0 {
				sb.WriteString(", ")
			}
			fmt.Fprintf(&sb, "%q=%q", k, n.vals[i])
		}
		fmt.Fprintf(&sb, "] → 頁 %d", n.next)
		return sb.String()
	}
	sb.WriteString("內部 ")
	for i, c := range n.children {
		if i > 0 {
			fmt.Fprintf(&sb, " %q ", n.keys[i-1])
		}
		fmt.Fprintf(&sb, "(頁 %d)", c)
	}
	return sb.String()
}
