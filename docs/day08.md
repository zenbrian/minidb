# Day 8：頁（Page）與 Pager（新手版）

> 預估時間：2.5～3 小時。
> 今天結束時：你有一個 `page.Pager`，能把檔案當成「一格一格、每格 4KB 的頁」來讀寫；配置 1,000 頁、釋放 500 頁、再配置 500 頁，檔案大小不變；關掉重開，meta 還在。

---

## 0. 今天在做什麼？

第 1 週的 LogKV 有兩個你自己寫在 NOTES 裡的缺點：

1. **索引全部在記憶體**：key 一多，記憶體裝不下，重開也越來越慢
2. **Scan 要掃全部 key**：雜湊表沒有順序

第 2 週要用 **B+ Tree** 解決這兩個問題：索引放在**磁碟上**、而且**有順序**。但 B+ Tree 的每個節點要放在磁碟的某個地方，還要能「改一個節點，只寫那個節點」。

LogKV 只會往檔尾追加，做不到「原地改某一塊」。所以第 2 週的第一步是換一種看檔案的方式：

```
LogKV（第 1 週）：一條越來越長的紀錄
┌────┬──────┬───┬────────┬──┬─────── …
│rec │ rec  │rec│  rec   │re│ ← 只能往後加
└────┴──────┴───┴────────┴──┴─────── …

Pager（今天）：切成一樣大的格子，每格有編號
┌────────┬────────┬────────┬────────┬────────┐
│ 第 0 頁 │ 第 1 頁 │ 第 2 頁 │ 第 3 頁 │ 第 4 頁 │ ← 任何一格都能讀、能改
│ (meta) │        │        │        │        │
└────────┴────────┴────────┴────────┴────────┘
  4096 B   4096 B   4096 B   4096 B   4096 B
```

今天的 Pager 只管「格子」，不管格子裡放什麼。明天（Day 9）在一頁裡放紀錄，Day 10 決定哪些頁留在記憶體，Day 11 起把 B+ Tree 的節點放進頁裡。

---

## 1. 觀念

### 1.1 為什麼要切成固定大小的頁？

**硬體本來就是一塊一塊讀寫的。** 硬碟和 SSD 最小的讀寫單位是一個區塊（現在大多是 4KB），作業系統的 page cache 也是 4KB 一格。你只想讀 1 byte，磁碟還是會讀一整塊上來。既然一定是整塊在搬，資料庫乾脆也用整塊來管理：

| 資料庫 | 頁大小 |
|---|---|
| SQLite | 4KB（預設） |
| PostgreSQL | 8KB |
| MySQL InnoDB | 16KB |
| 我們的 minidb | 4KB |

**大小固定，就能用編號找到它。** 這是今天最重要的一行：

```
第 n 頁在檔案裡的位置 = n × PageSize
```

| 頁號 | 位置（bytes） |
|---|---|
| 0 | 0 |
| 1 | 4,096 |
| 2 | 8,192 |
| 1000 | 4,096,000 |

不用索引、不用掃描，乘一下就知道在哪。LogKV 的紀錄長短不一，所以才需要 `map[string]entry` 記住每筆紀錄的位置；頁的大小都一樣，頁號本身就是位置。

> 之後 B+ Tree 的節點要指向子節點時，存的就是「子節點的頁號」，一個 `uint32`，4 bytes。

### 1.2 第 0 頁：meta 頁

打開一個檔案，Pager 要先知道幾件事：這真的是我們的檔案嗎？總共有幾頁？哪些頁是空的？B+ Tree 的根在哪一頁？這些資訊放在**第 0 頁**，叫做 meta 頁（SQLite 叫 database header，PG 叫 control file / metapage）。

```
偏移  長度  欄位
   0     8  magic     "MINIDBPG"     ← 用來認出「這是 minidb 的頁檔」
   8     4  version   1              ← 以後改格式時，舊程式能拒絕新檔案
  12     4  pageSize  4096           ← 用 4KB 寫的檔案，不能用 8KB 去讀
  16     4  numPages  檔案總共幾頁（含第 0 頁）
  20     4  freeHead  free list 第一頁，0 = 沒有空頁
  24     4  root      B+ Tree 的根（今天只負責存起來，Day 11 才用）
  28     …  補 0 到 4096
```

**為什麼要 magic？** 如果有人不小心把一張 JPG 傳給 `page.Open`，沒有 magic 的話，Pager 會把圖片的前幾個 byte 當成 numPages，然後開始亂讀亂寫，把那張圖毀掉。有 magic，開檔第一件事就能說「這不是我的檔案」，什麼都不做。PNG 檔開頭是 `\x89PNG`、ZIP 檔開頭是 `PK`，都是同一個想法。

**為什麼第 0 頁不給使用者讀寫？** 如果 B+ Tree 一不小心 `WritePage(0, …)`，meta 就被蓋掉了，整個檔案再也打不開。所以 `ReadPage`、`WritePage`、`Free` 碰到頁號 0 都要拒絕，第 0 頁只有 Pager 自己（`writeMeta`）能寫。

### 1.3 free list：把空頁串起來

B+ Tree 合併節點、刪掉資料時會「不要某一頁了」。這一頁該怎麼辦？

- 把檔案縮短？不行，它可能在檔案中間
- 標記成空的，下次要新頁時**優先重用**：對，這就是 free list

要記住「哪些頁是空的」，最直覺的做法是在 meta 放一個陣列。但空頁可能有幾萬個，meta 只有 4KB 放不下。經典的做法是：**空頁反正沒在用，就用空頁自己存「下一個空頁是誰」**。

```
Free(2)、Free(5)、Free(3) 之後：

meta.freeHead = 3
                │
                ▼
          ┌──────────┐    ┌──────────┐    ┌──────────┐
          │ 第 3 頁   │    │ 第 5 頁   │    │ 第 2 頁   │
          │ next = 5 ├───►│ next = 2 ├───►│ next = 0 │  ← 0 = 到底了
          └──────────┘    └──────────┘    └──────────┘
```

這是一個存在磁碟上的鏈結串列（linked list）。

- **Free(id)**：在第 id 頁的前 4 bytes 寫「原本的 freeHead」，再讓 freeHead = id（插在最前面）
- **Allocate()**：freeHead 不是 0 的話，拿走第一個（讀它的 next，讓 freeHead = next），把這頁清成 0 再交出去；是 0 才把檔案變長

> 為什麼 0 可以代表「沒有」？因為第 0 頁永遠是 meta，不可能是空頁。

**檔案永遠不會變小。** 釋放 500 頁，檔案還是一樣大，只是裡面有 500 頁等著重用。PG 也是這樣：`VACUUM` 把空間標記成可重用，但檔案通常不會縮小，要 `VACUUM FULL` 重寫整張表才會。SQLite 也有 free list，要執行 `VACUUM` 才會縮檔。

### 1.4 「原地改寫」和 LogKV 的差別

| | LogKV（第 1 週） | Pager（今天） |
|---|---|---|
| 怎麼寫 | 只往檔尾追加（`O_APPEND`） | 哪一頁都能直接覆蓋（`WriteAt`） |
| 舊資料 | 留著，等 compaction | 被蓋掉，直接消失 |
| 當機時 | 尾巴可能寫一半，截掉就好 | 某一頁可能寫一半，**新舊混在一起** |

最後一列是代價。4KB 的寫入對磁碟來說**不保證是原子的**：斷電時可能只寫進前 2KB，這一頁就變成「前半新、後半舊」，叫做 **torn page（撕裂頁）**。LogKV 用 CRC 抓壞掉的尾巴；原地改寫的頁要怎麼辦？

- PG 的做法：每次 checkpoint 之後第一次改某頁，先把**整頁**寫進 WAL（`full_page_writes`），當機後用 WAL 裡的完整頁蓋回去
- 這要等 Day 18 的 WAL 才做得到。今天先知道問題存在；加分題可以加頁尾 CRC，至少「讀到壞頁時知道它壞了」

### 1.5 寫入順序：寧可浪費，不要弄壞

`Allocate` 長檔要做兩件事：(a) 在檔尾寫一整頁的 0、(b) 把 meta 的 numPages 加一。哪個先？想想看中間當機會怎樣：

| 順序 | 中間當機後 | 結果 |
|---|---|---|
| 先 (a) 長檔，再 (b) 改 meta | 檔案多了一頁，meta 不知道 | 那一頁浪費掉（leak），**檔案還能用** ✅ |
| 先 (b) 改 meta，再 (a) 長檔 | meta 說有 N 頁，檔案只有 N−1 頁 | 讀最後一頁會讀到檔案外面，**檔案壞了** ❌ |

所以 Open 的檢查是：**檔案比 meta 說的大可以，比較小就拒絕**。

`Free` 也一樣：先把 next 寫進那一頁，再改 meta 的 freeHead。反過來的話，freeHead 會指向一頁 next 還是垃圾的頁，下一次 Allocate 就會拿到亂七八糟的頁號。

**原則：當機時，「浪費一點空間」比「資料壞掉」好太多了。** 這個原則 Day 18 寫 WAL 時還會一直出現。

> 另外，meta 要**每次改完立刻寫回第 0 頁**，不能等 Close。不然程式當掉（沒跑到 Close），重開後 free list 就不見了，已釋放的頁變成永遠用不到。`TestMetaSurvivesCrash` 就在測這件事。
>
> 今天我們沒有在每次寫入後 fsync，所以斷電時 page cache 裡的資料還是可能沒進磁碟。程式當掉（process crash）沒關係，資料已經交給作業系統；斷電才會丟。真正的保護要等 WAL。

### 1.6 跟 PG 的 ctid 對照

在 PG 裡執行：

```sql
SELECT ctid, * FROM courses;
```

會看到像 `(0,1)`、`(0,2)`、`(3,7)` 的值。ctid =（頁號, 頁內第幾筆）。PG 就是靠這兩個數字找到一列：頁號乘以 8KB 跳到那一頁，再到頁裡找第幾筆。今天你做了「頁號」那一半，明天的 slotted page 會做「頁內第幾筆」那一半。

---

## 2. Go 筆記

### 2.1 `ReadAt` / `WriteAt`：指定位置讀寫

第 1 週用 `O_APPEND` + `Write`，寫入一定接在檔尾。今天開檔**不要** `O_APPEND`，改用：

```go
n, err := f.ReadAt(buf, off)   // 從 off 開始讀 len(buf) bytes
n, err := f.WriteAt(buf, off)  // 從 off 開始寫 len(buf) bytes
```

- `ReadAt` 讀不滿 `len(buf)` 一定會回傳錯誤（例如 `io.EOF`），所以不用自己檢查 n
- `WriteAt` 寫到檔尾外面，檔案會自動變長。這就是 Allocate 長檔的方法
- 用 `O_APPEND` 開的檔案不能用 `WriteAt`（Go 會直接回傳錯誤），這也是今天不用 `O_APPEND` 的原因

### 2.2 `encoding/binary`

Day 2 用過了，今天只用 `uint32`：

```go
binary.LittleEndian.PutUint32(buf[16:20], m.numPages)  // 寫
n := binary.LittleEndian.Uint32(buf[16:20])            // 讀
```

`PageID` 是 `uint32` 的別名型別（`type PageID uint32`），兩者要明確轉換：`uint32(m.freeHead)`、`PageID(x)`。分開定義是為了讓編譯器幫你擋「把頁數當成頁號傳進去」之類的錯。

### 2.3 用 `%w` 包錯誤，用 `errors.Is` 檢查

```go
return fmt.Errorf("%w: magic = %q", ErrBadMeta, buf[0:8])
```

錯誤訊息會變成 `page: meta 頁格式不對: magic = "hello..."`，人看得懂哪裡不對；測試用 `errors.Is(err, ErrBadMeta)` 還是能認出它。Day 2 的 `ErrCorrupt` 也是這樣用的。

### 2.4 struct 可以直接用 `==` 比較

```go
if got != want { … }  // meta 的欄位都是數字，可以直接比
```

只要 struct 裡沒有 slice、map、func，就能用 `==`。`TestMetaRoundTrip` 就是這樣比的。

---

## 3. 步驟

檔案：
- [page/meta.go](../page/meta.go)：meta 頁的格式
- [page/pager.go](../page/pager.go)：Pager
- [page/pager_test.go](../page/pager_test.go)：7 個範例測試已經寫好，3 個要你寫

一開始跑 `go test ./page`，除了被 Skip 的，幾乎全部失敗，這是正常的。

### 步驟 1：meta 的編碼與解碼（30 分鐘）

填 `meta.go` 的 `encodeMeta` 和 `decodeMeta`。

```powershell
go test ./page -run "TestMeta|TestDecodeMeta" -v
```

`TestMetaRoundTrip` 和 `TestDecodeMetaRejects` 通過就完成。

### 步驟 2：Open、check、ReadPage、WritePage（40 分鐘）

填 `pager.go` 的 `open`、`check`、`ReadPage`、`WritePage`，然後寫 `TestInvalidPage`（測試裡的註解有步驟）。

```powershell
go test ./page -run "TestOpenNewFile|TestOpenRejectsGarbage|TestInvalidPage" -v
```

> `TestInvalidPage` 一開始會 Allocate 一次，所以要等步驟 3 做完才會過。可以先寫好，做完步驟 3 再跑。

### 步驟 3：Allocate（只長檔）（20 分鐘）

先不管 free list，只做「把檔案變長一頁」。

```powershell
go test ./page -run "TestAllocateGrowsFile|TestReadWriteRoundTrip|TestInvalidPage" -v
```

### 步驟 4：Free 和 free list（50 分鐘）

1. 填 `Free`
2. 在 `Allocate` 前面加上「freeHead 不是 0 就從 free list 拿」
3. 寫 `TestFreeReuse`（今天的完成標準）和 `TestReopenKeepsMeta`

```powershell
go test ./page -v
```

全部通過（沒有 SKIP）就完成。最後跑一次全部：

```powershell
go vet ./...
```

```powershell
go test ./...
```

### 步驟 5：親眼看看檔案（15 分鐘）

在 `pager_test.go` 最後暫時加一個測試，做出一個小檔案：

```go
func TestDemoFile(t *testing.T) {
	os.Remove("demo.db")
	p, err := Open("demo.db") // 建在 page 資料夾裡；.gitignore 已經排除 *.db，不會被 commit
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		p.Allocate()
	}
	p.Free(2)
	p.SetRoot(1)
	p.Close()
}
```

```powershell
go test ./page -run TestDemoFile
```

然後在 PowerShell 看第 0 頁：

```powershell
Format-Hex page\demo.db | Select-Object -First 2
```

我跑出來的結果：

```
00000000   4D 49 4E 49 44 42 50 47 01 00 00 00 00 10 00 00  MINIDBPG........
00000010   04 00 00 00 02 00 00 00 01 00 00 00 00 00 00 00  ................
```

對照 1.2 節的表格自己讀一次：

| bytes | 值 | 意思 |
|---|---|---|
| `4D 49 … 47` | `MINIDBPG` | magic |
| `01 00 00 00` | 1 | version |
| `00 10 00 00` | 0x1000 = 4096 | pageSize（little-endian，小的位數在前） |
| `04 00 00 00` | 4 | numPages：第 0 頁 + Allocate 的 3 頁 |
| `02 00 00 00` | 2 | freeHead：剛剛 Free 的第 2 頁 |
| `01 00 00 00` | 1 | root |

檔案大小應該是 16,384 bytes（4 頁 × 4096）。看完把 `TestDemoFile` 刪掉，`page\demo.db` 也可以刪。

### 步驟 6：NOTES

在 `NOTES.md` 寫 Day 8：做了什麼、`TestFreeReuse` 的檔案大小、還不懂的地方。

---

## 4. 提示

### 提示 1：encodeMeta

```go
copy(buf[0:8], magic)
binary.LittleEndian.PutUint32(buf[8:12], version)
binary.LittleEndian.PutUint32(buf[12:16], m.pageSize)
// 接著 numPages、freeHead、root，照表格的偏移量
```

記得 import `"encoding/binary"`（decodeMeta 還要 `"fmt"`）。

### 提示 2：open

```go
info, err := f.Stat()
size := info.Size()
p := &Pager{f: f}
if size == 0 { … 新檔案 … }
if size%PageSize != 0 { … }
buf := make([]byte, PageSize)
f.ReadAt(buf, 0)
m, err := decodeMeta(buf)
if size < int64(m.numPages)*PageSize { … }
```

注意型別：`size` 是 `int64`，`numPages` 是 `uint32`，要轉成同一種才能比。

### 提示 3：Allocate 長檔

```go
id := PageID(p.meta.numPages)
zero := make([]byte, PageSize)
// 先 WriteAt(zero, offset(id))，成功了才 numPages++ 和 writeMeta
```

不能用 `p.WritePage(id, zero)`：`check` 會說 id 超出範圍，因為 numPages 還沒加。直接用 `p.f.WriteAt`。

### 提示 4：free list

Free：

```go
buf := make([]byte, PageSize)
binary.LittleEndian.PutUint32(buf[0:4], uint32(p.meta.freeHead))
// WriteAt(buf, offset(id)) → p.meta.freeHead = id → writeMeta
```

Allocate 從 free list 拿：

```go
if id := p.meta.freeHead; id != 0 {
	// 1. 讀第 id 頁，前 4 bytes 就是 next
	// 2. p.meta.freeHead = next，writeMeta
	// 3. 把第 id 頁寫成全 0（不然使用者會看到 next 和以前的舊資料）
	// 4. return id, nil
}
```

### 提示 5：TestFreeReuse 怎麼抓「同一頁被配置兩次」

用 map 記下釋放了哪些頁。每次 Allocate 拿到 id：

```go
if !freed[id] {
	t.Fatalf("Allocate 回傳 %d，它不是剛剛釋放的頁（或被配置了兩次）", id)
}
delete(freed, id)
```

用過就從 map 刪掉，第二次拿到同一個 id 就會失敗。

---

## 5. 加分題

1. **頁尾 CRC**：每頁最後 4 bytes 存前面 4092 bytes 的 CRC32，ReadPage 時檢查，不對就回 `ErrCorrupt`。這樣至少讀到 torn page 時知道它壞了。（想想看：使用者能用的空間變成 4092 bytes，API 要怎麼改？）
2. **偵測重複 Free**：同一頁 Free 兩次，free list 會變成一個環（3 → 3 → 3 …），之後兩次 Allocate 會拿到同一頁。怎麼偵測？最簡單的做法和代價各是什麼？
3. **Close 可以呼叫兩次**：像 Day 5 那樣加 `closed` 旗標。
4. **縮檔**：如果 free list 裡剛好是檔案最後幾頁，能不能把檔案截短？要改哪些東西？

---

## 6. 自我檢查

- 第 37 頁在檔案的哪個位置？為什麼 Pager 不需要像 LogKV 那樣的 `map` 來找頁？
- magic 擋住了什麼樣的錯誤？
- free list 的「下一個空頁」存在哪裡？為什麼不存在 meta 裡？
- 為什麼 Allocate 要「先長檔、再改 meta」？反過來會怎樣？
- 為什麼 meta 不能等到 Close 才寫？
- 什麼是 torn page？LogKV 為什麼比較不怕它？
- PG 的 ctid `(3,7)` 是什麼意思？今天做的是哪一半？
