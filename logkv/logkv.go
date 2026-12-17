package logkv

import (
	"bytes"
	"errors"
	"io"
	"os"

	"bufio"
	"minidb"
)

// LogKV 是第 1 週的引擎：所有寫入都追加到一個檔案的尾端。
// Day 2 做了 Open、Put、Close；Day 3 加上 Get；Delete 是 Day 4，Scan 是 Day 6。
type LogKV struct {
	f *os.File
	// TODO(Day 3 步驟 1)：size int64，目前檔案大小（也就是下一筆紀錄的 offset）
	size int64
	// TODO(Day 3 步驟 3)：index map[string]entry，key → 紀錄在檔案的位置
	index map[string]entry
}
type entry struct {
	off  int64 // 紀錄從檔案的第幾個位元組開始
	size int   // 整筆紀錄（含 header）有幾個位元組
}

// TODO(Day 3 步驟 3)：定義 entry，記錄一筆紀錄的 off（int64）與 size（int），見 docs/day03.md 1.2 節

// 先讓編譯器確認方法都齊了；尚未實作的方法暫時回傳 errTODO。
var _ minidb.KV = (*LogKV)(nil)

var ErrTooLarge = errors.New("logkv: key or value too large")

// Open 開啟（或建立）path 這個資料檔。
//
// TODO(Day 4 步驟 3)：重開時要重建索引、截掉殘缺的尾巴（docs/day04.md 2.1 節）
//  1. load(path)：唯讀開檔，從頭 Decode，建出 index 並算出有效長度 valid（提示 3、4）
//  2. 檔案比 valid 長 → os.Truncate(path, valid)
//  3. 再用 O_APPEND 開檔，size = valid
//  ⚠️ Windows 上 O_APPEND 開的檔案不能 f.Truncate，所以截斷要在第 3 步之前。
func Open(path string) (*LogKV, error) {
	// TODO(Day 3 步驟 1)：今天要讀檔，O_WRONLY 要改成 O_RDWR（見 docs/day03.md 2.1 節）；
	//   並用 f.Stat().Size() 設定 size。步驟 3 再把 index make 出來。
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	return &LogKV{
		f:     f,
		size:  info.Size(),
		index: make(map[string]entry),
	}, nil
}

// Put 把一筆 PUT 紀錄追加到檔尾。
func (db *LogKV) Put(key, value []byte) error {
	if len(key) > MaxKeySize || len(value) > MaxValueSize {
		return ErrTooLarge
	}
	b := Encode(Record{Type: TypePut, Key: key, Value: value})
	// TODO(Day 3 步驟 3)：寫入成功之後，記錄 index[key] = entry{off: size, ...}，再更新 size（提示 2）
	if _, err := db.f.Write(b); err != nil {
		return err
	}
	db.index[string(key)] = entry{off: db.size, size: len(b)}
	db.size += int64(len(b))
	return nil
}

// Close 關閉檔案。
func (db *LogKV) Close() error {
	return db.f.Close()
}

// Get 用索引直接跳到紀錄所在位置讀取。找不到回傳 minidb.ErrNotFound。
func (db *LogKV) Get(key []byte) ([]byte, error) {
	// TODO(Day 3 步驟 3)：查 index → ReadAt（2.2 節）→ Decode → 確認 key 相同（提示 3）→ 回傳 Value
	e, ok := db.index[string(key)]
	if !ok {
		return nil, minidb.ErrNotFound
	}
	buf := make([]byte, e.size)
	if _, err := db.f.ReadAt(buf, e.off); err != nil {
		return nil, err
	}
	rec, err := Decode(bytes.NewReader(buf))
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(rec.Key, key) {
		return nil, ErrCorrupt
	}
	return rec.Value, nil
}

// getByScan 從檔案開頭掃到結尾，回傳 key 最後一次出現的值（最後一筆算數）。
// 慢，但一定對：拿來檢查 Get，第 4 天重開時重建索引也會用到同樣的迴圈。
func (db *LogKV) getByScan(key []byte) ([]byte, error) {
	// 步驟 5 再用 bufio.NewReader 包起來，比較 benchmark
	r := bufio.NewReader(io.NewSectionReader(db.f, 0, db.size))
	var val []byte
	found := false
	for {
		rec, err := Decode(r)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		// TODO(Day 4 步驟 2)：最後一筆是墓碑的話，要算「沒找到」（提示 2）
		if bytes.Equal(rec.Key, key) {
			val = rec.Value
			found = true
		}
	}
	if !found {
		return nil, minidb.ErrNotFound
	}
	return val, nil
}

// Delete 寫一筆墓碑（TypeDelete）。刪除不存在的 key 回傳 nil，而且什麼都不寫。
func (db *LogKV) Delete(key []byte) error {
	// TODO(Day 4 步驟 1)：不在索引裡就 return nil → 寫墓碑 → 成功後從索引刪除並更新 size
	return errTODO
}

// Scan：Day 6 再做。
func (db *LogKV) Scan(start, end []byte) (minidb.Iterator, error) { return nil, errTODO }
