// Package minidb 定義所有儲存引擎共用的 KV 介面。
package minidb

import "errors"

// ErrNotFound 表示 key 不存在（或已被刪除）。
var ErrNotFound = errors.New("minidb: key not found")

// KV 是每個引擎（MemKV、LogKV、B+ Tree…）都要實作的介面。
// 同一套 kvtest 測試會跑過所有實作。
type KV interface {
	Put(key, value []byte) error
	Get(key []byte) ([]byte, error) // 找不到回傳 ErrNotFound
	Delete(key []byte) error
	// Scan 依 key 由小到大走訪 [start, end)；end 為 nil 代表一路到最後。
	Scan(start, end []byte) (Iterator, error)
	Close() error
}

// Iterator 依序走訪 Scan 的結果。用法：
//
//	for it.Next() { use(it.Key(), it.Value()) }
//	if err := it.Err(); err != nil { ... }
//	it.Close()
type Iterator interface {
	Next() bool
	Key() []byte
	Value() []byte
	Err() error
	Close() error
}
