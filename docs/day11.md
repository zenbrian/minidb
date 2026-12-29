# Day 11：B+ Tree 理論與節點格式（新手版）

> 預估時間：2.5 小時。
> 今天結束時：你知道為什麼磁碟上的索引幾乎都是 B+ Tree，並且有一個 `node`，能編碼成一頁、從一頁解碼回來，還能在節點裡用二分搜尋找 key。

---

## 0. 今天在做什麼？

到昨天為止，要找一筆資料得先知道地址：「第 4 頁、第 1 個 slot」。但使用者只會說「我要 `course:db101`」。從 key 找到資料，就是**索引**的工作。

Week 1 的 LogKV 用記憶體裡的 hash map 當索引，它有兩個問題：

| 問題 | 原因 |
|---|---|
| 所有 key 都要放得進記憶體 | map 在記憶體裡 |
| `SCAN a..c` 要掃過全部的 key | hash 沒有順序 |

B+ Tree 兩個都解決：它存在磁碟的頁裡，而且 key 是排好序的。今天只做**一個節點**。明天開始把節點接成一棵樹。

---

## 1. 觀念

### 1.1 為什麼不用二元搜尋樹？

二元樹每個節點只有 2 個子節點，100 萬筆資料大約有 20 層。如果每一層都在磁碟上不同的頁，查一筆要讀 20 頁。

Day 8 學過，讀磁碟的單位是一頁。**既然一次一定會讀 4KB，就把 4KB 塞滿 key**，讓一次讀取就排除掉大部分的資料。

### 1.2 扇出（fanout）：樹為什麼這麼矮

一個內部節點有幾個子節點，叫做**扇出**。扇出 200 的話：

```
第 1 層：        1 個節點（根）
第 2 層：      200 個節點
第 3 層：   40,000 個節點（葉），每個放 200 筆 → 800 萬筆
```

**800 萬筆資料，只要讀 3 頁**。而且根節點每次都會用到，幾乎一定在 Buffer Pool 裡，實際讀磁碟的次數更少。

步驟 6 會算出你自己的格式扇出是多少。

### 1.3 內部節點和葉節點

```
                 內部節點（只負責指路）
              ┌───────────────────────┐
              │ (頁 3) "g" (頁 5) "p" (頁 8) │
              └───┬───────┬─────────┬─┘
         key < "g"│  "g" ≤ key < "p" │ key ≥ "p"
                  ▼       ▼         ▼
   葉（頁 3）            葉（頁 5）           葉（頁 8）
 ┌──────────────┐ next ┌───────────┐ next ┌───────────┐ next
 │apple  banana │ ───► │grape  kiwi│ ───► │pear  plum │ ───► 0（沒有了）
 └──────────────┘      └───────────┘      └───────────┘
```

- **內部節點**：只有 key 和子節點的頁號，沒有 value。它的 key 叫**分隔 key**，像路標：「比 g 小的往左」。
- **葉節點**：真正的 key 和 value 都在這裡。
- **`next`**：葉節點記著右邊鄰居的頁號。範圍查詢找到起點後，沿著 `next` 一直往右就好，不用回到上面。Day 15 的 SCAN 就靠它。

> **B Tree 和 B+ Tree 差在哪？** B Tree 的內部節點也放 value。B+ Tree 把 value 全部移到葉節點，內部節點就能塞更多 key，扇出更大、樹更矮，範圍查詢也更順。

### 1.4 n 個 key，n + 1 個子節點

2 個路標把路分成 3 段，所以內部節點**子節點永遠比 key 多一個**：

```
children[0]  keys[0]  children[1]  keys[1]  children[2]
   頁 3        "g"       頁 5        "p"       頁 8
```

記住：`children[i]` 在 `keys[i]` 的左邊，`children[i+1]` 在右邊。這個「多一個」是 B+ Tree 最容易寫錯的地方。

### 1.5 剛好等於分隔 key，往哪走？

找 `"g"` 的時候，要去頁 3 還是頁 5？我們規定：**等於就往右**。分隔 key 的意思是「右邊子樹裡的 key 都 ≥ 我」。

```
找 "a" → children[0]（頁 3）
找 "g" → children[1]（頁 5）   ← 等於，往右
找 "h" → children[1]（頁 5）
找 "z" → children[2]（頁 8）
```

這個規定要從頭到尾一致。Day 13 分裂時，會把右半邊的第一個 key 當成分隔 key，跟這裡剛好配合。如果一邊規定往左、一邊規定往右，剛好等於分隔 key 的資料就會「明明存進去了，卻找不到」。

### 1.6 節點在頁裡的格式

```
0        12              12 + 2×nkeys
┌────────┬───────────────┬────────┬────────┬─────┬──────────┐
│ header │ offset 陣列    │ cell 0 │ cell 1 │ ... │ 0 0 0 0  │
└────────┴───────────────┴────────┴────────┴─────┴──────────┘
             │  └──────────────────▲
             └────────────▲
```

**header（12 bytes）**

| 位置 | 欄位 | 說明 |
|---|---|---|
| 0 | type（1） | 1 = 內部節點，2 = 葉節點 |
| 1 | 保留（1） | 0 |
| 2 | nkeys（2） | 有幾個 key |
| 4 | next（4） | 葉節點：右邊兄弟的頁號 |
| 8 | first（4） | 內部節點：最左邊的子節點 `children[0]` |

**cell**（一個 key 的資料）

| | 格式 |
|---|---|
| 葉節點 | `klen(2) vlen(2) key value` |
| 內部節點 | `klen(2) child(4) key`，child 是**右邊**的子節點 `children[i+1]` |

多出來的那個 `children[0]` 沒有對應的 key，所以放在 header 的 `first`。

看起來很像 Day 9 的 slotted page：offset 陣列就是 slot 陣列。差別在於 slotted page 的編號要穩定、不能動；這裡的順序就是 key 的大小順序，插入時後面的都要往後移。

> **type 為什麼從 1 開始？** 還記得當機後磁碟上會留下「全部是 0」的頁嗎？它的 type 是 0，`decode` 馬上就能認出「這不是節點」，而不是當成一個空節點繼續用。

### 1.7 今天的做法：解碼 → 修改 → 整頁重寫

```
頁（[]byte）── decode ──► node（Go 的 slice）── 修改 ──► encode ──► 頁
```

節點變成 Go 的 slice 後，插入、分裂都是普通的 slice 操作，Day 12、13 會輕鬆很多。

代價是慢：每次都要把整個節點複製出來。真正的資料庫會利用 offset 陣列，**直接在頁的 bytes 上做二分搜尋**：第 i 個 key 在哪裡，看 offset 陣列第 i 格就知道，不用解開其他的 key。我量過一個 145 個 key 的節點：

| 做法 | 找一個 key |
|---|---|
| 先 decode 再搜尋 | 約 8.7 µs |
| 直接在頁上搜尋 | 約 0.04 µs |

差了約 200 倍。我們先選好寫、好懂的做法，格式已經替快的做法準備好了（加分題 1）。

### 1.8 真實資料庫怎麼用 B+ Tree

| | 葉節點放什麼 | 用主鍵查一筆 |
|---|---|---|
| **InnoDB（叢集索引）** | 整列資料。表本身就是一棵主鍵 B+ Tree | 走完樹就拿到 |
| **PG（heap + 索引）** | ctid，例如 `(3,2)` | 走完樹拿到 ctid，再去 heap 讀那一頁 |

PG 的 ctid 就是 Day 9 的「頁號 + slot」。所以你前幾天做的 slotted page 是 PG 的**表**，今天做的是 PG 的**索引**。

**跟你的面試題有關**：`UNIQUE(student_id, course_id)` 怎麼擋住重複選課？PG 會在這個索引的 B+ Tree 裡走到對應的葉節點，看那個 key 是不是已經存在。兩個人同時插入一樣的 key，會走到**同一個葉節點**，所以資料庫在那裡就能發現衝突。

---

## 2. Go 筆記

### 2.1 `bytes.Compare`

```go
bytes.Compare(a, b)   // a < b 回傳 -1，相等回傳 0，a > b 回傳 1
```

從第一個 byte 開始比，跟字典的順序一樣：`"a" < "ab" < "b"`。**不是比長度**。

也因為這樣，`"10" < "9"`（`'1'` 比 `'9'` 小）。數字當 key 時要補零（`"0009"`），或存成 big-endian 的 bytes。

### 2.2 二分搜尋：找「第一個 ≥ key 的位置」

這叫 **lower bound**，比「找到或找不到」更有用：

- 找到了：就是它的位置
- 找不到：就是「應該插入的位置」，Day 12 直接拿來用

用左閉右開的區間 `[lo, hi)`，最不容易錯：

```
答案一定在 lo..hi 之間
lo == hi 時，就是答案
```

標準函式庫有 `sort.Search` 和 `slices.BinarySearchFunc`，做的是同一件事。今天自己寫一次。

### 2.3 `copy` 會回傳複製了幾個 bytes

```go
pos += copy(buf[pos:], key)   // 複製，同時把 pos 往後移
```

### 2.4 decode 為什麼要複製？

`f.Data()` 是 Buffer Pool 的 frame。`UnpinPage` 之後，那一格可能換成別的頁。如果 `node.keys[0]` 還指著那塊記憶體，它就會突然變成別的內容。所以用 `bytes.Clone`，解完馬上就能 unpin。

---

## 3. 步驟

檔案：
- [btree/node.go](../btree/node.go)：要補 `size`、`encode`、`decode`、`search`、`childIndex`
- [btree/node_test.go](../btree/node_test.go)：8 個範例測試已經寫好，3 個要你寫

> 一開始測試都會失敗，是正常的。每個步驟只跑那一步的測試。

### 步驟 1：size（10 分鐘）

```powershell
go test ./btree -run "TestNodeSize" -v
```

### 步驟 2：encode（35 分鐘）

`TestEncodeBytes` 會逐個 byte 檢查。失敗時把「得到」和「預期」兩行對齊，找第一個不同的 byte，再對照 1.6 節的表。

```powershell
go test ./btree -run "TestEncodeBytes|TestEncodeFull" -v
```

### 步驟 3：decode（35 分鐘）

先寫正常的情況（`TestRoundTrip` 通過），再加上各種檢查（`TestDecodeRejects`）。

```powershell
go test ./btree -run "TestRoundTrip|TestDecode|TestNodeThroughPool" -v
```

`TestNodeThroughPool` 會把節點放進你 Day 10 的 Buffer Pool，換出去再讀回來。

### 步驟 4：search（20 分鐘）

```powershell
go test ./btree -run "TestSearch" -v
```

### 步驟 5：childIndex（15 分鐘）

填 `childIndex`，再寫 `TestChildIndex`。

```powershell
go test ./btree -run "TestChildIndex" -v
```

### 步驟 6：算扇出（15 分鐘）

**先用紙筆算**，再寫 `TestFanout` 驗證。4KB 的頁、key 20 bytes 時，一個內部節點能放幾個 key？

```powershell
go test ./btree -run "TestFanout" -v
```

### 步驟 7：隨機測試（25 分鐘）

寫 `TestRandomNodes`，這是今天的完成標準。

```powershell
go test ./btree -v
```

全部通過、沒有 SKIP 就完成。把 `errTODO` 那一行刪掉，最後：

```powershell
go vet ./...
```

```powershell
go test ./...
```

### 步驟 8（選做）：看 PG 的 B+ Tree

需要 `pageinspect`（Day 9 裝過的話就有了），把 `courses_pkey` 換成你的主鍵索引名稱：

```sql
CREATE EXTENSION IF NOT EXISTS pageinspect;

SELECT root, level FROM bt_metap('courses_pkey');

SELECT type, live_items, avg_item_size, free_size, btpo_prev, btpo_next
FROM bt_page_stats('courses_pkey', 1);
```

- `level`：根在第幾層，葉節點是第 0 層。`level = 2` 就是 3 層的樹。小表的 `level` 會是 0，代表根本身就是葉節點
- `live_items`：這一頁有幾個項目
- `btpo_next`：右邊兄弟的頁號，就是你的 `next`。PG 還多了 `btpo_prev`，可以往左走

### 步驟 9：NOTES

在 `NOTES.md` 寫 Day 11：做了什麼、你算出的扇出和三層能放幾筆、還不懂的地方。

---

## 4. 提示

### 提示 1：encode

```go
pos := nodeHeaderSize + len(n.keys)*offsetSize
for i, k := range n.keys {
	le.PutUint16(buf[nodeHeaderSize+i*offsetSize:], uint16(pos))
	le.PutUint16(buf[pos:], uint16(len(k)))
	if n.leaf {
		// buf[pos+2:] 寫 vlen，pos 移過 cell header，再 copy key 和 value
	} else {
		// buf[pos+2:] 寫 children[i+1]（4 bytes），pos 移過 cell header，再 copy key
	}
}
```

忘記 `clear(buf)` 的話，頁尾會留著上一次的內容。雖然 decode 不會讀到，但同樣的節點會編碼出不同的 bytes，除錯時很難比對。

### 提示 2：decode 的檢查

原則：**每次要讀 `buf[x:y]` 之前，先確定 `y <= len(buf)`**。一個 cell 要檢查兩次：

```go
off := int(le.Uint16(buf[nodeHeaderSize+i*offsetSize:]))
// 1. cell 的 header 有沒有超出頁面？off 有沒有指到 offset 陣列裡面？
klen := int(le.Uint16(buf[off:]))
// 2. 加上 klen（和 vlen）之後，有沒有超出頁面？
```

第 1 次檢查要在讀 `klen` 之前，不然讀 `klen` 本身就會 panic。葉節點和內部節點的 cell header 大小不同（4 和 6）。

先把讀出來的 `uint16` 轉成 `int` 再相加。直接用 `uint16` 相加，超過 65535 會繞回很小的數字，檢查就失效了。

### 提示 3：search

```go
lo, hi := 0, len(n.keys)
for lo < hi {
	mid := lo + (hi-lo)/2
	if /* keys[mid] < key */ {
		lo = mid + 1   // mid 太小，答案在右邊
	} else {
		hi = mid       // mid 可能就是答案，要留著
	}
}
// lo 就是答案。found 要先確定 lo < len(n.keys)，再比較是否相等
```

`hi` 從 `len(n.keys)` 開始，不是 `len(n.keys)-1`，因為答案可能是「比全部都大」。

### 提示 4：TestRandomNodes

產生隨機的 bytes 時，只用少數幾個字母（例如 a～d），才容易出現「剛好相等」和「前面都一樣」的情況：

```go
randBytes := func(max int) []byte {
	b := make([]byte, rng.Intn(max+1))
	for i := range b {
		b[i] = byte('a' + rng.Intn(4))
	}
	return b
}
```

排序和去掉重複：

```go
slices.SortFunc(n.keys, bytes.Compare)
n.keys = slices.CompactFunc(n.keys, bytes.Equal)
```

記得**去掉重複之後**，才決定要幾個 value 和 children。

「從頭一個一個找」的版本，就是今天的標準答案：

```go
i := 0
for i < len(n.keys) && bytes.Compare(n.keys[i], q) < 0 {
	i++
}
```

### 提示 5：扇出的算法（先自己算再看）

內部節點一個 key 要付：offset 2 + cell header 6 + key 20 = 28 bytes。

```
(4096 − 12) / 28 = 145 個 key → 146 個子節點
```

葉節點（value 100 bytes）一筆要付 2 + 4 + 20 + 100 = 126 bytes，一頁 32 筆。三層的樹：

```
146 × 146 × 32 ≈ 68 萬筆
```

---

## 5. 加分題

1. **直接在頁上搜尋**：寫 `searchPage(buf, key)`，不 decode，只靠 offset 陣列做二分搜尋。用 benchmark 跟 `decode` + `search` 比較，看看是不是也差 100 倍以上。
2. **key 越短，樹越矮**：把 key 換成 100 bytes，扇出剩多少？這就是「主鍵不要用太長的字串」的原因之一。
3. **前綴壓縮**：`course:db101`、`course:db102` 前面都一樣，每個都存一次很浪費。可以怎麼改格式？（PG 和 InnoDB 都有類似的做法。）
4. **截短分隔 key**：左邊最大是 `"banana"`、右邊最小是 `"grape"`，分隔 key 一定要是 `"grape"` 嗎？`"g"` 可不可以？

---

## 6. 自我檢查

- 為什麼磁碟上的索引用 B+ Tree，不用二元樹？
- 扇出是什麼？為什麼扇出大，樹就矮？
- 內部節點和葉節點各放什麼？為什麼 value 只放在葉節點？
- 為什麼內部節點的子節點比 key 多一個？多的那一個存在哪裡？
- 找的 key 剛好等於分隔 key，往哪邊走？不一致會怎樣？
- `search` 找不到時，回傳的位置有什麼用？
- decode 為什麼要複製 key 和 value？
- PG 的索引葉節點裡放的是什麼？跟 Day 9 有什麼關係？
