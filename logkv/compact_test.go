package logkv

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"

	"minidb"
	"minidb/kvtest"
)

// 範例（已寫好）：Day 1 寫的共用測試，第一次跑在 LogKV 上。
// MemKV 和 LogKV 通過同一套測試，代表它們對外的行為一樣。
func TestSuite(t *testing.T) {
	kvtest.RunSuite(t, func() minidb.KV {
		db, _ := openTemp(t)
		return db
	})
}

func TestCompactShrinks(t *testing.T) {
	// TODO(步驟 3)：
	//   1. openTemp 開 db。10 個 key（k0..k9）各覆寫 100 次，第 round 次的值是 fmt.Sprintf("v%03d", round)，
	//      最後 Delete k9
	//   2. 再 openTemp 開一個 ref，只把 k0..k8 各 Put 一次 "v099"：ref.size 就是「一份」的大小
	//   3. 記下 before := db.size，呼叫 db.Compact()
	//   4. t.Logf 印出前後大小；db.size 和 os.Stat(db.path) 的檔案大小都要等於 ref.size
	//   5. checkState 檢查 k0..k9（k9 要找不到）
	//   6. Compact 之後還要能繼續用：Put 一筆新的、Close、Open 同一個 path、再 checkState 一次
	t.Skip("TODO")
}

// 範例（已寫好）：在 Compact 的每一個關鍵步驟模擬當機，重開之後資料都要正確，暫存檔也要被清掉。
func TestCompactCrash(t *testing.T) {
	t.Skip("步驟 4：Compact 寫好、Open 會刪暫存檔之後，拿掉這行")
	for _, step := range []string{"written", "synced", "renamed"} {
		t.Run(step, func(t *testing.T) {
			db, path := openTemp(t)
			ops := []op{
				{k: "a", v: "1"},
				{k: "b", v: "2"},
				{k: "a", v: "3"},
				{del: true, k: "b"},
				{k: "c", v: "4"},
			}
			for _, o := range ops {
				apply(t, db, o)
			}

			// 讓 Compact 走到 step 這一步時「當機」
			crash := errors.New("模擬當機")
			compactHook = func(s string) error {
				if s == step {
					return crash
				}
				return nil
			}
			defer func() { compactHook = nil }()
			if err := db.Compact(); !errors.Is(err, crash) {
				t.Fatalf("Compact err = %v，預期是模擬的當機", err)
			}
			compactHook = nil

			// 當機了：記憶體裡的東西都不算數，只看磁碟上有什麼
			db.f.Close()
			db2, err := Open(path)
			if err != nil {
				t.Fatalf("當機後重開：%v", err)
			}
			defer db2.Close()
			checkState(t, db2, []string{"a", "b", "c"}, model(ops))
			if _, err := os.Stat(path + ".compact"); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("重開後暫存檔還在（err = %v）", err)
			}
		})
	}
}

// 範例（已寫好）：一邊 Compact、一邊有很多人在 Get 和 Put。
// 注意：它抓不到「Get 的 ReadAt 在鎖外面」這個 bug，原因見 docs/day06.md 2.2 節。
// 它檢查的是比較大的錯誤，例如 Compact 之後索引沒換好、Put 的資料不見了。
func TestCompactConcurrentGet(t *testing.T) {
	t.Skip("步驟 4：Compact 寫好之後，拿掉這行")
	db, _ := openTemp(t)
	for i := 0; i < 100; i++ {
		db.Put([]byte(fmt.Sprintf("k%02d", i)), []byte(fmt.Sprintf("v%02d", i)))
	}

	stop := make(chan struct{})
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				default:
				}
				k := fmt.Sprintf("k%02d", i%100)
				got, err := db.Get([]byte(k))
				if err != nil || string(got) != "v"+k[1:] {
					t.Errorf("Get(%s) = %q, %v", k, got, err)
					return
				}
			}
		}()
	}
	// 一個人一直寫新的 key
	wg.Add(1)
	written := 0
	go func() {
		defer wg.Done()
		for ; ; written++ {
			select {
			case <-stop:
				return
			default:
			}
			if err := db.Put([]byte(fmt.Sprintf("w%05d", written)), []byte("x")); err != nil {
				t.Errorf("Put: %v", err)
				return
			}
		}
	}()

	for i := 0; i < 30; i++ {
		if err := db.Compact(); err != nil {
			t.Errorf("Compact: %v", err)
			break
		}
	}
	close(stop)
	wg.Wait()

	// 一邊 Compact 一邊寫進去的資料，一筆都不能少
	for i := 0; i < written; i++ {
		if _, err := db.Get([]byte(fmt.Sprintf("w%05d", i))); err != nil {
			t.Fatalf("Get(w%05d) = %v，Compact 期間寫入的資料不見了", i, err)
		}
	}
}

// 量 Scan 一段只有 10 筆的範圍要多久。資料庫裡的 key 從 1,000 變成 100,000，結果一樣是 10 筆。
// 跑法：go test ./logkv -run xxx -bench ScanSmallRange
func BenchmarkScanSmallRange(b *testing.B) {
	for _, n := range []int{1_000, 100_000} {
		b.Run(fmt.Sprintf("keys=%d", n), func(b *testing.B) {
			db, _ := openTemp(b)
			for i := 0; i < n; i++ {
				if err := db.Put([]byte(fmt.Sprintf("key%08d", i)), []byte("v")); err != nil {
					b.Fatalf("Put: %v", err)
				}
			}
			for b.Loop() {
				it, err := db.Scan([]byte("key00000100"), []byte("key00000110"))
				if err != nil {
					b.Fatalf("Scan: %v", err)
				}
				for it.Next() {
				}
				it.Close()
			}
		})
	}
}
