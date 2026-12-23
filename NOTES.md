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
