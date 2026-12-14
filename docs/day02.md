# Day 2：記錄格式與 PUT（新手版）

> 預估時間：3 小時。今天第一次把資料**真的寫進檔案**。
> 今天結束時：`go test ./logkv` 全部綠燈，而且你能用 `Format-Hex` 看懂自己寫出來的檔案。

---

## 0. 今天在做什麼？

Day 1 的 MemKV 資料放在記憶體，程式一結束就沒了。從今天開始做第 1 週的主角 **LogKV**：

```
Put("cat", "dog")  ──>  data.log 檔尾多一筆紀錄
Put("cat", "cow")  ──>  data.log 檔尾再多一筆（舊的那筆不動）
```

**只往檔尾加、永遠不改舊資料**，這叫 **append-only log（只追加日誌）**。聽起來很浪費（舊的值還留在檔案裡），但它有三個大優點：

1. **快**：硬碟和 SSD 最擅長「從頭到尾連續寫」（循序寫），最怕「東改一點、西改一點」（隨機寫）。
2. **簡單**：不用管「舊資料放哪裡、空間夠不夠」。
3. **當機很安全**：就算寫到一半斷電，壞掉的頂多是**最後一筆**，前面的資料都沒被動過。

這個想法在資料庫裡到處都是：PostgreSQL 的 WAL、Redis 的 AOF、Kafka，本質上都是 append-only log。第 18 天做 WAL 時，**會直接重用你今天寫的程式碼**。

今天只做兩件事：

1. **記錄格式**：決定「一筆資料」在檔案裡長什麼樣子，寫出 `Encode`（資料 → 位元組）和 `Decode`（位元組 → 資料）。
2. **Put**：把 Encode 出來的位元組加到檔尾。

`Get` 是明天的事。今天的 LogKV 只會寫、不會讀，這是正常的。

---

## 1. 為什麼不用 JSON 存就好？

你可能會想：每筆存成一行 JSON 不就好了？

```
{"key":"cat","value":"dog"}
```

問題是：

- **key 和 value 是任意位元組**，可能包含換行、`"`、甚至不是合法的 UTF-8（例如圖片）。用「換行」或「引號」當分隔都會出事。
- **讀的時候不知道一筆有多長**，只能一個字元一個字元往後找結尾。
- **看不出資料有沒有壞掉**：斷電時寫到一半的 `{"key":"ca` 很難和正常資料區分。

所以資料庫幾乎都用**二進位格式**，靠兩個技巧解決上面的問題：

- **長度前綴**：先寫「key 有幾個位元組」，再寫 key 本身。讀的時候先讀長度，就知道接下來要讀多少，內容是什麼都不怕。
- **校驗碼（checksum）**：每筆附一個從內容算出來的數字，讀的時候重算一次，對不上就代表資料壞了。

---

## 2. 今天的記錄格式

```
 0        4    5           9           13         13+K        13+K+V
 ┌────────┬────┬───────────┬───────────┬──────────┬───────────┐
 │ crc32  │type│  keyLen   │  valLen   │   key    │   value   │
 │ 4 bytes│ 1  │  4 bytes  │  4 bytes  │  K bytes │  V bytes  │
 └────────┴────┴───────────┴───────────┴──────────┴───────────┘
 └────── header：固定 13 bytes ──────────┘
```

| 欄位 | 大小 | 意思 |
|---|---|---|
| `crc32` | 4 | 從 `type` 開始到 `value` 結尾，這一段的 CRC32 校驗碼 |
| `type` | 1 | `1` = PUT，`2` = DELETE（第 4 天才用到） |
| `keyLen` | 4 | key 有幾個位元組 |
| `valLen` | 4 | value 有幾個位元組 |
| `key` | keyLen | key 本身 |
| `value` | valLen | value 本身 |

所有數字都用 **little-endian**（下一節解釋）。

### 實際例子：`Put("cat", "dog")`

這是真的算出來的 19 個位元組：

```
7a b2 7c 49  01  03 00 00 00  03 00 00 00  63 61 74  64 6f 67
└─ crc32 ─┘ type └ keyLen=3 ┘ └ valLen=3 ┘ └ "cat" ┘ └ "dog" ┘
```

- `63 61 74` 是 `c`、`a`、`t` 的 ASCII 碼（十六進位）。
- `03 00 00 00` 是數字 3 用 little-endian 寫成 4 個位元組。
- `7a b2 7c 49` 是後面 15 個位元組算出來的 CRC32。

今天的測試裡有一題就是檢查你的 Encode 有沒有產生**一模一樣**的這 19 個位元組。

---

## 3. 今天會用到的知識

### 3.1 位元組與十六進位

一個位元組（byte）是 0–255 的數字，習慣用兩位十六進位表示：`0x00`–`0xff`。
`'c'` 的 ASCII 碼是 99，十六進位是 `0x63`。在 Go 裡 `byte('c') == 0x63`。

### 3.2 一個 4 位元組的數字怎麼排？（endianness）

數字 `3` 放進 4 個位元組（uint32），十六進位是 `0x00000003`。有兩種排法：

| 排法 | 檔案裡的順序 | 誰在用 |
|---|---|---|
| **little-endian**（小端） | `03 00 00 00` | x86、ARM 的 CPU、大部分檔案格式 |
| big-endian（大端） | `00 00 00 03` | 網路協定 |

哪一種都可以，**重點是寫和讀要用同一種**。我們選 little-endian。Go 幫你處理好了：

```go
buf := make([]byte, 4)
binary.LittleEndian.PutUint32(buf, 3)      // buf = [03 00 00 00]
n := binary.LittleEndian.Uint32(buf)       // n = 3

// 也可以一邊寫一邊往後接（Go 1.19+），寫 Encode 很好用：
out := []byte{}
out = binary.LittleEndian.AppendUint32(out, 3)  // out = [03 00 00 00]
```

注意 `len(key)` 是 `int`，放進去前要轉型：`uint32(len(key))`。

### 3.3 CRC32：資料有沒有壞掉？

CRC32 是一個「把任意長度資料變成 4 位元組指紋」的函式。內容只要改**一個位元**，指紋幾乎一定會變。

```go
sum := crc32.ChecksumIEEE(data)   // 回傳 uint32
```

用法：寫入時算一次存起來；讀取時把內容重算一次，和存的比，不一樣就回傳 `ErrCorrupt`。

> CRC 只能**偵測**意外的損壞（斷電、磁碟壞軌），不能防止有人故意竄改，那是加密雜湊（SHA-256）的工作。資料庫只需要前者。PostgreSQL 的 WAL 每筆紀錄也有 CRC32。

### 3.4 `io.Reader` 與 `io.ReadFull`

`io.Reader` 是 Go 裡「可以讀出位元組的東西」，檔案、網路連線、記憶體裡的 `bytes.Reader` 都是。我們的 `Decode` 吃一個 `io.Reader`，所以測試時可以直接用記憶體，不需要真的開檔。

⚠️ 坑：`r.Read(buf)` **不保證一次讀滿** `buf`。要「讀滿 N 個位元組，讀不滿就算錯」，用：

```go
buf := make([]byte, 13)
_, err := io.ReadFull(r, buf)
```

`io.ReadFull` 的錯誤剛好就是我們需要的：

| 情況 | 回傳的錯誤 | 對我們的意義 |
|---|---|---|
| 一個位元組都沒讀到 | `io.EOF` | 檔案正常結束，沒有下一筆了 |
| 讀到一部分就沒了 | `io.ErrUnexpectedEOF` | 最後一筆寫到一半（例如當機） |
| 讀滿了 | `nil` | 正常 |

所以 Decode 讀 header 時遇到 `io.EOF` 就直接回傳 `io.EOF`；讀到一半沒了就回傳 `io.ErrUnexpectedEOF`。第 4 天的「重啟復原」就靠這個區分。

### 3.5 開檔與追加寫入

```go
f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
```

- `O_CREATE`：檔案不存在就建立。
- `O_WRONLY`：只寫（明天要讀時會改成 `O_RDWR`）。
- `O_APPEND`：**每次寫入都自動加到檔尾**，就是我們要的。
- `0o644`：檔案權限（Windows 基本上不看，照寫就好）。

寫入：`f.Write(b)`。記得檢查錯誤，而且 `Write` 回傳的 `n` 小於 `len(b)` 時一定會有錯誤，所以只檢查 `err` 就夠了。

> 注意：`Write` 回傳成功，資料其實只進了作業系統的記憶體快取，**還沒真的寫到磁碟**。斷電就可能不見。這是第 5 天（fsync）的主題，今天先不管。

### 3.6 測試用的暫存資料夾

```go
dir := t.TempDir()                          // 每個測試一個新的空資料夾，測完自動刪除
path := filepath.Join(dir, "data.log")
```

不要把測試檔案寫在專案資料夾裡，不然會互相干擾。

### 3.7 看二進位檔案：`Format-Hex`

Windows PowerShell 內建：

```powershell
Format-Hex data.log
```

會印出每個位元組的十六進位，右邊是對應的文字。這是今天最重要的除錯工具。

---

## 4. 步驟

| 檔案 | 狀態 |
|---|---|
| `logkv/record.go` | ✏️ 寫 `Encode`、`Decode` |
| `logkv/record_test.go` | ✏️ 第一題是完整範例，其他的填 TODO |
| `logkv/logkv.go` | ✏️ 寫 `Open`、`Put`、`Close`；Get 等方法先不用動 |
| `logkv/logkv_test.go` | ✏️ 寫一個測試 |

### 步驟 1（10 分鐘）：看紅燈

```powershell
go test ./logkv -v
```

### 步驟 2（45 分鐘）：Encode

在 `record.go` 寫 `Encode`。建議順序：

1. 先組出「body」：`type`、`keyLen`、`valLen`、`key`、`value`
2. 算 `crc32.ChecksumIEEE(body)`
3. 最終結果 = 4 位元組 CRC + body

跑 `go test ./logkv -run TestEncodeKnownBytes -v`，和第 2 節的 19 個位元組比對。

### 步驟 3（60 分鐘）：Decode

1. `io.ReadFull` 讀 13 位元組的 header（注意 3.4 節的錯誤處理）
2. 從 header 取出 crc、type、keyLen、valLen
3. 再 `io.ReadFull` 讀 `keyLen + valLen` 個位元組
4. 重算 CRC，和 header 裡的比，不同就回傳 `ErrCorrupt`
5. 切出 key 和 value

然後把 `record_test.go` 的 TODO 測試一個一個寫完。

### 步驟 4（40 分鐘）：Open、Put、Close

寫 `logkv.go` 的這三個方法，再寫 `logkv_test.go` 的測試：Put 3 筆 → Close → 用 `os.ReadFile` 讀整個檔案 → 用 `Decode` 一筆一筆解出來比對。

### 步驟 5（25 分鐘）：親眼看檔案

在 `cmd/minidb/main.go`（或一個暫時的測試）裡開一個 LogKV，Put 幾筆，然後：

```powershell
Format-Hex data.log
```

試著不看程式，指出每一筆紀錄從哪裡開始、key 在哪、value 在哪。看完記得刪掉 `data.log`（`.gitignore` 已經設定不會被 commit）。

### 收尾

- `go vet ./...`、`go test ./...` 全綠
- `NOTES.md` 寫 Day 2
- commit

---

## 5. 卡住時看的提示

<details>
<summary>提示 1：Encode 的骨架</summary>

```go
body := make([]byte, 0, 9+len(r.Key)+len(r.Value))
body = append(body, r.Type)
body = binary.LittleEndian.AppendUint32(body, uint32(len(r.Key)))
// ... valLen、key、value
```

最後：

```go
out := binary.LittleEndian.AppendUint32(nil, crc32.ChecksumIEEE(body))
return append(out, body...)
```

</details>

<details>
<summary>提示 2：header 各欄位的位置</summary>

```go
crc    := binary.LittleEndian.Uint32(hdr[0:4])
typ    := hdr[4]
keyLen := binary.LittleEndian.Uint32(hdr[5:9])
valLen := binary.LittleEndian.Uint32(hdr[9:13])
```

</details>

<details>
<summary>提示 3：CRC 要算哪一段？</summary>

和 Encode 一樣：從 `type` 開始到 value 結尾，也就是 `hdr[4:13]` 再接上 key+value。
可以用 `crc32.Update` 分兩段算，或乾脆把兩段 append 成一個 slice 再算。

</details>

<details>
<summary>提示 4：讀 header 讀到一半，回傳什麼？</summary>

`io.ReadFull` 已經幫你分好了：一個都沒讀到是 `io.EOF`，讀到一部分是 `io.ErrUnexpectedEOF`。
讀 **body**（key+value）時呢？header 都讀到了，body 卻一個位元組都沒有，這算「正常結束」嗎？
不算，這一筆明明開始了卻沒寫完。所以讀 body 時若拿到 `io.EOF`，要轉成 `io.ErrUnexpectedEOF`。

</details>

<details>
<summary>提示 5：如果 keyLen 被損壞成 40 億怎麼辦？</summary>

Decode 會 `make([]byte, 40億)`，直接把記憶體吃光。這叫「信任了不該信任的長度」。
簡單的防護：定義 `MaxKeySize`、`MaxValueSize`，超過就回傳 `ErrCorrupt`。這是選做，但很值得做，真正的資料庫都會檢查。

</details>

---

## 6. 自我檢查

1. 為什麼 append-only 在當機時比「原地修改」安全？
2. 長度前綴解決了 JSON 的哪個問題？
3. little-endian 的 `0x00000102` 在檔案裡長什麼樣？
4. Decode 回傳 `io.EOF` 和 `io.ErrUnexpectedEOF` 分別代表什麼？第 4 天會怎麼用？
5. `f.Write` 回傳成功，資料就一定在磁碟上了嗎？
6. 同一個 key Put 兩次，檔案裡有幾筆？Get 的時候該用哪一筆？（明天的主題）
