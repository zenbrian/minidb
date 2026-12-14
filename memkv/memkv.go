package memkv

import (
	"errors"

	"minidb"
)

// errTODO 是暫時的錯誤，填完 TODO 後這個變數就用不到了，可以刪掉。
var errTODO = errors.New("TODO: 還沒實作")

// MemKV 把所有資料放在記憶體的 map 裡。
// map 的 key 用 string，因為 []byte 不能當 map 的 key（見 docs/day01.md 1.2 節）。
type MemKV struct {
	data map[string][]byte
}

// 讓編譯器檢查 *MemKV 有沒有實作 minidb.KV（見 1.4 節）。
var _ minidb.KV = (*MemKV)(nil)

// New 建立一個空的 MemKV。
func New() *MemKV {
	return &MemKV{data: make(map[string][]byte)}
}

// Put 存入一筆資料；key 已存在就覆蓋。
func (m *MemKV) Put(key, value []byte) error {
	// TODO(Day 1 步驟 2)：把 value 的「副本」存進 m.data（見 1.3 節，用 bytes.Clone）
	return errTODO
}

// Get 取回 key 對應的值；找不到回傳 minidb.ErrNotFound。
func (m *MemKV) Get(key []byte) ([]byte, error) {
	// TODO(Day 1 步驟 2)：
	//   1. 用 v, ok := m.data[...] 查詢
	//   2. 找不到回傳 nil, minidb.ErrNotFound
	//   3. 找到就回傳 v 的副本
	return nil, errTODO
}

// Delete 刪除一筆資料。刪除不存在的 key 不算錯誤，回傳 nil 即可。
func (m *MemKV) Delete(key []byte) error {
	// TODO(Day 1 步驟 2)：提示：Go 內建的 delete(map, key)
	return errTODO
}

// Scan 依 key 由小到大，回傳 [start, end) 範圍內資料的迭代器。
// start 為 nil 代表從頭開始；end 為 nil 代表一路到最後。
func (m *MemKV) Scan(start, end []byte) (minidb.Iterator, error) {
	// TODO(Day 1 步驟 4)：
	//   1. 把 m.data 所有 key 放進 []string
	//   2. 用 slices.Sort 排序
	//   3. 只留下在 [start, end) 裡的 key（見提示 2）
	//   4. 把留下的 key 與 value 的副本放進 sliceIter，pos 從 -1 開始
	return nil, errTODO
}

// Close 對記憶體版本來說不用做事。
func (m *MemKV) Close() error {
	return nil
}

// sliceIter 是一個走訪「事先準備好的陣列」的迭代器。
type sliceIter struct {
	// TODO(Day 1 步驟 4)：需要哪些欄位？見 docs/day01.md 提示 3
}

func (it *sliceIter) Next() bool {
	// TODO：位置往後移一格，回傳是否還有資料
	return false
}

func (it *sliceIter) Key() []byte {
	// TODO
	return nil
}

func (it *sliceIter) Value() []byte {
	// TODO
	return nil
}

// Err：記憶體版本不會出錯，回傳 nil。
func (it *sliceIter) Err() error { return nil }

// Close：記憶體版本不用釋放資源。
func (it *sliceIter) Close() error { return nil }
