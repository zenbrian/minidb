# Day 5：持久性——fsync、page cache 與 group commit（新手版）

> 預估時間：3 小時（今天的觀念比較多，第一次碰到「同時有很多人在用」）。
> 今天結束時：你能用自己量到的數字回答「寫入成功，到底寫到哪裡了？」，以及「為什麼熱門課的選課交易，瓶頸常常是 commit？」

---

## 0. 今天在做什麼？

到昨天為止，`Put` 回傳 `nil` 就代表「成功」。但成功是什麼意思？

```
你的程式  ──Write()──>  作業系統的記憶體（page cache）  ──之後某個時間──>  磁碟
                         ↑
                    Write() 回傳時，資料其實只到這裡
```

`Write` 回傳成功，資料只是進了作業系統的記憶體。

| 發生什麼事 | 資料還在嗎？ |
|---|---|
| 你的程式當掉、被砍掉 | ✅ 在。作業系統還活著，之後會寫到磁碟 |
| **整台電腦斷電、作業系統當機** | ❌ **可能不見**。記憶體裡還沒寫下去的都沒了 |

要確定資料真的在磁碟上，要呼叫 **fsync**（Go 裡是 `f.Sync()`，Windows 上實際呼叫的是 `FlushFileBuffers`）。它會等到磁碟回報「寫好了」才回傳。

問題是 fsync **非常慢**。我在自己電腦上量的結果：

| 模式 | 每次 Put | 每秒大約幾筆 |
|---|---|---|
| 不 fsync | 約 0.0028 ms | 約 35 萬筆 |
| 每次都 fsync | 約 2.3 ms | **約 430 筆** |
| 每次都 fsync，16 個人同時寫，加上 group commit | 約 0.5 ms | 約 2,000 筆 |

**慢了 800 倍**。所以每個資料庫都要在「安全」和「速度」之間做選擇，而且通常讓使用者自己選。今天你要做三種模式，再加上一個讓「安全模式」快好幾倍的技巧：**group commit**。

---

## 1. 觀念

### 1.1 三種模式，三種取捨

| 模式 | 做法 | 斷電時最多掉多少 | 真實世界的例子 |
|---|---|---|---|
| `SyncNever` | 從不 fsync，交給作業系統 | 幾秒到幾十秒（看作業系統） | Redis `appendfsync no` |
| `SyncInterval` | 背景每隔一段時間 fsync 一次 | 大約一個間隔 | Redis `appendfsync everysec`（最多掉約 1 秒） |
| `SyncAlways` | 每次寫入都 fsync 才回傳 | 不會掉已回傳成功的資料 | Redis `appendfsync always`、PostgreSQL 預設的 `synchronous_commit = on` |

你的選課系統用的 Redis 和 PostgreSQL，各自都有這個開關：

- Redis 預設是 `everysec`：如果你只把選課結果存在 Redis，斷電可能掉最近 1 秒的選課。
- PostgreSQL 預設 `synchronous_commit = on`：`COMMIT` 回傳之前，WAL 一定已經 fsync。

### 1.2 為什麼 fsync 這麼慢？

`Write` 只是複製到記憶體（奈秒到微秒）。fsync 要等磁碟控制器真的寫進儲存媒體並回報，SSD 大約幾十微秒到幾毫秒，傳統硬碟要等磁頭轉到位置，更慢。而且很多 SSD 為了安全，在 fsync 時要把自己內部的快取也清空。

### 1.3 Group commit：大家一起搭車

想像公車（fsync）一趟要 2ms：

- **沒有 group commit**：每個乘客到站，公車就單獨載他一趟。16 個人要 16 趟。
- **有 group commit**：公車出發前，把在站牌等的人全部載上。16 個人可能 2 趟就載完。

做法的關鍵是一個數字：**`synced`，已經確定在磁碟上的位置（offset）**。

```
寫入 A（結尾 offset 100） ┐
寫入 B（結尾 offset 200） ├─ 都還在 page cache 裡
寫入 C（結尾 offset 300） ┘

A 要 fsync：讀目前檔案大小 = 300 → fsync → synced = 300
B 要 fsync：synced(300) >= 我的結尾(200)  → 別人已經幫我寫好了，直接回傳！
C 要 fsync：synced(300) >= 我的結尾(300)  → 直接回傳！
```

一次 fsync，三個寫入都安全了。程式大概長這樣：

```go
func (db *LogKV) syncTo(end int64) error {
	db.syncMu.Lock()          // 同一時間只讓一個人去 fsync
	defer db.syncMu.Unlock()
	if db.synced >= end {
		return nil            // 搭到別人的車了
	}
	target := 目前的檔案大小    // ⚠️ 一定要在 fsync「之前」讀
	if err := db.f.Sync(); err != nil {
		return err
	}
	db.synced = target
	return nil
}
```

為什麼 `target` 要在 fsync **之前**讀？因為 fsync 保證的是「呼叫它之前寫入的資料」。如果在 fsync 之後才讀，中間有人新寫了資料，你會誤以為它也安全了。

> 這個 `synced` 就是 PostgreSQL 裡 **flushed LSN** 的簡化版。PG 的每個交易 `COMMIT` 時，也是檢查「WAL 已經 flush 到我的位置了嗎？沒有才自己去 flush」。第 18 天做 WAL 時你會再寫一次。

### 1.4 回到選課面試題

熱門課開放的那一秒，幾千人同時選同一堂課。每個選課交易 `COMMIT` 都要等 WAL fsync：

- 沒有 group commit：每秒最多幾百個交易，大家排隊等磁碟。
- 有 group commit：一次 fsync 送出一整批交易。PG 有內建，還有 `commit_delay` 參數，可以刻意多等一下讓車上多擠幾個人。

再加上下週會學的列鎖（大家搶同一列，要排隊），你就會懂為什麼高併發選課常在前面用 Redis 擋一層：不是 PG 不夠聰明，是每個 commit 都要碰磁碟。

---

## 2. 今天會用到的 Go 知識（第一次碰到併發）

### 2.1 goroutine 與 WaitGroup

```go
var wg sync.WaitGroup
for g := 0; g < 16; g++ {
	wg.Add(1)
	go func() {          // go 關鍵字：開一個同時執行的 goroutine
		defer wg.Done()
		// 做事...
	}()
}
wg.Wait()                // 等 16 個都做完
```

### 2.2 為什麼需要 Mutex？

`map` 和 `db.size` 被好幾個 goroutine 同時修改，結果會亂掉。Go 的 map 甚至會直接讓程式掛掉：

```
fatal error: concurrent map writes
```

用 `sync.Mutex` 保護共享的資料，同一時間只讓一個人進去：

```go
db.mu.Lock()
// 讀寫 db.index、db.size、db.f
db.mu.Unlock()
```

規則：**所有碰到 `index`、`size` 的地方都要在鎖裡面**，包括 Get，只讀也一樣。

⚠️ 但是**不要拿著 `mu` 去做 fsync**。fsync 要 2ms，拿著鎖等 2ms，其他人連寫都不能寫，group commit 就沒有意義了。所以今天有兩把鎖：

| 鎖 | 保護什麼 | 拿多久 |
|---|---|---|
| `mu` | `index`、`size`、寫檔 | 很短（微秒） |
| `syncMu` | `synced`、`syncs`，以及「同時只有一個人 fsync」 | fsync 那 2ms |

> 這是你第一次寫「鎖」。第 25 天會寫一個完整的鎖管理器，那時鎖的對象從「程式裡的變數」變成「資料庫裡的一列資料」，也就是面試題問的那種鎖。

### 2.3 `go test -race`：你的電腦暫時用不了

Go 有一個很強的工具 `go test -race`，可以抓出「忘了加鎖」的 bug。但在 Windows 上它需要 C 編譯器（gcc），我檢查過你的電腦目前沒有，所以會看到：

```
go: -race requires cgo; enable cgo by setting CGO_ENABLED=1
```

今天不用它也沒關係，`TestConcurrentPutGet` 在忘記加鎖時通常會直接觸發 `concurrent map writes` 而失敗。之後如果想用，可以自己安裝 MinGW-w64 或 llvm-mingw 這類 C 編譯器，再設定 `CGO_ENABLED=1`。

### 2.4 背景 goroutine 與怎麼停下它

`SyncInterval` 要有一個背景 goroutine，每隔一段時間 fsync：

```go
func (db *LogKV) background() {
	defer db.wg.Done()
	t := time.NewTicker(db.opts.Interval)
	defer t.Stop()
	for {
		select {
		case <-db.stop:        // Close 時會 close(db.stop)，這裡就收得到
			return
		case <-t.C:            // 每隔 Interval 收到一次
			// fsync 到目前的檔案大小
		}
	}
}
```

`Close` 的順序很重要：

0. **先檢查是不是已經關過了**：是的話直接 `return nil`（見下面的說明）
1. `close(db.stop)`：叫背景 goroutine 停
2. `db.wg.Wait()`：**等它真的停了**
3. 如果不是 `SyncNever`，最後再 fsync 一次（不要讓最後一段資料掉了）
4. 關檔

如果沒等它停就關檔，背景 goroutine 可能對一個已經關掉的檔案 fsync。

**為什麼要有第 0 步？** 你第 3、4 天寫的測試裡，很多都是自己呼叫 `db.Close()`，然後 `openTemp` 註冊的 `t.Cleanup` 又會再 `Close` 一次。以前關兩次只是 `f.Close()` 回傳一個沒人看的錯誤；但現在 `close` 一個已經 close 過的 channel，Go 會直接 **panic**：

```
panic: close of closed channel
```

所以要加一個 `closed bool` 欄位（已經幫你加在 struct 裡了），在 `mu` 裡面檢查和設定它。「Close 呼叫幾次都安全」是很常見的 API 設計：使用者常常會在 `defer` 和錯誤處理裡各關一次，函式庫最好撐得住。

### 2.5 `select` 是什麼？

`select` 同時等好幾個 channel，哪個先來就執行哪個 case。這裡等的是「停止訊號」和「計時器」，先到的先處理。

---

## 3. 步驟

| 檔案 | 狀態 |
|---|---|
| `logkv/logkv.go` | `Options`、`OpenWith`、struct 欄位、`syncCount` 已加好；✏️ 加鎖、`syncTo`、`background`、`Close` |
| `logkv/get_test.go`、`recovery_test.go` | 不用改。`Open(path)` 現在等於 `OpenWith(path, Options{})`，舊測試照常能跑 |
| `logkv/durability_test.go` | 輔助工具、`TestConcurrentPutGet`、兩個 benchmark 已寫好；其他填 TODO |

### 步驟 1（30 分鐘）：加鎖

先跑 `go test ./logkv -run Concurrent -v`，它應該會掛掉（`fatal error: concurrent map writes`）。親眼看一次。

注意：`fatal error` 會讓**整個測試程式**直接結束，其他測試也跑不到。加鎖之前，如果想跑別的測試，先跳過它：

```powershell
go test ./logkv -skip Concurrent
```

然後在 `Put`、`Get`、`getByScan`、`Delete` 加上 `mu`。Put 和 Delete 要注意：**出錯時也要記得 Unlock**（或用 defer，但看步驟 3 的提醒）。

### 步驟 2（30 分鐘）：SyncAlways（先寫最簡單的版本）

先不管 group commit：`SyncAlways` 時，在 Put 和 Delete 寫完之後直接 `f.Sync()`，記得 `syncs++`。寫 `TestSyncAlways`、`TestSyncNever`，跑 benchmark：

```powershell
go test ./logkv -run xxx -bench Put -benchtime 2s
```

記下 `BenchmarkPutNever` 和 `BenchmarkPutAlways` 的數字。

### 步驟 3（45 分鐘）：group commit

把步驟 2 的 fsync 改成 1.3 節的 `syncTo(end)`。

⚠️ 重點：Put 要先 `mu.Unlock()`，**才**呼叫 `syncTo`。如果你用 `defer db.mu.Unlock()`，fsync 時鎖還沒放，就失去意義了。

寫 `TestGroupCommit`，再寫 `BenchmarkPutAlwaysParallel`（照著註解，用 `b.RunParallel`）。比較 `syncs/op`。

> **更正（第 5 天檢查時發現）**：一開始的 `TestGroupCommit` 要求「16 個人同時寫，fsync 次數一定要少於 800」，在 Windows 上大約每 10 次會失敗 1 次。能不能共乘要看 goroutine 的時機，這種測試叫 **flaky test**（不穩定的測試），不應該留著。現在改成兩個：
> - `TestGroupCommit`：用 `SyncNever` 寫三筆，自己呼叫 `syncTo`，檢查「後面那筆 fsync 之後，前兩筆不會再 fsync」。不靠時機，每次結果都一樣。
> - `TestGroupCommitConcurrent`：16 個人同時寫，只用 `t.Logf` 印出省了幾次，不拿來判斷成敗。
>
> 教訓：**測試的結果不能取決於 goroutine 剛好怎麼排**。要測邏輯，就把邏輯單獨拿出來，用固定的順序呼叫。

### 步驟 4（45 分鐘）：SyncInterval 與 Close

照 2.4 節寫 `background` 和 `Close`（別忘了第 0 步）。寫 `TestSyncInterval`。

寫完 Close 之後跑一次全部的測試 `go test ./logkv`。如果看到 `panic: close of closed channel`，就是第 0 步沒做好。

### 收尾

- `go vet ./...`、`go test ./...` 全綠
- `NOTES.md` 寫 Day 5，附上你的三個 benchmark 數字
- commit

---

## 4. 卡住時看的提示

<details>
<summary>提示 1：Put 加鎖後長什麼樣？</summary>

```go
db.mu.Lock()
if _, err := db.f.Write(b); err != nil {
	db.mu.Unlock()
	return err
}
db.index[string(key)] = entry{off: db.size, size: len(b)}
db.size += int64(len(b))
end := db.size          // 記下「我的資料寫到哪裡」
db.mu.Unlock()

if db.opts.Sync == SyncAlways {
	return db.syncTo(end)
}
return nil
```

</details>

<details>
<summary>提示 2：syncTo 裡怎麼讀「目前的檔案大小」？</summary>

`db.size` 是 `mu` 保護的，所以要短暫拿一下 `mu`：

```go
db.mu.Lock()
target := db.size
db.mu.Unlock()
```

這時你同時拿著 `syncMu` 和 `mu`。只要**所有地方都是先拿 syncMu 再拿 mu**（不能反過來），就不會死結。死結是第 26 天的主題，先記住「拿多把鎖時順序要固定」。

</details>

<details>
<summary>提示 3：OpenWith 裡 synced 的初始值是多少？</summary>

開檔時檔案裡已經有的資料（`valid` 個位元組），可以當作已經在磁碟上了，所以 `synced = valid`。
（嚴格說，上次如果用 SyncNever 寫，這些資料不一定真的在磁碟上。真正的資料庫會在開檔時先 fsync 一次。你可以想想要不要加。）

</details>

<details>
<summary>提示 4：TestSyncInterval 怎麼測「背景有在 fsync」？</summary>

```go
deadline := time.Now().Add(time.Second)
for db.syncCount() == 0 {
	if time.Now().After(deadline) {
		t.Fatal("1 秒內背景都沒有 fsync")
	}
	time.Sleep(time.Millisecond)
}
```

不要寫 `time.Sleep(10 * time.Millisecond)` 然後直接檢查，電腦忙的時候背景可能還沒跑到，測試就會「有時過、有時不過」（flaky）。用「等到某個條件成立，但設上限」的方式比較穩。

</details>

<details>
<summary>提示 5：TestGroupCommitConcurrent 的 fsync 次數只少了一點點？</summary>

我在你的電腦上跑參考解：800 次寫入，fsync 大約 670 到 770 次，省得不多。可是 benchmark 的 `syncs/op` 是 0.2，代表一次 fsync 平均載了 5 筆。為什麼測試裡效果比較差？

我追查的結果：**Windows 對同一個檔案代號（handle）的 I/O 是一個一個排隊做的**。fsync 進行的那 2ms 裡，其他 goroutine 的 `Write` 也被卡住，寫不進去，所以每班車能載的人就少了。

這就是下面加分挑戰的由來，也是 `TestGroupCommitConcurrent` 只印數字、不判斷成敗的原因。

</details>

---

## 5. 加分挑戰：用第二個檔案代號做 fsync

既然同一個 handle 的 I/O 會排隊，那就**另外開一個 handle 專門拿來 fsync**：

```go
sf, err := os.OpenFile(path, os.O_RDWR, 0)  // 第二個 handle，只用來 Sync
// syncTo 裡改成 db.sf.Sync()
// Close 時兩個都要關
```

Windows 的檔案快取是以「檔案」為單位，不是以 handle 為單位，所以對第二個 handle 做 fsync，一樣會把第一個 handle 寫入的資料寫到磁碟。我實驗的結果：

| 做法 | 800 次寫入的 fsync 次數 |
|---|---|
| 同一個 handle | 約 700 |
| 第二個 handle | **約 100** |

試著做做看，量你自己的數字。這種「同一個演算法，在不同作業系統上效果差很多」的現象，寫資料庫的人天天在遇到。

---

## 6. 自我檢查

1. `Write` 回傳成功時，程式當掉和電腦斷電，哪一個會讓資料不見？
2. Redis `everysec` 和 PostgreSQL `synchronous_commit = on`，斷電時各自最多掉多少？
3. 為什麼 `syncTo` 要在 fsync **之前**讀 `target`？
4. 為什麼 fsync 時不能拿著 `mu`？
5. Close 為什麼要先等背景 goroutine 停下來，才能關檔？為什麼 Close 要能呼叫兩次？
6. 熱門課開搶時，PostgreSQL 的 commit 為什麼會成為瓶頸？group commit 怎麼幫忙？
