package page

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// openTemp 在暫存資料夾開一個新的頁檔，測試結束時自動 Close。
func openTemp(t *testing.T) (*Pager, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "data.db")
	p, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { p.Close() })
	return p, path
}

// fileSize 回傳檔案目前的大小。
func fileSize(t *testing.T, path string) int64 {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	return info.Size()
}

// fill 回傳一整頁，內容全部是 b。
func fill(b byte) []byte { return bytes.Repeat([]byte{b}, PageSize) }

// 範例（已寫好）：meta 編碼後再解碼，要得到一樣的值。
func TestMetaRoundTrip(t *testing.T) {
	want := meta{pageSize: PageSize, numPages: 1234, freeHead: 56, root: 7}
	buf := make([]byte, PageSize)
	encodeMeta(want, buf)
	if string(buf[0:8]) != "MINIDBPG" {
		t.Fatalf("前 8 bytes = %q，預期 magic \"MINIDBPG\"", buf[0:8])
	}
	got, err := decodeMeta(buf)
	if err != nil {
		t.Fatalf("decodeMeta: %v", err)
	}
	if got != want {
		t.Fatalf("decodeMeta = %+v，預期 %+v", got, want)
	}
}

// 範例（已寫好）：magic、version、pageSize 不對都要回傳 ErrBadMeta。
func TestDecodeMetaRejects(t *testing.T) {
	good := make([]byte, PageSize)
	encodeMeta(meta{pageSize: PageSize, numPages: 1}, good)

	cases := []struct {
		name   string
		mutate func(b []byte)
	}{
		{"magic", func(b []byte) { b[0] = 'X' }},
		{"version", func(b []byte) { b[8] = 99 }},
		{"pageSize", func(b []byte) { b[13] = 0x20 }}, // 4096 → 8192
		{"numPages=0", func(b []byte) { b[16] = 0 }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := bytes.Clone(good)
			c.mutate(b)
			if _, err := decodeMeta(b); !errors.Is(err, ErrBadMeta) {
				t.Fatalf("err = %v，預期 ErrBadMeta", err)
			}
		})
	}
}

// 範例（已寫好）：新檔案只有一頁（meta 頁）。
func TestOpenNewFile(t *testing.T) {
	p, path := openTemp(t)
	if n := p.NumPages(); n != 1 {
		t.Fatalf("NumPages = %d，預期 1", n)
	}
	if s := fileSize(t, path); s != PageSize {
		t.Fatalf("檔案大小 = %d，預期 %d", s, PageSize)
	}
}

// 範例（已寫好）：配置 3 頁、各寫不同內容，讀回來要一樣。
func TestReadWriteRoundTrip(t *testing.T) {
	p, _ := openTemp(t)
	var ids []PageID
	for i := 0; i < 3; i++ {
		id, err := p.Allocate()
		if err != nil {
			t.Fatalf("Allocate: %v", err)
		}
		ids = append(ids, id)
	}
	for i, id := range ids {
		if err := p.WritePage(id, fill(byte('a'+i))); err != nil {
			t.Fatalf("WritePage(%d): %v", id, err)
		}
	}
	buf := make([]byte, PageSize)
	for i, id := range ids {
		if err := p.ReadPage(id, buf); err != nil {
			t.Fatalf("ReadPage(%d): %v", id, err)
		}
		if !bytes.Equal(buf, fill(byte('a'+i))) {
			t.Fatalf("第 %d 頁內容不對：開頭是 %q", id, buf[:8])
		}
	}
}

// 範例（已寫好）：沒有空頁時，每配置一頁檔案就長一頁，而且新頁全是 0。
func TestAllocateGrowsFile(t *testing.T) {
	p, path := openTemp(t)
	buf := make([]byte, PageSize)
	for i := 1; i <= 10; i++ {
		id, err := p.Allocate()
		if err != nil {
			t.Fatalf("Allocate: %v", err)
		}
		if id != PageID(i) {
			t.Fatalf("第 %d 次 Allocate 回傳 %d，預期 %d", i, id, i)
		}
		if err := p.ReadPage(id, buf); err != nil {
			t.Fatalf("ReadPage(%d): %v", id, err)
		}
		if !bytes.Equal(buf, make([]byte, PageSize)) {
			t.Fatalf("新配置的第 %d 頁不是全 0", id)
		}
	}
	if s := fileSize(t, path); s != 11*PageSize {
		t.Fatalf("檔案大小 = %d，預期 %d（11 頁）", s, 11*PageSize)
	}
}

// shortFile 回傳一個 meta 說有 3 頁、實際只有 1 頁的檔案內容。
func shortFile() []byte {
	b := make([]byte, PageSize)
	encodeMeta(meta{pageSize: PageSize, numPages: 3}, b)
	return b
}

// 範例（已寫好）：不是頁檔、或是被截斷的檔案要拒絕。
func TestOpenRejectsGarbage(t *testing.T) {
	dir := t.TempDir()
	cases := map[string][]byte{
		"not_a_pager_file": bytes.Repeat([]byte("hello"), PageSize/5+1)[:PageSize],
		"odd_size":         make([]byte, PageSize+100),
		"too_short":        shortFile(),
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, name)
			if err := os.WriteFile(path, content, 0o644); err != nil {
				t.Fatal(err)
			}
			p, err := Open(path)
			if err == nil {
				p.Close()
				t.Fatal("Open 成功了，預期失敗")
			}
			if !errors.Is(err, ErrBadMeta) {
				t.Fatalf("err = %v，預期 ErrBadMeta", err)
			}
		})
	}
}

func TestInvalidPage(t *testing.T) {
	p, _ := openTemp(t)
	if _, err := p.Allocate(); err != nil {
		t.Fatalf("Allocate: %v", err)
	}

	buf := make([]byte, PageSize)
	for _, id := range []PageID{0, 2, 1000} {
		if err := p.ReadPage(id, buf); !errors.Is(err, ErrInvalidPage) {
			t.Fatalf("ReadPage(%d) err = %v，預期 ErrInvalidPage", id, err)
		}
		if err := p.WritePage(id, buf); !errors.Is(err, ErrInvalidPage) {
			t.Fatalf("WritePage(%d) err = %v，預期 ErrInvalidPage", id, err)
		}
		if err := p.Free(id); !errors.Is(err, ErrInvalidPage) {
			t.Fatalf("Free(%d) err = %v，預期 ErrInvalidPage", id, err)
		}
	}

	for _, n := range []int{0, 100, PageSize + 1} {
		bad := make([]byte, n)
		if err := p.ReadPage(1, bad); !errors.Is(err, ErrBufSize) {
			t.Fatalf("ReadPage(len=%d) err = %v，預期 ErrBufSize", n, err)
		}
		if err := p.WritePage(1, bad); !errors.Is(err, ErrBufSize) {
			t.Fatalf("WritePage(len=%d) err = %v，預期 ErrBufSize", n, err)
		}
	}
}

func TestFreeReuse(t *testing.T) {
	p, path := openTemp(t)

	// 1. Allocate 1,000 次，每頁寫滿 0xAB
	dirty := fill(0xAB)
	for i := 0; i < 1000; i++ {
		id, err := p.Allocate()
		if err != nil {
			t.Fatalf("Allocate #%d: %v", i, err)
		}
		if err := p.WritePage(id, dirty); err != nil {
			t.Fatalf("WritePage(%d): %v", id, err)
		}
	}

	// 2. 記下檔案大小（1001 頁 = 4,100,096 bytes）
	sizeBefore := fileSize(t, path)

	// 3. 釋放偶數頁 2, 4, ..., 1000（共 500 頁）
	freed := make(map[PageID]bool, 500)
	for id := PageID(2); id <= 1000; id += 2 {
		if err := p.Free(id); err != nil {
			t.Fatalf("Free(%d): %v", id, err)
		}
		freed[id] = true
	}

	// 4. 再 Allocate 500 次：每次都要拿到剛釋放的頁（不可重複），且內容已清為全 0
	zero := make([]byte, PageSize)
	buf := make([]byte, PageSize)
	for i := 0; i < 500; i++ {
		id, err := p.Allocate()
		if err != nil {
			t.Fatalf("re-Allocate #%d: %v", i, err)
		}
		if !freed[id] {
			t.Fatalf("Allocate 回傳 %d，不是剛釋放的頁（或重複配置）", id)
		}
		delete(freed, id)
		if err := p.ReadPage(id, buf); err != nil {
			t.Fatalf("ReadPage(%d): %v", id, err)
		}
		if !bytes.Equal(buf, zero) {
			t.Fatalf("重用的第 %d 頁沒有清成全 0", id)
		}
	}

	// 5. 檔案大小不變，NumPages 仍是 1001
	sizeAfter := fileSize(t, path)
	t.Logf("配置 1000 頁 → 釋放 500 頁 → 重用 500 頁：檔案大小 %d bytes（維持不變）", sizeAfter)
	if sizeAfter != sizeBefore {
		t.Fatalf("檔案大小變成了 %d，預期維持 %d", sizeAfter, sizeBefore)
	}
	if got := p.NumPages(); got != 1001 {
		t.Fatalf("NumPages = %d，預期 1001", got)
	}

	// 6. free list 已空，再 Allocate 一次應長出第 1001 頁
	id, err := p.Allocate()
	if err != nil {
		t.Fatalf("Allocate 1001: %v", err)
	}
	if id != 1001 {
		t.Fatalf("free list 用完後 Allocate = %d，預期 1001", id)
	}
}

func TestReopenKeepsMeta(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	p, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	for i := 1; i <= 5; i++ {
		id, err := p.Allocate()
		if err != nil {
			t.Fatalf("Allocate: %v", err)
		}
		if err := p.WritePage(id, fill(byte('0'+id))); err != nil {
			t.Fatalf("WritePage(%d): %v", id, err)
		}
	}
	if err := p.Free(3); err != nil {
		t.Fatalf("Free(3): %v", err)
	}
	if err := p.SetRoot(4); err != nil {
		t.Fatalf("SetRoot(4): %v", err)
	}
	if err := p.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// 重開驗證 meta、資料、free list 都在
	p2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer p2.Close()

	if got := p2.NumPages(); got != 6 {
		t.Fatalf("重開後 NumPages = %d，預期 6", got)
	}
	if got := p2.Root(); got != 4 {
		t.Fatalf("重開後 Root = %d，預期 4", got)
	}
	buf := make([]byte, PageSize)
	if err := p2.ReadPage(5, buf); err != nil {
		t.Fatalf("ReadPage(5): %v", err)
	}
	if !bytes.Equal(buf, fill('0'+5)) {
		t.Fatalf("重開後第 5 頁內容不符")
	}

	// 下一次 Allocate 應重用第 3 頁，再下一次長出第 6 頁
	id1, err := p2.Allocate()
	if err != nil || id1 != 3 {
		t.Fatalf("重開後第 1 次 Allocate = %d, %v；預期 3", id1, err)
	}
	id2, err := p2.Allocate()
	if err != nil || id2 != 6 {
		t.Fatalf("重開後第 2 次 Allocate = %d, %v；預期 6", id2, err)
	}
}

// 範例（已寫好）：模擬「沒有 Close 就當機」。
// 不關 p，直接用另一個 Pager 打開同一個檔案，看到的 meta 要是最新的。
// 如果 Allocate / Free 只改記憶體裡的 meta、等到 Close 才寫回，這裡就會失敗。
func TestMetaSurvivesCrash(t *testing.T) {
	p, path := openTemp(t)
	// peek 用另一個 Pager 看檔案裡現在的 meta（p 不用關）。
	peek := func() meta {
		t.Helper()
		q, err := Open(path)
		if err != nil {
			t.Fatalf("第二次 Open: %v", err)
		}
		m := q.meta
		q.f.Close() // 直接關檔，不走 Close（Close 會寫 meta）
		return m
	}

	for i := 0; i < 4; i++ {
		if _, err := p.Allocate(); err != nil {
			t.Fatal(err)
		}
	}
	if m := peek(); m.numPages != 5 {
		t.Fatalf("Allocate 4 次後，檔案裡的 numPages = %d，預期 5", m.numPages)
	}
	if err := p.Free(2); err != nil {
		t.Fatal(err)
	}
	if m := peek(); m.freeHead != 2 {
		t.Fatalf("Free(2) 後，檔案裡的 freeHead = %d，預期 2", m.freeHead)
	}
	if _, err := p.Allocate(); err != nil {
		t.Fatal(err)
	}
	if m := peek(); m.freeHead != 0 {
		t.Fatalf("重用第 2 頁後，檔案裡的 freeHead = %d，預期 0", m.freeHead)
	}
}
