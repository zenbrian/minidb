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
	// TODO(步驟 1)：Put 一筆後記下 db.size，Delete 一個不存在的 key：
	//   要回傳 nil，而且 db.size 不能變（什麼都不寫，見提示 1）
	t.Skip("TODO")
}

func TestGetByScanSeesTombstone(t *testing.T) {
	// TODO(步驟 2)：Put a → Delete a，getByScan(a) 要回傳 ErrNotFound；
	//   再 Put a=2，getByScan(a) 要拿到 "2"
	t.Skip("TODO")
}

func TestReopenRebuildsIndex(t *testing.T) {
	// TODO(步驟 3)：
	//   1. 用 apply 做一串操作：有覆寫、有刪除、有「刪除後又 Put」
	//   2. Close，再 Open 同一個 path
	//   3. checkState(t, db2, 所有用過的 key 加上一個沒用過的, model(ops))
	t.Skip("TODO")
}

func TestTruncatedTail(t *testing.T) {
	// TODO(步驟 3)：見提示 5
	//   1. Put a、b、c，記下 db.size（完整資料的長度），Close
	//   2. 自己開檔追加「半筆」紀錄
	//   3. 重開：a、b、c 都在，d 不存在，檔案大小被截回步驟 1 的長度
	//   4. 再 Put d、Close、重開，d 要讀得到
	t.Skip("TODO")
}

// 已寫好：步驟 4 拿掉 t.Skip，讀懂它在做什麼。
func TestCrashPrefix(t *testing.T) {
	t.Skip("步驟 4：Open 能截斷殘缺尾巴之後，拿掉這行")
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

	// 2. 隨機截斷 300 次：重開後的資料必須等於「完整寫完的那些操作」的結果
	dir := t.TempDir()
	for trial := 0; trial < 300; trial++ {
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
		db.Close()
	}
}
