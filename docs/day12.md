# Day 12：搜尋與不分裂的插入（新手版）

> 預估時間：2.5 小時。
> 今天結束時：你有一棵真的存在磁碟上的 B+ Tree，可以 `Get` 和 `Put`，關掉再打開資料還在。葉節點滿了會回傳錯誤，明天再解決。

---

## 0. 今天在做什麼？

昨天做好了**一個節點**。動畫頁面的情境「從 key 找到紀錄」，就是把「找節點 → 換下一頁」重複做，一直到葉節點。今天要把這個迴圈寫成程式。

```
Tree          ← 今天：從根走到葉，Get / Put
node          ← Day 11：一頁的格式、節點內搜尋
Buffer Pool   ← Day 10：FetchPage / UnpinPage
Pager         ← Day 8：讀寫檔案、記住 root
```

---

## 1. 觀念

### 1.1 從根走到葉

找 `"n"`：

```
                      ┌─────┐
  第 1 步：讀根        │  m  │      n ≥ m → 往右
                      └┬───┬┘
              ┌───────┘   └───────┐
           ┌──┴──┐             ┌──┴──┐
  第 2 步： │  g  │             │  t  │   n < t → 往左
           └┬───┬┘             └┬───┬┘
         ┌──┘   └──┐         ┌──┘   └──┐
      ┌──┴──┐   ┌──┴──┐   ┌──┴──┐   ┌──┴──┐
      │ a c │→  │ g i │→  │ m p │→  │ t x │
      └─────┘   └─────┘   └─────┘   └─────┘
                             ▲ 第 3 步：葉節點裡沒有 n → ErrNotFound
```

- 內部節點裡沒有 `"n"` 不代表不存在，它只是路標。**只有葉節點說了算**。
- 反過來，就算在內部節點看到 `"m"`，也要繼續走到葉節點才拿得到 value。

### 1.2 根在哪裡？

根節點的頁號存在第 0 頁（meta 頁）的 `root` 欄位。你在 Day 8 已經寫好 `Root()` 和 `SetRoot()` 了。

- `root == 0`：還沒有樹。建立一個**空的葉節點**當根
- `root != 0`：直接用

一棵只有一個葉節點的樹，根就是葉。這是合法的，資料少的時候都長這樣。

**建立的順序很重要。** `SetRoot` 會馬上寫到檔案，但 `NewPage` 拿到的頁只在記憶體裡：

```
❌ SetRoot(1) → 當機
   檔案：meta 說「根在第 1 頁」，但第 1 頁全部是 0
   再打開：ErrBadNode，資料庫打不開

✅ 先把第 1 頁寫到磁碟 → 再 SetRoot(1)
   中間當機：meta 的 root 還是 0，重建一次就好，只浪費一頁
```

**先寫資料，最後才寫指向它的指標。** Day 6 的 Compaction 也是一樣的道理：新檔案寫好了，最後才 rename。

> 這裡只考慮「程式當掉」。真的斷電的話，作業系統可能還沒把資料寫進硬碟，要靠 fsync 和第 18 天的 WAL。

### 1.3 有借有還：withPage

Day 10 說過，借了頁不還，那一格就永遠不能換出。看看忘記還是怎麼發生的：

```go
f, err := t.pool.FetchPage(id)
if err != nil {
	return err
}
n, err := decode(f.Data())
if err != nil {
	return err      // ← 忘了 Unpin！只有遇到壞掉的頁才會發生，平常測不出來
}
t.pool.UnpinPage(id, false)
```

每多一個 `return`，就多一個忘記的機會。解決方法是**把「借」和「還」寫在同一個地方**：

```go
t.withPage(id, func(buf []byte) (dirty bool, err error) {
	// 在這裡用 buf，想從哪裡 return 都可以
})
```

`withPage` 負責借和還，你只要專心處理 `buf`。很多資料庫的程式碼都有類似的設計。

### 1.4 一次只借一頁

`readNode` 解碼（複製）完就把頁還回去，才去讀下一層。所以**就算 Buffer Pool 只有 1 格，也能走完任何高度的樹**。`TestGet` 就是用 1 格來測的。

不過能走完不代表走得快。我用測試裡那棵三層的樹（共 7 頁），隨機 `Get` 一萬次：

| frame 數 | 每次 Get 讀幾次磁碟 |
|---|---|
| 1 | 3.00 |
| 2 | 3.00 |
| 3 | 1.25 |
| 4 | 1.16 |
| 7 | 0 |

為什麼 2 格跟 1 格一樣差？每次都是「根 → 中間 → 葉」，要再用到根的時候，中間隔了兩頁，根早就被 LRU 換出去了。格子夠多之後，**根每次都會用到，所以會一直留在記憶體裡**。

### 1.5 Put：讀 → 改 → 寫

```
findLeaf(key) → 葉節點的頁號和內容
  search(key)
    找到   → 換掉 vals[i]
    沒找到 → 在第 i 個位置插入（Day 11 的 lower bound 直接拿來用）
  writeNode(同一頁)
```

整棵樹**只有一個葉節點會變**。內部節點完全不用動，因為新的 key 本來就在這個葉的範圍裡。

放不下時 `encode` 會回傳 `ErrNodeFull`，頁一個 byte 都不會變，所以樹還是好好的。這就是昨天要求「先檢查大小、再改 buf」的原因。

### 1.6 跟你的面試題有關：兩個人同時 Put

`Put` 是「讀 → 改 → 寫」三步，中間沒有任何保護：

```
A：讀葉節點 [a, m]
B：讀葉節點 [a, m]
A：插入 c，寫回 [a, c, m]
B：插入 g，寫回 [a, g, m]     ← c 不見了，而且 A 早就收到「成功」
```

這叫 **lost update（更新遺失）**。我開 100 個 goroutine 各 Put 一個不同的 key，跑了 8 輪：每輪有 **32～65 筆「回傳成功卻不見了」**，另外還有 26～39 筆讀到別人寫到一半的頁，直接回傳錯誤。

你的 Buffer Pool 有 mutex，為什麼還是會這樣？因為它只保護自己的帳本（哪一頁在哪一格），**不保護頁裡的內容**，更不保護「讀和寫之間不能有別人插進來」。

選課系統的「檢查名額 → 名額減一」也是讀 → 改 → 寫，問題一模一樣。真正的資料庫靠鎖來解決，第 25 天會做。今天先約定：**一次只有一個 goroutine 用這棵樹**。

---

## 2. Go 筆記

### 2.1 把函式當參數傳

```go
func (t *Tree) withPage(id page.PageID, fn func(buf []byte) (dirty bool, err error)) error
```

`fn` 的型別是「吃一個 `[]byte`、回傳 `bool` 和 `error` 的函式」。呼叫時直接寫一個匿名函式。

匿名函式可以改外面的變數，`readNode` 就是靠這個把 `n` 帶出來：

```go
var n *node
err := t.withPage(id, func(buf []byte) (bool, error) {
	var err error
	n, err = decode(buf)   // 用 = 不是 :=，才會改到外面的 n
	return false, err
})
```

寫成 `n, err := decode(buf)` 的話，會在裡面建立一個新的 `n`，外面的還是 `nil`。

### 2.2 `slices.Insert`

```go
s := []string{"a", "c"}
s = slices.Insert(s, 1, "b")   // [a b c]
s = slices.Insert(s, 3, "d")   // 位置等於長度 = 放到最後面
```

一定要把結果存回去，跟 `append` 一樣。

### 2.3 `for range 32`

Go 1.22 開始可以直接寫「重複 32 次」，不需要 `i`：

```go
for range maxDepth {
```

---

## 3. 步驟

檔案：
- [btree/tree.go](../btree/tree.go)：要補 `withPage`、`writeNode`、`Open`、`findLeaf`、`Get`、`Put`
- [btree/tree_test.go](../btree/tree_test.go)：7 個範例測試已經寫好，3 個要你寫

測試用的 `env` 把樹和底下每一層包在一起。常用的有 `e.put`、`e.want`、`e.wantMissing`、`e.reopen`。用 `newEnv` 建立的測試，**結束時會自動檢查有沒有頁借了沒還**。

### 步驟 1：withPage（20 分鐘）

```powershell
go test ./btree -run "TestWithPage" -v
```

### 步驟 2：writeNode（10 分鐘）

先看已經寫好的 `readNode`，再照著寫。

```powershell
go test ./btree -run "TestWriteNode" -v
```

### 步驟 3：Open（20 分鐘）

```powershell
go test ./btree -run "TestOpen" -v
```

會跑兩個測試。`TestOpenCrash` 模擬剛建好樹就當機，順序寫反了就會失敗。

### 步驟 4：findLeaf 和 Get（25 分鐘）

`Get` 要 import `"minidb"`（`ErrNotFound` 在那裡）。

```powershell
go test ./btree -run "TestGet" -v
```

### 步驟 5：Put（20 分鐘）

要 import `"slices"`。

```powershell
go test ./btree -run "TestPut$" -v
```

### 步驟 6：在三層的樹裡 Put（15 分鐘）

寫 `TestPutThreeLevels`。

> 前面的 `TestPut` 只有一個葉節點，根就是葉。如果 `Put` 不小心永遠寫到根那一頁，它**測不出來**，要靠你這個測試抓。

```powershell
go test ./btree -run "TestPutThreeLevels" -v
```

### 步驟 7：葉節點滿了（15 分鐘）

寫 `TestPutFull`。

```powershell
go test ./btree -run "TestPutFull" -v
```

### 步驟 8：隨機測試（25 分鐘）

寫 `TestRandomTree`，這是今天的完成標準。

```powershell
go test ./btree -v
```

全部通過、沒有 SKIP 就完成。把 `errTODO` 刪掉，最後：

```powershell
go vet ./...
```

```powershell
go test ./...
```

### 步驟 9（選做）：看 PG 做一樣的事

小表 PG 會覺得整張掃過更快，所以先建一張大一點的：

```sql
CREATE TABLE day12 AS SELECT i AS id, 'course ' || i AS name FROM generate_series(1, 100000) i;
ALTER TABLE day12 ADD PRIMARY KEY (id);
ANALYZE day12;

EXPLAIN (ANALYZE, BUFFERS) SELECT * FROM day12 WHERE id = 42;
```

看兩個地方：

- `Index Scan using day12_pkey`：從根走到葉，就是你的 `findLeaf`
- `Buffers: shared hit=…`：這次查詢總共碰了幾頁。10 萬筆的索引有 2 層（`bt_metap` 的 `level` 是 1），加上去表裡讀那一筆的 1 頁，大約是 3

看完可以刪掉：

```sql
DROP TABLE day12;
```

### 步驟 10：NOTES

在 `NOTES.md` 寫 Day 12：做了什麼、`TestRandomTree` 印出來的統計、還不懂的地方。

---

## 4. 提示

### 提示 1：withPage

```go
dirty, err := fn(f.Data())
if uerr := t.pool.UnpinPage(id, dirty); err == nil {
	err = uerr
}
return err
```

`UnpinPage` 每次都會執行，但只有在 `fn` 沒出錯時，才會用它的錯誤。這樣**先發生的錯誤不會被蓋掉**。

### 提示 2：Open

這裡不能用 `withPage`，因為 `NewPage` 已經幫你 pin 好了，再 `FetchPage` 就會變成 pin 兩次。要自己還：

```go
f, err := pool.NewPage()
if err != nil {
	return nil, err
}
id := f.ID()   // 先記下來，還了之後就不要再碰 f
```

空的葉節點就是 `&node{leaf: true}`。`dirty` 要傳 `true`，不然 `FlushPage` 會覺得沒改過、什麼都不寫。

### 提示 3：findLeaf

```go
id := t.root
for range maxDepth {
	n, err := t.readNode(id)
	// 出錯 → 回傳
	// n.leaf → 回傳 id 和 n
	id = /* childIndex 告訴你走第幾個子節點 */
}
```

### 提示 4：Put

```go
i, found := n.search(key)
if found {
	n.vals[i] = value
} else {
	n.keys = slices.Insert(n.keys, i, key)
	// vals 也要在一樣的位置插入
}
```

寫回去時，用 `findLeaf` 給你的頁號，不是 `t.root`。

不用 `bytes.Clone(key)`：`encode` 會把內容複製到頁裡，`n` 用完就丟了。（Week 1 的 MemKV 需要，因為 map 會一直留著它。）

### 提示 5：TestRandomTree 的骨架

```go
rng := rand.New(rand.NewSource(1))
randKey := func() string { return fmt.Sprintf("%c%d", 'a'+rng.Intn(26), rng.Intn(8)) } // 208 種
for step := range 20_000 {
	if rng.Intn(2) == 0 {
		// Put，value 長度 0～149
	} else {
		// Get：model 裡有就 e.want，沒有就 e.wantMissing
	}
	if step%500 == 499 {
		e.reopen(true)
	}
	if t.Failed() {
		t.Fatalf("第 %d 步出錯", step)   // e.want 只會記錯誤，不會停。這裡停下來，才不會印出幾千行
	}
}
```

value 要夠長，才會真的碰到 `ErrNodeFull`。我的版本大約發生 1,000 次；如果你的是 0 次，代表這種情況沒有測到。

---

## 5. 加分題

1. **panic 也要還**：`fn` 裡面 panic 的話，`withPage` 就不會 unpin。改用 `defer` 可以怎麼寫？想想看：如果沒有 `withPage`，直接在 `findLeaf` 的迴圈裡寫 `defer UnpinPage`，會發生什麼事？
2. **親眼看到更新遺失**：開 100 個 goroutine，各 Put 一個不同的 key，等它們都做完，數一數有幾個「回傳 nil 卻查不到」。再替 `Tree` 加一把 `sync.Mutex`，結果會變成怎樣？
3. **讀寫鎖**：全部用一把大鎖，兩個人同時 `Get` 也要排隊。`sync.RWMutex` 可以怎麼改善？
4. **頁數統計**：用 `e.pool.Stats()` 量一次 `Put` 要借幾頁。為什麼比 `Get` 多 1？

---

## 6. 自我檢查

- 為什麼在內部節點看到 key，還是要走到葉節點？
- 根節點的頁號存在哪裡？樹是空的時候，根是什麼？
- 為什麼要先把根頁寫到磁碟，才能 `SetRoot`？
- `withPage` 解決了什麼問題？
- 為什麼 Buffer Pool 只有 1 格也能走完三層的樹？
- 2 格的時候，為什麼根節點每次都要重新讀？
- `Put` 之後，有幾個節點會變？
- Buffer Pool 有 mutex，為什麼兩個人同時 `Put` 還是會弄丟資料？這跟選課系統有什麼關係？
