# Day 7：複習——隨機差分測試與第一週總結（新手版）

> 預估時間：2.5 小時（複習日，比較輕鬆）。
> 今天結束時：LogKV 和 MemKV 一起吃下 10 萬個隨機操作（包括重開和 compaction），每一步的結果都一樣；`NOTES.md` 有一頁你自己寫的 Log KV 優缺點。

---

## 0. 今天在做什麼？

這一週你寫了很多測試，但它們都是**你想得到的情況**：覆寫、刪除、截斷、當機……。真正的 bug 常常藏在**你沒想到的組合**裡，例如：

> 刪掉 `k08` → 重開 → 對 `k06` 以後做 Scan

每一步單獨看都沒問題，三步連在一起才出錯。這種組合多到寫不完，所以今天換一個方法：**讓電腦自己亂打，然後對答案**。

```
          同一串隨機操作
         ┌──────────────┐
         ▼              ▼
      MemKV            LogKV
   （參考答案）       （受測的引擎）
         │              │
         └──── 比對 ────┘   每一步的結果都要一樣
```

這叫**差分測試（differential testing）**。MemKV 很簡單，簡單到幾乎不會錯，所以拿它當標準答案。LogKV 有檔案、索引、墓碑、截斷、compaction，複雜得多。只要兩者在任何一步說法不一樣，就是 LogKV 有 bug（或 MemKV 有 bug，那也值得知道）。

我先把參考解跑過一次，結果：

| | |
|---|---|
| 5 個 seed × 2 萬步 = 10 萬步 | 全部通過，你這一週寫的 LogKV 沒有被找到 bug ✅ |
| 我故意放 3 個 bug 進去 | 3 個都被抓到，最慢的在第 608 步 |

---

## 1. 觀念

### 1.1 隨機，但是可以重現

「隨機」聽起來跟 Day 5 那個不穩定的測試（flaky test）很像，但差很多：

```go
rng := rand.New(rand.NewSource(seed))  // seed 固定，產生的「隨機」數字每次都一樣
```

`seed`（種子）一樣，產生的亂數序列就一模一樣。所以：

- 測試失敗時，印出 `seed=3 第 608 步`，你用同一個 seed 再跑，**一定會在同一步失敗**
- 修好之後再跑同一個 seed，就知道真的修好了

| | Day 5 的 flaky test | 今天的隨機測試 |
|---|---|---|
| 不確定的來源 | goroutine 剛好怎麼排（無法控制） | 亂數（seed 固定就能控制） |
| 失敗能重現嗎 | 不一定 | 一定 |

> 注意：這也是為什麼今天的測試**不用 goroutine** 去打資料庫，只有一條執行線，一步一步來。

### 1.2 把「重開」和「compaction」也當成隨機操作

如果隨機操作只有 put、get、delete、scan，那 Day 4 的重建索引、Day 6 的 compaction 都測不到。所以操作清單是：

| 操作 | 機率 | 為什麼 |
|---|---|---|
| put | 35% | |
| get | 25% | |
| delete | 15% | |
| scan | 24% | 起點、終點隨機，包括 `nil`、空字串、超出範圍 |
| reopen | 0.5% | 關掉再開，測 Day 4 的重建索引 |
| compact | 0.5% | 測 Day 6 |

reopen 和 compact 只有 0.5%，因為它們很慢。我在你的電腦上量過：

| 操作 | 一次要多久 |
|---|---|
| put、get、delete、scan | 幾微秒 |
| reopen | 約 5 ms |
| compact | 約 15 ms（建檔、fsync、rename 在 Windows 上都慢） |

一開始我設成各 5%，10 萬步跑了**將近 5 分鐘**，幾乎所有時間都花在這兩個操作上。降到 0.5% 之後，10 萬步裡還是各有約 500 次，足夠測到它們。

### 1.3 key 要「故意很少」

key 只從 `k00` 到 `k19` 這 20 個裡面挑（偶爾是空字串 `""`）。如果 key 是從幾百萬個裡面挑，幾乎每次 put 都是新的 key，覆寫、刪除後再寫、get 到被刪掉的 key 這些有趣的情況就很少發生。

**空間小，碰撞才多，bug 才容易出現。**

### 1.4 失敗時要印什麼

只印「第 608 步錯了」不夠，你會不知道怎麼走到那裡的。所以每一步都記錄下來，失敗時印出**最後 20 個操作**：

```
seed=1 第 608 步：Scan = [... {k08 dtfhwwserelsbysh} ...]；預期 [...（沒有 k08）...]
最後 20 個操作：
   ...
   603  delete "k08"
   604  reopen
   605  scan "k06" ""
   606  get "k10"
   607  put "k03" = "tgiy"
   608  scan "k06" nil
```

這是我故意把 Day 4 的「重開時處理墓碑」拿掉之後印出來的。一眼就看得出來：**刪掉 k08、重開，k08 就回來了**。

---

## 2. 今天會用到的 Go 知識

### 2.1 `math/rand`

```go
rng := rand.New(rand.NewSource(1))
rng.Intn(100)  // 0 到 99 之間的整數
```

不要用 `rand.Intn`（套件層級的函式）：它的 seed 每次執行都不一樣，失敗就無法重現。

### 2.2 型別斷言：從介面拿回具體型別

`RunDifferential` 在 `kvtest` 套件裡，它只認得 `minidb.KV` 介面，不知道有 `LogKV`，所以也不知道有 `Compact` 這個方法（`Compact` 不在 `KV` 介面裡）。在 `logkv` 那邊接線時要轉回來：

```go
Compact: func(db minidb.KV) error {
	return db.(*LogKV).Compact()  // 「我知道這個 db 其實是 *LogKV」
},
```

`db.(*LogKV)` 叫做**型別斷言**。如果 `db` 其實不是 `*LogKV`，程式會 panic。這裡一定是，所以沒關係。

### 2.3 為什麼 `kvtest` 不能直接用 MemKV？

直覺上 `RunDifferential` 自己 `memkv.New()` 就好，但這樣會出現**循環 import**：

```
memkv 的測試  → import kvtest   （Day 1 的 TestSuite）
kvtest        → import memkv    （如果在這裡用 memkv.New）
```

Go 不允許這樣繞一圈。所以讓呼叫的人把參考答案傳進來：`DiffConfig.Model`。這也讓 `RunDifferential` 更通用：第 2 週的 B+ Tree 也可以拿 MemKV 當參考答案來測。

### 2.4 `t.Parallel()`：讓 5 個 seed 同時跑

```go
for seed := int64(1); seed <= 5; seed++ {
	t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) {
		t.Parallel()   // 這個子測試可以和其他子測試同時跑
		...
	})
}
```

每個 seed 有自己的暫存資料夾、自己的資料檔，彼此不會互相干擾，所以可以平行。在我電腦上從 24 秒降到 4 秒。

> 跟 Day 5 的 goroutine 不一樣：這裡是 5 個**各自獨立**的資料庫同時跑，每個資料庫裡面還是一步一步來，結果完全可以重現。

---

## 3. 步驟

| 檔案 | 狀態 |
|---|---|
| `kvtest/diff.go` | `DiffConfig`、迴圈骨架、記錄歷史、`fail`、隨機產生器、`scanAll` 已寫好，put 是範例；✏️ get、delete、scan、reopen、compact、最後的檢查 |
| `logkv/diff_test.go` | `TestDifferential` 已寫好；✏️ 接上 `Reopen` 和 `Compact` |

### 步驟 1（40 分鐘）：get、delete、scan

照著 put 的範例，在 `kvtest/diff.go` 補上這三種操作。每一種都是：

1. 產生隨機參數
2. 記錄到 `history`
3. 對 `model` 和 `db` 做同樣的操作
4. 比對結果，不一樣就呼叫 `fail`

跑看看：

```powershell
go test ./logkv -run TestDifferential -v
```

### 步驟 2（20 分鐘）：reopen、compact

1. `kvtest/diff.go`：補上這兩種操作。`cfg.Reopen` 或 `cfg.Compact` 是 `nil` 的話就跳過（不是每個引擎都支援）
2. `logkv/diff_test.go`：把 `Reopen` 和 `Compact` 接上（2.2 節）
3. 補上迴圈結束後的「最後完整比對」：`Scan(nil, nil)` 兩邊要一樣

### 步驟 3（30 分鐘）：親手放一個 bug，看它被抓到

這是今天最重要的一步：**一個從來沒失敗過的測試，你不知道它有沒有用**。

1. 打開 `logkv/logkv.go`，找到 `load` 裡的 `case TypeDelete:`，把下一行 `delete(index, string(rec.Key))` 註解掉
2. 跑 `go test ./logkv -run TestDifferential -v`
3. 讀印出來的歷史，試著自己說出「是哪幾步造成的」
4. 只跑那一個 seed：`go test ./logkv -run "TestDifferential/seed=1$" -v`，確認每次都在同一步失敗
5. 還原

有餘力的話，再自己想一個 bug 放進去（Scan 的邊界、Compact 少搬一筆……），看看要第幾步才會被抓到。

### 步驟 4（40 分鐘）：第一週總結

在 `NOTES.md` 寫一頁「Log KV（Bitcask 式設計）的優缺點」。可以從這些問題開始想：

- 寫入為什麼快？（提示：永遠只追加在檔尾，磁碟不用跳來跳去）
- 讀取為什麼快？代價是什麼？（提示：所有 key 都要放在記憶體裡）
- 如果有 1 億個 key，`index` 要佔多少記憶體？重開要多久？
- Scan 為什麼慢？（你 Day 6 量過的數字）
- 當機安全靠的是什麼？（CRC、截斷、原子 rename）
- 什麼樣的應用適合它？（提示：Riak 就是用 Bitcask。key 不多、寫很多、幾乎不做範圍查詢）

這些問題的答案，正好就是第 2 週要做 B+ Tree 的理由。

### 收尾

- `go vet ./...`、`go test ./...` 全綠
- 跟我說，我幫你檢查

---

## 4. 卡住時看的提示

<details>
<summary>提示 1：get 的比對怎麼寫？</summary>

要比兩件事：「是不是 ErrNotFound」要一樣，value 要一樣。另外，除了 ErrNotFound 以外的錯誤（例如讀檔失敗）都是 bug：

```go
want, werr := model.Get([]byte(k))
got, gerr := db.Get([]byte(k))
wantMissing := errors.Is(werr, minidb.ErrNotFound)
gotMissing := errors.Is(gerr, minidb.ErrNotFound)
if gerr != nil && !gotMissing {
	fail(step, "Get(%q): %v", k, gerr)
}
if wantMissing != gotMissing || !bytes.Equal(want, got) {
	fail(step, "Get(%q) = %q, %v；預期 %q, %v", k, got, gerr, want, werr)
}
```

`bytes.Equal` 把 `nil` 和空的 `[]byte{}` 當作一樣，這正是我們要的：value 是空字串時，兩個引擎回傳 `nil` 或 `[]byte{}` 都算對。

</details>

<details>
<summary>提示 2：delete 要比什麼？</summary>

`Delete` 只回傳 error，兩邊都應該是 `nil`。結果對不對，之後的 get 和 scan 自然會檢查到，不用在這裡特別比。

</details>

<details>
<summary>提示 3：reopen 之後，db 變數要換掉</summary>

```go
db = cfg.Reopen(db)
```

`Reopen` 回傳的是新的資料庫物件，之後所有操作都要用新的。`model` 不用動：MemKV 沒有檔案，「重開」對它沒有意義。

骨架裡 `defer func() { db.Close() }()` 寫成 func 包起來，就是為了讓它關到「最後那個」`db`，而不是一開始的那個。

</details>

<details>
<summary>提示 4：為什麼失敗訊息的行號都是 diff_test.go？</summary>

`RunDifferential` 和 `fail` 都呼叫了 `t.Helper()`，告訴 Go「出錯時不要指著我，往上找呼叫我的人」。所以行號會指到 `logkv/diff_test.go` 呼叫 `RunDifferential` 的那一行。要知道是哪一種操作錯，看訊息內容和歷史就好。

</details>

---

## 5. 加分挑戰

1. **縮小失敗案例（shrinking）**：失敗時，自動試著拿掉歷史裡的某些操作，看還會不會失敗，最後找出「最少幾步就能重現」。Go 內建的 fuzzing（`go test -fuzz`）和 Hypothesis、QuickCheck 這類工具都會做這件事。
2. **用 SyncAlways 跑一次**：把 `Open(path)` 換成 `OpenWith(path, Options{Sync: SyncAlways})`，結果應該一樣，只是比較慢。
3. **用差分測試測 MemKV 自己**：`memkv` 也加一個 `TestDifferential`，Model 和 Open 都是 MemKV。這看起來很蠢，但它能抓到 `RunDifferential` 自己的 bug（例如比對寫反了）。

---

## 6. 自我檢查

1. 差分測試的「參考答案」為什麼要選 MemKV？
2. 隨機測試和 Day 5 的 flaky test 差在哪裡？為什麼今天的測試失敗一定能重現？
3. 為什麼要把 reopen 和 compact 也當成隨機操作？為什麼它們的機率要設得很低？
4. key 為什麼只從 20 個裡面挑？
5. 一個從來沒失敗過的測試，你怎麼知道它有用？
6. Log KV 最大的兩個限制是什麼？第 2 週的 B+ Tree 會怎麼解決？
