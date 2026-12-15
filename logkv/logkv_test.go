package logkv

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestPutAppendsRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.log")

	// 1~3. Open → Put 3 筆（a 故意寫兩次）→ Close
	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	want := []Record{
		{Type: TypePut, Key: []byte("a"), Value: []byte("1")},
		{Type: TypePut, Key: []byte("b"), Value: []byte("2")},
		{Type: TypePut, Key: []byte("a"), Value: []byte("3")},
	}
	for _, r := range want {
		if err := db.Put(r.Key, r.Value); err != nil {
			t.Fatalf("Put(%q): %v", r.Key, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// 4~5. 讀檔並確認剛好解出這 3 筆，接著 io.EOF
	checkFileRecords(t, path, want)

	// 6. 再 Open 同一個檔案 Put 第 4 筆，確認是「追加」不是「覆蓋」
	db, err = Open(path)
	if err != nil {
		t.Fatalf("Re-Open: %v", err)
	}
	extra := Record{Type: TypePut, Key: []byte("c"), Value: []byte("4")}
	if err := db.Put(extra.Key, extra.Value); err != nil {
		t.Fatalf("Put(c): %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	checkFileRecords(t, path, append(want, extra))
}

func checkFileRecords(t *testing.T, path string, want []Record) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	rd := bytes.NewReader(data)
	for i, w := range want {
		got, err := Decode(rd)
		if err != nil {
			t.Fatalf("第 %d 筆 Decode: %v", i, err)
		}
		if got.Type != w.Type || !bytes.Equal(got.Key, w.Key) || !bytes.Equal(got.Value, w.Value) {
			t.Fatalf("第 %d 筆 = %+v，預期 %+v", i, got, w)
		}
	}
	if _, err := Decode(rd); !errors.Is(err, io.EOF) {
		t.Fatalf("預期結尾為 io.EOF，卻拿到 %v", err)
	}
}
