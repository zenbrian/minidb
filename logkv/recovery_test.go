package logkv

import (
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"minidb"
)

// ---- 輔助工具（已寫好，直接用） ----

// op 是一個操作：Put(k, v) 或 Delete(k)。
type op struct {
	del  bool
	k, v string
}

// apply 對 db 執行一個操作。
func apply(t *testing.T, db *LogKV, o op) {
	t.Helper()
	var err error
	if o.del {
		err = db.Delete([]byte(o.k))
	} else {
		err = db.Put([]byte(o.k), []byte(o.v))
	}
	if err != nil {
		t.Fatalf("apply(%+v): %v", o, err)
	}
}

// model 回傳「依序做完 ops 之後」應該有的資料，用最簡單的 map 計算（標準答案）。
func model(ops []op) map[string]string {
	m := map[string]string{}
	for _, o := range ops {
		if o.del {
			delete(m, o.k)
		} else {
			m[o.k] = o.v
		}
	}
	return m
}

// checkState 檢查 keys 裡每一個 key：在 want 裡就要 Get 得到相同的值，不在就要 ErrNotFound。
func checkState(t *testing.T, db *LogKV, keys []string, want map[string]string) {
	t.Helper()
	for _, k := range keys {
		got, err := db.Get([]byte(k))
		w, ok := want[k]
		switch {
		case ok && (err != nil || string(got) != w):
			t.Fatalf("Get(%q) = %q, %v；預期 %q", k, got, err, w)
		case !ok && !errors.Is(err, minidb.ErrNotFound):
			t.Fatalf("Get(%q) = %q, %v；預期 ErrNotFound", k, got, err)
		}
	}
}

// ✅ 範例：完整寫好的第一個測試。
func TestDelete(t *testing.T) {
	db, _ := openTemp(t)
	apply(t, db, op{k: "a", v: "1"})
	apply(t, db, op{k: "b", v: "2"})
	apply(t, db, op{del: true, k: "a"})
	checkState(t, db, []string{"a", "b"}, map[string]string{"b": "2"})

	// 刪掉之後再 Put 一次，要拿得到新值
	apply(t, db, op{k: "a", v: "3"})
	checkState(t, db, []string{"a", "b"}, map[string]string{"a": "3", "b": "2"})
}

func TestDeleteMissing(t *testing.T) {
	db, _ := openTemp(t)
	apply(t, db, op{k: "a", v: "1"})
	before := db.size
	if err := db.Delete([]byte("missing")); err != nil {
		t.Fatalf("Delete(missing): %v", err)
	}
	if db.size != before {
		t.Fatalf("db.size = %d，預期不變 %d", db.size, before)
	}
}

func TestGetByScanSeesTombstone(t *testing.T) {
	db, _ := openTemp(t)
	apply(t, db, op{k: "a", v: "1"})
	apply(t, db, op{del: true, k: "a"})

	// 1. 刪掉之後，getByScan 要看到墓碑、回傳 ErrNotFound
	if _, err := db.getByScan([]byte("a")); !errors.Is(err, minidb.ErrNotFound) {
		t.Fatalf("getByScan(a) err = %v，預期 ErrNotFound", err)
	}

	// 2. 刪掉之後再 Put 新值，getByScan 要拿到 "2"
	apply(t, db, op{k: "a", v: "2"})
	if got, err := db.getByScan([]byte("a")); err != nil || string(got) != "2" {
		t.Fatalf("getByScan(a) = %q, %v；預期 \"2\"", got, err)
	}
}

func TestReopenRebuildsIndex(t *testing.T) {
	db, path := openTemp(t)
	ops := []op{
		{k: "a", v: "1"},
		{k: "b", v: "2"},
		{k: "a", v: "10"},   // 覆寫
		{del: true, k: "b"}, // 刪除
		{k: "c", v: "3"},
		{del: true, k: "c"}, // 刪除
		{k: "c", v: "30"},   // 刪除後再 Put
	}
	for _, o := range ops {
		apply(t, db, o)
	}
	db.Close()

	db2, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db2.Close()
	checkState(t, db2, []string{"a", "b", "c", "never"}, model(ops))
}

func TestTruncatedTail(t *testing.T) {
	//   1. Put a、b、c，記下 db.size（完整資料的長度），Close
	db, path := openTemp(t)
	ops := []op{
		{k: "a", v: "1"},
		{k: "b", v: "2"},
		{k: "c", v: "10"},
	}
	for _, o := range ops {
		apply(t, db, o)
	}
	goodSize := db.size
	db.Close()
	//   2. 自己開檔追加「半筆」紀錄
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	partial := Encode(Record{Type: TypePut, Key: []byte("d"), Value: []byte("4")})[:7]
	if _, err := f.Write(partial); err != nil {
		t.Fatalf("Write partial: %v", err)
	}
	f.Close()
	//   3. 重開：a、b、c 都在，d 不存在，檔案大小被截回步驟 1 的長度
	db2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	checkState(t, db2, []string{"a", "b", "c", "d"}, model(ops))
	if db2.size != goodSize {
		t.Fatalf("db2.size = %d，預期截回 %d", db2.size, goodSize)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Size() != goodSize {
		t.Fatalf("檔案大小 = %d，預期 %d", info.Size(), goodSize)
	}
	//   4. 再 Put d、Close、重開，d 要讀得到
	apply(t, db2, op{k: "d", v: "4"})
	db2.Close()

	db3, err := Open(path)
	if err != nil {
		t.Fatalf("reopen2: %v", err)
	}
	defer db3.Close()
	checkState(t, db3, []string{"a", "b", "c", "d"}, map[string]string{"a": "1", "b": "2", "c": "10", "d": "4"})
}

func TestCorruptTail(t *testing.T) {
	// 1. Put a、b、c，記下完整長度，Close
	db, path := openTemp(t)
	ops := []op{
		{k: "a", v: "1"},
		{k: "b", v: "2"},
		{k: "c", v: "10"},
	}
	for _, o := range ops {
		apply(t, db, o)
	}
	goodSize := db.size
	db.Close()

	// 2. 追加一筆長度完整但 CRC 損壞的紀錄
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	corrupt := Encode(Record{Type: TypePut, Key: []byte("d"), Value: []byte("4")})
	corrupt[len(corrupt)-1] ^= 0xff // 翻轉最後一個位元組，使 CRC 驗證失敗
	if _, err := f.Write(corrupt); err != nil {
		t.Fatalf("Write corrupt: %v", err)
	}
	f.Close()

	// 3. 重開：a、b、c 都在，d 不存在，且損壞的尾巴被截斷
	db2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	checkState(t, db2, []string{"a", "b", "c", "d"}, model(ops))
	if db2.size != goodSize {
		t.Fatalf("db2.size = %d，預期截回 %d", db2.size, goodSize)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Size() != goodSize {
		t.Fatalf("檔案大小 = %d，預期 %d", info.Size(), goodSize)
	}

	// 4. 截斷後可繼續正常寫入並持久化
	apply(t, db2, op{k: "d", v: "4"})
	db2.Close()

	db3, err := Open(path)
	if err != nil {
		t.Fatalf("reopen2: %v", err)
	}
	defer db3.Close()
	checkState(t, db3, []string{"a", "b", "c", "d"}, map[string]string{"a": "1", "b": "2", "c": "10", "d": "4"})
}

// 已寫好：步驟 4 拿掉 t.Skip，讀懂它在做什麼。
func TestCrashPrefix(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	keys := []string{"k0", "k1", "k2", "k3", "k4", "k5", "k6", "k7"}

	// 1. 產生 200 個隨機操作，寫進檔案，記下每個操作做完後的檔案大小
	db, path := openTemp(t)
	var ops []op
	var ends []int64
	for i := 0; i < 200; i++ {
		o := op{k: keys[rng.Intn(len(keys))], v: fmt.Sprintf("v%d", i)}
		if rng.Intn(4) == 0 {
			o = op{del: true, k: o.k}
		}
		apply(t, db, o)
		ops = append(ops, o)
		ends = append(ends, db.size)
	}
	db.Close()
	full, _ := os.ReadFile(path)

	// 2. 隨機截斷 100 次：重開後的資料必須等於「完整寫完的那些操作」的結果
	dir := t.TempDir()
	for trial := 0; trial < 100; trial++ {
		cut := rng.Int63n(int64(len(full)) + 1)
		p := filepath.Join(dir, fmt.Sprintf("crash%d.log", trial))
		os.WriteFile(p, full[:cut], 0o644)

		k := 0 // 有幾個操作完整寫進了前 cut 個位元組
		for k < len(ends) && ends[k] <= cut {
			k++
		}
		db, err := Open(p)
		if err != nil {
			t.Fatalf("trial %d：截斷在 %d 後 Open 失敗：%v", trial, cut, err)
		}
		checkState(t, db, keys, model(ops[:k]))

		// 3. 當機重開後還要能繼續寫：再 Put 一筆、關掉、重開一次。
		//    如果 Open 沒有截斷殘缺的尾巴，新資料會被寫在尾巴「後面」，
		//    索引卻以為它在尾巴的位置，這一步就會讀錯。只讀不寫是抓不到這種 bug 的。
		after := op{k: "after", v: fmt.Sprintf("after-%d", trial)}
		apply(t, db, after)
		db.Close()
		db, err = Open(p)
		if err != nil {
			t.Fatalf("trial %d：寫入後重開失敗：%v", trial, err)
		}
		checkState(t, db, append(keys, "after"), model(append(ops[:k:k], after)))
		db.Close()
	}
}
