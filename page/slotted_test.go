package page

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"path/filepath"
	"slices"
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

func TestSlotReuse(t *testing.T) {
	p := newPage()
	mustInsert(t, p, []byte("a"))
	mustInsert(t, p, []byte("b"))
	mustInsert(t, p, []byte("c"))
	if err := p.Delete(1); err != nil {
		t.Fatalf("Delete(1): %v", err)
	}
	free := p.FreeSpace()

	slot := mustInsert(t, p, []byte("zz"))
	if slot != 1 {
		t.Fatalf("重用後拿到 slot %d，預期 1", slot)
	}
	if n := p.NumSlots(); n != 3 {
		t.Fatalf("NumSlots = %d，預期 3", n)
	}
	if f := p.FreeSpace(); f != free-2 {
		t.Fatalf("重用後 FreeSpace = %d，預期 %d（只少 2 bytes）", f, free-2)
	}
	mustGet(t, p, 1, []byte("zz"))

	// 剛好塞滿：Delete(0) 後插入長度等於 FreeSpace() 的紀錄，重用 slot 0 不多付 4 bytes
	if err := p.Delete(0); err != nil {
		t.Fatalf("Delete(0): %v", err)
	}
	exact := rec('E', p.FreeSpace())
	slot2 := mustInsert(t, p, exact)
	if slot2 != 0 {
		t.Fatalf("第二次重用拿到 slot %d，預期 0", slot2)
	}
	if f := p.FreeSpace(); f != 0 {
		t.Fatalf("剛好塞滿後 FreeSpace = %d，預期 0", f)
	}
	mustGet(t, p, 0, exact)
}

func TestFillDeleteCompact(t *testing.T) {
	p := newPage()
	// 1. 塞滿 100 bytes 的紀錄 → 應剛好 39 筆
	n := 0
	for {
		_, err := p.Insert(rec(byte('A'+n%26), 100))
		if errors.Is(err, ErrPageFull) {
			break
		}
		if err != nil {
			t.Fatalf("Insert #%d: %v", n, err)
		}
		n++
	}
	if n != 39 {
		t.Fatalf("塞滿筆數 = %d，預期 39", n)
	}

	// 2. 刪掉所有偶數 slot（0, 2, ..., 38，共 20 筆）
	for i := 0; i < 39; i += 2 {
		if err := p.Delete(i); err != nil {
			t.Fatalf("Delete(%d): %v", i, err)
		}
	}

	// 3. 還沒 Compact 前，洞雖然有 2000 bytes，但連續空閒只有 36 bytes → 放不下 100 bytes
	if _, err := p.Insert(rec('Z', 100)); !errors.Is(err, ErrPageFull) {
		t.Fatalf("Compact 前 Insert(100) err = %v，預期 ErrPageFull", err)
	}

	// 4. Compact 後，FreeSpace 應變為 36 + 20*100 = 2036
	p.Compact()
	if f := p.FreeSpace(); f != 36+20*100 {
		t.Fatalf("Compact 後 FreeSpace = %d，預期 %d", f, 36+20*100)
	}

	// 5. 奇數 slot 內容都還在、編號不變
	for i := 1; i < 39; i += 2 {
		mustGet(t, p, i, rec(byte('A'+i%26), 100))
	}

	// 6. 再塞 100 bytes 直到滿 → 應剛好 20 筆，且全部重用偶數 slot
	added := 0
	for {
		slot, err := p.Insert(rec('Z', 100))
		if errors.Is(err, ErrPageFull) {
			break
		}
		if err != nil {
			t.Fatalf("再插入 #%d: %v", added, err)
		}
		if slot%2 != 0 {
			t.Fatalf("再插入拿到奇數 slot %d，預期重用偶數 slot", slot)
		}
		added++
	}
	if added != 20 {
		t.Fatalf("Compact 後再插入 = %d 筆，預期 20 筆", added)
	}

	// 7. 奇數 slot 內容依然完好
	for i := 1; i < 39; i += 2 {
		mustGet(t, p, i, rec(byte('A'+i%26), 100))
	}
}

func TestRandomSlotted(t *testing.T) {
	p := newPage()
	rng := rand.New(rand.NewSource(1))
	model := map[int][]byte{}

	var inserts, deletes, fulls, compacts int
	const steps = 10_000

	for step := 0; step < steps; step++ {
		if len(model) > 0 && rng.Intn(100) < 45 {
			// 45% 刪除一筆活著的（先排序讓同 seed 可重現）
			slots := make([]int, 0, len(model))
			for s := range model {
				slots = append(slots, s)
			}
			slices.Sort(slots)
			s := slots[rng.Intn(len(slots))]
			if err := p.Delete(s); err != nil {
				t.Fatalf("step %d: Delete(%d): %v", step, s, err)
			}
			delete(model, s)
			deletes++
		} else {
			// 55% 插入一筆隨機長度（0~200 bytes + 前綴）
			payload := make([]byte, rng.Intn(201))
			for i := range payload {
				payload[i] = byte('a' + rng.Intn(26))
			}
			r := append([]byte(fmt.Sprintf("%d:", step)), payload...)
			slot, err := p.Insert(r)
			if errors.Is(err, ErrPageFull) {
				p.Compact()
				compacts++
				slot, err = p.Insert(r)
			}
			if errors.Is(err, ErrPageFull) {
				fulls++
			} else if err != nil {
				t.Fatalf("step %d: Insert: %v", step, err)
			} else {
				if _, exists := model[slot]; exists {
					t.Fatalf("step %d: Insert 回傳了還在使用的 slot %d", step, slot)
				}
				model[slot] = r
				inserts++
			}
		}

		// 每一步比對所有 slot
		for s := 0; s < p.NumSlots(); s++ {
			got, err := p.Get(s)
			want, ok := model[s]
			if ok {
				if err != nil || !bytes.Equal(got, want) {
					t.Fatalf("step %d: Get(%d) = %q, %v；預期 %q", step, s, got, err, want)
				}
			} else {
				if !errors.Is(err, ErrBadSlot) {
					t.Fatalf("step %d: Get(已刪 %d) err = %v，預期 ErrBadSlot", step, s, err)
				}
			}
		}
		if _, err := p.Get(p.NumSlots()); !errors.Is(err, ErrBadSlot) {
			t.Fatalf("step %d: Get(NumSlots) err = %v，預期 ErrBadSlot", step, err)
		}
		if err := p.Delete(p.NumSlots()); !errors.Is(err, ErrBadSlot) {
			t.Fatalf("step %d: Delete(NumSlots) err = %v，預期 ErrBadSlot", step, err)
		}

		// 每 100 步 Compact 一次並檢查精確的空閒空間公式
		if (step+1)%100 == 0 {
			p.Compact()
			compacts++
			totalLen := 0
			for _, r := range model {
				totalLen += len(r)
			}
			wantFree := PageSize - slottedHeaderSize - slotSize*p.NumSlots() - totalLen
			if got := p.FreeSpace(); got != wantFree {
				t.Fatalf("step %d: Compact 後 FreeSpace = %d，預期 %d", step, got, wantFree)
			}
		}
	}

	t.Logf("10,000 步完成：插入 %d 次、刪除 %d 次、頁滿跳過 %d 次、Compact %d 次", inserts, deletes, fulls, compacts)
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
