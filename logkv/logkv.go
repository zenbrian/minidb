package logkv

import (
	"errors"
	"os"

	"minidb"
)

// LogKV 是第 1 週的引擎：所有寫入都追加到一個檔案的尾端。
// Day 2 做了 Open、Put、Close；Day 3 加上 Get；Delete 是 Day 4，Scan 是 Day 6。
type LogKV struct {
	f *os.File
	// TODO(Day 3 步驟 1)：size int64，目前檔案大小（也就是下一筆紀錄的 offset）
	// TODO(Day 3 步驟 3)：index map[string]entry，key → 紀錄在檔案的位置
}

// TODO(Day 3 步驟 3)：定義 entry，記錄一筆紀錄的 off（int64）與 size（int），見 docs/day03.md 1.2 節

// 先讓編譯器確認方法都齊了；尚未實作的方法暫時回傳 errTODO。
var _ minidb.KV = (*LogKV)(nil)

var ErrTooLarge = errors.New("logkv: key or value too large")

// Open 開啟（或建立）path 這個資料檔。
func Open(path string) (*LogKV, error) {
	// TODO(Day 3 步驟 1)：今天要讀檔，O_WRONLY 要改成 O_RDWR（見 docs/day03.md 2.1 節）；
	//   並用 f.Stat().Size() 設定 size。步驟 3 再把 index make 出來。
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	return &LogKV{f: f}, nil
}

// Put 把一筆 PUT 紀錄追加到檔尾。
func (db *LogKV) Put(key, value []byte) error {
	if len(key) > MaxKeySize || len(value) > MaxValueSize {
		return ErrTooLarge
	}
	b := Encode(Record{Type: TypePut, Key: key, Value: value})
	// TODO(Day 3 步驟 3)：寫入成功之後，記錄 index[key] = entry{off: size, ...}，再更新 size（提示 2）
	_, err := db.f.Write(b)
	return err
}

// Close 關閉檔案。
func (db *LogKV) Close() error {
	return db.f.Close()
}

// Get 用索引直接跳到紀錄所在位置讀取。找不到回傳 minidb.ErrNotFound。
func (db *LogKV) Get(key []byte) ([]byte, error) {
	// TODO(Day 3 步驟 3)：查 index → ReadAt（2.2 節）→ Decode → 確認 key 相同（提示 3）→ 回傳 Value
	return nil, errTODO
}

// getByScan 從檔案開頭掃到結尾，回傳 key 最後一次出現的值（最後一筆算數）。
// 慢，但一定對：拿來檢查 Get，第 4 天重開時重建索引也會用到同樣的迴圈。
func (db *LogKV) getByScan(key []byte) ([]byte, error) {
	// TODO(Day 3 步驟 2)：io.NewSectionReader(db.f, 0, db.size) 從頭 Decode 到 io.EOF（2.3 節、提示 1）
	//   步驟 5 再用 bufio.NewReader 包起來，比較 benchmark
	return nil, errTODO
}

// Delete：Day 4 再做。
func (db *LogKV) Delete(key []byte) error { return errTODO }

// Scan：Day 6 再做。
func (db *LogKV) Scan(start, end []byte) (minidb.Iterator, error) { return nil, errTODO }
