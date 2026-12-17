package logkv

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"

	"minidb"
)

// LogKV 是第 1 週的引擎：所有寫入都追加到一個檔案的尾端。
// Day 2 做了 Open、Put、Close；Day 3 加上 Get；Day 4 加上 Delete 與重啟復原；Scan 是 Day 6。
type LogKV struct {
	f     *os.File
	size  int64            // 目前檔案大小（也就是下一筆紀錄的 offset）
	index map[string]entry // key → 紀錄在檔案的位置
}

type entry struct {
	off  int64 // 紀錄從檔案的第幾個位元組開始
	size int   // 整筆紀錄（含 header）有幾個位元組
}

// 先讓編譯器確認方法都齊了；尚未實作的方法暫時回傳 errTODO。
var _ minidb.KV = (*LogKV)(nil)

var ErrTooLarge = errors.New("logkv: key or value too large")

// Open 開啟（或建立）path 這個資料檔，重開時重建索引並截掉殘缺尾巴。
func Open(path string) (*LogKV, error) {
	// 1. 唯讀掃描檔案，建出 index 並算出有效長度 valid
	index, valid, err := load(path)
	if err != nil {
		return nil, err
	}
	// 2. 如果檔案存在且比 valid 長，代表尾端有寫一半的殘缺資料 → 截斷
	if info, err := os.Stat(path); err == nil && info.Size() > valid {
		if err := os.Truncate(path, valid); err != nil {
			return nil, err
		}
	}
	// 3. 截斷完才用 O_APPEND 開檔（避開 Windows 上 O_APPEND 不能 Truncate 的坑）
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	return &LogKV{
		f:     f,
		size:  valid,
		index: index,
	}, nil
}

// load 唯讀掃描整個檔案，重建記憶體索引，並回傳最後一筆完整紀錄的結尾位置。
func load(path string) (map[string]entry, int64, error) {
	index := make(map[string]entry)
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return index, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()

	r := bufio.NewReader(f)
	var off int64
	for {
		rec, err := Decode(r)
		if errors.Is(err, io.EOF) {
			break
		}
		if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, ErrCorrupt) {
			break
		}
		if err != nil {
			return nil, 0, err
		}
		n := headerSize + len(rec.Key) + len(rec.Value)
		switch rec.Type {
		case TypePut:
			index[string(rec.Key)] = entry{off: off, size: n}
		case TypeDelete:
			delete(index, string(rec.Key))
		}
		off += int64(n)
	}
	return index, off, nil
}

// Put 把一筆 PUT 紀錄追加到檔尾。
func (db *LogKV) Put(key, value []byte) error {
	if len(key) > MaxKeySize || len(value) > MaxValueSize {
		return ErrTooLarge
	}
	b := Encode(Record{Type: TypePut, Key: key, Value: value})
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
		if bytes.Equal(rec.Key, key) {
			val = rec.Value
			found = rec.Type == TypePut
		}
	}
	if !found {
		return nil, minidb.ErrNotFound
	}
	return val, nil
}

// Delete 寫一筆墓碑（TypeDelete）。刪除不存在的 key 回傳 nil，而且什麼都不寫。
func (db *LogKV) Delete(key []byte) error {
	if _, ok := db.index[string(key)]; !ok {
		return nil
	}
	b := Encode(Record{Type: TypeDelete, Key: key})
	if _, err := db.f.Write(b); err != nil {
		return err
	}
	delete(db.index, string(key))

	db.size += int64(len(b))

	return nil
}

// Scan：Day 6 再做。
func (db *LogKV) Scan(start, end []byte) (minidb.Iterator, error) { return nil, errTODO }
