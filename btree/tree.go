package btree

import (
	"errors"
	"fmt"

	"minidb/buffer"
	"minidb/page"
)

var errTODO = errors.New("btree: TODO") // 全部做完後把這行刪掉

// maxDepth 是從根走到葉最多幾層。正常的樹只有 3～4 層，走超過代表指標壞了（繞圈圈）。
const maxDepth = 32

// ErrTooDeep 表示走了 maxDepth 層還沒到葉節點。
var ErrTooDeep = errors.New("btree: 樹太深，子節點指標可能壞了")

// Meta 是記住「根節點在第幾頁」的地方。*page.Pager 就符合。
type Meta interface {
	Root() page.PageID // 0 = 還沒有樹
	SetRoot(id page.PageID) error
}

// Tree 是一棵存在頁裡的 B+ Tree。節點都透過 buffer pool 讀寫。
//
// 目前一次只能有一個 goroutine 使用，而且葉節點滿了就不能再插入（第 13 天會分裂）。
type Tree struct {
	pool *buffer.Pool
	meta Meta
	root page.PageID
}

// Open 打開 meta 記錄的樹。還沒有樹的話，建立一個空的葉節點當根。
func Open(pool *buffer.Pool, meta Meta) (*Tree, error) {
	t := &Tree{pool: pool, meta: meta, root: meta.Root()}
	if t.root != 0 {
		return t, nil
	}
	// TODO(步驟 3)：建立空的樹（提示 2）
	//   1. pool.NewPage() 拿一頁
	//   2. 把空的葉節點 encode 進去，然後 UnpinPage（內容改過了，dirty 要傳什麼？）
	//   3. pool.FlushPage 把這一頁寫到磁碟
	//   4. 最後才 meta.SetRoot，並記到 t.root。為什麼 3 要在 4 前面？（1.2 節）
	return nil, errTODO
}

// withPage 借出第 id 頁交給 fn，fn 結束後一定會還（就算 fn 回傳錯誤）。
// fn 回傳 dirty = true 表示它改了 buf。buf 只能在 fn 裡面用，不能帶出去。
func (t *Tree) withPage(id page.PageID, fn func(buf []byte) (dirty bool, err error)) error {
	// TODO(步驟 1)：（提示 1）
	//   1. FetchPage，失敗就直接回傳（沒借到，不用還）
	//   2. 呼叫 fn(f.Data())，先把 dirty 和 err 記下來
	//   3. UnpinPage(id, dirty)：不管 fn 有沒有出錯都要做
	//   4. fn 有錯就回傳 fn 的錯；沒有的話，回傳 UnpinPage 的錯
	return errTODO
}

// readNode 讀出第 id 頁的節點（已寫好，示範 withPage 怎麼用）。
// decode 會複製內容，所以頁還回去之後，節點還是可以放心使用。
func (t *Tree) readNode(id page.PageID) (*node, error) {
	var n *node
	err := t.withPage(id, func(buf []byte) (bool, error) {
		var err error
		n, err = decode(buf)
		return false, err // 只有讀，沒有改
	})
	if err != nil {
		return nil, fmt.Errorf("讀第 %d 頁: %w", id, err)
	}
	return n, nil
}

// writeNode 把 n 寫進第 id 頁。放不下回傳 ErrNodeFull，頁的內容不變。
func (t *Tree) writeNode(id page.PageID, n *node) error {
	// TODO(步驟 2)：用 withPage 呼叫 n.encode。encode 失敗時頁沒有被改，dirty 要是多少？
	return errTODO
}

// findLeaf 從根往下走，找到 key 應該在的葉節點。回傳它的頁號和內容。
func (t *Tree) findLeaf(key []byte) (page.PageID, *node, error) {
	// TODO(步驟 4)：（提示 3）
	//   從 t.root 開始，最多走 maxDepth 次：
	//     讀節點 → 是葉就回傳 → 不是就用 childIndex 換到下一頁
	//   走完還沒到葉 → 回傳 ErrTooDeep
	return 0, nil, errTODO
}

// Get 回傳 key 的 value。找不到回傳 minidb.ErrNotFound。
func (t *Tree) Get(key []byte) ([]byte, error) {
	// TODO(步驟 4)：findLeaf 找到葉，再用 search 找位置（要 import "minidb"）
	return nil, errTODO
}

// Put 寫入 key。已經存在就覆寫。
// 葉節點放不下回傳 ErrNodeFull，樹的內容不變（第 13 天會改成分裂）。
func (t *Tree) Put(key, value []byte) error {
	// TODO(步驟 5)：（提示 4）
	//   1. findLeaf，再 search
	//   2. 找到了：換掉 vals[i]
	//      沒找到：在 keys 和 vals 的第 i 個位置插入，用 slices.Insert（要 import "slices"）
	//   3. writeNode 寫回同一頁
	return errTODO
}
