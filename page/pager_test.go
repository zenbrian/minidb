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

// TODO(步驟 2)：不合法的頁號和 buf 長度都要回傳錯誤。
//   - 先 Allocate 一次，現在有第 0、1 頁
//   - 頁號 0、2、1000：ReadPage、WritePage、Free 都要 errors.Is(err, ErrInvalidPage)
//   - buf 長度 0、100、PageSize+1：ReadPage、WritePage 都要 errors.Is(err, ErrBufSize)
func TestInvalidPage(t *testing.T) {
	t.Skip("TODO(步驟 2)")
}

// TODO(步驟 4)：今天的完成標準——配置 1,000 頁、釋放 500 頁、再配置 500 頁，檔案大小不變（提示 5）。
//  1. Allocate 1,000 次，每頁都用 WritePage 寫滿 0xAB（弄髒，等等才驗得出「重用時有清成 0」）
//  2. 記下檔案大小（fileSize）
//  3. Free 第 2、4、6、…、1000 頁，用 map[PageID]bool 記下釋放了哪些
//  4. 再 Allocate 500 次：每次回傳的頁號都要在 map 裡（用過就從 map 刪掉，才抓得到重複配置），
//     而且讀出來全是 0
//  5. 檔案大小要跟第 2 步一樣；NumPages 要是 1001
//  6. 再 Allocate 一次，free list 用完了，應該拿到 1001
func TestFreeReuse(t *testing.T) {
	t.Skip("TODO(步驟 4)")
}

// TODO(步驟 4)：關掉再打開，numPages、root、free list、資料都要還在。
//  1. 自己 Open（不要用 openTemp，因為要手動 Close 再重開）
//  2. Allocate 5 頁（第 1..5 頁），每頁寫不同內容，例如 fill(byte('0'+id))
//  3. Free(3)、SetRoot(4)、Close
//  4. 重開：NumPages 是 6、Root 是 4、第 5 頁內容還在
//  5. 下一次 Allocate 要拿到 3（free list 有存下來），再下一次拿到 6
func TestReopenKeepsMeta(t *testing.T) {
	t.Skip("TODO(步驟 4)")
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
