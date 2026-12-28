# Day 9：Slotted page——一頁裡放長度不一的紀錄（新手版）

> 預估時間：3 小時（課表標記為較難的一天）。
> 今天結束時：你有一個 `page.SlottedPage`，能在一頁 4KB 裡放很多筆長短不一的紀錄，每筆有一個穩定的編號（slot）；隨機插入、刪除 1 萬次，內容和空閒空間都算得對。

---

## 0. 今天在做什麼？

昨天的 Pager 能借出一頁 4KB，但它只把那一頁當成 4096 個 byte，不知道裡面放了什麼。今天要決定**一頁裡怎麼放紀錄**。

難處在於紀錄長短不一：

```
"course:db101"            12 bytes
"student:42,name:王小明"   27 bytes
""                         0 bytes
```

如果紀錄都一樣長，第 i 筆就在 `i × 長度`，跟昨天的頁號一樣簡單。長短不一的話，就需要一張「目錄」記住每筆紀錄在哪裡。這就是 **slotted page**，幾乎所有資料庫都用它（PG 的 heap page、SQLite 的 B-tree page、InnoDB 的 page 都是這個想法）。

---

## 1. 觀念

### 1.1 長什麼樣子

```
0         4                                          freeEnd                 4096
┌─────────┬────────┬────────┬────────┬──────────────┬────────┬────────┬────────┐
│ header  │ slot 0 │ slot 1 │ slot 2 │   空閒空間    │ 紀錄 2  │ 紀錄 1  │ 紀錄 0  │
└─────────┴────────┴────────┴────────┴──────────────┴────────┴────────┴────────┘
             slot 陣列往後長 ──►                       ◄── 紀錄從尾端往前長
```

- **header**（4 bytes）：`numSlots`（幾個 slot）、`freeEnd`（紀錄區從哪裡開始）
- **slot 陣列**：每個 slot 4 bytes，記錄一筆紀錄的 `offset`（在頁裡的位置）和 `length`（長度）
- **紀錄**：從頁尾往前放

兩邊往中間長，**空閒空間永遠是中間那一整塊**。不用事先決定「slot 陣列要留多少格」：放很多筆小紀錄，slot 陣列就長；放幾筆大紀錄，紀錄區就大。

```
空閒空間 = freeEnd − (4 + numSlots × 4)
```

### 1.2 為什麼要多一層 slot？——穩定的編號

你可能會想：直接記「紀錄在第幾個 byte」不就好了，為什麼要 slot？

因為**紀錄會搬家**（1.4 節的整理），但外面的人需要一個**不會變的地址**。

- 外面記的是「第 3 頁、slot 2」
- 紀錄搬到哪裡，只要改 slot 2 裡的 offset
- 外面的地址完全不用改

這就是 PG 的 ctid `(3,2)`：第 3 頁、第 2 個 line pointer（PG 把 slot 叫做 line pointer）。PG 的索引裡存的就是 ctid，紀錄在頁內搬家時，索引不用跟著改。

> 一個常見比喻：slot 陣列是圖書館的「索書號目錄」，書（紀錄）可以換書架，目錄改一下就好，讀者手上的索書號不變。

### 1.3 插入：放得下嗎？

插入一筆 `len(rec)` bytes 的紀錄，需要：

| 情況 | 需要的空間 |
|---|---|
| 要開一格新的 slot | `len(rec) + 4` |
| 重用一格刪掉的 slot（1.5 節） | `len(rec)` |

不夠就回傳 `ErrPageFull`，**而且頁面一個 byte 都不能改**。先檢查，再動手。（如果先寫了紀錄才發現放不下，頁面就被弄髒了。）

算一下：100 bytes 的紀錄，一筆要 104 bytes（含 slot），一頁能放 `(4096 − 4) / 104 = 39` 筆，剩 36 bytes。這個數字今天的測試會用到。

一筆紀錄最大能多大？空頁時 `4096 − 4（header）− 4（slot）= 4088` bytes。更大的紀錄一頁放不下，真正的資料庫會切開放到別的頁（PG 叫 TOAST、SQLite 叫 overflow page），我們先不處理。

### 1.4 刪除：只做標記，之後再整理

刪除 slot 1 時，不用急著搬動其他紀錄把洞補起來，那樣每刪一筆就要搬很多 bytes，很慢。只要把 slot 1 的 offset 改成 0，表示「這格是空的」：

```
刪除 slot 1 之前：
│ hdr │ s0 │ s1 │ s2 │      空閒      │ 紀錄2 │ 紀錄1 │ 紀錄0 │

刪除 slot 1 之後：
│ hdr │ s0 │ ✗  │ s2 │      空閒      │ 紀錄2 │ (洞)  │ 紀錄0 │
                                              ↑ bytes 還在，但沒有 slot 指向它
```

> 為什麼 offset = 0 可以代表「已刪除」？因為 0 是 header 的位置，真正的紀錄不可能從 0 開始。跟昨天「頁號 0 代表 free list 結束」是同一個技巧。

刪除留下的**洞**不在中間那塊連續的空閒空間裡，所以 `FreeSpace()` 不會變大。洞多了，就會出現「總共有 2,000 bytes 是空的，但一筆 100 bytes 的紀錄卻放不下」的情況。這叫**碎片（fragmentation）**。

### 1.5 整理（Compact）：把洞擠掉

Compact 把所有活著的紀錄重新緊密排到頁尾，洞就併回中間的空閒空間：

```
整理前：│ hdr │ s0 │ ✗ │ s2 │     空閒     │ 紀錄2 │ (洞) │ 紀錄0 │
整理後：│ hdr │ s0 │ ✗ │ s2 │       空閒（變大了）      │ 紀錄2 │ 紀錄0 │
```

- slot 編號**不變**（s2 還是 s2），只有 slot 裡的 offset 改了
- 已刪除的 slot 還在（s1 還是 ✗），只是之後插入時可以重用它

**小心互相覆蓋**：如果一邊讀一邊往後搬，可能會把還沒讀的紀錄蓋掉。最簡單的做法是先把所有活著的紀錄**複製**出來，再一筆一筆放回去。

PG 也會做這件事，叫 page pruning / defragmentation：在頁面快滿時，順手把同一頁裡的死紀錄空間整理出來。

### 1.6 重用 slot

刪掉的 slot 留著不用，slot 陣列會越長越大。插入時先找有沒有 offset == 0 的 slot，有就重用它，省下 4 bytes。

> 真實世界的細節：PG 不會馬上重用 line pointer。因為索引裡可能還有舊的 ctid 指向它，要等 VACUUM 把索引清乾淨，才能安全重用。我們今天沒有索引，可以直接重用。這個「地址被重用、舊的指標指到別人」的問題，Day 22 做 MVCC 時會再遇到。

### 1.7 跟 Pager 的關係

SlottedPage 只是**在一個 `[]byte` 上操作**，它不知道檔案的存在：

```go
buf := make([]byte, PageSize)
pager.ReadPage(id, buf)       // 從檔案讀進 buf
sp := page.LoadSlottedPage(buf)
sp.Insert([]byte("hello"))    // 改的是 buf
pager.WritePage(id, buf)      // 把 buf 寫回檔案
```

這樣分工的好處是：SlottedPage 的測試完全不用碰檔案，很快；Pager 也不用管頁裡放什麼。`TestSlottedThroughPager` 示範了兩個怎麼一起用。

---

## 2. Go 筆記

### 2.1 `uint16`

一頁只有 4096 bytes，offset 和 length 都不會超過 4096，用 2 bytes 的 `uint16`（最大 65535）就夠了，比 `uint32` 省一半。

```go
binary.LittleEndian.PutUint16(b[0:2], uint16(off))
off := int(binary.LittleEndian.Uint16(b[0:2]))
```

讀出來馬上轉成 `int`，之後做加減法比較不會出錯。小工具 `slot(i)`、`setSlot(i, off, length)`、`numSlots()`、`freeEnd()` 都已經寫好了，直接用。

### 2.2 為什麼 Get 要回傳複本？

```go
return p.buf[off : off+length], nil   // ❌ 直接回傳頁面的一段
```

這樣呼叫的人拿到的 slice 跟頁面**共用同一塊記憶體**（Day 2 學過）。他一改，頁面就被改了；之後 Compact 搬動紀錄，他手上的資料也會突然變成別的東西。所以要複製一份：

```go
out := make([]byte, length)
copy(out, p.buf[off:off+length])
```

或 `bytes.Clone(p.buf[off : off+length])`。`TestGetReturnsCopy` 會檢查這件事。

> 真正的資料庫為了快，常常回傳「指向頁面的 view」，但規定呼叫的人在某段時間內不能改、不能留著用。這要靠 Day 10 的 pin 機制。我們今天先選安全的做法。

### 2.3 `String()` 方法

已經幫你寫好 `func (p *SlottedPage) String() string`，把頁面印成：

```
numSlots=3 freeEnd=4079 freeSpace=4063
  [0] off=4091 len=5 "apple"
  [1] (deleted)
  [2] off=4079 len=6 "cherry"
```

測試出錯看不懂時，加一行 `t.Log("\n" + p.String())` 印出來看。（`go test -v ./page -run TestDump` 可以看到上面這個例子，以及 Compact 之後 cherry 搬到 4085。）

---

## 3. 步驟

檔案：
- [page/slotted.go](../page/slotted.go)：要補 `FreeSpace`、`Insert`、`Get`、`Delete`、`Compact`
- [page/slotted_test.go](../page/slotted_test.go)：7 個範例測試已經寫好，3 個要你寫

### 步驟 1：FreeSpace、Insert（不重用 slot）、Get（40 分鐘）

```powershell
go test ./page -run "TestSlottedEmpty|TestInsertGet|TestGetReturnsCopy|TestInsertFull" -v
```

### 步驟 2：Delete 與重用 slot（30 分鐘）

1. 填 `Delete`
2. 在 `Insert` 開頭加上「找 offset == 0 的 slot 重用」
3. 寫 `TestSlotReuse`

```powershell
go test ./page -run "TestDelete|TestSlottedThroughPager|TestSlotReuse" -v
```

### 步驟 3：Compact（30 分鐘）

填 `Compact`，然後寫 `TestFillDeleteCompact`（課表上的測試：塞滿、刪一半、整理後再塞）。

```powershell
go test ./page -run "TestFillDeleteCompact|TestDump" -v
```

### 步驟 4：隨機測試 1 萬次（40 分鐘）

寫 `TestRandomSlotted`，這是今天的完成標準。做法跟 Day 7 的差分測試一樣：用 `map[int][]byte` 當標準答案。

```powershell
go test ./page -v
```

全部通過（沒有 SKIP）就完成。最後：

```powershell
go vet ./...
```

```powershell
go test ./...
```

### 步驟 5（選做）：看 PG 真正的頁

如果你手邊有 PG（例如你的選課系統），可以看看真正的 slotted page。需要有權限建立 extension（通常要 superuser，在自己電腦的 PG 上做）。

```sql
CREATE EXTENSION IF NOT EXISTS pageinspect;

SELECT lp, lp_off, lp_len, t_xmin, t_xmax
FROM heap_page_items(get_raw_page('courses', 0));
```

把 `courses` 換成你自己的表名。每一列就是第 0 頁的一個 slot：

| 欄位 | 對照今天 |
|---|---|
| `lp` | slot 編號（PG 從 1 開始） |
| `lp_off` | offset。你會看到數字很大、越來越小：紀錄從頁尾往前長 |
| `lp_len` | length |
| `t_xmin`、`t_xmax` | 紀錄的 header：誰新增了它、誰刪除（或鎖住）了它 |

試試看：`DELETE` 一列後再查一次，那個 lp 還在，只是 `t_xmax` 有值了。這就是 1.4 節的「只做標記」。**記住 `t_xmax`**：Day 29 會看到，PG 的列鎖（`SELECT … FOR UPDATE`）就是寫在這裡。這正是你面試被問的「兩個人同時選同一堂課，資料庫怎麼鎖」的答案的一部分。

### 步驟 6：NOTES

在 `NOTES.md` 寫 Day 9：做了什麼、`TestRandomSlotted` 的統計（可以用 `t.Logf` 印出插入幾次、放不下幾次）、還不懂的地方。

---

## 4. 提示

### 提示 1：Insert（不重用）

```go
n := p.numSlots()
need := len(rec) + slotSize
if need > p.FreeSpace() {
	return 0, ErrPageFull
}
off := p.freeEnd() - len(rec)
copy(p.buf[off:], rec)
p.setFreeEnd(off)
p.setNumSlots(n + 1)
p.setSlot(n, off, len(rec))
return n, nil
```

注意順序：新 slot 佔用的 4 bytes 在 slot 陣列尾端，已經算在 `need` 裡了，所以檢查通過後，slot 陣列多長 4 bytes 也不會撞到紀錄。

### 提示 2：Get 的檢查順序

先檢查範圍（`slot < 0 || slot >= p.numSlots()`），再呼叫 `p.slot(slot)`。反過來的話，`slot` 太大時 `p.slot` 會讀到 slot 陣列外面的 bytes（可能是空閒空間裡的垃圾），甚至讀出頁面外面而 panic。

### 提示 3：重用 slot

```go
slot := -1
for i := 0; i < n; i++ {
	if off, _ := p.slot(i); off == 0 {
		slot = i
		break
	}
}
need := len(rec)
if slot < 0 {
	need += slotSize   // 沒有可以重用的，才要多付一格 slot
}
```

後面寫完紀錄後：`slot < 0` 才要 `slot = n` 和 `setNumSlots(n + 1)`。

### 提示 4：Compact

```go
n := p.numSlots()
recs := make([][]byte, n)
live := make([]bool, n)
for i := 0; i < n; i++ {
	if off, length := p.slot(i); off != 0 {
		recs[i] = bytes.Clone(p.buf[off : off+length])
		live[i] = true
	}
}
end := PageSize
for i := 0; i < n; i++ {
	if !live[i] { continue }
	end -= len(recs[i])
	// 複製到 buf[end:]，更新 slot i 的 offset
}
p.setFreeEnd(end)
```

記得 import `"bytes"`。

### 提示 5：TestFillDeleteCompact 的數字

- 塞滿：39 筆，剩 36 bytes（1.3 節）
- 刪掉 20 筆偶數 slot：洞共 2,000 bytes，但 `FreeSpace()` 還是 36，所以 100 bytes 放不下
- Compact 後：`FreeSpace() = 36 + 2000 = 2036`
- 再塞：每筆重用一個偶數 slot，只要 100 bytes，20 筆用掉 2,000，剩 36，再下一筆要 104，放不下 → 剛好 20 筆

### 提示 6：TestRandomSlotted 怎麼挑「一筆活著的」來刪

map 沒辦法直接隨機挑，先把 key 收集成 slice：

```go
slots := make([]int, 0, len(model))
for s := range model {
	slots = append(slots, s)
}
slices.Sort(slots) // 需要 import "slices"
s := slots[rng.Intn(len(slots))]
```

> 為什麼要排序？Go 的 map 每次走訪的順序都不一樣，就算 seed 相同，`slots` 的順序也會變，挑到的就不是同一筆，測試失敗時就沒辦法重現。先排序，同一個 seed 才會每次都做一模一樣的事（Day 7 的 1.1 節）。

---

## 5. 加分題

1. **Insert 自動整理**：空間不夠、但「空閒 + 洞」加起來夠的時候，Insert 自己先 Compact 再插入。要怎麼知道洞有多大？（提示：可以在 header 多記一個欄位，或是每次掃一遍 slot。）
2. **縮短 slot 陣列**：刪掉的如果是最後幾個 slot，可以直接把 numSlots 減少，空閒空間就多了。
3. **Update**：原地更新一筆紀錄，長度變短時直接蓋；變長時呢？
4. **PG 的 HOT update**：查查看 PG 的「Heap-Only Tuple」，它跟今天的 slot 間接層有什麼關係？

---

## 6. 自我檢查

- slot 陣列和紀錄為什麼要從兩端往中間長？
- 為什麼外面要用 slot 編號，而不是直接用 offset 當地址？
- 刪除為什麼只做標記？標記用什麼表示？
- 什麼是碎片？為什麼 `FreeSpace()` 在刪除後不會變大？
- Compact 會改變什麼、不會改變什麼？
- 為什麼 Insert 遇到 ErrPageFull 時，頁面一個 byte 都不能改？
- PG 的 ctid `(3,2)` 現在你兩半都做過了：分別對應哪一天的什麼東西？
