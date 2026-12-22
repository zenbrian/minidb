package logkv

import (
	"fmt"
	"path/filepath"
	"testing"

	"minidb"
	"minidb/kvtest"
	"minidb/memkv"
)

// TestDifferential 讓 LogKV 和 MemKV 吃下同一串隨機操作：5 個 seed × 2 萬步 = 10 萬步。
// 只跑某一個 seed：go test ./logkv -run "TestDifferential/seed=3$" -v
// 跑快一點的版本：go test ./logkv -short
func TestDifferential(t *testing.T) {
	steps := 20_000
	if testing.Short() {
		steps = 1_000
	}
	for seed := int64(1); seed <= 5; seed++ {
		t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) {
			t.Parallel() // 每個 seed 用自己的資料檔，可以同時跑（docs/day07.md 2.4 節）
			path := filepath.Join(t.TempDir(), "data.log")
			open := func() minidb.KV {
				db, err := Open(path)
				if err != nil {
					t.Fatalf("Open: %v", err)
				}
				return db
			}
			kvtest.RunDifferential(t, kvtest.DiffConfig{
				Seed:  seed,
				Steps: steps,
				Model: func() minidb.KV { return memkv.New() },
				Open:  open,
				Reopen: func(db minidb.KV) minidb.KV {
					if err := db.Close(); err != nil {
						t.Fatalf("Close: %v", err)
					}
					return open()
				},
				Compact: func(db minidb.KV) error {
					return db.(*LogKV).Compact()
				},
			})
		})
	}
}
