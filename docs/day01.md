# Day 1：參考模型 MemKV 與共用測試（新手版）

> 預估時間：3 小時。不用一次看完，照「步驟」一段一段做。
> 今天結束時：`go test ./...` 全部綠燈，而且你知道自己為什麼這樣寫。

---

## 0. 今天到底在做什麼？（先看懂這段）

我們要做的資料庫，對外只提供 5 個動作：

| 動作 | 意思 | 生活比喻 |
|---|---|---|
| `Put(key, value)` | 存一筆資料；key 已存在就覆蓋 | 在置物櫃 key 號放東西 |
| `Get(key)` | 拿回資料；沒有就回 `ErrNotFound` | 打開 key 號置物櫃 |
| `Delete(key)` | 刪掉一筆 | 清空那一格 |
| `Scan(start, end)` | 依 key 排序，列出範圍內所有資料 | 從 A 號掃到 F 號 |
| `Close()` | 收工 | 鎖門 |

這種「只有 key 和 value」的資料庫叫 **KV 儲存（Key-Value store）**。Redis 就是一種 KV 儲存；PostgreSQL 的最底層其實也長得很像 KV（「第幾頁第幾筆」→「那一列的內容」）。

**為什麼第一天先寫一個「放在記憶體、斷電就沒」的版本？**

因為之後的引擎（寫檔案的、B+ Tree 的）都很複雜，很容易寫錯。我們需要一個「一定對」的版本當**標準答案**：

```
同一串操作 ──┬──> MemKV（簡單，一定對）──> 結果 A
             └──> 你之後寫的複雜引擎 ────> 結果 B
                                          A 必須等於 B
```

所以今天其實做兩件事：

1. **MemKV**：用 Go 的 `map` 寫的超簡單 KV。
2. **共用測試 `kvtest.RunSuite`**：一套測試，之後每個引擎都拿來跑。

---

## 1. 今天會用到的 Go 知識

如果下面某一項你不熟，先花 10 分鐘看 [A Tour of Go](https://go.dev/tour/)（有中文版）對應的章節。

### 1.1 `[]byte` 和 `string`

- `[]byte` 是「一串位元組」，可以修改。資料庫最底層處理的都是位元組，所以介面用 `[]byte`。
- `string` 也是一串位元組，但**不能修改**。
- 互轉：`string(b)`、`[]byte(s)`。轉換會**複製一份**資料。

### 1.2 `map` 的 key 不能是 `[]byte`

```go
m := map[[]byte][]byte{}   // ❌ 編譯錯誤：slice 不能當 map 的 key
m := map[string][]byte{}   // ✅ 把 key 轉成 string 再存
m[string(key)] = value
```

### 1.3 ⚠️ 新手最常踩的坑：slice 是「共用」的

slice 其實是「指向一塊記憶體的窗口」。看這段：

```go
buf := []byte("hello")
db.Put([]byte("k"), buf)   // 如果 Put 只是 m["k"] = buf ...
buf[0] = 'J'               // 呼叫者之後改了自己的 buf
v, _ := db.Get([]byte("k"))
fmt.Println(string(v))     // 印出 "Jello"！資料庫裡的值被別人改掉了
```

真正的資料庫不會發生這種事（資料寫到磁碟上了）。所以 MemKV 要**存一份自己的副本**：

```go
m.data[string(key)] = bytes.Clone(value)
```

Get 回傳時也要回傳副本，否則呼叫者改了回傳值，也會改到資料庫內部。**今天的測試會專門抓這個 bug。**

### 1.4 介面（interface）是「隱式實作」的

`kv.go` 裡定義了 `minidb.KV` 介面。Go 不需要寫 `implements`，只要你的型別有那 5 個方法，它就自動算是 `KV`。

`memkv.go` 裡有這一行：

```go
var _ minidb.KV = (*MemKV)(nil)
```

意思是「請編譯器檢查 `*MemKV` 有沒有實作 `minidb.KV`」，少一個方法就編譯失敗。這是 Go 的慣用技巧。

### 1.5 錯誤處理

Go 沒有 exception，函式回傳 `error`，`nil` 代表成功：

```go
v, err := db.Get(k)
if errors.Is(err, minidb.ErrNotFound) {
    // 找不到
} else if err != nil {
    // 其他錯誤
}
```

### 1.6 比較與排序 `[]byte`

- `bytes.Compare(a, b)`：a<b 回 -1、相等回 0、a>b 回 1。依「字典順序」逐位元組比較，所以 `"apple" < "b" < "banana"`。
- 排序一串 string：`slices.Sort(keys)`（Go 1.21+ 的 `slices` 套件）。

### 1.7 半開區間 `[start, end)`

`Scan(start, end)` 包含 start、**不包含** end：

```
key 有：a  b  c  d  e
Scan("b", "d")  → b, c          （d 不算）
Scan("b", nil)  → b, c, d, e    （end 為 nil = 一路到最後）
Scan(nil, "c")  → a, b          （start 為 nil = 從頭開始）
Scan("c", "c")  → 空的
```

為什麼用半開區間？因為「切成連續的好幾段」時不會重疊也不會漏：`[a,c)` + `[c,e)` 剛好等於 `[a,e)`。資料庫的分頁查詢、PG 的範圍掃描都是這樣想的。

### 1.8 迭代器（Iterator）

Scan 不直接回傳一個大陣列，而是回傳一個「一次給你一筆」的迭代器。原因：之後的引擎資料在磁碟上，可能有幾百萬筆，不能一次全部載入記憶體。

用法固定是這樣：

```go
it, err := db.Scan(start, end)
if err != nil { ... }
defer it.Close()
for it.Next() {            // 先呼叫 Next，回傳 true 才代表有資料
    fmt.Println(string(it.Key()), string(it.Value()))
}
if err := it.Err(); err != nil { ... }
```

注意：**第一次呼叫 `Next()` 之前，`Key()` 沒有意義**。這叫「先移動再讀取」的風格，和 Go 標準庫的 `bufio.Scanner`、`sql.Rows` 一樣。

### 1.9 Go 的測試

- 測試檔名稱以 `_test.go` 結尾，函式名稱 `TestXxx(t *testing.T)`。
- `t.Run("名字", func(t *testing.T){...})` 建立子測試，報錯時會顯示是哪一個。
- `t.Fatalf(...)`：報錯並停止這個測試；`t.Errorf(...)`：報錯但繼續。
- `t.Helper()`：放在輔助函式第一行，報錯時會指向「呼叫它的那一行」，比較好除錯。
- 跑測試：`go test ./...`；只跑某個：`go test ./memkv -run TestSuite/overwrite -v`。

---

## 2. 步驟

專案裡已經幫你放好了**有 TODO 的檔案**，你的工作是把 TODO 填完：

| 檔案 | 狀態 |
|---|---|
| `kv.go` | ✅ 已完成，讀懂就好 |
| `memkv/memkv.go` | ✏️ 填 TODO |
| `memkv/memkv_test.go` | ✅ 已完成（只有 3 行，呼叫共用測試） |
| `kvtest/suite.go` | ✏️ 第一個測試是完整範例，其他的填 TODO |

### 步驟 1（15 分鐘）：先看到紅燈

```powershell
go test ./... 
```

你會看到 `memkv` 的測試失敗。**這是正常的**，這種「先寫測試、看它失敗、再寫程式讓它通過」的做法叫 TDD。之後每完成一個 TODO，就會多一個綠燈。

### 步驟 2（30 分鐘）：Put、Get、Delete

打開 `memkv/memkv.go`，完成 `Put`、`Get`、`Delete`。記得 1.3 節的副本問題。

跑：`go test ./memkv -run TestSuite/put_then_get -v`，應該變綠燈。

### 步驟 3（45 分鐘）：寫其他測試

打開 `kvtest/suite.go`，參考第一個範例測試，把每個 `t.Skip("TODO")` 換成真的測試。每寫完一個就跑一次，**先確定它能抓到 bug**：故意把 MemKV 改錯（例如 Put 不複製），測試應該要變紅；改回來再變綠。測試沒辦法變紅，就代表它沒在測東西。

### 步驟 4（60 分鐘）：Scan 與迭代器

完成 `Scan` 和 `sliceIter`。做法建議：

1. 把 map 裡所有 key 拿出來放進一個 `[]string`
2. 排序
3. 只留下在 `[start, end)` 範圍內的
4. 把這些 key 和**當下的 value 副本**存進 `sliceIter`
5. `Next()` 每次把位置往後移一格

然後寫 Scan 的測試（suite.go 裡有列出要測的情況）。

### 步驟 5（15 分鐘）：收尾

- `go vet ./...` 沒有警告
- `go test ./...` 全綠
- 在 `NOTES.md` 寫三句話
- `git add . && git commit -m "Day 1: MemKV 與共用測試"`

---

## 3. 卡住時看的提示（先自己想 10 分鐘再打開）

<details>
<summary>提示 1：Get 找不到時要怎麼判斷？</summary>

map 取值可以多拿一個布林值：

```go
v, ok := m.data[string(key)]
if !ok {
    return nil, minidb.ErrNotFound
}
```

</details>

<details>
<summary>提示 2：怎麼判斷一個 key 在 [start, end) 裡？</summary>

兩個條件都要成立：

- `start == nil` 或 `key >= start`（`bytes.Compare(key, start) >= 0`）
- `end == nil` 或 `key < end`（`bytes.Compare(key, end) < 0`）

因為 key 在 map 裡是 string，也可以直接用 string 比較：`k >= string(start)`，結果和 `bytes.Compare` 一樣。

</details>

<details>
<summary>提示 3：sliceIter 需要哪些欄位？</summary>

```go
type sliceIter struct {
    keys   [][]byte
    values [][]byte
    pos    int // 從 -1 開始，第一次 Next() 後變成 0
}
```

`Next()`：`pos++`，回傳 `pos < len(keys)`。
`Key()`：回傳 `keys[pos]`。

</details>

<details>
<summary>提示 4：測試裡怎麼比較兩個 []byte？</summary>

不能用 `==`（slice 不能直接比較）。用 `bytes.Equal(a, b)`，或轉成 string 再比：`string(a) == string(b)`。`suite.go` 裡已經有寫好的 `mustGet` 輔助函式可以用。

</details>

<details>
<summary>提示 5：為什麼 Scan 要在呼叫當下就複製 value？</summary>

想像：`it := Scan(...)` 之後，有人又 `Put` 改了某個值，你的迭代器應該看到舊值還是新值？
今天我們先選最簡單的答案：**看到呼叫 Scan 那一刻的資料**（像拍一張快照）。
這其實就是第 27 天 MVCC「快照讀取」的雛形，記住這個感覺。

</details>

---

## 4. 自我檢查（答得出來就過關）

1. 為什麼 MemKV 要存 value 的副本？不存會怎樣？
2. `Scan("b", "d")` 會不會回傳 key `"d"`？為什麼設計成這樣？
3. 為什麼要有一套「所有引擎共用」的測試？
4. 迭代器比「直接回傳整個陣列」好在哪裡？
5. （延伸）`map` 是無序的，為什麼 PostgreSQL 不能只用 hash 來存資料？（第 3、6 天會回答）

把答案寫進 `NOTES.md`。有任何一題不確定，直接問我。
