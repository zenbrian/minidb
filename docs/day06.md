# Day 6：Compaction 與 SCAN 的難題（新手版）

> 預估時間：3 小時。
> 今天結束時：同一批 key 覆寫 100 次再 compaction，檔案縮回只剩一份的大小；compaction 做到一半當機，重開資料都正確；LogKV 第一次通過 Day 1 寫的共用測試 `kvtest.RunSuite`。

---

## 0. 今天在做什麼？

到目前為止，LogKV 只會往檔尾追加。這帶來兩個問題：

**問題 1：檔案只會變大。** 同一個 key 覆寫 100 次，檔案裡就有 100 筆，其中 99 筆是沒人會再讀的舊資料。刪掉的 key 也一樣，舊資料和墓碑都還在。我在自己電腦上量到：

| | 檔案大小 |
|---|---|
| 10 個 key 各覆寫 100 次，再刪掉 1 個 | 19,015 bytes |
| compaction 之後 | **171 bytes** |

只剩 1% 是有用的。**Compaction** 就是把還有效的資料搬到新檔，丟掉舊的。

**問題 2：雜湊索引做不好範圍查詢。** `index` 是 Go 的 `map`，裡面的 key 沒有順序。要回答「`b` 到 `d` 之間有哪些 key」，只能把**所有** key 拿出來、過濾、排序：

| 資料庫裡有幾個 key | Scan 一段只有 10 筆的範圍 |
|---|---|
| 1,000 | 約 0.04 ms |
| 100,000 | 約 1.5 ms（**慢 36 倍**，結果一樣只有 10 筆） |

今天先用這個笨方法做出 `Scan`，親眼看到它的極限。第 15 天用 B+ Tree 做 Scan 時，你會看到同樣的查詢只要幾微秒。

---

## 1. 觀念

### 1.1 Compaction 怎麼做

```
data.log（舊）                          data.log.compact（新）
┌───────────┐
│ a = 1     │ ← 被覆寫，丟掉
│ b = 2     │ ← 被刪除，丟掉
│ a = 3     │ ─────────────────────>  │ a = 3 │
│ DEL b     │ ← 墓碑也丟掉             │ c = 4 │
│ c = 4     │ ─────────────────────>
└───────────┘
```

「還有效的資料」是什麼？**就是 `index` 裡現在指到的那些紀錄**。所以 compaction 不用重新解析整個檔案，只要照著 `index` 一筆一筆搬過去就好。而且搬的時候連 `Decode` 都不用：用 `ReadAt` 把整筆紀錄（含 header 和 CRC）原封不動地讀出來，直接寫進新檔。

### 1.2 原子替換：最重要的觀念

搬完之後，要讓新檔「變成」`data.log`。最直覺的寫法是直接改寫原本的檔案，但如果寫到一半當機，舊的資料已經被蓋掉、新的又還沒寫完，**資料就全毀了**。

正確的做法是四個步驟：

```
1. 寫暫存檔 data.log.compact      ← 當機的話：原檔完好，暫存檔是垃圾
2. fsync 暫存檔                   ← 確定新檔的內容真的在磁碟上
3. rename(data.log.compact → data.log)
                                  ← rename 是「原子的」：要嘛完全換好，要嘛完全沒換
4. fsync 目錄                     ← 確定「rename 這件事」也寫進磁碟了
```

**原子（atomic）** 的意思是不可分割：其他人或當機後重開的程式，只會看到「全舊」或「全新」，不會看到「一半舊一半新」。檔案系統保證 rename 有這個性質，所以它是資料庫換檔時的標準手法。

為什麼一定要第 2 步？如果沒有 fsync 就 rename，作業系統可能**先把 rename 寫進磁碟、新檔的內容卻還在記憶體裡**。這時斷電，`data.log` 就變成一個空的或寫一半的檔案。

不管在哪一步當機，重開時都能恢復：

| 在哪裡當機 | 磁碟上的狀態 | 重開時怎麼辦 |
|---|---|---|
| 第 1、2 步 | `data.log` 是完整舊檔，`data.log.compact` 是垃圾 | 刪掉 `.compact`，照常讀 `data.log` |
| 第 3 步之後 | `data.log` 已經是完整新檔 | 照常讀 |

所以 `Open` 只要多做一件事：**看到 `data.log.compact` 就刪掉**。

### 1.3 Windows 的兩個坑（我都實際測過）

**坑 1：rename 時舊檔不能是開著的。** 我們的 `db.f` 一直開著 `data.log`。在 Windows 上，要把別的檔案 rename 成一個「正被開著」的檔名，會得到：

```
rename data.log.compact data.log: Access is denied.
```

所以順序是：**先關 `db.f` → rename → 再用 `O_APPEND` 重新開 `data.log`**。Linux 沒有這個限制，可以先 rename 再關舊檔。

**坑 2：Windows 不能 fsync 目錄。** 在 Windows 上對目錄呼叫 `Sync` 一樣會 `Access is denied`。Windows 的檔案系統（NTFS）會自己用日誌保護 rename 這類操作，所以 Go 的慣例是在 Windows 上跳過這一步。`syncDir` 已經幫你寫好了，它在 Windows 上什麼都不做。

### 1.4 寫放大與空間放大

這兩個詞第 21 天講 LSM Tree 時會一直出現，今天先認識：

- **空間放大**：檔案大小 ÷ 有效資料大小。剛才的例子是 19,015 ÷ 171 ≈ **111 倍**。compaction 把它壓回 1 倍。
- **寫放大**：磁碟實際寫入的量 ÷ 使用者寫入的量。compaction 會把有效資料**再寫一次**，所以越常 compaction，寫放大越高。

這又是一個取捨：常常 compaction，空間省了，但磁碟一直在搬資料；很少 compaction，磁碟輕鬆，但檔案很大。

### 1.5 和 PostgreSQL 的關係：VACUUM

PostgreSQL 的 `UPDATE` 也**不會原地修改**那一列，而是寫一個新版本，舊版本留在原地（這是第 22 天 MVCC 的主題）。那些舊版本由 **VACUUM** 回收，概念上就是今天的 compaction。

你的選課系統如果一直 `UPDATE courses SET seats = seats - 1`，每次都會留下一個舊版本，熱門課開搶後，這張表裡就堆滿了沒用的舊列。PG 的 autovacuum 會在背景清掉它們。

---

## 2. 今天會用到的 Go 知識

### 2.1 讀寫鎖 `sync.RWMutex`

Day 5 的 `sync.Mutex` 同一時間只讓一個人進去，就算大家都只是讀也一樣。`sync.RWMutex` 分成兩種鎖：

| 方法 | 叫做 | 誰可以同時拿 |
|---|---|---|
| `RLock` / `RUnlock` | 讀鎖（共享鎖） | 很多個讀的人可以同時拿 |
| `Lock` / `Unlock` | 寫鎖（排他鎖） | 只有一個人，而且這時不能有任何人在讀 |

`Get`、`Scan`、`getByScan` 用讀鎖；`Put`、`Delete`、`Compact`、`Close`、`syncTo` 裡讀 `size` 的地方，繼續用寫鎖（`Lock`）也沒問題。

> 這兩種鎖就是資料庫的 **S 鎖（Shared）和 X 鎖（eXclusive）**。PostgreSQL 的 `SELECT ... FOR SHARE` 拿的是共享鎖，`UPDATE` 和 `SELECT ... FOR UPDATE` 拿的是排他鎖。面試題「兩個人同時選同一堂課」，答案的核心就是：兩個人都要對同一列拿排他鎖，第二個人只能等第一個人 commit。第 25 天你會自己寫一個鎖管理器。

### 2.2 ⚠️ Day 5 的一個優化，今天變成了 bug

你 Day 5 的 `Get` 寫得很聰明：只在查 `index` 時拿鎖，`ReadAt` 放在鎖外面。當時是安全的，因為**紀錄一旦寫進檔案就永遠不會變**。

今天這個前提不成立了。`Compact` 會關掉 `db.f`、換成新檔，所有紀錄的 offset 都變了：

```
Get：                                   Compact：
  拿讀鎖，查到 a 在舊檔 offset 500
  放掉讀鎖
                                          拿寫鎖
                                          搬資料、關掉舊檔、換成新檔
                                          放掉寫鎖
  ReadAt(offset 500)
    → 舊檔已經關了：file already closed
    → 或讀到新檔的 offset 500：別的資料，甚至超過檔尾
```

**修法：`Get` 從查 `index` 到 `ReadAt` 結束，整段都拿著讀鎖。** 改用 `RWMutex` 之後，很多個 `Get` 還是可以同時讀，只是 `Compact` 要等它們讀完才能開始，代價很小。

**這個 bug 測試很難抓到。** 我寫了 `TestCompactConcurrentGet`，讓 8 個 goroutine 一直 Get、同時 compaction 30 次，故意把 Get 改回 Day 5 的寫法，連跑 3 次**都沒有失敗**。因為 Get 要剛好在「放掉鎖」和「`ReadAt`」之間的那幾奈秒被暫停，而且一停就要停好幾毫秒，這很少發生。但在正式環境，機器很忙、GC 剛好暫停時，它就會發生，而且很難重現。

這就是 Day 5 提到的 `go test -race` 存在的原因：它不靠運氣，會直接看「有沒有兩個 goroutine 沒拿同一把鎖就碰同一個變數」。也是為什麼這類 bug 要靠**推理**：問自己「我在鎖外面用的這個東西，有沒有可能被別人改掉？」

### 2.3 `slices.Sort`

```go
import "slices"

keys := []string{"c", "a", "b"}
slices.Sort(keys) // keys 變成 [a b c]
```

Go 1.21 以後的標準函式庫，Day 1 的 MemKV 你可能用的是 `sort.Strings`，效果一樣。

---

## 3. 步驟

| 檔案 | 狀態 |
|---|---|
| `logkv/logkv.go` | `path` 欄位、`sliceIter`、`compactHook`/`crashPoint`、`syncDir` 已寫好；✏️ 改讀寫鎖、`Scan`、`Compact`、`Open` 刪暫存檔 |
| `logkv/compact_test.go` | `TestSuite`、`TestCompactCrash`、`TestCompactConcurrentGet`、`BenchmarkScanSmallRange` 已寫好；✏️ `TestCompactShrinks` |

### 步驟 1（20 分鐘）：改成讀寫鎖

1. `mu sync.Mutex` 改成 `mu sync.RWMutex`
2. `Get`：整段拿讀鎖（2.2 節）。建議把「`ReadAt` → `Decode` → 檢查 key → 回傳 Value」抽成一個 `readValue(key, e)` 方法，等一下 `Scan` 和 `Compact` 都用得到
3. `getByScan`：也整段拿讀鎖
4. `go test ./logkv` 全部照常通過（除了今天新的測試）

### 步驟 2（30 分鐘）：Scan

先跑 `go test ./logkv -run TestSuite -v`，你會看到 Day 1 寫的共用測試第一次跑在 LogKV 上，除了 scan 的兩個都通過。

`Scan(start, end)`：
1. 拿讀鎖
2. 走過 `index` 的每一個 key，留下 `[start, end)` 範圍內的（`start` 或 `end` 是 `nil` 代表沒有邊界）
3. `slices.Sort`
4. 依序用 `readValue` 讀出 value，放進 `sliceIter`

跑 `TestSuite` 全綠，再跑 benchmark 看看問題 2：

```powershell
go test ./logkv -run xxx -bench ScanSmallRange
```

### 步驟 3（60 分鐘）：Compact

照著 `Compact` 裡的 TODO 一步一步寫，對照 1.2 節的四個步驟。重點：

- **先拿 `syncMu` 再拿 `mu`**（Day 5 定下的順序）。拿 `syncMu` 是因為 `syncTo` 會在 `mu` 外面呼叫 `db.f.Sync()`，不能讓它對一個正要被關掉的檔案 fsync
- 在註解標的三個地方呼叫 `db.crashPoint("written")`、`"synced"`、`"renamed"`，測試用它來模擬在那一步當機
- 成功之後，`index`、`size`、`synced`、`f` 都要換成新的

寫 `TestCompactShrinks`。

### 步驟 4（30 分鐘）：當機恢復

1. `Open` 開頭刪掉 `path + ".compact"`（不存在不算錯誤，用 `errors.Is(err, os.ErrNotExist)` 判斷）
2. 拿掉 `TestCompactCrash` 和 `TestCompactConcurrentGet` 的 `t.Skip`，跑全部測試

### 收尾

- `go vet ./...`、`go test ./...` 全綠
- `NOTES.md` 寫 Day 6，附上 compaction 前後的大小和 Scan 的 benchmark 數字
- 跟我說，我幫你檢查

---

## 4. 卡住時看的提示

<details>
<summary>提示 1：Scan 怎麼判斷範圍？</summary>

`index` 的 key 是 `string`，`start`、`end` 是 `[]byte`。Go 的字串可以直接用 `<`、`>=` 比較，比的就是位元組順序，和 `bytes.Compare` 一樣：

```go
if start != nil && k < string(start) {
	continue // 比起點小
}
if end != nil && k >= string(end) {
	continue // 到終點了（不包含 end）
}
```

注意不能寫 `len(start) == 0` 當作「沒有邊界」：`[]byte("")` 和 `nil` 不一樣，空字串是一個合法的起點。

</details>

<details>
<summary>提示 2：Compact 搬資料的迴圈長什麼樣？</summary>

```go
w := bufio.NewWriter(tmp)
newIndex := make(map[string]entry, len(db.index))
var off int64
for k, e := range db.index {
	buf := make([]byte, e.size)
	if _, err := db.f.ReadAt(buf, e.off); err != nil {
		return err
	}
	if _, err := w.Write(buf); err != nil {
		return err
	}
	newIndex[k] = entry{off: off, size: e.size}
	off += int64(e.size)
}
if err := w.Flush(); err != nil { // bufio 一定要 Flush，不然最後一段還在記憶體裡
	return err
}
```

`bufio.Writer` 把很多次小的寫入合成一次大的，就像 Day 3 讀檔時用 `bufio.Reader` 一樣。

</details>

<details>
<summary>提示 3：出錯時暫存檔要怎麼處理？</summary>

開完暫存檔之後馬上 `defer tmp.Close()`，這樣不管在哪裡 `return err`，暫存檔都會被關掉。正常流程裡你也會自己 `tmp.Close()` 一次（fsync 之後、rename 之前），被 defer 再關一次只會回傳一個沒人看的錯誤，沒關係。

出錯時**不用**刪掉暫存檔：下次 `Open` 會刪。真的當機時也沒有機會刪，所以 `Open` 本來就要處理這個情況。

</details>

<details>
<summary>提示 4：TestCompactCrash 在 "renamed" 那一步，db 的狀態是什麼？</summary>

這時舊的 `db.f` 已經關了，新的還沒開，`db` 是壞掉的。這就是在模擬「rename 之後立刻斷電」：記憶體裡的東西全部不算數，只看磁碟上有什麼。測試會關掉 `db.f`、重新 `Open`，檢查資料是不是完整的新檔。

</details>

<details>
<summary>提示 5：為什麼新檔的 key 要排序後再寫？</summary>

不排序也是對的。但排序後寫，新檔裡的紀錄就是依 key 排好的，`Scan` 時讀檔會比較連續。更重要的是：**有排序的檔案**，就是第 21 天 LSM Tree 的 SSTable（Sorted String Table）。今天你其實已經寫出它的雛形了。

</details>

---

## 5. 加分挑戰

1. **hint 檔**：compaction 時另外寫一個 `data.log.hint`，只存「key、offset、size」，不存 value。重開時讀 hint 檔就能重建 `index`，不用讀過整個資料檔。這是 Bitcask 論文裡的設計。想想看：hint 檔和資料檔不一致時（例如 compaction 寫完 hint 檔前當機），要怎麼辦？
2. **segment 檔**：真正的 Bitcask 不會只有一個檔案。檔案超過一定大小就換一個新檔繼續寫，舊的檔案不再變動，compaction 時一次處理幾個舊檔。好處是 compaction 不用停住寫入。今天先做單檔版本，第 21 天 LSM Tree 會用到這個想法。

---

## 6. 自我檢查

1. compaction 時，怎麼知道哪些紀錄是「還有效的」？
2. 為什麼不能直接改寫原本的 `data.log`？
3. 為什麼 rename 之前一定要 fsync 暫存檔？
4. 在 Windows 上，`Compact` 為什麼要先關掉 `db.f` 才能 rename？
5. 你 Day 5 的 `Get` 在 Day 5 是對的，為什麼今天變成 bug？為什麼測試很難抓到？
6. 雜湊索引為什麼做不好 `Scan`？資料量變成 100 倍，Scan 10 筆會慢多少？
7. PostgreSQL 的 VACUUM 和今天的 compaction 有什麼相似的地方？
