package btree

import (
	"bytes"
	"errors"
	"path/filepath"
	"testing"

	"minidb"
	"minidb/buffer"
	"minidb/page"
)

// ---- 測試用的工具（已寫好） ----

// env 是一棵打開的樹，加上它底下的每一層。
type env struct {
	t      *testing.T
	path   string
	frames int
	pg     *page.Pager
	pool   *buffer.Pool
	tree   *Tree
}

// openEnv 打開（或建立）path 的樹，buffer pool 有 frames 格。
func openEnv(t *testing.T, path string, frames int) *env {
	t.Helper()
	pg, err := page.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, path: path, frames: frames, pg: pg, pool: buffer.NewPool(pg, frames)}
	e.tree, err = Open(e.pool, pg)
	if err != nil {
		pg.Close()
		t.Fatalf("Open: %v", err)
	}
	return e
}

// newEnv 建立一棵空的樹。測試結束時會檢查所有頁都還了，再關檔。
func newEnv(t *testing.T, frames int) *env {
	t.Helper()
	e := openEnv(t, filepath.Join(t.TempDir(), "tree.db"), frames)
	t.Cleanup(func() {
		e.checkPins()
		e.pg.Close()
	})
	return e
}

// checkPins 檢查沒有借了不還的頁。
func (e *env) checkPins() {
	e.t.Helper()
	if ids := e.pool.PinnedPages(); len(ids) != 0 {
		e.t.Errorf("第 %v 頁借了沒還", ids)
	}
}

// reopen 重新打開檔案，換一個全新的 buffer pool。flush = false 模擬當機：記憶體裡還沒寫回的都不見。
func (e *env) reopen(flush bool) {
	e.t.Helper()
	if flush {
		if err := e.pool.FlushAll(); err != nil {
			e.t.Fatalf("FlushAll: %v", err)
		}
	}
	e.checkPins()
	if err := e.pg.Close(); err != nil {
		e.t.Fatal(err)
	}
	n := openEnv(e.t, e.path, e.frames)
	e.pg, e.pool, e.tree = n.pg, n.pool, n.tree
}

// addNode 把 n 放進新的一頁，回傳頁號。
func (e *env) addNode(n *node) page.PageID {
	e.t.Helper()
	f, err := e.pool.NewPage()
	if err != nil {
		e.t.Fatal(err)
	}
	encErr := n.encode(f.Data())
	if err := e.pool.UnpinPage(f.ID(), true); err != nil {
		e.t.Fatal(err)
	}
	if encErr != nil {
		e.t.Fatal(encErr)
	}
	return f.ID()
}

// setRoot 把樹的根換成第 id 頁。
func (e *env) setRoot(id page.PageID) {
	e.t.Helper()
	if err := e.pg.SetRoot(id); err != nil {
		e.t.Fatal(err)
	}
	e.tree.root = id
}

// threeLevels 手工蓋一棵三層的樹（還不會分裂，只好自己蓋）：
//
//	                  "m"
//	        "g"                  "t"
//	a c  →  g i        →  m p  →  t x
//
// 每個 key 的 value 是大寫，例如 "a" → "A"。
func (e *env) threeLevels() {
	e.t.Helper()
	var next page.PageID
	leaf := func(ks ...string) page.PageID { // 從右邊的葉開始蓋，才知道 next 是誰
		n := &node{leaf: true, next: next, keys: bs(ks...)}
		for _, k := range n.keys {
			n.vals = append(n.vals, bytes.ToUpper(k))
		}
		next = e.addNode(n)
		return next
	}
	inner := func(key string, l, r page.PageID) page.PageID {
		return e.addNode(&node{keys: bs(key), children: []page.PageID{l, r}})
	}
	l4 := leaf("t", "x")
	l3 := leaf("m", "p")
	l2 := leaf("g", "i")
	l1 := leaf("a", "c")
	e.setRoot(inner("m", inner("g", l1, l2), inner("t", l3, l4)))
}

func (e *env) put(key, value string) {
	e.t.Helper()
	if err := e.tree.Put([]byte(key), []byte(value)); err != nil {
		e.t.Fatalf("Put(%q): %v", key, err)
	}
}

// want 檢查 key 的 value。
func (e *env) want(key, value string) {
	e.t.Helper()
	got, err := e.tree.Get([]byte(key))
	if err != nil || string(got) != value {
		e.t.Errorf("Get(%q) = %q, %v，預期 %q", key, got, err, value)
	}
}

// wantMissing 檢查 key 不存在。
func (e *env) wantMissing(key string) {
	e.t.Helper()
	if got, err := e.tree.Get([]byte(key)); !errors.Is(err, minidb.ErrNotFound) {
		e.t.Errorf("Get(%q) = %q, %v，預期 ErrNotFound", key, got, err)
	}
}

// ---- 範例測試（已寫好） ----

// 步驟 1：不管 fn 有沒有出錯，頁都要還；dirty 要照 fn 說的傳。
func TestWithPage(t *testing.T) {
	pg, err := page.Open(filepath.Join(t.TempDir(), "tree.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Close()
	e := &env{t: t, pg: pg, pool: buffer.NewPool(pg, 1)} // 只有一格：忘了還，下一頁就借不到
	e.tree = &Tree{pool: e.pool, meta: pg}               // 還不能用 Open（步驟 3）
	a, b := e.addNode(fruitLeaf()), e.addNode(fruitLeaf())

	set := func(id page.PageID, v byte, dirty bool, ret error) error {
		return e.tree.withPage(id, func(buf []byte) (bool, error) {
			buf[4000] = v
			return dirty, ret
		})
	}
	get := func(id page.PageID) (v byte) {
		t.Helper()
		if err := e.tree.withPage(id, func(buf []byte) (bool, error) { v = buf[4000]; return false, nil }); err != nil {
			t.Fatalf("withPage(%d): %v", id, err)
		}
		return v
	}

	if err := set(a, 7, true, nil); err != nil {
		t.Fatalf("withPage: %v", err)
	}
	get(b) // 把 a 擠出去：dirty 有傳對才會寫回磁碟
	if v := get(a); v != 7 {
		t.Errorf("回傳 dirty = true，但是改的內容不見了（讀到 %d）", v)
	}

	boom := errors.New("boom")
	if err := set(a, 8, false, boom); !errors.Is(err, boom) {
		t.Errorf("err = %v，預期 fn 回傳的錯誤", err)
	}
	e.checkPins()
	get(b)
	if v := get(a); v != 7 {
		t.Errorf("回傳 dirty = false，卻把內容寫回磁碟了（讀到 %d）", v)
	}

	if err := e.tree.withPage(999, func([]byte) (bool, error) { t.Error("借不到頁，不應該呼叫 fn"); return false, nil }); !errors.Is(err, page.ErrInvalidPage) {
		t.Errorf("不存在的頁：err = %v，預期 ErrInvalidPage", err)
	}
	e.checkPins()
}

// 步驟 2：writeNode 寫進去，readNode 讀出來。放不下時頁不能變。
func TestWriteNode(t *testing.T) {
	pg, err := page.Open(filepath.Join(t.TempDir(), "tree.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Close()
	e := &env{t: t, pg: pg, pool: buffer.NewPool(pg, 1)}
	e.tree = &Tree{pool: e.pool, meta: pg}
	a, b := e.addNode(&node{leaf: true}), e.addNode(&node{leaf: true})

	check := func(want *node) {
		t.Helper()
		if _, err := e.tree.readNode(b); err != nil { // 把 a 擠出去再讀回來
			t.Fatal(err)
		}
		if got, err := e.tree.readNode(a); err != nil || !sameNode(got, want) {
			t.Fatalf("readNode = %v, %v，預期 %v", got, err, want)
		}
	}
	if err := e.tree.writeNode(a, fruitInternal()); err != nil {
		t.Fatalf("writeNode: %v", err)
	}
	check(fruitInternal())

	big := &node{leaf: true, keys: bs("k"), vals: [][]byte{make([]byte, page.PageSize)}}
	writes := e.pool.Stats().Writes
	if err := e.tree.writeNode(a, big); !errors.Is(err, ErrNodeFull) {
		t.Fatalf("太大的節點：err = %v，預期 ErrNodeFull", err)
	}
	check(fruitInternal())
	if n := e.pool.Stats().Writes - writes; n != 0 {
		t.Errorf("放不下時頁沒有變，不應該標成 dirty（多寫了 %d 次磁碟）", n)
	}
	e.checkPins()
}

// 步驟 3：新的檔案會建立空的根；再打開時要用同一個根。
func TestOpen(t *testing.T) {
	e := newEnv(t, 4)
	root := e.pg.Root()
	if root == 0 || e.tree.root != root {
		t.Fatalf("meta 的 root = %d、樹的 root = %d，預期一樣而且不是 0", root, e.tree.root)
	}
	n, err := e.tree.readNode(root)
	if err != nil || !sameNode(n, &node{leaf: true}) {
		t.Fatalf("根 = %v, %v，預期空的葉節點", n, err)
	}
	pages := e.pg.NumPages()
	e.reopen(true)
	if e.tree.root != root || e.pg.NumPages() != pages {
		t.Fatalf("重開後 root = %d、共 %d 頁，預期 %d、%d（不能再建一次）", e.tree.root, e.pg.NumPages(), root, pages)
	}
}

// 步驟 3：剛建好就當機，記憶體裡的東西都不見了，再打開時樹還是要能用。
func TestOpenCrash(t *testing.T) {
	e := newEnv(t, 4)
	e.reopen(false)
	if n, err := e.tree.readNode(e.tree.root); err != nil || !sameNode(n, &node{leaf: true}) {
		t.Fatalf("當機後的根 = %v, %v，預期空的葉節點", n, err)
	}
}

// 步驟 4：在三層的樹裡找每一個 key，還有它們之間的空隙。
func TestGet(t *testing.T) {
	e := newEnv(t, 1) // 只有一格也要能走完：讀完一個節點就還，才去借下一個
	e.wantMissing("a")
	e.threeLevels()
	for _, k := range []string{"a", "c", "g", "i", "m", "p", "t", "x"} {
		e.want(k, string(bytes.ToUpper([]byte(k))))
	}
	for _, k := range []string{"", "b", "f", "h", "l", "n", "s", "u", "z", "aa", "mm"} {
		e.wantMissing(k)
	}
}

// 步驟 4：樹壞掉時要回傳錯誤，不能 panic、不能停不下來，借的頁也要還。
func TestGetBroken(t *testing.T) {
	e := newEnv(t, 2)

	loop := e.addNode(&node{leaf: true})
	if err := e.tree.withPage(loop, func(buf []byte) (bool, error) {
		return true, (&node{children: []page.PageID{loop}}).encode(buf) // 子節點就是自己
	}); err != nil {
		t.Fatal(err)
	}
	e.setRoot(loop)
	if _, err := e.tree.Get([]byte("a")); !errors.Is(err, ErrTooDeep) {
		t.Errorf("繞圈圈的樹：err = %v，預期 ErrTooDeep", err)
	}

	blank := e.addNode(&node{leaf: true})
	if err := e.tree.withPage(blank, func(buf []byte) (bool, error) { clear(buf); return true, nil }); err != nil {
		t.Fatal(err)
	}
	e.setRoot(blank)
	if _, err := e.tree.Get([]byte("a")); !errors.Is(err, ErrBadNode) {
		t.Errorf("根是空白頁：err = %v，預期 ErrBadNode", err)
	}
}

// 步驟 5：插入、覆寫，順序要對，重開之後還在。
func TestPut(t *testing.T) {
	e := newEnv(t, 4)
	for _, k := range []string{"m", "a", "z", "g", "b"} { // 故意不照順序
		e.put(k, "v-"+k)
	}
	e.put("g", "換掉了，而且比較長")
	e.put("a", "")
	e.put("", "空的 key")

	want := &node{leaf: true, keys: bs("", "a", "b", "g", "m", "z"),
		vals: bs("空的 key", "", "v-b", "換掉了，而且比較長", "v-m", "v-z")}
	for _, when := range []string{"寫完", "重開後"} {
		if n, err := e.tree.readNode(e.tree.root); err != nil || !sameNode(n, want) {
			t.Fatalf("%s：%v, %v\n預期 %v", when, n, err, want)
		}
		e.reopen(true)
	}
	e.want("g", "換掉了，而且比較長")
	e.wantMissing("c")
}

// ---- 你的測試 ----

// TODO(步驟 6)：在三層的樹裡 Put。
//   - e := newEnv(t, 1)，再 e.threeLevels()
//   - 新增 "b"、"h"、"n"、"z"，再新增 "f"、"l"（比分隔 key 小一點點），覆寫 "m"（剛好等於分隔 key）
//   - 用 e.want 檢查每一個新的和舊的 key
//   - 用 e.pg.NumPages() 檢查頁數沒有增加（還不會分裂，不應該有新的頁）
func TestPutThreeLevels(t *testing.T) {
	t.Skip("TODO(步驟 6)")
}

// TODO(步驟 7)：葉節點滿了。
//   - 一直 Put 100 bytes 的 value（key 用 fmt.Sprintf("k%03d", i)），直到 Put 回傳錯誤，檢查是 ErrNodeFull
//   - 失敗的那個 key 要查不到，之前的每一個都還在
//   - 把已經有的 key 換成短的 value：要成功。換完之後，剛剛放不下的 key 就放得下了
//   - 把已經有的 key 換成 4,000 bytes 的 value：ErrNodeFull，而且舊的 value 還在
func TestPutFull(t *testing.T) {
	t.Skip("TODO(步驟 7)")
}

// TODO(步驟 8)：今天的完成標準——隨機 20,000 步，跟 map 比對（提示 5）。
// 需要 import "fmt" 和 "math/rand"。
//   - 三層的樹，frame 只有 2 格；model 是 map[string]string，先放進 threeLevels 的 8 筆
//   - 一半：Put 隨機的 key（用少數幾個，例如 200 種）和隨機長度的 value
//     成功 → 更新 model；ErrNodeFull → model 不變；其他錯誤 → t.Fatal
//   - 另一半：Get 隨機的 key，跟 model 比
//   - 每 500 步 e.reopen(true) 一次
//   - 最後檢查 model 裡的每一個 key，並用 t.Logf 印出 ErrNodeFull 發生幾次、e.pool.Stats()
func TestRandomTree(t *testing.T) {
	t.Skip("TODO(步驟 8)")
}
