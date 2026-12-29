package btree

import (
	"bytes"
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
	total := nodeHeaderSize
	for i, k := range n.keys {
		total += offsetSize
		if n.leaf {
			total += leafCellHeader + len(k) + len(n.vals[i])
		} else {
			total += internCellHeader + len(k)
		}
	}
	return total
}

// encode 把節點寫進 buf（一整頁）。放不下回傳 ErrNodeFull，而且 buf 一個 byte 都不改。
func (n *node) encode(buf []byte) error {
	if err := n.checkShape(); err != nil {
		return err
	}
	if n.size() > len(buf) {
		return ErrNodeFull
	}
	clear(buf)

	if n.leaf {
		buf[0] = typeLeaf
		le.PutUint32(buf[4:8], uint32(n.next))
	} else {
		buf[0] = typeInternal
		le.PutUint32(buf[8:12], uint32(n.children[0]))
	}
	le.PutUint16(buf[2:4], uint16(len(n.keys)))

	pos := nodeHeaderSize + len(n.keys)*offsetSize
	for i, k := range n.keys {
		le.PutUint16(buf[nodeHeaderSize+i*offsetSize:], uint16(pos))
		le.PutUint16(buf[pos:], uint16(len(k)))
		if n.leaf {
			le.PutUint16(buf[pos+2:], uint16(len(n.vals[i])))
			pos += leafCellHeader
			pos += copy(buf[pos:], k)
			pos += copy(buf[pos:], n.vals[i])
		} else {
			le.PutUint32(buf[pos+2:], uint32(n.children[i+1]))
			pos += internCellHeader
			pos += copy(buf[pos:], k)
		}
	}
	return nil
}

// decode 從一頁解出節點。keys 和 vals 都是複本，之後 buf 被改掉也不受影響。
// 內容不合理（type 不認識、offset 或長度超出頁面）回傳包著 ErrBadNode 的錯誤，不能 panic。
func decode(buf []byte) (*node, error) {
	if len(buf) < nodeHeaderSize {
		return nil, fmt.Errorf("%w: 頁面太短 (%d)", ErrBadNode, len(buf))
	}
	var n *node
	switch buf[0] {
	case typeLeaf:
		n = &node{leaf: true}
	case typeInternal:
		n = &node{leaf: false}
	default:
		return nil, fmt.Errorf("%w: 未知節點類型 %d", ErrBadNode, buf[0])
	}

	nkeys := int(le.Uint16(buf[2:4]))
	dirEnd := nodeHeaderSize + nkeys*offsetSize
	if dirEnd > len(buf) {
		return nil, fmt.Errorf("%w: nkeys=%d 超出頁面大小", ErrBadNode, nkeys)
	}

	n.keys = make([][]byte, 0, nkeys)
	if n.leaf {
		n.next = page.PageID(le.Uint32(buf[4:8]))
		n.vals = make([][]byte, 0, nkeys)
	} else {
		n.children = make([]page.PageID, 0, nkeys+1)
		n.children = append(n.children, page.PageID(le.Uint32(buf[8:12])))
	}

	hdr := internCellHeader
	if n.leaf {
		hdr = leafCellHeader
	}
	for i := 0; i < nkeys; i++ {
		off := int(le.Uint16(buf[nodeHeaderSize+i*offsetSize:]))
		if off < dirEnd || off+hdr > len(buf) {
			return nil, fmt.Errorf("%w: cell %d offset=%d 不合法", ErrBadNode, i, off)
		}
		klen := int(le.Uint16(buf[off:]))
		if n.leaf {
			vlen := int(le.Uint16(buf[off+2:]))
			kStart := off + leafCellHeader
			vStart := kStart + klen
			if vStart+vlen > len(buf) {
				return nil, fmt.Errorf("%w: 葉 cell %d 超出頁面", ErrBadNode, i)
			}
			n.keys = append(n.keys, bytes.Clone(buf[kStart:vStart]))
			n.vals = append(n.vals, bytes.Clone(buf[vStart:vStart+vlen]))
		} else {
			child := page.PageID(le.Uint32(buf[off+2:]))
			kStart := off + internCellHeader
			if kStart+klen > len(buf) {
				return nil, fmt.Errorf("%w: 內部 cell %d 超出頁面", ErrBadNode, i)
			}
			n.keys = append(n.keys, bytes.Clone(buf[kStart:kStart+klen]))
			n.children = append(n.children, child)
		}
	}
	return n, nil
}

// search 用二分搜尋找第一個 >= key 的位置 i。keys[i] 剛好等於 key 時 found 是 true。
// 每個 key 都比 key 小（或節點是空的）時，i == len(keys)。
func (n *node) search(key []byte) (i int, found bool) {
	lo, hi := 0, len(n.keys)
	for lo < hi {
		mid := lo + (hi-lo)/2
		if bytes.Compare(n.keys[mid], key) < 0 {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	found = lo < len(n.keys) && bytes.Equal(n.keys[lo], key)
	return lo, found
}

// childIndex 回傳要找 key 的話，該往 children 的第幾個走。只能用在內部節點。
// key 剛好等於分隔 key 時要往右邊走。
func (n *node) childIndex(key []byte) int {
	i, found := n.search(key)
	if found {
		return i + 1
	}
	return i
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
