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

