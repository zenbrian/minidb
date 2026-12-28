# Day 10：Buffer Pool——決定哪些頁留在記憶體（新手版）

> 預估時間：3 小時（課表標記為較難的一天）。
> 今天結束時：你有一個 `buffer.Pool`，只用 10 格記憶體就能正確地隨機讀寫 100 頁；改過的頁會在換出時寫回磁碟；有人忘記歸還頁，測試會抓到。

---

## 0. 今天在做什麼？

Day 8 的 Pager 每次 `ReadPage` 都跟作業系統要一次資料。但資料庫常常反覆用同樣幾頁（例如 B+ Tree 的根節點，**每次**查詢都要讀它），每次都重讀很浪費。

最簡單的想法是「讀過的頁都留在記憶體」，但資料庫可能有 100 GB，記憶體只有 16 GB。所以需要一個東西來管理**有限的格子**：

```
        你的程式（之後是 B+ Tree）
              │  FetchPage(7) / UnpinPage(7, dirty)
              ▼
┌──────────── Buffer Pool ────────────┐
│  frame 0     frame 1     frame 2    │   ← 記憶體，只有幾格
│  [第 7 頁]   [第 3 頁]   [第 9 頁]   │
└─────────────────┬───────────────────┘
                  │  ReadPage / WritePage
                  ▼
        Pager（磁碟上有很多頁）
```

**比喻**：你的書桌（記憶體）只放得下 3 本書，圖書館（磁碟）有 1 萬本。桌子滿了又要拿新書，就得先還一本。還哪一本？如果那本書你寫了筆記，還之前要先做什麼？

PG 的這一層叫 **shared buffers**，InnoDB 叫 **buffer pool**，都是資料庫最重要的記憶體設定。

---

## 1. 觀念

### 1.1 四個名詞

| 名詞 | 意思 | 程式裡 |
|---|---|---|
| **frame** | 記憶體裡的一格，剛好放一頁 | `Frame` |
| **page table** | 「第幾頁現在在哪一格」的對照表 | `table map[PageID]int` |
| **pin count** | 現在有幾個人正在用這一格 | `pins` |
| **dirty** | 記憶體裡的內容改過了，磁碟上還是舊的 | `dirty` |

### 1.2 拿一頁的流程

```
FetchPage(id)
  │
  ├─ 在 page table 裡？ ── 是 → 命中（hit）：pins++，直接回傳
  │
  └─ 否 → 沒命中（miss）
        1. 找一格：有空的就用空的，沒有就換出（evict）一頁
        2. 從磁碟讀進那一格
        3. 登記到 page table，pins = 1
```

### 1.3 pin：我正在用，不准換掉

`FetchPage` 給你的 `f.Data()` **不是複本**，就是那一格的記憶體。假設沒有 pin：

```
你：   f := FetchPage(7)        拿到 frame 0，裡面是第 7 頁
別人： FetchPage(20)            桌子滿了，把 frame 0 換成第 20 頁
你：   寫 f.Data()              以為在改第 7 頁，其實改壞了第 20 頁！
```

所以拿到頁時 `pins++`，用完時 `UnpinPage` 讓 `pins--`。**只有 `pins == 0` 的頁可以換出**。用數字而不是 true/false，是因為同一頁可能同時有好幾個人在用，要等最後一個人放手。

這帶來兩個後果：

- **全部都被 pin 住**，就沒有格子可用，只能回傳 `ErrNoFreeFrame`。
- **忘記 unpin**，那一格就永遠不能換出。漏幾次之後整個 pool 就卡死了。這種 bug 很煩：漏掉的當下沒事，很久之後才在別的地方出錯。今天的測試工具會在每個測試結束時，自動檢查有沒有頁還被 pin 住。

> 還記得 Day 9 的 `Get` 為什麼要回傳複本嗎？有了 pin，就能安全地直接給你看頁面本身，代價是你要遵守規則：**UnpinPage 之後就不能再碰 `Data()`**。

### 1.4 dirty：換出前要不要寫回？

- 沒改過的頁（clean）：磁碟上有一模一樣的，直接丟掉就好
- 改過的頁（dirty）：先寫回磁碟，才能丟

誰知道有沒有改過？用的人自己知道，所以歸還時要說：`UnpinPage(id, true)`。

**陷阱**：兩個人用同一頁，A 改了、B 只是看：

```
A: UnpinPage(7, true)    → dirty = true
B: UnpinPage(7, false)   → 如果寫 f.dirty = dirty，就變回 false，A 的修改會不見！
```

`false` 的意思是「**我**沒改」，不是「這一頁是乾淨的」。只有寫回磁碟之後，dirty 才能變回 false。

這種「改了先放記憶體，之後才寫磁碟」的做法叫 **write-back**。好處是同一頁改 100 次，可能只要寫磁碟 1 次；壞處是**當機時還沒寫回的修改會消失**。今天先接受這件事，Day 18 的 WAL 會解決它。

### 1.5 換出誰？LRU

最理想是換出「未來最久不會用到」的頁，但沒人能預知未來。**LRU**（Least Recently Used）用過去猜未來：換出**最久沒用**的那一頁。

做法是讓「可以換出的 frame」排一條隊：

```
最久沒用 ← [ frame 2 ] [ frame 0 ] [ frame 1 ] ← 剛用完
   ↑                                                ↑
換出從這裡拿                               pins 變成 0 時排到這裡
```

- `UnpinPage` 讓 pins 變成 0 → 排到最後面
- `FetchPage` 命中 → 有人要用了，從隊伍拿掉
- 要換出 → 拿最前面的

所以**被 pin 住的 frame 根本不在隊伍裡**，不可能被選中。每個 frame 一定是這三種狀態之一：

| 狀態 | 在 `free` | 在 `table` | 在 `lru` |
|---|---|---|---|
| 空的 | ✓ | | |
| 使用中（pins > 0） | | ✓ | |
| 可換出（pins == 0） | | ✓ | ✓ |

除錯時先問：「這一格現在是哪一種？三個地方有沒有對上？」

**LRU 的弱點**：99 格的 pool，把 100 頁從頭到尾重複掃 5 次，我量到的命中率是 **0%**。每次要讀的，都剛好是不久前被換出去的那一頁。所以真正的資料庫都會改良它：PG 用 clock-sweep（近似 LRU，但更省），而且掃大表時只給它一小圈 buffer，不讓一次全表掃描把大家常用的頁都擠掉。

### 1.6 出錯的時候

今天的程式不長，但**錯誤路徑**特別容易寫錯：

| 狀況 | 沒處理好會怎樣 | 該怎麼做 |
|---|---|---|
| 換出時寫回失敗（磁碟滿了） | 使用者的修改不見了 | 那一頁留在記憶體、維持 dirty、放回 lru |
| 讀磁碟失敗 | 這一格從此沒人記得，pool 少一格 | 把 frame 還給 `free` |
| `NewPage` 沒有格子可用 | 磁碟上多了一頁沒人用的空間 | 先拿格子，再 Allocate |

原則跟 Day 8 一樣：**先做可能失敗的事，成功了才改自己的紀錄**。

### 1.7 為什麼不直接用 mmap？

作業系統有個功能叫 mmap：把整個檔案當成記憶體，由作業系統決定哪些頁留在記憶體。聽起來就是免費的 buffer pool，為什麼資料庫大多自己寫？

最重要的原因是**寫回的時機**。mmap 下，作業系統隨時可能把改到一半的頁寫進磁碟，你擋不住。但 Day 18 的 WAL 有條鐵則：「日誌要**先**落盤，資料頁才能寫回」。要遵守這條規則，就一定要自己控制什麼時候寫。

你今天寫的 `writeBack` 就是那個控制點：所有寫回都經過它，Day 19 只要在那裡加一個檢查就好。

### 1.8 pin、mutex、列鎖：三種不一樣的東西

這三個都像「鎖」，面試時很容易混在一起：

| | 保護什麼 | 持有多久 | 今天有嗎 |
|---|---|---|---|
| **pin** | 這一頁不能從記憶體換出 | 用這一頁的期間 | 有 |
| **mutex / latch** | 記憶體裡的資料結構不被同時改壞 | 極短，做完就放 | 有（`p.mu`） |
| **lock（列鎖）** | 這一筆資料不被別的**交易**改 | 直到交易 commit 或 rollback | Day 25 |

你面試被問的「兩人同時選同一堂課怎麼鎖」，問的是**第三種**。pin 不會擋住別人改同一頁：兩個人可以同時 pin 住同一頁。

---

## 2. Go 筆記

### 2.1 `container/list`：雙向鏈結串列

LRU 需要「從中間拿掉一個」很快。slice 要搬動後面全部的元素，鏈結串列只要改前後兩個指標。

```go
l := list.New()
e := l.PushBack(5)      // 加到最後，回傳 *list.Element（之後拿它來刪除）
l.Remove(e)             // 直接拿掉，不用找
front := l.Front()      // 最前面的元素；空的話是 nil
n := front.Value.(int)  // Value 的型別是 any，要用 .(int) 轉回來
```

但要刪「frame 3」時，怎麼知道它是哪個 element？所以另外用 `map[int]*list.Element` 記住位置。**map + 鏈結串列**就是 LRU 的標準做法，也是很常見的面試題（LeetCode 146）。

### 2.2 用 interface 換掉底層

Pool 不直接依賴 `*page.Pager`，而是依賴一個 `Store` interface（4 個方法）。Pager 剛好有這些方法，就自動符合，不用宣告。測試時就能換成 `spyStore`：它會記錄讀寫了哪些頁，還可以假裝磁碟滿了。

```go
type spyStore struct {
	*page.Pager            // 內嵌：Pager 的方法都直接能用
	writes []page.PageID
}
func (s *spyStore) WritePage(...) error { ... }  // 只改寫想改的
```

### 2.3 Mutex 不能重複鎖

```go
func (p *Pool) FlushAll() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.FlushPage(id)   // ❌ FlushPage 也會 p.mu.Lock()，等一個自己拿著的鎖 → 永遠卡住
}
```

Go 的 `sync.Mutex` 沒有「同一個人可以再鎖一次」這種事。所以範本這樣分工：

- **大寫開頭**的方法（`FetchPage`…）：自己上鎖
- **小寫開頭**的方法（`writeBack`、`takeFrame`）：假設已經鎖好了，不再上鎖

大寫的可以呼叫小寫的，大寫的不要呼叫大寫的。

### 2.4 `clear`

`clear(f.data)` 把 slice 的每個元素設成零值（Go 1.21 起）。

---

## 3. 步驟

檔案：
- [buffer/pool.go](../buffer/pool.go)：要補 lru 的 3 個方法，和 Pool 的 7 個方法
- [buffer/pool_test.go](../buffer/pool_test.go)：10 個範例測試和工具已經寫好，3 個要你寫

> 一開始大部分測試會失敗，是正常的。每個步驟只跑那一步的測試。

### 步驟 1：LRU（25 分鐘）

填 `add`、`remove`、`victim`。

```powershell
go test ./buffer -run "TestLRU" -v
```

### 步驟 2：FetchPage 與 UnpinPage（45 分鐘）

先不管換出：`takeFrame` 只處理「有空的 frame」。

```powershell
go test ./buffer -run "TestFetchHit|TestUnpinErrors|TestReadFails" -v
```

### 步驟 3：換出與寫回（45 分鐘）

1. 填 `writeBack`
2. 補完 `takeFrame` 的換出部分
3. 寫 `TestEvictOrder`

```powershell
go test ./buffer -run "TestAllPinned|TestDirtySticky|TestEvictWriteFails|TestEvictOrder" -v
```

### 步驟 4：NewPage、FlushPage、FlushAll（25 分鐘）

```powershell
go test ./buffer -run "TestNewPage|TestFlush" -v
```

### 步驟 5：抓忘記 unpin 的 bug（15 分鐘）

寫 `TestForgetUnpin`。記得照 TODO 的第 5 點，先看一次自動檢查報錯的樣子，以後看到就認得。

```powershell
go test ./buffer -run "TestForgetUnpin" -v
```

### 步驟 6：隨機測試與併發（30 分鐘）

寫 `TestRandomPool`，這是今天的完成標準。

```powershell
go test ./buffer -v
```

全部通過、沒有 SKIP 就完成。把 `errTODO` 那一行刪掉，最後：

```powershell
go vet ./...
```

```powershell
go test ./...
```

### 步驟 7（選做）：看 PG 的 buffer pool

```sql
SHOW shared_buffers;

EXPLAIN (ANALYZE, BUFFERS) SELECT * FROM courses;
```

`courses` 換成你自己的表，連續跑兩次，看 `Buffers:` 那一行：

- `shared hit=N`：在 shared buffers 裡找到（你的 `Hits`）
- `read=N`：不在，要跟作業系統要（你的 `Misses`）

第二次的 `hit` 通常會變多。注意 `read` 不一定真的碰到磁碟，作業系統自己也有一層快取。

### 步驟 8：NOTES

在 `NOTES.md` 寫 Day 10：做了什麼、`TestRandomPool` 印出的統計、還不懂的地方。

---

## 4. 提示

### 提示 1：LRU

```go
l.pos[frame] = l.order.PushBack(frame)   // add
```

`remove` 要先用 `e, ok := l.pos[frame]` 確認它在不在。`victim` 拿到最前面的編號後，可以直接呼叫 `l.remove(frame)`。

### 提示 2：FetchPage

```go
if i, ok := p.table[id]; ok {
	// 命中：Hits++、lru.remove(i)、pins++，回傳 p.frames[i]
}
p.stats.Misses++
i, err := p.takeFrame()
if err != nil {
	return nil, err
}
f := p.frames[i]
if err := p.store.ReadPage(id, f.data); err != nil {
	p.free = append(p.free, i)   // 還回去
	return nil, err
}
// 讀成功了，才設定 f 的欄位、登記到 table
```

忘記 `lru.remove(i)` 的話，正在用的頁還排在隊伍裡，會被換出去。

### 提示 3：takeFrame 的換出

```go
i, ok := p.lru.victim()
if !ok {
	return 0, ErrNoFreeFrame
}
f := p.frames[i]
// writeBack(f)：失敗的話 p.lru.add(i) 再回傳錯誤
// 成功了才 delete(p.table, f.id)
```

如果先 `delete` 才寫回，寫回失敗時 table 已經找不到這一頁，下次 `FetchPage` 會從磁碟讀到舊的內容。

### 提示 4：NewPage

`takeFrame` → `store.Allocate` → `clear(f.data)` → 設定欄位、登記。`Allocate` 失敗時也要把 frame 還給 `free`。

dirty 設成 `false` 就好：Pager 的 `Allocate` 已經在磁碟上寫了一頁 0，內容是一致的。

### 提示 5：FlushAll

```go
for _, i := range p.table {
	if err := p.writeBack(p.frames[i]); err != nil {
		return err
	}
}
return p.store.Sync()
```

### 提示 6：TestRandomPool 的骨架

```go
for step := 0; step < 20_000; step++ {
	a := page.PageID(1 + rng.Intn(100))
	switch r := rng.Intn(100); {
	case r < 50: // 讀
	case r < 75: // 寫，新的數字可以用 rng.Uint64()
	default: // 交換
	}
}
```

交換時要先把兩個數字都讀出來，再寫回去。每次 `mustFetch` 都要有一次對應的 `mustUnpin`，就算 `a == b` 也一樣。

---

## 5. 加分題

1. **命中率實驗**：只有 readVal，100 頁，改變 frame 數，比較「平均挑」和「80% 的讀取集中在 20 頁」。我量到的（5 萬次讀取）：

   | frame 數 | 平均挑 | 80% 集中在 20 頁 |
   |---|---|---|
   | 5 | 5% | 16% |
   | 10 | 10% | 31% |
   | 20 | 20% | 58% |
   | 50 | 50% | 87% |

   為什麼平均挑的時候，命中率剛好等於 frame 數的比例？真實的系統比較像哪一種？
2. **Clock 替換器**：PG 用的 clock-sweep。每一格有一個計數，指針繞圈走，看到計數大於 0 就減 1，看到 0 就換出。它為什麼比 LRU 更適合很多人同時用？
3. **FreePage**：從 pool 和 Pager 同時釋放一頁。如果那一頁還被 pin 住怎麼辦？如果是 dirty 呢？
4. **不要拿著鎖讀磁碟**：現在一個人在讀磁碟時，其他人連命中的頁都拿不到。要怎麼改？兩個人同時 miss 同一頁時會發生什麼事？（很難，想一想就好。）

---

## 6. 自我檢查

- pin 是用來防止什麼？為什麼是數字，不是 true/false？
- `UnpinPage(id, false)` 為什麼不能把 dirty 清掉？
- 什麼時候 `FetchPage` 會回傳 `ErrNoFreeFrame`？
- 換出 dirty 頁時寫回失敗，這一頁應該在哪裡？
- 只用 Buffer Pool，程式突然當機會丟掉什麼？
- 為什麼資料庫不直接用 mmap？
- pin、mutex、列鎖差在哪裡？
