package btree

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"os"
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

// orderMeta 在 SetRoot 被呼叫的當下，記下磁碟上的根頁能不能解碼。
type orderMeta struct {
	Meta
	path  string
	calls int
	err   error
}

func (m *orderMeta) SetRoot(id page.PageID) error {
	m.calls++
	data, err := os.ReadFile(m.path)
	if err == nil {
		off := int(id) * page.PageSize
		_, err = decode(data[off : off+page.PageSize])
	}
	m.err = err
	return m.Meta.SetRoot(id)
}

// 步驟 3：呼叫 SetRoot 的時候，根頁必須已經在磁碟上，不然在兩步中間當機就打不開了。
func TestOpenOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tree.db")
	pg, err := page.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Close()
	m := &orderMeta{Meta: pg, path: path}
	if _, err := Open(buffer.NewPool(pg, 2), m); err != nil {
		t.Fatal(err)
	}
	if m.calls != 1 {
		t.Fatalf("SetRoot 被呼叫 %d 次，預期 1 次", m.calls)
	}
	if m.err != nil {
		t.Fatalf("SetRoot 時根頁還沒寫到磁碟: %v", m.err)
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

func TestPutThreeLevels(t *testing.T) {
	e := newEnv(t, 1)
	e.threeLevels()
	pagesBefore := e.pg.NumPages()

	want := map[string]string{
		"a": "A", "c": "C", "g": "G", "i": "I",
		"m": "M", "p": "P", "t": "T", "x": "X",
	}
	for _, kv := range [][2]string{
		{"b", "B"}, {"h", "H"}, {"n", "N"}, {"z", "Z"},
		{"f", "F"}, {"l", "L"}, {"m", "M2"}, // 覆寫剛好等於分隔 key 的 "m"
	} {
		e.put(kv[0], kv[1])
		want[kv[0]] = kv[1]
	}

	for k, v := range want {
		e.want(k, v)
	}
	if got := e.pg.NumPages(); got != pagesBefore {
		t.Fatalf("頁數變成了 %d，預期維持 %d（尚未實作分裂）", got, pagesBefore)
	}

	e.reopen(true)
	for k, v := range want {
		e.want(k, v)
	}
}

func TestPutFull(t *testing.T) {
	e := newEnv(t, 4)
	val100 := bytes.Repeat([]byte("v"), 100)
	var count int
	for i := 0; ; i++ {
		k := fmt.Sprintf("k%03d", i)
		err := e.tree.Put([]byte(k), val100)
		if errors.Is(err, ErrNodeFull) {
			count = i
			break
		}
		if err != nil {
			t.Fatalf("Put(%s): %v", k, err)
		}
	}
	if count == 0 {
		t.Fatal("至少應該能塞進 1 筆")
	}

	// 失敗的那筆查不到，之前寫入的都還在
	failedKey := fmt.Sprintf("k%03d", count)
	e.wantMissing(failedKey)
	for i := 0; i < count; i++ {
		e.want(fmt.Sprintf("k%03d", i), string(val100))
	}

	// 把 k000 換成短值後，騰出空間，剛剛失敗的 key 就能放進去
	e.put("k000", "s")
	e.put(failedKey, string(val100))
	e.want("k000", "s")
	e.want(failedKey, string(val100))

	// 把既有 key 換成 4000 bytes → ErrNodeFull，且舊值還在
	if err := e.tree.Put([]byte("k000"), bytes.Repeat([]byte("x"), 4000)); !errors.Is(err, ErrNodeFull) {
		t.Fatalf("Put 4000 bytes err = %v，預期 ErrNodeFull", err)
	}
	e.want("k000", "s")
}

func TestRandomTree(t *testing.T) {
	e := newEnv(t, 2)
	e.threeLevels()

	model := map[string]string{
		"a": "A", "c": "C", "g": "G", "i": "I",
		"m": "M", "p": "P", "t": "T", "x": "X",
	}
	rng := rand.New(rand.NewSource(1))
	randKey := func() string { return fmt.Sprintf("%c%d", 'a'+rng.Intn(26), rng.Intn(8)) }
	randVal := func() string {
		b := make([]byte, rng.Intn(150))
		for i := range b {
			b[i] = byte('a' + rng.Intn(26))
		}
		return string(b)
	}

	var puts, fulls, gets int
	for step := range 20_000 {
		k := randKey()
		if rng.Intn(2) == 0 {
			v := randVal()
			err := e.tree.Put([]byte(k), []byte(v))
			if errors.Is(err, ErrNodeFull) {
				fulls++
			} else if err != nil {
				t.Fatalf("step %d: Put(%q): %v", step, k, err)
			} else {
				model[k] = v
				puts++
			}
		} else {
			gets++
			if want, ok := model[k]; ok {
				e.want(k, want)
			} else {
				e.wantMissing(k)
			}
		}
		if step%500 == 499 {
			e.reopen(true)
		}
		if t.Failed() {
			t.Fatalf("第 %d 步出錯", step)
		}
	}

	for k, v := range model {
		e.want(k, v)
	}
	t.Logf("20,000 步完成：Put 成功 %d、ErrNodeFull %d、Get %d；最後一段 %s", puts, fulls, gets, e.pool.Stats())
}
