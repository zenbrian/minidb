package memkv

import (
	"bytes"
	"minidb"
	"slices"
)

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
	m.data[string(key)] = bytes.Clone(value)
	return nil
}

// Get 取回 key 對應的值；找不到回傳 minidb.ErrNotFound。
func (m *MemKV) Get(key []byte) ([]byte, error) {
	// TODO(Day 1 步驟 2)：
	//   1. 用 v, ok := m.data[...] 查詢
	//   2. 找不到回傳 nil, minidb.ErrNotFound
	//   3. 找到就回傳 v 的副本
	v, ok := m.data[string(key)]
	if !ok {
		return nil, minidb.ErrNotFound
	}
	return bytes.Clone(v), nil
}

// Delete 刪除一筆資料。刪除不存在的 key 不算錯誤，回傳 nil 即可。
func (m *MemKV) Delete(key []byte) error {
	// TODO(Day 1 步驟 2)：提示：Go 內建的 delete(map, key)
	delete(m.data, string(key))
	return nil
}

// Scan 依 key 由小到大，回傳 [start, end) 範圍內資料的迭代器。
// start 為 nil 代表從頭開始；end 為 nil 代表一路到最後。
func (m *MemKV) Scan(start, end []byte) (minidb.Iterator, error) {
	// TODO(Day 1 步驟 4)：
	//   1. 把 m.data 所有 key 放進 []string
	//   2. 用 slices.Sort 排序
	//   3. 只留下在 [start, end) 裡的 key（見提示 2）
	//   4. 把留下的 key 與 value 的副本放進 sliceIter，pos 從 -1 開始
	keys := make([]string, 0, len(m.data))
	for k := range m.data {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	var filtered []string

	for _, k := range keys {
		if start != nil && k < string(start) {
			continue // 比 start 小，跳過
		}
		if end != nil && k >= string(end) {
			break // 已經大於等於 end（半開區間不含 end），因為已排序直接結束
		}
		filtered = append(filtered, k)
	}

	it := &sliceIter{
		keys:   make([][]byte, 0, len(filtered)),
		values: make([][]byte, 0, len(filtered)),
		pos:    -1,
	}
	for _, k := range filtered {
		it.keys = append(it.keys, []byte(k))
		it.values = append(it.values, bytes.Clone(m.data[k]))
	}
	return it, nil
}

// Close 對記憶體版本來說不用做事。
func (m *MemKV) Close() error {
	return nil
}

// sliceIter 是一個走訪「事先準備好的陣列」的迭代器。
type sliceIter struct {
	keys   [][]byte
	values [][]byte
	pos    int
}

func (it *sliceIter) Next() bool {
	it.pos++
	return it.pos < len(it.keys)
}

func (it *sliceIter) Key() []byte {
	return it.keys[it.pos]
}

func (it *sliceIter) Value() []byte {
	return it.values[it.pos]
}

// Err：記憶體版本不會出錯，回傳 nil。
func (it *sliceIter) Err() error { return nil }

// Close：記憶體版本不用釋放資源。
func (it *sliceIter) Close() error { return nil }
