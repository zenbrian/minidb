package logkv

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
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
	db := openWithTemp(t, Options{Sync: SyncAlways})
	for i := 0; i < 10; i++ {
		k := []byte(fmt.Sprintf("k%d", i))
		if err := db.Put(k, []byte("v")); err != nil {
			t.Fatalf("Put: %v", err)
		}
	}
	if got := db.syncCount(); got != 10 {
		t.Fatalf("Put 10 筆後 syncCount = %d，預期 10", got)
	}
	if err := db.Delete([]byte("k0")); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if got := db.syncCount(); got != 11 {
		t.Fatalf("再 Delete 1 筆後 syncCount = %d，預期 11", got)
	}
}

func TestSyncNever(t *testing.T) {
	db := openWithTemp(t, Options{Sync: SyncNever})
	for i := 0; i < 10; i++ {
		k := []byte(fmt.Sprintf("k%d", i))
		if err := db.Put(k, []byte("v")); err != nil {
			t.Fatalf("Put: %v", err)
		}
	}
	if got := db.syncCount(); got != 0 {
		t.Fatalf("SyncNever 時 syncCount = %d，預期 0", got)
	}
}

// TestGroupCommit 直接測 syncTo 的「搭車」邏輯，不靠 goroutine 的時機，所以每次結果都一樣。
func TestGroupCommit(t *testing.T) {
	// 用 SyncNever 開檔，Put 不會自己 fsync，由測試自己呼叫 syncTo
	db := openWithTemp(t, Options{Sync: SyncNever})
	var ends []int64
	for _, k := range []string{"a", "b", "c"} {
		if err := db.Put([]byte(k), []byte("v")); err != nil {
			t.Fatalf("Put: %v", err)
		}
		ends = append(ends, db.size) // 這一筆寫到哪裡
	}

	// 最後一筆要 fsync：一次 fsync 會把前面兩筆一起帶上
	if err := db.syncTo(ends[2]); err != nil {
		t.Fatalf("syncTo: %v", err)
	}
	if got := db.syncCount(); got != 1 {
		t.Fatalf("syncTo(最後一筆) 之後 syncCount = %d，預期 1", got)
	}

	// 前兩筆已經搭上車了，不應該再 fsync
	for _, end := range ends[:2] {
		if err := db.syncTo(end); err != nil {
			t.Fatalf("syncTo: %v", err)
		}
	}
	if got := db.syncCount(); got != 1 {
		t.Fatalf("前兩筆已經被涵蓋，syncCount = %d，預期還是 1", got)
	}

	// 又寫了新的一筆，它還沒在磁碟上，要再 fsync 一次
	if err := db.Put([]byte("d"), []byte("v")); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if err := db.syncTo(db.size); err != nil {
		t.Fatalf("syncTo: %v", err)
	}
	if got := db.syncCount(); got != 2 {
		t.Fatalf("新寫入之後 syncCount = %d，預期 2", got)
	}
}

// TestGroupCommitConcurrent 讓 16 個人同時寫，只印出省了多少 fsync，不拿來判斷成敗：
// 能共乘幾次要看 goroutine 的時機，在 Windows 上差很多（見 docs/day05.md 提示 5）。
// 它真正檢查的是：同時寫的時候，每一筆都還讀得到。
func TestGroupCommitConcurrent(t *testing.T) {
	db := openWithTemp(t, Options{Sync: SyncAlways})
	const G, N = 16, 50
	var wg sync.WaitGroup
	for g := 0; g < G; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < N; i++ {
				k := []byte(fmt.Sprintf("g%d-k%d", g, i))
				if err := db.Put(k, []byte("val")); err != nil {
					t.Errorf("Put: %v", err)
					return
				}
			}
		}()
	}
	wg.Wait()

	total := G * N
	syncs := db.syncCount()
	t.Logf("總寫入 %d 次，實際 fsync %d 次（平均每次載 %.2f 筆）", total, syncs, float64(total)/float64(syncs))
	for g := 0; g < G; g++ {
		for i := 0; i < N; i++ {
			k := fmt.Sprintf("g%d-k%d", g, i)
			if got, err := db.Get([]byte(k)); err != nil || string(got) != "val" {
				t.Fatalf("Get(%s) = %q, %v", k, got, err)
			}
		}
	}
}

func TestSyncInterval(t *testing.T) {
	db := openWithTemp(t, Options{Sync: SyncInterval, Interval: 5 * time.Millisecond})
	if err := db.Put([]byte("a"), []byte("1")); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if got := db.syncCount(); got != 0 {
		t.Fatalf("Put 後立刻 syncCount = %d，預期 0（交給背景 fsync）", got)
	}

	deadline := time.Now().Add(time.Second)
	for db.syncCount() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("1 秒內背景都沒有 fsync")
		}
		time.Sleep(time.Millisecond)
	}

	if err := db.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	n := db.syncCount()
	time.Sleep(30 * time.Millisecond)
	if got := db.syncCount(); got != n {
		t.Fatalf("Close 後 syncCount 從 %d 變成 %d，背景 goroutine 沒有停下來", n, got)
	}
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
	db := openWithTemp(b, Options{Sync: SyncAlways})
	v := []byte("some-value-of-moderate-length")
	var mu sync.Mutex
	next := 0
	b.SetParallelism(16)
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			mu.Lock()
			id := next
			next++
			mu.Unlock()
			if err := db.Put([]byte(fmt.Sprintf("key%08d", id)), v); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.ReportMetric(float64(db.syncCount())/float64(b.N), "syncs/op")
}

// TestCloseSyncs 檢查 Close 會把還沒 fsync 的資料最後再 fsync 一次。
// Interval 設成一小時，背景 goroutine 在測試期間絕對不會觸發，所以結果不靠時機。
func TestCloseSyncs(t *testing.T) {
	for _, mode := range []SyncMode{SyncInterval, SyncNever} {
		db := openWithTemp(t, Options{Sync: mode, Interval: time.Hour})
		if err := db.Put([]byte("a"), []byte("1")); err != nil {
			t.Fatalf("Put: %v", err)
		}
		if err := db.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		want := 1 // SyncInterval：最後一段資料要在 Close 時 fsync
		if mode == SyncNever {
			want = 0 // SyncNever：使用者選了不 fsync，Close 也不做
		}
		if got := db.syncCount(); got != want {
			t.Fatalf("mode %d：Close 之後 syncCount = %d，預期 %d", mode, got, want)
		}
	}
}
