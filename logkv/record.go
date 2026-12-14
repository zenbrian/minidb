package logkv

import (
	"errors"
	"io"
)

// 紀錄類型。
const (
	TypePut    byte = 1
	TypeDelete byte = 2 // 第 4 天才會用到
)

// headerSize 是固定長度的 header：crc32(4) + type(1) + keyLen(4) + valLen(4)。
const headerSize = 13

// ErrCorrupt 代表紀錄的 CRC 對不上（資料損壞）。
var ErrCorrupt = errors.New("logkv: corrupt record")

// errTODO 是暫時的錯誤，填完 TODO 後就用不到了，可以刪掉。
var errTODO = errors.New("TODO: 還沒實作")

// Record 是檔案裡的一筆紀錄。
type Record struct {
	Type  byte
	Key   []byte
	Value []byte
}

// Encode 把一筆紀錄轉成位元組，格式見 docs/day02.md 第 2 節：
//
//	crc32(4) · type(1) · keyLen(4) · valLen(4) · key · value
//
// 數字一律用 little-endian；crc32 涵蓋 type 到 value 結尾。
func Encode(r Record) []byte {
	// TODO(Day 2 步驟 2)：
	//   1. 組出 body：type、keyLen、valLen、key、value
	//   2. crc32.ChecksumIEEE(body)
	//   3. 回傳 CRC（4 位元組）+ body
	return nil
}

// Decode 從 rd 讀出下一筆紀錄。
//
//   - 沒有下一筆（一個位元組都沒讀到）：回傳 io.EOF
//   - 紀錄寫到一半就沒了：回傳 io.ErrUnexpectedEOF
//   - CRC 對不上：回傳 ErrCorrupt
func Decode(rd io.Reader) (Record, error) {
	// TODO(Day 2 步驟 3)：
	//   1. io.ReadFull 讀 headerSize 個位元組（見教學 3.4 節）
	//   2. 取出 crc、type、keyLen、valLen（提示 2）
	//   3. io.ReadFull 讀 keyLen+valLen 個位元組（注意提示 4）
	//   4. 重算 CRC，不同就回傳 ErrCorrupt（提示 3）
	//   5. 切出 Key、Value
	return Record{}, errTODO
}
