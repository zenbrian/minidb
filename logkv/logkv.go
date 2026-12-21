package logkv

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"time"

	"minidb"
)

// LogKV 是第 1 週的引擎：所有寫入都追加到一個檔案的尾端。
// Day 2 做了 Open、Put、Close；Day 3 加上 Get；Day 4 加上 Delete 與重啟復原；
// Day 5 加上鎖與 fsync；Day 6 加上 Scan 與 Compact。
type LogKV struct {
	// mu 保護 f、size、index、closed。Get、Scan、getByScan 用讀鎖；寫入與 Compact 用寫鎖。
	mu     sync.RWMutex
	path   string // 資料檔的路徑，Compact 要用它找到暫存檔和 rename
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
	// 0. 刪掉上次 compaction 做到一半當機留下的暫存檔（檔案不存在不算錯誤）
	if err := os.Remove(path + ".compact"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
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
		path:   path,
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

// readValue 讀出 e 指到的那筆紀錄，確認 key 相同後回傳 value。
// 呼叫的人要拿著 mu（讀鎖或寫鎖都可以），不然 Compact 可能正在換檔（docs/day06.md 2.2 節）。
func (db *LogKV) readValue(key []byte, e entry) ([]byte, error) {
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

// Get 用索引直接跳到紀錄所在位置讀取。找不到回傳 minidb.ErrNotFound。
func (db *LogKV) Get(key []byte) ([]byte, error) {
	db.mu.RLock()
	defer db.mu.RUnlock()
	e, ok := db.index[string(key)]
	if !ok {
		return nil, minidb.ErrNotFound
	}
	return db.readValue(key, e)
}

// getByScan 從檔案開頭掃到結尾，回傳 key 最後一次出現的值（最後一筆算數）。
// 慢，但一定對：拿來檢查 Get，第 4 天重開時重建索引也會用到同樣的迴圈。
func (db *LogKV) getByScan(key []byte) ([]byte, error) {
	db.mu.RLock()
	defer db.mu.RUnlock()
	size := db.size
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

// Scan 回傳 [start, end) 範圍內的 key，依序排列。start 或 end 是 nil 代表那一邊沒有邊界。
// 雜湊索引沒有順序，只能把所有 key 拿出來過濾、排序（docs/day06.md 0 節，問題 2）。
func (db *LogKV) Scan(start, end []byte) (minidb.Iterator, error) {
	db.mu.RLock()
	defer db.mu.RUnlock()
	var matched []string
	for k := range db.index {
		if start != nil && k < string(start) {
			continue
		}
		if end != nil && k >= string(end) {
			continue
		}
		matched = append(matched, k)
	}
	slices.Sort(matched)
	keys := make([][]byte, len(matched))
	values := make([][]byte, len(matched))
	for i, k := range matched {
		kb := []byte(k)
		v, err := db.readValue(kb, db.index[k])
		if err != nil {
			return nil, err
		}
		keys[i] = kb
		values[i] = v
	}
	return &sliceIter{keys: keys, values: values, pos: -1}, nil
}

// sliceIter 是一個走過切片的迭代器，和 Day 1 MemKV 的一樣。
// Scan 時就把 key 和 value 全部讀出來，所以之後就算有人 Put 或 Compact，迭代器看到的也不會變。
type sliceIter struct {
	keys, values [][]byte
	pos          int // 從 -1 開始，第一次 Next 之後變成 0
}

func (it *sliceIter) Next() bool    { it.pos++; return it.pos < len(it.keys) }
func (it *sliceIter) Key() []byte   { return it.keys[it.pos] }
func (it *sliceIter) Value() []byte { return it.values[it.pos] }
func (it *sliceIter) Err() error    { return nil }
func (it *sliceIter) Close() error  { return nil }

// compactHook 給測試用來模擬「Compact 做到某一步時當機」。正常使用時是 nil。
var compactHook func(step string) error

// crashPoint 在 Compact 的關鍵步驟之間呼叫。測試設定了 compactHook 時，
// 它可能回傳錯誤，Compact 就要立刻 return 這個錯誤（像當機一樣，後面的事都不做）。
func (db *LogKV) crashPoint(step string) error {
	if compactHook != nil {
		return compactHook(step)
	}
	return nil
}

// syncDir 對目錄做 fsync，確定 rename 這件事也寫進磁碟了。
// Windows 不能 fsync 目錄（會回 Access is denied），NTFS 自己會保護 rename，所以跳過。
func syncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// Compact 把還有效的紀錄搬到新檔，再原子替換掉舊檔（docs/day06.md 1.1、1.2 節）。
// 搬的時候會擋住所有讀寫。
func (db *LogKV) Compact() error {
	// 1. 先拿 syncMu、再拿 mu（都用 defer 放掉）
	db.syncMu.Lock()
	defer db.syncMu.Unlock()
	db.mu.Lock()
	defer db.mu.Unlock()
	//   2. 開暫存檔 db.path + ".compact"（os.O_CREATE|os.O_TRUNC|os.O_WRONLY），defer tmp.Close()
	tmpPath := db.path + ".compact"
	tmp, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer tmp.Close()
	//   3. 照著 db.index 把每筆紀錄原封不動搬過去，同時建 newIndex、算新的 off（提示 2）
	keys := make([]string, 0, len(db.index))
	for k := range db.index {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	w := bufio.NewWriter(tmp)
	newIndex := make(map[string]entry, len(db.index))
	var off int64
	for _, k := range keys {
		e := db.index[k]
		buf := make([]byte, e.size)
		if _, err := db.f.ReadAt(buf, e.off); err != nil {
			return err
		}
		if _, err := w.Write(buf); err != nil {
			return err
		}
		newIndex[k] = entry{off: off, size: e.size}
		off += int64(e.size)
	}
	if err := w.Flush(); err != nil {
		return err
	}
	//   4. db.crashPoint("written")，有錯就 return
	if err := db.crashPoint("written"); err != nil {
		return err
	}
	//   5. tmp.Sync()、tmp.Close()
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	//   6. db.crashPoint("synced")
	if err := db.crashPoint("synced"); err != nil {
		return err
	}
	//   7. db.f.Close() → os.Rename(暫存檔, db.path) → syncDir(filepath.Dir(db.path))
	//      （Windows 上一定要先關舊檔才能 rename，見 1.3 節）
	if err := db.f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, db.path); err != nil {
		return err
	}
	if err := syncDir(filepath.Dir(db.path)); err != nil {
		return err
	}
	//   8. db.crashPoint("renamed")
	if err := db.crashPoint("renamed"); err != nil {
		return err
	}
	//   9. 用 os.O_RDWR|os.O_APPEND 重新開 db.path，換掉 db.f、db.index、db.size、db.synced
	f, err := os.OpenFile(db.path, os.O_RDWR|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	db.f = f
	db.index = newIndex
	db.size = off
	db.synced = off
	return nil
}
