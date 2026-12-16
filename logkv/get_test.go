package logkv

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"minidb"
)

// openTemp 在暫存資料夾開一個新的 LogKV，測試結束自動關閉。（已寫好，直接用）
func openTemp(t testing.TB) (*LogKV, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "data.log")
	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db, path
}

// ✅ 範例：完整寫好的第一個測試。
func TestGetByScan(t *testing.T) {
	db, _ := openTemp(t)
	for _, kv := range [][2]string{{"a", "1"}, {"b", "2"}, {"a", "3"}} {
		if err := db.Put([]byte(kv[0]), []byte(kv[1])); err != nil {
			t.Fatalf("Put: %v", err)
		}
	}
	// a 寫了兩次，要拿到「最後一筆」
	for k, want := range map[string]string{"a": "3", "b": "2"} {
		got, err := db.getByScan([]byte(k))
		if err != nil || string(got) != want {
			t.Fatalf("getByScan(%q) = %q, %v；預期 %q", k, got, err, want)
		}
	}
	if _, err := db.getByScan([]byte("zzz")); !errors.Is(err, minidb.ErrNotFound) {
		t.Fatalf("getByScan(zzz) err = %v，預期 ErrNotFound", err)
	}
}

func TestGetIndexed(t *testing.T) {
	// TODO(步驟 3)：和 TestGetByScan 一樣的情境，改呼叫 db.Get。
	// 再加一個：Put 一個空 value，Get 要成功且長度為 0。
	db, _ := openTemp(t)
	for _, kv := range [][2]string{{"a", "1"}, {"b", "2"}, {"a", "3"}} {
		if err := db.Put([]byte(kv[0]), []byte(kv[1])); err != nil {
			t.Fatalf("Put: %v", err)
		}
	}
	for k, want := range map[string]string{"a": "3", "b": "2"} {
		got, err := db.Get([]byte(k))
		if err != nil || string(got) != want {
			t.Fatalf("Get(%q) = %q, %v；預期 %q", k, got, err, want)
		}
	}
	if _, err := db.Get([]byte("zzz")); !errors.Is(err, minidb.ErrNotFound) {
		t.Fatalf("Get(zzz) err = %v，預期 ErrNotFound", err)
	}
	// 3. 空 value 要成功且長度為 0
	if err := db.Put([]byte("empty"), []byte{}); err != nil {
		t.Fatalf("Put(empty): %v", err)
	}
	got, err := db.Get([]byte("empty"))
	if err != nil || len(got) != 0 {
		t.Fatalf("Get(empty) = %q, %v；預期空 slice", got, err)
	}
}

func TestGetMatchesScan(t *testing.T) {
	// TODO(步驟 4)：差分測試（Day 1 提過的想法）
	db, _ := openTemp(t)
	//   1. 用迴圈 Put 2000 次，key 從 "k0"~"k99" 裡挑（i%100 或 math/rand），
	//      value 用 fmt.Sprintf("v%d", i)，所以同一個 key 會被覆寫很多次
	for i := 0; i < 2000; i++ {
		k := []byte(fmt.Sprintf("k%d", i%100))
		v := []byte(fmt.Sprintf("v%d", i))
		if err := db.Put(k, v); err != nil {
			t.Fatalf("Put: %v", err)
		}
	}

	//   2. 對 k0~k99 每一個 key，Get 和 getByScan 的結果必須一樣
	for i := 0; i < 100; i++ {
		k := []byte(fmt.Sprintf("k%d", i))
		gotIndex, err1 := db.Get(k)
		gotScan, err2 := db.getByScan(k)
		if err1 != nil || err2 != nil || string(gotIndex) != string(gotScan) {
			t.Fatalf("key %q: Get=(%q, %v), getByScan=(%q, %v)", k, gotIndex, err1, gotScan, err2)
		}
	}
}

// 這個測試現在會失敗，所以先跳過：重開之後記憶體裡的索引是空的。
// 第 4 天你會在 Open() 裡掃描檔案、重建索引，到時把 t.Skip 拿掉，它就該通過。
func TestGetAfterReopen(t *testing.T) {
	t.Skip("Day 4：重開時重建索引")
	db, path := openTemp(t)
	db.Put([]byte("a"), []byte("1"))
	db.Close()

	db2, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db2.Close()
	if got, err := db2.Get([]byte("a")); err != nil || string(got) != "1" {
		t.Fatalf("重開後 Get(a) = %q, %v；預期 \"1\"", got, err)
	}
}

// ---- Benchmark：go test ./logkv -bench . -benchmem ----

const benchKeys = 100_000

// fillDB 寫入 n 個不同的 key。（已寫好）
func fillDB(b *testing.B, n int) *LogKV {
	b.Helper()
	db, _ := openTemp(b)
	for i := 0; i < n; i++ {
		k := []byte(fmt.Sprintf("key%08d", i))
		if err := db.Put(k, []byte("some-value-of-moderate-length")); err != nil {
			b.Fatalf("Put: %v", err)
		}
	}
	return db
}

// ✅ 範例：有索引的 Get。
func BenchmarkGetIndex(b *testing.B) {
	db := fillDB(b, benchKeys)
	key := []byte(fmt.Sprintf("key%08d", benchKeys/2)) // 查中間那一個
	for b.Loop() {
		if _, err := db.Get(key); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGetScan(b *testing.B) {
	// TODO(步驟 5)：照 BenchmarkGetIndex 寫，改呼叫 db.getByScan。
	db := fillDB(b, benchKeys)
	key := []byte(fmt.Sprintf("key%08d", benchKeys/2)) // 查中間那一個
	for b.Loop() {
		if _, err := db.getByScan(key); err != nil {
			b.Fatal(err)
		}
	}
}
