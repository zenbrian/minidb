# minidb 學習筆記

每天做完寫三句話：今天做了什麼、學到什麼、還不懂什麼。

## Day 1

## Day 4
- **做了什麼**：實作 `LogKV.Delete`（寫入 `TypeDelete` 墓碑紀錄）、讓 `getByScan` 辨識墓碑、改寫 `Open` 與 `load` 在重開時從檔案重建記憶體索引並截斷殘缺或損壞的尾巴，並補齊 `TestDeleteMissing`、`TestGetByScanSeesTombstone`、`TestReopenRebuildsIndex`、`TestTruncatedTail`、`TestCorruptTail` 與通過 `TestCrashPrefix`。
- **學到什麼**：
  - Append-only 引擎的刪除不是抹掉舊資料，而是在檔尾追加墓碑，刪除不存在的 key 則不寫入避免浪費空間。
  - 當機復原的「前綴性質（prefix property）」：重開後只保留完整寫完的前 k 個操作，殘缺或 CRC 損壞的尾巴必須截斷，否則後續新寫入會接在垃圾後面而遺失。
  - Windows 上用 `O_APPEND` 開啟的檔案不能呼叫 `f.Truncate`，必須先唯讀掃描完、關檔、用 `os.Truncate(path, valid)` 截斷，最後再用 `O_APPEND` 開啟。
- **還不懂／待探索**：`Put` 回傳成功但尚未 `fsync` 落盤就斷電的持久性保證（Day 5），以及如何回收舊資料與墓碑佔用的磁碟空間（Day 6 compaction）。


## Day 5
- **做了什麼**：替 `LogKV` 加上 `mu`（保護 `index`、`size`、寫檔、關閉狀態）與 `syncMu`（保護 `synced`、`syncs` 與 `fsync` 序列化），實作 `SyncNever` / `SyncAlways` / `SyncInterval` 三種持久性模式、Group Commit（`syncTo`）、背景定時同步 goroutine（`background`）與可重複呼叫的安全 `Close`，並補齊併發與持久性測試與 benchmark。
- **學到什麼**：
  - `Write()` 回傳時資料只進了作業系統 page cache，真正落盤必須呼叫 `fsync`（`f.Sync()`），但單次 `fsync` 約 2.5ms，比不 `fsync` 慢約 900 倍。
  - 絕不能拿著 `mu` 做 `fsync`：先放掉 `mu` 讓其他請求繼續寫進 page cache 並記下 `end`，再用 `syncTo(end)` 搭配 `synced` 水位線實現 Group Commit（且 `target := db.size` 一定要在 `f.Sync()` 之前讀取）。
  - `Close` 必須用 `closed` 防重複關閉 channel（避免 `panic: close of closed channel`），並先 `close(stop)` + `wg.Wait()` 等背景 goroutine 停止後再做最後一次 `syncTo` 與關檔。
- **Benchmark 數據（2s）**：
  - `BenchmarkPutNever`：`2,722 ns/op`（約 36.7 萬筆/秒）
  - `BenchmarkPutAlways`（單執行緒）：`2,479,778 ns/op`（約 403 筆/秒，1.0 syncs/op）
  - `BenchmarkPutAlwaysParallel`（16 併發 + Group Commit）：`321,108 ns/op`（約 3,114 筆/秒，`0.1064 syncs/op`，每次 fsync 平均載約 9.4 筆，快了 7.7 倍）
- **還不懂／待探索**：Windows 上用第二個檔案 handle 專做 `Sync` 的效能提升（Day 5 加分挑戰），以及檔案不斷長大後的 `Scan` 與 compaction（Day 6）。

## Day 6
- **做了什麼**：將 `LogKV.mu` 改為 `sync.RWMutex`（`Get`、`Scan`、`getByScan` 整段持讀鎖避免與 `Compact` 競態），實作 `Scan`（通過共用測試 `kvtest.RunSuite`）與 `Compact`（暫存檔寫入 → `fsync` → 關舊檔 → 原子 `os.Rename` → 重開更新狀態），並在 `OpenWith` 清理殘留的 `.compact` 暫存檔；補齊 `TestCompactShrinks` 並通過 `TestCompactCrash`（`written`/`synced`/`renamed`）與 `TestCompactConcurrentGet`。
- **學到什麼**：
  - 雜湊索引（`map`）沒有順序，範圍查詢 `Scan` 只能掃過所有 key 再過濾排序，時間隨總資料量線性變慢。
  - Compaction 不能原地改寫原檔，必須「寫 `.compact` → `fsync` → 原子 `rename`」，且在 Windows 上必須先關舊檔 `db.f` 才能 `rename`，並跳過目錄 `fsync`。
  - 以前在鎖外做 `ReadAt` 的優化，在加入 `Compact` 換檔後會變成競態 bug，因此需要改用 `RWMutex` 讓讀鎖保護整個讀取流程。
- **實測數據**：
  - `TestCompactShrinks`：`19,015 bytes → 171 bytes`（空間縮小 **111.2 倍**）
  - `BenchmarkScanSmallRange`（同樣只查 10 筆）：`keys=1,000` 為 `54,061 ns/op`，`keys=100,000` 為 `1,686,357 ns/op`（慢 **31 倍**）
- **還不懂／待探索**：如何用有序結構（B+ Tree）讓 `Scan` 不用掃全部 key，以及透過 page / buffer pool 管理磁碟空間（第 2 週）。

## Day 7（第 1 週總結：LogKV / Bitcask 架構）
- **做了什麼**：完成 `kvtest.RunDifferential` 隨機差分測試，讓 `LogKV` 與 `MemKV` 同步執行 5 個固定 seed × 2 萬步（共 10 萬步，含 `put`、`get`、`delete`、`scan`、`reopen`、`compact`）並全部通過；親手在 `load` 註解掉墓碑處理驗證測試確實能在第 608 步精準抓出並可重現。
- **LogKV（Bitcask 式引擎）優缺點總結**：
  - **優點**：
    - **寫入極快**：所有 `Put`/`Delete` 只做檔尾順序追加（append-only），磁碟不需隨機尋道（搭配 Group Commit 在 `SyncAlways` 下也能大幅提高吞吐）。
    - **點查極快（O(1)）**：記憶體裡維護 `map[string]entry`（key → `{off, size}`），一次 `ReadAt` 直接跳到檔案位置讀出。
    - **當機復原簡單可靠**：CRC32 抓損壞、開檔掃描截斷殘缺尾巴（前綴性質）、Compaction 用「暫存檔 → `fsync` → 原子 `rename`」保證不毀檔。
  - **缺點（第 2 週做 B+ Tree 的原因）**：
    - **所有 key 必須全放進記憶體**：若有 1 億個 key，光是 `index` 就會吃掉數 GB 記憶體，且重開機掃描重建索引會越來越慢。
    - **範圍查詢 `Scan` 很慢**：雜湊表沒有順序，只查 10 筆也要掃過全部 key 再排序（1,000 keys 54 µs → 100,000 keys 1,686 µs）。
    - **空間放大與寫放大權衡**：刪除與覆寫會留下垃圾，必須靠 Compaction 回收空間，但重寫檔案會增加寫放大。
  - **適合場景**：key 數量裝得進記憶體、高併發寫入、以點查為主、幾乎不做範圍查詢的系統（如 Riak / Bitcask）。

## Day 8（頁 Page 與 Pager）
- **做了什麼**：實作 `page/meta.go`（第 0 頁 meta 的編解碼與驗證）與 `page/pager.go`（`Open`、`ReadPage`、`WritePage`、`Allocate`、`Free` 與磁碟上的 free list），並完成 `TestInvalidPage`、`TestFreeReuse`、`TestReopenKeepsMeta` 等全部測試。
- **核心比喻（一本書）**：
  - **第 0 頁（meta 頁）＝書的封面與版權頁**：不存使用者的資料，記錄檔案身分證（`magic = "MINIDBPG"`）、版本、每頁大小（4096 bytes）、總頁數（`numPages`）、B+ Tree 根節點頁號（`root`），以及回收空白頁清單的起點（`freeHead`）。
  - **正文頁（第 1 頁起）＝硬碟上的固定大小陣列**：第 `n` 頁的位置永遠是 `n × 4096`，靠 `*os.File` 內建的 `ReadAt` / `WriteAt` 直接隨機跳頁讀寫（邏輯上在檔案裡連續，實體上在 SSD/硬碟由檔案系統分散管理）。
  - **`Allocate()`**：直接看封面的 `freeHead`（O(1) 不必逐頁翻找）——回收清單有空頁就抽第一張出來清成全 0 重用；沒有空頁才在書尾裝訂一張新空白頁。
  - **`Free(id)`**：把廢頁收進存在空頁開頭 4 bytes 的 linked list（free list），檔案本身不會縮小，留給未來 `Allocate()` 重複使用。
- **學到什麼**：
  - 寫入順序原則「寧可浪費空間，不要弄壞資料」：長檔時先寫出新頁再改 `numPages`；釋放時先寫 `next` 進廢頁再改 `freeHead`，且每次改完 meta 都要立刻寫回第 0 頁。
  - `Pager` 只管借出/讀寫/回收 4KB 格子，不處理頁內裝什麼或寫滿怎麼辦（那是 Day 9 Slotted Page 與 Day 11～13 B+ Tree 分裂的事）。
- **實測數據**：
  - `TestFreeReuse`：配置 1,000 頁 → 釋放 500 頁 → 再配置 500 頁，檔案大小維持 **4,100,096 bytes**（1,001 頁 × 4,096 bytes）完全不變。
- **還不懂／待探索**：4KB 頁內如何存放多筆變長紀錄（Day 9 Slotted Page）、原地改寫遇到 torn page 的保護（Day 18 WAL）。

## Day 9（Slotted Page——頁內變長紀錄管理）
- **做了什麼**：實作 `page/slotted.go`（`FreeSpace`、`Insert` 含重用已刪除 slot、`Get` 回傳複本、`Delete` 只做標記、`Compact` 頁內整理），並完成 `TestSlotReuse`、`TestFillDeleteCompact` 與 1 萬步隨機差分測試 `TestRandomSlotted`。
- **學到什麼**：
  - 處理頁內「每筆資料長度不一」的解法：開頭只有 4 bytes 的 `header`（`numSlots` + `freeEnd`）是固定預留的，**`slot` 目錄預設不預留空間（0 bytes）**，每插一筆才動態往右長 4 bytes（存 `(off, len)`），右邊變長紀錄則從 `4096` 往左長，兩邊自動瓜分 4092 bytes 直到快撞在一起，不管塞 1 筆大紀錄或幾百筆小紀錄都不浪費空間。
  - 查詢永遠是兩步跳（先到 `4 + i×4` 查 `slot i` 拿 `(off, len)`，再切出資料）；`Compact()` 搬動資料時只改 `slot` 裡的 `off`，外部記住的 slot 編號保持穩定（對應 PostgreSQL 的 `ctid = (頁號, line pointer)`）。
  - `Delete` 只把 `slot` 標記為 `off = 0`（留下碎片洞、`FreeSpace()` 不變）；單頁 `Compact()` 雖掃過頁內活著的紀錄（頁內 $O(n)$），但因每頁上限 4KB 且純記憶體操作，對整個資料庫來說是 $O(1)$（實測：19 筆 100 bytes 約 6 µs、146 筆 10 bytes 約 60 µs，筆數越多越慢）。
- **實測數據**：
  - `TestRandomSlotted`（10,000 步、0.08s）：插入 **4,504 次**、刪除 **4,465 次**、頁滿跳過 **1,031 次**、Compact **2,230 次**，每步內容與每 100 步的精確空閒空間全部吻合。
- **還不懂／待探索**：記憶體裡如何快取多個 4KB 頁、滿了怎麼淘汰與 pin 機制（Day 10 Buffer Pool）。

## Day 10（Buffer Pool——記憶體頁快取與 LRU 淘汰）
- **做了什麼**：實作 `buffer/pool.go` 的 `lru`（雙向鏈結串列 `container/list` + `map[int]*list.Element` 實現 O(1) 的 `add`、`remove`、`victim`）與 `Pool`（`FetchPage`、`NewPage`、`UnpinPage`、`FlushPage`、`FlushAll`、`takeFrame`、`writeBack`），並補齊 `TestEvictOrder`、`TestForgetUnpin` 與 2 萬步隨機測試 `TestRandomPool`。
- **學到什麼**：
  - **LRU（Least Recently Used）** 類似 Queue（隊尾進、隊頭踢），但結合 `map` + 雙向鏈結串列後，能 O(1) 從隊伍中間抽走重新被命中的 frame（`remove`）；等 `UnpinPage` 讓 `pins` 降回 0 時再 `add` 回隊尾。
  - **LRU 的弱點**：循序掃描污染（Sequential Flooding，例如 99 格快取重複掃 100 頁會讓命中率掉到 0% 並洗掉熱門頁）與高併發鎖競爭（PG 用 Clock-sweep + ring buffer 改良）。
  - **pin 機制與 dirty 標記**：`FetchPage`/`NewPage` 會自動 pin 住頁防止被踢，用完必配對 `UnpinPage(id, dirty)`；`dirty` 由呼叫端回報且具黏性（傳 `false` 不能清掉 `true`），直到 `writeBack` 寫回磁碟成功才清掉。
  - **`FlushPage` vs `FlushAll`**：前者只寫回單一髒頁（不 `fsync`），後者把所有髒頁寫回並在最後做一次 `Sync()`（用於關機與 Checkpoint）。
  - 錯誤路徑原則：寫回失敗時把 frame 放回 LRU 不丟修改；讀檔或 `Allocate` 失敗時把 frame 還回 `free` 不漏格子。
- **實測數據**：
  - `TestRandomPool`（10 格 frame 隨機讀寫交換 100 頁共 20,000 步、0.13s）：**命中 2,533、未命中 22,514（命中率 10.1%）、換出 22,504、寫回 14,122**，`FlushAll` 後磁碟上 100 頁完全吻合標準答案。
- **還不懂／待探索**：把 B+ Tree 節點放進這些 4KB 頁並透過 Buffer Pool 讀寫（Day 11 起）。

## Day 11（B+ Tree 理論與節點格式）
- **做了什麼**：實作 `btree/node.go` 單一節點的頁內格式與基本操作（`size`、`encode`、`decode`、二分搜尋 `search`、內部節點指路 `childIndex`），並完成 `TestChildIndex`、`TestFanout` 與 2,000 個隨機節點測試 `TestRandomNodes`。
- **學到什麼**：
  - 磁碟索引選 B+ Tree 而非二元樹，是因為磁碟一次讀一頁 4KB，把 4KB 塞滿路標 key（高扇出）能把樹壓到只有 3～4 層，大幅減少磁碟 I/O 次數（$O(\log_{\text{扇出}} N)$），且 CPU 節點內用二分搜尋（`lo`/`hi` 夾逼）總比較次數仍是 $O(\log_2 N)$。
  - 內部節點只放路標 key 與子頁號（`len(children) == len(keys) + 1`，多出來的 `children[0]` 放 header 的 `first`）；葉節點放真正的 `(key, value)` 並用 `next` 串起右兄弟方便範圍查詢。
  - 等於分隔 key 時規定往右走（`childIndex` 在 `found == true` 時回傳 `i + 1`），與葉節點直接用 `i` 取 `vals[i]` 不同。
  - `encode` / `decode` 跟 `logkv` 不同之處：打包單位是「整頁 4KB 的有序節點（含 header + offset 目錄 + cells）」，且 `decode` 會 `bytes.Clone` 避免 unpin 後 frame 被換出而汙染資料。
- **實測數據（4KB 頁、key 20B、value 100B）**：
  - 內部節點最多放 **145 個 key** → **扇出 = 146**
  - 葉節點每頁最多放 **32 筆**
  - **2 層**最多 **4,672 筆**、**3 層**最多 **682,112 筆（約 68 萬筆）**、**4 層**最多 **99,588,352 筆（近 1 億筆！）**
- **還不懂／待探索**：如何透過 Buffer Pool 把節點串成真正的樹、實作樹的 `Get` / `Put` 與滿頁分裂（Day 12～13）。

## Day 12（B+ Tree 搜尋與不分裂的插入）
- **做了什麼**：實作 `btree/tree.go`（`withPage`、`writeNode`、`Open`、`findLeaf`、`Get`、`Put`），把 Day 8 Pager、Day 10 Buffer Pool、Day 11 `node` 串成一棵真正存在磁碟上的 B+ Tree；並完成 `TestPutThreeLevels`、`TestPutFull` 與 2 萬步隨機測試 `TestRandomTree`。
- **學到什麼**：
  - **`withPage` 設計模式**：把「借頁（`FetchPage`）→ 執行 `fn` → 保證歸還（`UnpinPage(id, dirty)`）」集中在一處，由 `fn` 回傳 `(dirty, err)` 告知是否修改過該頁，避免中途 `return` 漏 unpin。
  - **建立空樹的順序**：先 `NewPage` → 編碼空葉節點（1 層樹時，根本身就是葉節點）→ `UnpinPage(true)` → **`FlushPage` 寫到磁碟** → 最後才 **`SetRoot`**，確保當機時不會讓 meta 指到一頁全 0 的壞頁。
  - **RAM vs Disk 分工**：RAM 的 Buffer Pool 只快取最近常用的幾頁 4KB，`*node` 解碼出來用完即丟；整棵 B+ Tree 的所有內部節點與葉節點都存在 Disk 上，且一次只借 1 頁就能走完任意高度的樹。
  - **`findLeaf` vs `Get`**：`findLeaf` 在內部節點用 `childIndex` 找到目標葉節點頁號，`Get` 拿到葉節點後再用 `search` 查該頁內的位置 `i`。
- **實測數據**：
  - `TestRandomTree`（3 層樹、2 格 Buffer Pool、每 500 步重開、20,000 步、2.53s）：**Put 成功 9,042 次、ErrNodeFull 994 次、Get 9,964 次**；2 格快取走 3 層樹最後一段命中率為 **0.0%**（648 次未命中、646 次換出），印證了 LRU 循環踢掉根節點的現象。
- **還不懂／待探索**：葉節點塞滿回傳 `ErrNodeFull` 時如何一分為二（節點分裂 Split）並往上傳分隔 key 讓樹長高（Day 13）。
