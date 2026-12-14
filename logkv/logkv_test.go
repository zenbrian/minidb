package logkv

import "testing"

func TestPutAppendsRecords(t *testing.T) {
	// TODO(Day 2 步驟 4)：
	//   1. path := filepath.Join(t.TempDir(), "data.log")
	//   2. Open(path)，Put 三筆：("a","1")、("b","2")、("a","3")  ← 注意 a 寫了兩次
	//   3. Close()
	//   4. data, _ := os.ReadFile(path)
	//   5. 用 bytes.NewReader(data) 連續 Decode，應該剛好解出這 3 筆（順序相同），
	//      然後是 io.EOF
	//   6. 再 Open 同一個檔案 Put 一筆、Close，檔案裡應該有 4 筆（確認是「追加」不是「覆蓋」）
	t.Skip("TODO")
}
