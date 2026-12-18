package logkv

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"sync"
	"time"

	"minidb"
)

// LogKV 是第 1 週的引擎：所有寫入都追加到一個檔案的尾端。
// Day 2 做了 Open、Put、Close；Day 3 加上 Get；Day 4 加上 Delete 與重啟復原；
// Day 5 加上鎖與 fsync；Scan 是 Day 6。
type LogKV struct {
	// mu 保護 f 的寫入、size、index、closed。拿的時間要很短（不要拿著它做 fsync）。
	mu     sync.Mutex
	f      *os.File
	size   int64            // 目前檔案大小（也就是下一筆紀錄的 offset）
	index  map[string]entry // key → 紀錄在檔案的位置
	closed bool             // Close 呼叫過了嗎？（Close 要能安全地呼叫兩次）

	opts Options

	// syncMu 保護 synced、syncs，同時保證「同一時間只有一個人在 fsync」。
	// 兩把鎖都要拿的時候，一律先拿 syncMu 再拿 mu（順序固定才不會死結）。
	syncMu sync.Mutex
	synced int64 // 檔案中 [0, synced) 這段已經確定在磁碟上了
	syncs  int   // 一共做了幾次 fsync（測試用來檢查 group commit）

	// 給 SyncInterval 的背景 goroutine 用
	stop chan struct{}  // Close 時 close(stop)，通知背景 goroutine 結束
	wg   sync.WaitGroup // 等背景 goroutine 真的結束
}

// SyncMode 決定什麼時候呼叫 fsync（f.Sync），見 docs/day05.md 1.1 節。
type SyncMode int

const (
	SyncNever    SyncMode = iota // 從不 fsync，交給作業系統（最快，斷電可能掉資料）
	SyncAlways                   // 每次 Put/Delete 回傳前都確定資料在磁碟上（最安全）
	SyncInterval                 // 背景每隔 Options.Interval fsync 一次
)

// Options 是開檔時的設定。零值就是 SyncNever，所以 Open(path) 的行為和以前一樣。
type Options struct {
	Sync     SyncMode
	Interval time.Duration // 只有 SyncInterval 會用到
}

type entry struct {
	off  int64 // 紀錄從檔案的第幾個位元組開始
	size int   // 整筆紀錄（含 header）有幾個位元組
}

// 先讓編譯器確認方法都齊了；尚未實作的方法暫時回傳 errTODO。
var _ minidb.KV = (*LogKV)(nil)

var ErrTooLarge = errors.New("logkv: key or value too large")

// Open 用預設設定（SyncNever）開檔。
func Open(path string) (*LogKV, error) { return OpenWith(path, Options{}) }

// OpenWith 開啟（或建立）path 這個資料檔，重開時重建索引並截掉殘缺尾巴。
func OpenWith(path string, opts Options) (*LogKV, error) {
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
	db := &LogKV{
		f:      f,
		size:   valid,
		index:  index,
		opts:   opts,
		synced: valid, // 開檔時已經在檔案裡的資料，先當作已經在磁碟上（見 docs/day05.md 提示 3）
		stop:   make(chan struct{}),
	}
	if opts.Sync == SyncInterval {
		db.wg.Add(1)
		go db.background()
	}
	return db, nil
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
	db.mu.Lock()
	if _, err := db.f.Write(b); err != nil {
		db.mu.Unlock()
		return err
	}
	db.index[string(key)] = entry{off: db.size, size: len(b)}
	db.size += int64(len(b))
	end := db.size
	db.mu.Unlock()
	if db.opts.Sync == SyncAlways {
		return db.syncTo(end)
	}
	return nil
}

// Close 關閉檔案。可安全地重複呼叫多次。
func (db *LogKV) Close() error {
	db.mu.Lock()
	if db.closed {
		db.mu.Unlock()
		return nil
	}
	db.closed = true
	end := db.size
	db.mu.Unlock()

	close(db.stop)
	db.wg.Wait()

	var syncErr error
	if db.opts.Sync != SyncNever {
		syncErr = db.syncTo(end)
	}
	closeErr := db.f.Close()
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

// syncCount 回傳目前做過幾次 fsync（給測試用）。
func (db *LogKV) syncCount() int {
	db.syncMu.Lock()
	defer db.syncMu.Unlock()
	return db.syncs
}

// syncTo 確保檔案 [0, end) 這段已經在磁碟上。這就是 group commit（docs/day05.md 1.3 節）：
// 如果別人的 fsync 已經涵蓋到 end，就不用再 fsync 一次。
func (db *LogKV) syncTo(end int64) error {
	db.syncMu.Lock()
	defer db.syncMu.Unlock()
	if db.synced >= end {
		return nil // 搭到別人的車了，直接回傳！
	}
	db.mu.Lock()
	target := db.size // 一定要在 fsync「之前」讀！
	db.mu.Unlock()
	if err := db.f.Sync(); err != nil {
		return err
	}
	db.syncs++
	db.synced = target
	return nil
}

// background 是 SyncInterval 的背景 goroutine：每隔 opts.Interval fsync 一次，收到 stop 就結束。
func (db *LogKV) background() {
	defer db.wg.Done()
	ticker := time.NewTicker(db.opts.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-db.stop:
			return
		case <-ticker.C:
			db.mu.Lock()
			end := db.size
			db.mu.Unlock()
			_ = db.syncTo(end)
		}
	}
}

// Get 用索引直接跳到紀錄所在位置讀取。找不到回傳 minidb.ErrNotFound。
func (db *LogKV) Get(key []byte) ([]byte, error) {
	db.mu.Lock()
	e, ok := db.index[string(key)]
	db.mu.Unlock()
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
	db.mu.Lock()
	size := db.size
	db.mu.Unlock()
	r := bufio.NewReader(io.NewSectionReader(db.f, 0, size))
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
	b := Encode(Record{Type: TypeDelete, Key: key})
	db.mu.Lock()
	if _, ok := db.index[string(key)]; !ok {
		db.mu.Unlock()
		return nil
	}
	if _, err := db.f.Write(b); err != nil {
		db.mu.Unlock()
		return err
	}
	delete(db.index, string(key))
	db.size += int64(len(b))
	end := db.size
	db.mu.Unlock()
	if db.opts.Sync == SyncAlways {
		return db.syncTo(end)
	}
	return nil
}

// Scan：Day 6 再做。
func (db *LogKV) Scan(start, end []byte) (minidb.Iterator, error) { return nil, errTODO }
