package btree

import (
	"errors"
	"fmt"
	"slices"

	"minidb"
	"minidb/buffer"
	"minidb/page"
)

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
	f, err := pool.NewPage()
	if err != nil {
		return nil, err
	}
	id := f.ID()
	encErr := (&node{leaf: true}).encode(f.Data())
	uerr := pool.UnpinPage(id, encErr == nil)
	if encErr != nil {
		return nil, encErr
	}
	if uerr != nil {
		return nil, uerr
	}
	if err := pool.FlushPage(id); err != nil {
		return nil, err
	}
	if err := meta.SetRoot(id); err != nil {
		return nil, err
	}
	t.root = id
	return t, nil
}

// withPage 借出第 id 頁交給 fn，fn 結束後一定會還（就算 fn 回傳錯誤）。
// fn 回傳 dirty = true 表示它改了 buf。buf 只能在 fn 裡面用，不能帶出去。
func (t *Tree) withPage(id page.PageID, fn func(buf []byte) (dirty bool, err error)) error {
	f, err := t.pool.FetchPage(id)
	if err != nil {
		return err // 沒借到頁就不能呼叫 f.Data()，也不用還
	}
	dirty, err := fn(f.Data())
	if uerr := t.pool.UnpinPage(id, dirty); err == nil {
		err = uerr
	}
	return err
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
	return t.withPage(id, func(buf []byte) (bool, error) {
		err := n.encode(buf)
		return err == nil, err
	})
}

// findLeaf 從根往下走，找到 key 應該在的葉節點。回傳它的頁號和內容。
func (t *Tree) findLeaf(key []byte) (page.PageID, *node, error) {
	id := t.root
	for range maxDepth {
		n, err := t.readNode(id)
		if err != nil {
			return 0, nil, err
		}
		if n.leaf {
			return id, n, nil
		}
		id = n.children[n.childIndex(key)]
	}
	return 0, nil, ErrTooDeep
}

// Get 回傳 key 的 value。找不到回傳 minidb.ErrNotFound。
func (t *Tree) Get(key []byte) ([]byte, error) {
	_, n, err := t.findLeaf(key)
	if err != nil {
		return nil, err
	}
	i, found := n.search(key)
	if !found {
		return nil, minidb.ErrNotFound
	}
	return n.vals[i], nil
}

// Put 寫入 key。已經存在就覆寫。
// 葉節點放不下回傳 ErrNodeFull，樹的內容不變（第 13 天會改成分裂）。
func (t *Tree) Put(key, value []byte) error {
	id, n, err := t.findLeaf(key)
	if err != nil {
		return err
	}
	i, found := n.search(key)
	if found {
		n.vals[i] = value
	} else {
		n.keys = slices.Insert(n.keys, i, key)
		n.vals = slices.Insert(n.vals, i, value)
	}
	return t.writeNode(id, n)
}
