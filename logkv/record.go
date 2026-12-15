package logkv

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
)

// 紀錄類型。
const (
	TypePut    byte = 1
	TypeDelete byte = 2 // 第 4 天才會用到
)

const (
	MaxKeySize   = 1 << 20  // 1 MB
	MaxValueSize = 64 << 20 // 64 MB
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
	// 1. 先組出 body：type(1) + keyLen(4) + valLen(4) + key + value

	body := make([]byte, 0, 9+len(r.Key)+len(r.Value))
	body = append(body, r.Type)
	body = binary.LittleEndian.AppendUint32(body, uint32(len(r.Key)))
	body = binary.LittleEndian.AppendUint32(body, uint32(len(r.Value)))
	body = append(body, r.Key...)
	body = append(body, r.Value...)
	// 2. 算 body 的 CRC32 校驗碼
	sum := crc32.ChecksumIEEE(body)

	// 3. 把 CRC（4 bytes）接在 body 最前面
	out := make([]byte, 0, 4+len(body))
	out = binary.LittleEndian.AppendUint32(out, sum)
	out = append(out, body...)
	return out
}

// Decode 從 rd 讀出下一筆紀錄。
//
//   - 沒有下一筆（一個位元組都沒讀到）：回傳 io.EOF
//   - 紀錄寫到一半就沒了：回傳 io.ErrUnexpectedEOF
//   - CRC 對不上：回傳 ErrCorrupt
func Decode(rd io.Reader) (Record, error) {
	// TODO(Day 2 步驟 3)：
	//   1. io.ReadFull 讀 headerSize 個位元組（見教學 3.4 節）
	hdr := make([]byte, headerSize)
	if _, err := io.ReadFull(rd, hdr); err != nil {
		return Record{}, err // 沒資料會是 io.EOF，讀一半會是 io.ErrUnexpectedEOF
	}
	//   2. 取出 crc、type、keyLen、valLen（提示 2）
	wantCRC := binary.LittleEndian.Uint32(hdr[0:4])
	typ := hdr[4]
	keyLen := binary.LittleEndian.Uint32(hdr[5:9])
	valLen := binary.LittleEndian.Uint32(hdr[9:13])
	if keyLen > MaxKeySize || valLen > MaxValueSize {
		return Record{}, ErrCorrupt
	}
	//   3. io.ReadFull 讀 keyLen+valLen 個位元組（注意提示 4）
	payload := make([]byte, keyLen+valLen)
	if _, err := io.ReadFull(rd, payload); err != nil {
		if errors.Is(err, io.EOF) {
			return Record{}, io.ErrUnexpectedEOF // header 都讀到了卻沒 payload，代表寫到一半斷掉！
		}
		return Record{}, err
	}
	//   4. 重算 CRC，不同就回傳 ErrCorrupt（提示 3）
	gotCRC := crc32.ChecksumIEEE(hdr[4:13])
	gotCRC = crc32.Update(gotCRC, crc32.IEEETable, payload)
	if gotCRC != wantCRC {
		return Record{}, ErrCorrupt
	}
	//   5. 切出 Key、Value
	return Record{
		Type:  typ,
		Key:   payload[:keyLen:keyLen],
		Value: payload[keyLen:],
	}, nil
}
