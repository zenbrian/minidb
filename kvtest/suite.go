package kvtest

import (
	"bytes"
	"errors"
	"testing"

	"minidb"
)

// RunSuite 對任何 KV 實作跑同一套測試。
// open 每次呼叫都要回傳一個「全新、空的」資料庫。
func RunSuite(t *testing.T, open func() minidb.KV) {
	// ✅ 範例：完整寫好的第一個測試，照著這個格式寫其他的。
	t.Run("put_then_get", func(t *testing.T) {
		db := open()
		defer db.Close()

		mustPut(t, db, "apple", "red")
		mustGet(t, db, "apple", "red")
	})

	t.Run("get_missing_returns_ErrNotFound", func(t *testing.T) {
		// TODO：對空資料庫 Get 一個不存在的 key，
		// 檢查 errors.Is(err, minidb.ErrNotFound) 為 true
		t.Skip("TODO")
	})

	t.Run("overwrite", func(t *testing.T) {
		// TODO：同一個 key Put 兩次，Get 應該拿到第二次的值
		t.Skip("TODO")
	})

	t.Run("delete", func(t *testing.T) {
		// TODO：Put → Delete → Get 應該回 ErrNotFound；
		// 再 Delete 一個不存在的 key 不應該回錯誤
		t.Skip("TODO")
	})

	t.Run("caller_cannot_modify_stored_value", func(t *testing.T) {
		// TODO：見 docs/day01.md 1.3 節
		//   1. buf := []byte("hello")，Put("k", buf)
		//   2. 改掉 buf[0] = 'J'
		//   3. Get("k") 仍然要是 "hello"
		//   4. 再把 Get 回來的值改掉，重新 Get 仍然要是 "hello"
		t.Skip("TODO")
	})

	t.Run("empty_value", func(t *testing.T) {
		// TODO：Put("k", []byte{}) 後，Get 應該成功（err == nil）且長度為 0，
		// 「值是空的」和「key 不存在」是兩回事
		t.Skip("TODO")
	})

	t.Run("scan_order_and_range", func(t *testing.T) {
		// TODO(步驟 4)：Put a、b、c、d、e（故意亂序放入，例如 d、a、e、c、b）
		// 用 collect 檢查：
		//   Scan("b", "d")  → [b c]
		//   Scan("b", nil)  → [b c d e]
		//   Scan(nil, "c")  → [a b]
		//   Scan(nil, nil)  → [a b c d e]
		//   Scan("c", "c")  → []
		//   Scan("x", nil)  → []
		t.Skip("TODO")
	})

	t.Run("scan_skips_deleted", func(t *testing.T) {
		// TODO(步驟 4)：Put a、b、c，Delete b，Scan(nil, nil) 應該是 [a c]
		t.Skip("TODO")
	})
}

// ---- 輔助函式（已寫好，直接用） ----

func mustPut(t *testing.T, db minidb.KV, k, v string) {
	t.Helper()
	if err := db.Put([]byte(k), []byte(v)); err != nil {
		t.Fatalf("Put(%q): %v", k, err)
	}
}

func mustGet(t *testing.T, db minidb.KV, k, want string) {
	t.Helper()
	got, err := db.Get([]byte(k))
	if err != nil {
		t.Fatalf("Get(%q): %v", k, err)
	}
	if !bytes.Equal(got, []byte(want)) {
		t.Fatalf("Get(%q) = %q，預期 %q", k, got, want)
	}
}

// collect 跑完 Scan，回傳所有 key（依序）。start 或 end 傳 "" 代表 nil。
func collect(t *testing.T, db minidb.KV, start, end string) []string {
	t.Helper()
	it, err := db.Scan(toBytes(start), toBytes(end))
	if err != nil {
		t.Fatalf("Scan(%q, %q): %v", start, end, err)
	}
	defer it.Close()
	keys := []string{}
	for it.Next() {
		keys = append(keys, string(it.Key()))
	}
	if err := it.Err(); err != nil {
		t.Fatalf("Scan(%q, %q) iterator: %v", start, end, err)
	}
	return keys
}

func toBytes(s string) []byte {
	if s == "" {
		return nil
	}
	return []byte(s)
}

// 先保留這兩個 import，讓你寫 TODO 時可以直接用；寫完之後就不需要這兩行。
var _ = errors.Is
var _ = collect
