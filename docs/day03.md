# Day 3：GET——從全檔掃描到雜湊索引（新手版）

> 預估時間：3 小時。今天會親眼看到「索引」這兩個字到底值多少錢。
> 今天結束時：`go test ./logkv` 全綠，而且你有一組自己量出來的 benchmark 數字。

---

## 0. 今天在做什麼？

昨天的 LogKV 只會寫。今天讓它會讀，而且要做**兩個版本**：

| 版本 | 做法 | 速度 |
|---|---|---|
| `getByScan`（慢） | 從檔案第一筆讀到最後一筆，記住最後一次看到這個 key 的值 | 檔案越大越慢：O(n) |
| `Get`（快） | 記憶體裡有一張表：key → 「這筆紀錄在檔案的第幾個位元組」，直接跳過去讀 | 不管檔案多大都一樣快：O(1) |

第二個版本裡的「那張表」，就是**索引（index）**。這正是 Bitcask（Riak 資料庫的儲存引擎）的設計，Bitcask 把它叫做 **keydir**。

為什麼要先寫慢的版本？三個理由：

1. **它一定對**，可以拿來檢查快的版本（差分測試，Day 1 的老招）。
2. **你會親眼看到差距**。我在自己電腦上量的結果（10 萬筆資料，查一個 key）：

   | 做法 | 每次查詢 |
   |---|---|
   | 全檔掃描，沒有 buffer | 約 **1,090 ms** |
   | 全檔掃描，有 buffer（bufio） | 約 **15 ms** |
   | 雜湊索引 | 約 **0.0024 ms**（2.4 µs） |

   索引比最好的掃描版還快 **6,000 倍**。你的數字會不一樣，但數量級應該差不多。
3. **第 4 天要用**：程式重開時，記憶體裡的索引是空的，得把檔案從頭掃一遍重建索引。那個「從頭掃一遍」的迴圈，就是今天的 `getByScan`。

---

## 1. 觀念

### 1.1 為什麼「最後一筆算數」？

append-only log 不會改舊資料。`Put("a","1")` 再 `Put("a","3")`，檔案裡兩筆都在：

```
offset 0   : [a = 1]
offset 15  : [b = 2]
offset 30  : [a = 3]   ← 這筆比較新
```

所以掃描時，看到 `a` 不能馬上回傳，要**一路掃到檔尾**，最後一次看到的才是答案。這也是掃描版一定是 O(n) 的原因：就算 key 在第一筆，你也不知道後面有沒有更新的版本。

### 1.2 offset：資料在檔案裡的「地址」

offset 就是「從檔案開頭算起第幾個位元組」。上面的例子裡，`a = 3` 這筆的 offset 是 30。

只要知道 **offset** 和 **這筆紀錄有幾個位元組（size）**，就能直接跳過去讀，不用從頭掃。所以索引長這樣：

```go
type entry struct {
	off  int64 // 紀錄從檔案的第幾個位元組開始
	size int   // 整筆紀錄（含 header）有幾個位元組
}

index map[string]entry
```

### 1.3 Put 時怎麼知道 offset？

檔案是 append-only，**每一筆的 offset 就是寫入前的檔案大小**。所以 LogKV 只要記住目前的檔案大小：

```
Open 時：size = 檔案目前的大小（f.Stat().Size()）
Put 時：off = size
        寫入 b
        index[key] = entry{off, len(b)}
        size += len(b)
```

注意順序：**寫入成功之後**才更新索引。如果寫入失敗，索引就不該指向一筆不存在的資料。

### 1.4 雜湊索引的代價

天下沒有白吃的午餐：

- **所有 key 都要放在記憶體**。一億個 key、每個平均 20 位元組，光 key 就 2 GB，再加上 map 本身的開銷會更多。Bitcask 的論文直接承認這個限制。
- **做不到範圍查詢**。map 是無序的，「列出 b 到 d 之間的所有 key」只能把全部 key 拿出來排序。這是第 6 天的難題，也是第 2 週改做 B+ Tree 的原因。

> 面試題：PostgreSQL 也有 hash index（`CREATE INDEX ... USING hash`），為什麼大家幾乎都用預設的 B-tree？
> 提示：`WHERE id BETWEEN 10 AND 20`、`ORDER BY id` 用 hash index 幫得上忙嗎？

---

## 2. 今天會用到的 Go 知識

### 2.1 同一個檔案又寫又讀：`O_RDWR`

昨天用的是 `O_WRONLY`（只能寫）。今天要讀，所以改成：

```go
os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o644)
```

`O_APPEND` 依然保證「寫一定寫在檔尾」，讀則可以讀任何位置。

### 2.2 `ReadAt`：指定位置讀取

```go
buf := make([]byte, e.size)
_, err := db.f.ReadAt(buf, e.off) // 從 e.off 開始，讀滿 len(buf) 個位元組
```

`ReadAt` 和 `Read` 的差別：`Read` 從「檔案目前的讀寫位置」開始讀，而且會移動那個位置；`ReadAt` 自己指定位置，**不影響也不依賴**檔案目前的位置。資料庫幾乎都用這種方式讀（在 Linux 上叫 `pread`），因為多個地方同時讀也不會互相干擾。

讀到 `buf` 之後，昨天寫的 `Decode` 就派上用場：

```go
rec, err := Decode(bytes.NewReader(buf))
```

### 2.3 `io.SectionReader`：把檔案的一段當成 Reader

掃描版要「從檔案開頭一筆一筆 Decode」。`Decode` 吃的是 `io.Reader`，可以這樣做：

```go
r := io.NewSectionReader(db.f, 0, db.size) // 從 0 開始、長度 db.size 的一段
for {
	rec, err := Decode(r)
	// ...
}
```

用 SectionReader（底下用的是 ReadAt）而不是直接 `Decode(db.f)`，是因為直接讀 `db.f` 會移動檔案的讀寫位置，下一次掃描就不會從頭開始了。

### 2.4 `bufio`：為什麼差了 70 倍？

上面的表格裡，沒有 buffer 的掃描要 1 秒，有 buffer 只要 15 毫秒。原因是：

- 每次從檔案讀資料，都要請作業系統幫忙，這叫**系統呼叫（system call）**，每次都有固定成本（大約幾微秒）。
- 你的 `Decode` 每一筆紀錄會讀兩次（header 一次、key+value 一次），10 萬筆就是 **20 萬次系統呼叫**。
- `bufio.NewReader(r)` 會一次跟作業系統要 4KB，之後的小讀取都從這 4KB 裡拿，系統呼叫次數降到大約 **1,300 次**（10 萬筆約 5MB ÷ 4KB）。

```go
r := bufio.NewReader(io.NewSectionReader(db.f, 0, db.size))
```

一行的差別，70 倍的速度。記住這個感覺：**資料庫效能，很多時候是在算「跟作業系統（或磁碟）講了幾次話」**。第 2 週的「頁」和 Buffer Pool，就是這個想法的完整版。

建議你**兩個都量量看**：先寫沒有 bufio 的版本跑 benchmark，再加上 bufio。

### 2.5 Benchmark 怎麼寫、怎麼看

```go
func BenchmarkGetIndex(b *testing.B) {
	db := fillDB(b, 100_000)        // 準備資料：不會算進時間
	key := []byte("key00050000")
	for b.Loop() {                  // Go 1.24+：只有迴圈裡的部分會被計時
		db.Get(key)
	}
}
```

執行：

```powershell
go test ./logkv -run xxx -bench . -benchmem
```

（`-run xxx` 是「不要跑一般測試」的小技巧，因為沒有測試叫 xxx。）

輸出長這樣：

```
BenchmarkGetIndex-20   490602    2430 ns/op    176 B/op    4 allocs/op
```

| 欄位 | 意思 |
|---|---|
| `490602` | 迴圈跑了幾次 |
| `2430 ns/op` | **每次操作花多久**（最重要），1,000,000 ns = 1 ms |
| `176 B/op` | 每次操作配置了多少記憶體 |
| `4 allocs/op` | 每次操作配置了幾次記憶體 |

---

## 3. 步驟

| 檔案 | 狀態 |
|---|---|
| `logkv/logkv.go` | ✏️ 加欄位、改 Open、改 Put、寫 `getByScan` 與 `Get` |
| `logkv/get_test.go` | 第一個測試和兩個輔助函式已寫好；其他填 TODO |

### 步驟 1（15 分鐘）：看紅燈、改 Open

`go test ./logkv -v` 會看到 `TestGetByScan` 失敗。先把 Open 改成 `O_RDWR`，並在 `LogKV` 加上 `size` 欄位，Open 時用 `f.Stat()` 設定。

### 步驟 2（45 分鐘）：getByScan

照 2.3 節，從 offset 0 一路 Decode 到 `io.EOF`，記住最後一次符合的值。找不到就回傳 `minidb.ErrNotFound`。
先**不要**加 bufio，跑通 `TestGetByScan`。

### 步驟 3（45 分鐘）：索引與 Get

1. 定義 `entry`，`LogKV` 加上 `index map[string]entry`，在 Open 裡 `make` 出來
2. Put 寫入成功後，記錄 offset 並更新 `size`（1.3 節）
3. Get：查 index → `ReadAt` → `Decode` → 回傳 value

寫 `TestGetIndexed`。

### 步驟 4（30 分鐘）：差分測試

寫 `TestGetMatchesScan`。同一個 key 覆寫很多次，最能抓到「offset 記錯」這類 bug。

### 步驟 5（30 分鐘）：量數字

1. 寫 `BenchmarkGetScan`，跑 benchmark，記下兩個數字
2. 在 getByScan 加上 bufio，再跑一次
3. 把三個數字寫進 `NOTES.md`，用自己的話解釋為什麼差這麼多

### 收尾

- `go vet ./...`、`go test ./...` 全綠
- `NOTES.md` 寫 Day 3
- commit

---

## 4. 卡住時看的提示

<details>
<summary>提示 1：getByScan 的迴圈骨架</summary>

```go
var val []byte
found := false
for {
	rec, err := Decode(r)
	if errors.Is(err, io.EOF) {
		break // 正常讀完
	}
	if err != nil {
		return nil, err
	}
	if bytes.Equal(rec.Key, key) {
		val, found = rec.Value, true // 不 return，繼續找更新的
	}
}
```

</details>

<details>
<summary>提示 2：Put 的順序</summary>

```go
b := Encode(...)
if _, err := db.f.Write(b); err != nil {
	return err // 寫失敗：索引和 size 都不動
}
db.index[string(key)] = entry{off: db.size, size: len(b)}
db.size += int64(len(b))
```

</details>

<details>
<summary>提示 3：Get 讀回來之後，要不要確認 key？</summary>

正常情況下，index 指向的那筆紀錄 key 一定相同。但如果 offset 記錯（bug），你會讀到別的 key 的值，而且**不會報錯**，這是最可怕的那種 bug。
多加一行 `if !bytes.Equal(rec.Key, key) { return nil, ErrCorrupt }`，花費幾乎為零，卻能把這種 bug 變成明確的錯誤。真正的資料庫到處都是這種「便宜的自我檢查」。

</details>

<details>
<summary>提示 4：TestGetMatchesScan 很慢怎麼辦？</summary>

每次 getByScan 都要掃整個檔案：100 個 key × 2000 筆 = 20 萬次 Decode，加了 bufio 之後應該不到 1 秒。
如果要好幾秒，你的 getByScan 可能還沒加 bufio，這正好證明 2.4 節的重點。

</details>

---

## 5. 自我檢查

1. 為什麼掃描版就算在第一筆找到 key，也不能馬上回傳？
2. 索引裡為什麼存 offset 和 size，而不是直接存 value？（提示：value 可能有 64MB）
3. Put 為什麼要在「寫入成功之後」才更新索引？
4. bufio 為什麼能快 70 倍？
5. 程式重開之後，Get 會發生什麼事？第 4 天要怎麼修？
6. 雜湊索引的兩大限制是什麼？
