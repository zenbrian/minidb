package kvtest

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"minidb"
)

// DiffConfig 是隨機差分測試的設定（docs/day07.md）。
type DiffConfig struct {
	Seed  int64 // 亂數種子：一樣的 seed，產生一模一樣的操作序列
	Steps int   // 要跑幾步

	Model func() minidb.KV // 參考答案，例如 memkv.New（kvtest 不能自己 import memkv，見 2.3 節）
	Open  func() minidb.KV // 受測的引擎，要回傳全新、空的資料庫

	// 下面兩個是 nil 的話，就跳過那種操作（不是每個引擎都支援）。
	Reopen  func(db minidb.KV) minidb.KV // 關掉 db 再開一次，回傳新的資料庫
	Compact func(db minidb.KV) error
}

// RunDifferential 對 Model 和受測引擎做同一串隨機操作，每一步結果都要一樣。
func RunDifferential(t *testing.T, cfg DiffConfig) {
	t.Helper()
	rng := rand.New(rand.NewSource(cfg.Seed))
	model := cfg.Model()
	defer model.Close()
	db := cfg.Open()
	defer func() { db.Close() }() // 包成 func：reopen 之後要關的是「最新的」db（提示 3）

	// 每一步都記下來，失敗時印出最後 20 步，才知道是怎麼走到這裡的（1.4 節）
	var history []string
	fail := func(step int, format string, args ...any) {
		t.Helper()
		from := max(0, len(history)-20)
		t.Fatalf("seed=%d 第 %d 步：%s\n最後 %d 個操作：\n%s",
			cfg.Seed, step, fmt.Sprintf(format, args...), len(history)-from, strings.Join(history[from:], "\n"))
	}

	for step := 0; step < cfg.Steps; step++ {
		r := rng.Intn(1000) // 用 1000 而不是 100，才能設出 0.5% 這種機率
		switch {
		case r < 350: // ✅ 範例：put（35%）
			k, v := randKey(rng), randValue(rng)
			history = append(history, fmt.Sprintf("%6d  put %q = %q", step, k, v))
			if err := model.Put([]byte(k), []byte(v)); err != nil {
				fail(step, "model.Put: %v", err)
			}
			if err := db.Put([]byte(k), []byte(v)); err != nil {
				fail(step, "Put(%q): %v", k, err)
			}

		case r < 600: // get（25%）
			// TODO(步驟 1)：k := randKey(rng)，記錄 "get %q"，兩邊都 Get，比對（提示 1）
			//   需要 import "bytes" 和 "errors"

		case r < 750: // delete（15%）
			// TODO(步驟 1)：記錄 "delete %q"，兩邊都 Delete，db 那邊不能回錯誤（提示 2）

		case r < 990: // scan（24%）
			// TODO(步驟 1)：start, end := randBound(rng), randBound(rng)
			//   記錄 "scan %s %s"（用 showBound 顯示，才分得出 nil 和空字串）
			//   兩邊都用 scanAll 跑完，用 equalPairs 比對

		case r < 995: // reopen（0.5%）
			// TODO(步驟 2)：cfg.Reopen 是 nil 就 continue；否則記錄 "reopen"，db = cfg.Reopen(db)

		default: // compact（0.5%）
			// TODO(步驟 2)：cfg.Compact 是 nil 就 continue；否則記錄 "compact"，呼叫它，有錯就 fail
		}
	}

	// TODO(步驟 2)：全部跑完，最後用 scanAll(…, nil, nil) 把兩邊的全部內容比一次
}

// randKey 從 k00..k19 裡挑一個，偶爾是空字串。key 故意很少，覆寫和刪除才會常常碰到（1.3 節）。
func randKey(rng *rand.Rand) string {
	if rng.Intn(50) == 0 {
		return ""
	}
	return fmt.Sprintf("k%02d", rng.Intn(20))
}

// randValue 產生 1 到 16 個小寫字母，十次有一次是空字串。
func randValue(rng *rand.Rand) string {
	if rng.Intn(10) == 0 {
		return ""
	}
	b := make([]byte, rng.Intn(16)+1)
	for i := range b {
		b[i] = byte('a' + rng.Intn(26))
	}
	return string(b)
}

// randBound 產生 Scan 的邊界：nil（沒有邊界）、空字串，或 k00..k21（k20、k21 比所有 key 都大）。
func randBound(rng *rand.Rand) []byte {
	switch rng.Intn(5) {
	case 0:
		return nil
	case 1:
		return []byte{}
	default:
		return []byte(fmt.Sprintf("k%02d", rng.Intn(22)))
	}
}

// showBound 把邊界印成看得懂的樣子：nil 印成 nil，其他加上引號。
func showBound(b []byte) string {
	if b == nil {
		return "nil"
	}
	return fmt.Sprintf("%q", b)
}

type kvPair struct{ k, v string }

// scanAll 跑完一次 Scan，回傳所有 key/value。
func scanAll(db minidb.KV, start, end []byte) ([]kvPair, error) {
	it, err := db.Scan(start, end)
	if err != nil {
		return nil, err
	}
	defer it.Close()
	var out []kvPair
	for it.Next() {
		out = append(out, kvPair{string(it.Key()), string(it.Value())})
	}
	return out, it.Err()
}

// equalPairs 比對兩次 Scan 的結果是否完全一樣（順序也要一樣）。
func equalPairs(a, b []kvPair) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
