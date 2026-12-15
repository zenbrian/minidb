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
	cases := []struct {
		name string
		rec  Record
	}{
		{"normal", Record{Type: TypePut, Key: []byte("cat"), Value: []byte("dog")}},
		{"empty_key", Record{Type: TypePut, Key: []byte{}, Value: []byte("val")}},
		{"empty_value", Record{Type: TypePut, Key: []byte("k"), Value: []byte{}}},
		{"delete_type", Record{Type: TypeDelete, Key: []byte("k"), Value: []byte{}}},
		{"large_value", Record{Type: TypePut, Key: []byte("big"), Value: bytes.Repeat([]byte("a"), 1<<20)}}, // 1MB
		{"weird_bytes", Record{Type: TypePut, Key: []byte("a\nb\x00c"), Value: []byte{0x00, 0xff, '\r', '\n'}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := Encode(tc.rec)
			got, err := Decode(bytes.NewReader(raw))
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			if got.Type != tc.rec.Type || !bytes.Equal(got.Key, tc.rec.Key) || !bytes.Equal(got.Value, tc.rec.Value) {
				t.Fatalf("Decode = %+v，預期 %+v", got, tc.rec)
			}
		})
	}
}

func TestDecodeSequence(t *testing.T) {
	// TODO：把 3 筆紀錄的 Encode 結果接在一起（像檔案裡那樣），
	recs := []Record{
		{Type: TypePut, Key: []byte("cat"), Value: []byte("dog")},
		{Type: TypePut, Key: []byte{}, Value: []byte("val")},
		{Type: TypePut, Key: []byte("k"), Value: []byte{}},
	}
	// 把 3 筆的 Encode 結果全部接在一起
	var buf []byte
	for _, r := range recs {
		buf = append(buf, Encode(r)...)
	}
	// 連續呼叫 Decode 3 次都成功、內容正確，
	rd := bytes.NewReader(buf)
	for i, want := range recs {
		got, err := Decode(rd)
		if err != nil {
			t.Fatalf("第 %d 筆 Decode: %v", i, err)
		}
		if got.Type != want.Type || !bytes.Equal(got.Key, want.Key) || !bytes.Equal(got.Value, want.Value) {
			t.Fatalf("第 %d 筆 Decode = %+v，預期 %+v", i, got, want)
		}
	}
	// 第 4 次要回傳 io.EOF（用 errors.Is 判斷）。
	if _, err := Decode(rd); !errors.Is(err, io.EOF) {
		t.Fatalf("第 4 次 Decode err = %v，預期 io.EOF", err)
	}
}

func TestDecodeCorrupt(t *testing.T) {
	// TODO：Encode 一筆紀錄，把「最後一個位元組」改掉一個 bit（b[len(b)-1] ^= 0x01），
	orig := Encode(Record{Type: TypePut, Key: []byte("cat"), Value: []byte("dog")})
	// Decode 要回傳 ErrCorrupt。
	b1 := bytes.Clone(orig)
	b1[len(b1)-1] ^= 0x01
	if _, err := Decode(bytes.NewReader(b1)); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("改壞 value 後 err = %v，預期 ErrCorrupt", err)
	}
	// 加分：改 header 裡的 type 欄位（b[4]），也應該被抓到。
	b2 := bytes.Clone(orig)
	b2[4] ^= 0x01
	if _, err := Decode(bytes.NewReader(b2)); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("改壞 type 後 err = %v，預期 ErrCorrupt", err)
	}
}

func TestDecodeTruncated(t *testing.T) {
	b := Encode(Record{Type: TypePut, Key: []byte("cat"), Value: []byte("dog")})

	// 長度 1 ~ len(b)-1：每種「寫到一半」的情況都要回 io.ErrUnexpectedEOF
	for n := 1; n < len(b); n++ {
		if _, err := Decode(bytes.NewReader(b[:n])); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("截斷到 %d/%d bytes 時 err = %v，預期 io.ErrUnexpectedEOF", n, len(b), err)
		}
	}

	// 空輸入（0 bytes）：代表正常結束，要回 io.EOF
	if _, err := Decode(bytes.NewReader(b[:0])); !errors.Is(err, io.EOF) {
		t.Fatalf("空輸入時 err = %v，預期 io.EOF", err)
	}
}

// 保留這些 import 讓你寫 TODO 時可以直接用；寫完之後就不需要。
var _ = errors.Is
var _ = io.EOF
