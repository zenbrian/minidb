package btree

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"path/filepath"
	"slices"
	"testing"

	"minidb/buffer"
	"minidb/page"
)

// ---- 測試工具（已寫好） ----

func bs(ss ...string) [][]byte {
	var out [][]byte
	for _, s := range ss {
		out = append(out, []byte(s))
	}
	return out
}

// sameNode 比較兩個節點。bytes.Equal 把 nil 和空 slice 當成一樣。
func sameNode(a, b *node) bool {
	return a.leaf == b.leaf && a.next == b.next &&
		slices.EqualFunc(a.keys, b.keys, bytes.Equal) &&
		slices.EqualFunc(a.vals, b.vals, bytes.Equal) &&
		slices.Equal(a.children, b.children)
}

// mustRoundTrip 把 n 編碼到一頁再解回來，內容要一樣。回傳那一頁。
func mustRoundTrip(t *testing.T, n *node, pageSize int) []byte {
	t.Helper()
	buf := bytes.Repeat([]byte{0xEE}, pageSize) // 先填垃圾，模擬「這一頁之前放過別的東西」
	if err := n.encode(buf); err != nil {
		t.Fatalf("encode: %v", err)
	}
	got, err := decode(buf)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !sameNode(got, n) {
		t.Fatalf("解回來不一樣\n得到 %v\n預期 %v", got, n)
	}
	return buf
}

func fruitLeaf() *node {
	return &node{leaf: true, next: 9, keys: bs("apple", "banana", "cherry"), vals: bs("red", "", "dark red")}
}

func fruitInternal() *node {
	return &node{keys: bs("g", "p"), children: []page.PageID{3, 5, 8}}
}

// ---- 範例測試（已寫好） ----

// 步驟 1：size 要跟格式一致。
func TestNodeSize(t *testing.T) {
	for _, c := range []struct {
		name string
		n    *node
		want int
	}{
		{"空的葉節點", &node{leaf: true}, 12},
		{"葉節點", fruitLeaf(), 12 + 3*2 + 3*4 + (5 + 3) + (6 + 0) + (6 + 8)},
		{"內部節點", fruitInternal(), 12 + 2*2 + 2*6 + 1 + 1},
	} {
		if got := c.n.size(); got != c.want {
			t.Errorf("%s: size = %d，預期 %d", c.name, got, c.want)
		}
	}
}

// 步驟 2：逐個 byte 檢查格式。這是存在磁碟上的東西，格式不能隨便變。
func TestEncodeBytes(t *testing.T) {
	leaf := &node{leaf: true, next: 7, keys: bs("a", "bc"), vals: bs("X", "YZ")}
	intern := &node{keys: bs("k"), children: []page.PageID{3, 0x0102}}
	for _, c := range []struct {
		name string
		n    *node
		want []byte
	}{
		{"葉節點", leaf, []byte{
			2, 0, 2, 0, 7, 0, 0, 0, 0, 0, 0, 0, // header：type=2 nkeys=2 next=7 first=0
			16, 0, 22, 0, // offset 陣列
			1, 0, 1, 0, 'a', 'X', // cell 0
			2, 0, 2, 0, 'b', 'c', 'Y', 'Z', // cell 1
			0, 0, // 剩下的補 0
		}},
		{"內部節點", intern, []byte{
			1, 0, 1, 0, 0, 0, 0, 0, 3, 0, 0, 0, // header：type=1 nkeys=1 next=0 first=3
			14, 0, // offset 陣列
			1, 0, 2, 1, 0, 0, 'k', // cell 0
			0, 0,
		}},
	} {
		buf := bytes.Repeat([]byte{0xEE}, len(c.want))
		if err := c.n.encode(buf); err != nil {
			t.Fatalf("%s: encode: %v", c.name, err)
		}
		if !bytes.Equal(buf, c.want) {
			t.Errorf("%s:\n得到 % x\n預期 % x", c.name, buf, c.want)
		}
	}
}

// 步驟 2：剛好放得下要成功；少 1 byte 要回 ErrNodeFull，而且頁面不能被改到。
func TestEncodeFull(t *testing.T) {
	for _, n := range []*node{fruitLeaf(), fruitInternal()} {
		size := n.size()
		if err := n.encode(make([]byte, size)); err != nil {
			t.Fatalf("剛好 %d bytes 應該放得下: %v", size, err)
		}
		buf := bytes.Repeat([]byte{0xEE}, size-1)
		if err := n.encode(buf); !errors.Is(err, ErrNodeFull) {
			t.Fatalf("少 1 byte 時 err = %v，預期 ErrNodeFull", err)
		}
		if !bytes.Equal(buf, bytes.Repeat([]byte{0xEE}, size-1)) {
			t.Fatal("回傳 ErrNodeFull，頁面卻被改了")
		}
	}
}

// 步驟 3：編碼再解碼，內容要一樣（含空節點、空的 key 和 value）。
func TestRoundTrip(t *testing.T) {
	for name, n := range map[string]*node{
		"空的葉節點":        {leaf: true},
		"葉節點":          fruitLeaf(),
		"空的 key":       {leaf: true, keys: bs("", "a"), vals: bs("v", "")},
		"內部節點":         fruitInternal(),
		"只有一個子節點的內部節點": {children: []page.PageID{4}},
	} {
		t.Run(name, func(t *testing.T) { mustRoundTrip(t, n, page.PageSize) })
	}
}

// 步驟 3：頁被重複使用時，解出來的節點不能跟著變（decode 要複製）。
func TestDecodeCopies(t *testing.T) {
	// 葉節點和內部節點在 decode 裡走不同的分支，兩種都要測
	for _, n := range []*node{fruitLeaf(), fruitInternal()} {
		buf := mustRoundTrip(t, n, page.PageSize)
		got, err := decode(buf)
		if err != nil {
			t.Fatal(err)
		}
		clear(buf) // 假裝這個 frame 換成別的頁了
		if !sameNode(got, n) {
			t.Fatalf("頁被改掉之後，節點變成 %v，預期 %v", got, n)
		}
	}
}

// 步驟 3：壞掉的頁要回 ErrBadNode，不能 panic。
func TestDecodeRejects(t *testing.T) {
	leaf := make([]byte, 64)
	if err := fruitLeaf().encode(leaf); err != nil {
		t.Fatalf("encode: %v", err)
	}
	intern := make([]byte, 64)
	if err := fruitInternal().encode(intern); err != nil {
		t.Fatalf("encode: %v", err)
	}
	// edit 複製一頁，從 pos 開始改掉幾個 byte
	edit := func(src []byte, pos int, b ...byte) []byte {
		out := bytes.Clone(src)
		copy(out[pos:], b)
		return out
	}
	for name, buf := range map[string][]byte{
		"空的 buf":            nil,
		"整頁都是 0":            make([]byte, page.PageSize),
		"不認識的 type":         edit(leaf, 0, 9),
		"nkeys 太大":          edit(leaf, 2, 0xFF, 0xFF),
		"offset 超出頁面":       edit(leaf, 12, 0xFF, 0xFF),
		"offset 指到 header":  edit(leaf, 12, 0, 0),
		"offset 在最後 1 byte": edit(leaf, 12, 63, 0),
		"葉節點 klen 太大":       edit(leaf, 18, 0xFF, 0xFF),
		"葉節點 vlen 太大":       edit(leaf, 20, 0xFF, 0xFF),
		"內部節點 offset 在尾端附近": edit(intern, 12, 60, 0),
		"內部節點 klen 太大":      edit(intern, 16, 0xFF, 0xFF),
	} {
		t.Run(name, func(t *testing.T) {
			if n, err := decode(buf); !errors.Is(err, ErrBadNode) {
				t.Fatalf("decode = %v, %v，預期 ErrBadNode", n, err)
			}
		})
	}
}

// 步驟 4：空節點、單一 key、找不到時的位置。
func TestSearch(t *testing.T) {
	for _, c := range []struct {
		keys  [][]byte
		key   string
		i     int
		found bool
	}{
		{nil, "a", 0, false}, // 空節點
		{bs("m"), "a", 0, false},
		{bs("m"), "m", 0, true},
		{bs("m"), "z", 1, false},
		{bs("b", "d", "f"), "a", 0, false},
		{bs("b", "d", "f"), "b", 0, true},
		{bs("b", "d", "f"), "c", 1, false},
		{bs("b", "d", "f"), "d", 1, true},
		{bs("b", "d", "f"), "f", 2, true},
		{bs("b", "d", "f"), "g", 3, false},
		{bs("a", "ab", "b"), "aa", 1, false}, // 按 byte 比，不是按長度
	} {
		n := &node{leaf: true, keys: c.keys, vals: make([][]byte, len(c.keys))}
		if i, found := n.search([]byte(c.key)); i != c.i || found != c.found {
			t.Errorf("在 %q 找 %q = %d, %v，預期 %d, %v", c.keys, c.key, i, found, c.i, c.found)
		}
	}
}

// 步驟 3：節點放進 Day 10 的 buffer pool，換出去再讀回來。
func TestNodeThroughPool(t *testing.T) {
	pg, err := page.Open(filepath.Join(t.TempDir(), "tree.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Close()
	pool := buffer.NewPool(pg, 1) // 只有一格，下一頁一定會把上一頁換出去

	want := []*node{fruitLeaf(), fruitInternal()}
	var ids []page.PageID
	for _, n := range want {
		f, err := pool.NewPage()
		if err != nil {
			t.Fatal(err)
		}
		encErr := n.encode(f.Data())
		ids = append(ids, f.ID())
		if err := pool.UnpinPage(f.ID(), true); err != nil {
			t.Fatal(err)
		}
		if encErr != nil {
			t.Fatalf("encode: %v", encErr)
		}
	}
	for i, id := range ids {
		f, err := pool.FetchPage(id)
		if err != nil {
			t.Fatal(err)
		}
		got, decErr := decode(f.Data())
		if err := pool.UnpinPage(id, false); err != nil {
			t.Fatal(err)
		}
		if decErr != nil || !sameNode(got, want[i]) {
			t.Fatalf("第 %d 頁 = %v, %v，預期 %v", id, got, decErr, want[i])
		}
	}
}

// ---- 你的測試 ----

func TestChildIndex(t *testing.T) {
	// fruitInternal(): (頁 3) "g" (頁 5) "p" (頁 8)
	n := fruitInternal()
	cases := []struct {
		key  string
		want page.PageID
	}{
		{"", 3},
		{"a", 3},
		{"g", 5}, // 等於分隔 key → 往右走
		{"h", 5},
		{"p", 8}, // 等於分隔 key → 往右走
		{"z", 8},
	}
	for _, c := range cases {
		got := n.children[n.childIndex([]byte(c.key))]
		if got != c.want {
			t.Errorf("childIndex(%q) → 頁 %d，預期頁 %d", c.key, got, c.want)
		}
	}

	// 只有一個子節點的內部節點：不管找什麼都走那一個
	single := &node{leaf: false, children: []page.PageID{42}}
	for _, k := range []string{"", "a", "z"} {
		if got := single.children[single.childIndex([]byte(k))]; got != 42 {
			t.Errorf("single childIndex(%q) → 頁 %d，預期 42", k, got)
		}
	}
}

func TestFanout(t *testing.T) {
	// 1. 內部節點：每筆 2(offset) + 6(header) + 20(key) = 28 bytes → (4096-12)/28 = 145 個 key
	internal := &node{leaf: false, children: []page.PageID{1}}
	for i := 0; ; i++ {
		k := fmt.Appendf(nil, "%020d", i)
		internal.keys = append(internal.keys, k)
		internal.children = append(internal.children, page.PageID(i+2))
		if internal.size() > page.PageSize {
			internal.keys = internal.keys[:len(internal.keys)-1]
			internal.children = internal.children[:len(internal.children)-1]
			break
		}
	}
	if len(internal.keys) != 145 {
		t.Fatalf("內部節點最多放 %d 個 key，預期 145", len(internal.keys))
	}

	// 2. 葉節點：每筆 2(offset) + 4(header) + 20(key) + 100(val) = 126 bytes → (4096-12)/126 = 32 筆
	leaf := &node{leaf: true}
	val100 := bytes.Repeat([]byte("v"), 100)
	for i := 0; ; i++ {
		k := fmt.Appendf(nil, "%020d", i)
		leaf.keys = append(leaf.keys, k)
		leaf.vals = append(leaf.vals, val100)
		if leaf.size() > page.PageSize {
			leaf.keys = leaf.keys[:len(leaf.keys)-1]
			leaf.vals = leaf.vals[:len(leaf.vals)-1]
			break
		}
	}
	if len(leaf.keys) != 32 {
		t.Fatalf("葉節點最多放 %d 筆，預期 32", len(leaf.keys))
	}

	fanout := len(internal.children) // 146
	perLeaf := len(leaf.keys)        // 32
	t.Logf("扇出 = %d（145 keys），每葉 %d 筆；2 層最多 %d 筆、3 層最多 %d 筆、4 層最多 %d 筆",
		fanout, perLeaf,
		fanout*perLeaf,
		fanout*fanout*perLeaf,
		fanout*fanout*fanout*perLeaf)
}

func TestRandomNodes(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	randBytes := func(max int) []byte {
		b := make([]byte, rng.Intn(max+1))
		for i := range b {
			b[i] = byte('a' + rng.Intn(4))
		}
		return b
	}

	for trial := 0; trial < 2_000; trial++ {
		isLeaf := rng.Intn(2) == 0
		kCount := rng.Intn(51)
		keys := make([][]byte, kCount)
		for i := range keys {
			keys[i] = randBytes(20)
		}
		slices.SortFunc(keys, bytes.Compare)
		keys = slices.CompactFunc(keys, bytes.Equal)

		n := &node{leaf: isLeaf, keys: keys}
		if isLeaf {
			n.next = page.PageID(rng.Intn(1000))
			n.vals = make([][]byte, len(keys))
			for i := range n.vals {
				n.vals[i] = randBytes(40)
			}
		} else {
			n.children = make([]page.PageID, len(keys)+1)
			for i := range n.children {
				n.children[i] = page.PageID(1 + rng.Intn(1000))
			}
		}

		buf := mustRoundTrip(t, n, page.PageSize)
		got, err := decode(buf)
		if err != nil {
			t.Fatalf("trial %d: decode: %v", trial, err)
		}

		// 測試 20 個隨機 key 加上節點裡原本的每個 key
		queries := make([][]byte, 0, 20+len(keys))
		for i := 0; i < 20; i++ {
			queries = append(queries, randBytes(20))
		}
		queries = append(queries, keys...)

		for _, q := range queries {
			// 標準答案：從頭線性找第一個 >= q
			wantI := 0
			for wantI < len(got.keys) && bytes.Compare(got.keys[wantI], q) < 0 {
				wantI++
			}
			wantFound := wantI < len(got.keys) && bytes.Equal(got.keys[wantI], q)

			gotI, gotFound := got.search(q)
			if gotI != wantI || gotFound != wantFound {
				t.Fatalf("trial %d: search(%q) = (%d, %v)，預期 (%d, %v)", trial, q, gotI, gotFound, wantI, wantFound)
			}

			if !got.leaf {
				// 內部節點：childIndex 應等於「有幾個分隔 key <= q」
				wantC := 0
				for _, k := range got.keys {
					if bytes.Compare(k, q) <= 0 {
						wantC++
					}
				}
				if gotC := got.childIndex(q); gotC != wantC {
					t.Fatalf("trial %d: childIndex(%q) = %d，預期 %d", trial, q, gotC, wantC)
				}
			}
		}
	}
}
