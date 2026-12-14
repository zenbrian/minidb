package logkv

import (
	"os"

	"minidb"
)

// LogKV 是第 1 週的引擎：所有寫入都追加到一個檔案的尾端。
// 今天（Day 2）只做 Open、Put、Close；Get 是 Day 3，Delete 是 Day 4，Scan 是 Day 6。
type LogKV struct {
	f *os.File
}

// 先讓編譯器確認方法都齊了；尚未實作的方法暫時回傳 errTODO。
var _ minidb.KV = (*LogKV)(nil)

// Open 開啟（或建立）path 這個資料檔。
func Open(path string) (*LogKV, error) {
	// TODO(Day 2 步驟 4)：用 os.OpenFile 開檔（見教學 3.5 節）
	return nil, errTODO
}

// Put 把一筆 PUT 紀錄追加到檔尾。
func (db *LogKV) Put(key, value []byte) error {
	// TODO(Day 2 步驟 4)：Encode 後寫入 db.f
	return errTODO
}

// Close 關閉檔案。
func (db *LogKV) Close() error {
	// TODO(Day 2 步驟 4)
	return errTODO
}

// Get：Day 3 再做。
func (db *LogKV) Get(key []byte) ([]byte, error) { return nil, errTODO }

// Delete：Day 4 再做。
func (db *LogKV) Delete(key []byte) error { return errTODO }

// Scan：Day 6 再做。
func (db *LogKV) Scan(start, end []byte) (minidb.Iterator, error) { return nil, errTODO }
