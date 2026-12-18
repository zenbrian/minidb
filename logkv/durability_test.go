package logkv

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"
)

// openWithTemp 用指定的 Options 在暫存資料夾開一個資料庫，測試結束時自動 Close。
func openWithTemp(t testing.TB, opts Options) *LogKV {
	t.Helper()
	db, err := OpenWith(filepath.Join(t.TempDir(), "data.log"), opts)
	if err != nil {
		t.Fatalf("OpenWith: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// 範例（已寫好）：16 個 goroutine 同時 Put 和 Get。
// 步驟 1 之前先跑一次，親眼看它怎麼壞掉（通常是 fatal error: concurrent map writes）。
func TestConcurrentPutGet(t *testing.T) {
	db, _ := openTemp(t)
	const G, N = 16, 200
	var wg sync.WaitGroup
	for g := 0; g < G; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < N; i++ {
				k := []byte(fmt.Sprintf("g%d-k%d", g, i))
				if err := db.Put(k, k); err != nil {
					t.Errorf("Put: %v", err) // goroutine 裡不能用 t.Fatalf，用 t.Errorf 再 return
					return
				}
				if got, err := db.Get(k); err != nil || string(got) != string(k) {
					t.Errorf("Get(%s) = %q, %v", k, got, err)
					return
				}
			}
		}()
	}
	wg.Wait()

	// 全部寫完之後，每一筆都要讀得到
	for g := 0; g < G; g++ {
		for i := 0; i < N; i++ {
			k := fmt.Sprintf("g%d-k%d", g, i)
			if got, err := db.Get([]byte(k)); err != nil || string(got) != k {
				t.Fatalf("最後檢查 Get(%s) = %q, %v", k, got, err)
			}
		}
	}
}

func TestSyncAlways(t *testing.T) {
	// TODO(步驟 2)：openWithTemp 開 SyncAlways，依序 Put 10 筆，db.syncCount() 要是 10；
	//   再 Delete 其中一筆，要變成 11（一個人依序寫，沒有人可以跟你共乘）
	t.Skip("TODO")
}

func TestSyncNever(t *testing.T) {
	// TODO(步驟 2)：SyncNever 時 Put 10 筆，db.syncCount() 要是 0
	t.Skip("TODO")
}

func TestGroupCommit(t *testing.T) {
	// TODO(步驟 3)：SyncAlways，開 16 個 goroutine，每個依序 Put 50 筆（key 不要重複）。
	//   wg.Wait() 之後：
	//   1. t.Logf 印出「幾次寫入、幾次 fsync」（跑的時候加 -v 才看得到）
	//   2. fsync 次數要「少於」寫入次數 800，否則 t.Fatalf
	//   （在 Windows 上可能只少一點點，原因見 docs/day05.md 提示 5）
	t.Skip("TODO")
}

func TestSyncInterval(t *testing.T) {
	// TODO(步驟 4)：
	//   1. openWithTemp 開 SyncInterval，Interval 設 5 * time.Millisecond
	//   2. Put 一筆，馬上檢查 syncCount() 要是 0（Put 自己不 fsync，交給背景）
	//   3. 等到 syncCount() > 0，最多等 1 秒（寫法見 docs/day05.md 提示 4）
	//   4. 自己 Close（Cleanup 會再 Close 一次，你的 Close 要撐得住），記下 n := syncCount()
	//   5. time.Sleep(30 * time.Millisecond)，syncCount() 還要是 n（背景真的停了）
	t.Skip("TODO")
}

// benchPut 量 Put 一筆要多久。跑法：
//
//	go test ./logkv -run xxx -bench Put -benchtime 2s
func benchPut(b *testing.B, mode SyncMode) {
	db := openWithTemp(b, Options{Sync: mode})
	v := []byte("some-value-of-moderate-length")
	i := 0
	for b.Loop() {
		if err := db.Put([]byte(fmt.Sprintf("key%08d", i)), v); err != nil {
			b.Fatalf("Put: %v", err)
		}
		i++
	}
}

func BenchmarkPutNever(b *testing.B)  { benchPut(b, SyncNever) }
func BenchmarkPutAlways(b *testing.B) { benchPut(b, SyncAlways) }

func BenchmarkPutAlwaysParallel(b *testing.B) {
	// TODO(步驟 3)：16 個 goroutine 同時 Put，看 group commit 省下多少 fsync。
	//   1. db := openWithTemp(b, Options{Sync: SyncAlways})
	//   2. b.SetParallelism(16)
	//   3. b.RunParallel(func(pb *testing.PB) { for pb.Next() { ...Put 一筆... } })
	//      key 不能重複：用一個 sync.Mutex 保護的計數器 next 來產生編號
	//   4. 最後 b.ReportMetric(float64(db.syncCount())/float64(b.N), "syncs/op")
	//      這個數字越小，代表每次 fsync 載了越多筆
	b.Skip("TODO")
}
