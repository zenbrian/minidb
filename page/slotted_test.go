package page

import (
	"bytes"
	"errors"
	"path/filepath"
	"testing"
)

// newPage 回傳一個新的空 slotted page。
func newPage() *SlottedPage { return NewSlottedPage(make([]byte, PageSize)) }

// rec 回傳一筆長度 n 的紀錄，內容是重複的 b，方便肉眼辨認。
func rec(b byte, n int) []byte { return bytes.Repeat([]byte{b}, n) }

// mustInsert 插入一筆紀錄，失敗就讓測試停下來。
func mustInsert(t *testing.T, p *SlottedPage, r []byte) int {
	t.Helper()
	slot, err := p.Insert(r)
	if err != nil {
		t.Fatalf("Insert(%d bytes): %v", len(r), err)
	}
	return slot
}

// mustGet 讀出一筆紀錄並確認內容。
func mustGet(t *testing.T, p *SlottedPage, slot int, want []byte) {
	t.Helper()
	got, err := p.Get(slot)
	if err != nil {
		t.Fatalf("Get(%d): %v", slot, err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("Get(%d) = %q，預期 %q", slot, got, want)
	}
}

// 範例（已寫好）：空頁沒有 slot，空閒空間 = 4096 − 4（header）。
func TestSlottedEmpty(t *testing.T) {
	p := newPage()
	if n := p.NumSlots(); n != 0 {
		t.Fatalf("NumSlots = %d，預期 0", n)
	}
	if f := p.FreeSpace(); f != PageSize-4 {
		t.Fatalf("FreeSpace = %d，預期 %d", f, PageSize-4)
	}
}

// 範例（已寫好）：插入三筆（含空紀錄），讀回來要一樣；每插一筆，空閒空間少「長度 + 4」。
func TestInsertGet(t *testing.T) {
	p := newPage()
	recs := [][]byte{[]byte("apple"), []byte("banana"), {}}
	free := p.FreeSpace()
	for i, r := range recs {
		slot := mustInsert(t, p, r)
		if slot != i {
			t.Fatalf("第 %d 筆拿到 slot %d，預期 %d", i, slot, i)
		}
		free -= len(r) + 4
		if f := p.FreeSpace(); f != free {
			t.Fatalf("插入第 %d 筆後 FreeSpace = %d，預期 %d", i, f, free)
		}
	}
	for i, r := range recs {
		mustGet(t, p, i, r)
	}
}

// 範例（已寫好）：Get 回傳的是複本，改它不會改到頁面。
func TestGetReturnsCopy(t *testing.T) {
	p := newPage()
	slot := mustInsert(t, p, []byte("hello"))
	got, _ := p.Get(slot)
	got[0] = 'J'
	mustGet(t, p, slot, []byte("hello"))
}

// 範例（已寫好）：刪除只做標記；刪過的、不存在的 slot 都回傳 ErrBadSlot。
func TestDelete(t *testing.T) {
	p := newPage()
	for _, s := range []string{"a", "bb", "ccc"} {
		mustInsert(t, p, []byte(s))
	}
	free := p.FreeSpace()
	if err := p.Delete(1); err != nil {
		t.Fatalf("Delete(1): %v", err)
	}
	if f := p.FreeSpace(); f != free {
		t.Fatalf("Delete 後 FreeSpace = %d，預期不變（%d）：刪除留下的洞要 Compact 才算", f, free)
	}
	if _, err := p.Get(1); !errors.Is(err, ErrBadSlot) {
		t.Fatalf("Get(已刪除) err = %v，預期 ErrBadSlot", err)
	}
	if err := p.Delete(1); !errors.Is(err, ErrBadSlot) {
		t.Fatalf("再 Delete 一次 err = %v，預期 ErrBadSlot", err)
	}
	for _, s := range []int{-1, 3, 100} {
		if _, err := p.Get(s); !errors.Is(err, ErrBadSlot) {
			t.Fatalf("Get(%d) err = %v，預期 ErrBadSlot", s, err)
		}
		if err := p.Delete(s); !errors.Is(err, ErrBadSlot) {
			t.Fatalf("Delete(%d) err = %v，預期 ErrBadSlot", s, err)
		}
	}
	mustGet(t, p, 0, []byte("a"))
	mustGet(t, p, 2, []byte("ccc"))
}

// 範例（已寫好）：放不下時回傳 ErrPageFull，而且頁面一個 byte 都不能改。
func TestInsertFull(t *testing.T) {
	p := newPage()
	n := 0
	for {
		before := bytes.Clone(p.buf)
		_, err := p.Insert(rec('x', 100))
		if errors.Is(err, ErrPageFull) {
			if !bytes.Equal(p.buf, before) {
				t.Fatal("Insert 回傳 ErrPageFull，但頁面內容被改了")
			}
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		n++
	}
	// 每筆佔 100 + 4 bytes：(4096 − 4) / 104 = 39 筆，剩 36 bytes
	if n != 39 || p.FreeSpace() != 36 {
		t.Fatalf("放了 %d 筆、剩 %d bytes，預期 39 筆、剩 36 bytes", n, p.FreeSpace())
	}

	// 一筆紀錄最大是 4096 − 4 − 4 = 4088 bytes
	if _, err := newPage().Insert(rec('y', 4088)); err != nil {
		t.Fatalf("4088 bytes 應該放得下：%v", err)
	}
	if _, err := newPage().Insert(rec('y', 4089)); !errors.Is(err, ErrPageFull) {
		t.Fatalf("4089 bytes err = %v，預期 ErrPageFull", err)
	}
}

// 範例（已寫好）：slotted page 透過 Pager 存進檔案，重開後讀回來。
// SlottedPage 只是在一個 []byte 上操作，跟 Pager 是兩件分開的事。
func TestSlottedThroughPager(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	pg, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	id, err := pg.Allocate()
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, PageSize)
	sp := NewSlottedPage(buf)
	mustInsert(t, sp, []byte("course:db101"))
	mustInsert(t, sp, []byte("course:os201"))
	if err := sp.Delete(0); err != nil {
		t.Fatal(err)
	}
	if err := pg.WritePage(id, buf); err != nil {
		t.Fatal(err)
	}
	if err := pg.Close(); err != nil {
		t.Fatal(err)
	}

	pg, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Close()
	buf2 := make([]byte, PageSize)
	if err := pg.ReadPage(id, buf2); err != nil {
		t.Fatal(err)
	}
	sp2 := LoadSlottedPage(buf2)
	if _, err := sp2.Get(0); !errors.Is(err, ErrBadSlot) {
		t.Fatalf("重開後 Get(0) err = %v，預期 ErrBadSlot", err)
	}
	mustGet(t, sp2, 1, []byte("course:os201"))
}

// TODO(步驟 2)：刪除的 slot 要被重用。
//  1. 插入 "a"、"b"、"c"，Delete(1)，記下 FreeSpace
//  2. 插入 "zz"：要拿到 slot 1、NumSlots 還是 3
//  3. FreeSpace 只少 2（重用 slot 不用多付 4 bytes）
//  4. Get(1) 是 "zz"
//  5. 剛好塞滿：Delete(0)，再插入一筆長度 = FreeSpace() 的紀錄，要成功、拿到 slot 0，
//     之後 FreeSpace 是 0（如果重用時還是多算 4 bytes，這裡會變成 ErrPageFull）
func TestSlotReuse(t *testing.T) {
	t.Skip("TODO(步驟 2)")
}

// TODO(步驟 3)：今天的課表測試——塞滿一頁、刪一半、整理後能再塞（提示 5）。
//  1. 一直插入 100 bytes 的紀錄（每筆內容不同，例如 rec(byte('A'+n%26), 100)），直到 ErrPageFull。
//     應該剛好 39 筆（為什麼？見 1.3 節）
//  2. 刪掉偶數 slot（0、2、…、38，共 20 筆）
//  3. 再插一筆 100 bytes：還是 ErrPageFull（空間有 2,000 bytes，但都是零散的洞）
//  4. Compact。FreeSpace 要是 36 + 20×100
//  5. 奇數 slot 的內容都還在、slot 編號沒變
//  6. 再一直插入 100 bytes 直到 ErrPageFull：應該剛好 20 筆，而且拿到的都是偶數 slot
//  7. 奇數 slot 的內容還是都在
func TestFillDeleteCompact(t *testing.T) {
	t.Skip("TODO(步驟 3)")
}

// TODO(步驟 4)：今天的完成標準——隨機插入與刪除 1 萬次，跟 map 對答案（提示 6）。
// 需要 import "fmt"、"math/rand" 和 "slices"。
//   - rng := rand.New(rand.NewSource(1))，model := map[int][]byte{}（slot → 內容）
//   - 每一步：45% 刪除一筆活著的（model 不是空的時候；挑法見提示 6，要先排序才能重現），其他時候插入一筆
//     長度隨機的紀錄（0～200 bytes 加上一個前綴，例如 fmt.Sprintf("%d:", step)）
//   - 插入遇到 ErrPageFull：Compact 再試一次；還是滿的就跳過這一步
//   - Insert 回傳的 slot 不能是 model 裡還在用的
//   - 每一步都檢查：每個 slot 的 Get 結果跟 model 一樣（存在／不存在、內容）；
//     Get(NumSlots()) 和 Delete(NumSlots()) 都要回傳 ErrBadSlot
//   - 每 100 步 Compact 一次，然後檢查
//     FreeSpace == PageSize − 4 − 4×NumSlots − （model 裡所有紀錄的長度總和）
func TestRandomSlotted(t *testing.T) {
	t.Skip("TODO(步驟 4)")
}

// 加分題的 dump 工具，順便看看長什麼樣子。
func TestDump(t *testing.T) {
	p := newPage()
	mustInsert(t, p, []byte("apple"))
	mustInsert(t, p, []byte("banana"))
	mustInsert(t, p, []byte("cherry"))
	p.Delete(1)
	t.Log("\n" + p.String())
	p.Compact()
	t.Log("\n" + p.String())
}
