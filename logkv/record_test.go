package logkv

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

// ✅ 範例：完整寫好的第一個測試。
// 對照 docs/day02.md 第 2 節的 19 個位元組。
func TestEncodeKnownBytes(t *testing.T) {
	got := Encode(Record{Type: TypePut, Key: []byte("cat"), Value: []byte("dog")})
	want := []byte{
		0x7a, 0xb2, 0x7c, 0x49, // crc32
		0x01,                   // type = PUT
		0x03, 0x00, 0x00, 0x00, // keyLen = 3
		0x03, 0x00, 0x00, 0x00, // valLen = 3
		'c', 'a', 't',
		'd', 'o', 'g',
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("Encode =\n % x\n預期\n % x", got, want)
	}
}

func TestRoundTrip(t *testing.T) {
	// TODO：Encode 一筆紀錄，用 bytes.NewReader 包起來交給 Decode，
	// 解出來的 Type、Key、Value 要和原本一樣。
	// 多測幾種：一般的、空 key、空 value、value 很長（例如 1MB）、
	// key 裡有換行或 0x00 這種「怪」位元組。
	// 提示：用表格驅動測試（像 Day 1 的 scan_order_and_range）。
	t.Skip("TODO")
}

func TestDecodeSequence(t *testing.T) {
	// TODO：把 3 筆紀錄的 Encode 結果接在一起（像檔案裡那樣），
	// 連續呼叫 Decode 3 次都成功、內容正確，
	// 第 4 次要回傳 io.EOF（用 errors.Is 判斷）。
	t.Skip("TODO")
}

func TestDecodeCorrupt(t *testing.T) {
	// TODO：Encode 一筆紀錄，把「最後一個位元組」改掉一個 bit（b[len(b)-1] ^= 0x01），
	// Decode 要回傳 ErrCorrupt。
	// 加分：改 header 裡的 type 欄位（b[4]），也應該被抓到。
	t.Skip("TODO")
}

func TestDecodeTruncated(t *testing.T) {
	// TODO：Encode 一筆紀錄 b，對每一個長度 n（1 到 len(b)-1）
	// 只把 b[:n] 交給 Decode，都要回傳 io.ErrUnexpectedEOF。
	// 這模擬「寫到一半就當機」，第 4 天的復原會用到。
	// 再測：空的輸入（b[:0]）要回傳 io.EOF。
	t.Skip("TODO")
}

// 保留這些 import 讓你寫 TODO 時可以直接用；寫完之後就不需要。
var _ = errors.Is
var _ = io.EOF
