# Day 4：DELETE 與重啟——你寫的第一個復原機制（新手版）

> 預估時間：3 小時。今天之後，LogKV 第一次能「關掉再打開，資料都還在」，而且就算寫到一半當機也不會壞。
> 今天結束時：`go test ./logkv` 全綠，包括一個把檔案隨機截斷 100 次的當機測試。

---

## 0. 今天在做什麼？

三件事，一件接一件：

1. **Delete**：append-only 不能刪舊資料，那怎麼刪？答案是寫一筆「墓碑」。
2. **重開時重建索引**：昨天的索引只存在記憶體，程式一重開就沒了（還記得被跳過的 `TestGetAfterReopen` 嗎？）。今天在 `Open` 裡把檔案從頭掃一遍，把索引建回來。
3. **處理寫一半的尾巴**：如果上次程式在寫最後一筆時當機，檔案尾巴會是半筆資料。`Open` 要能發現它、把它切掉，然後正常運作。

第 2、3 件合起來，就是你寫的**第一個復原（recovery）機制**。PostgreSQL 當機重啟時做的事（第 20 天你會自己做一次），本質上也是「讀日誌、重建狀態、丟掉沒寫完的部分」。

---

## 1. 觀念

### 1.1 墓碑（tombstone）

檔案只能往後加，所以刪除也是「加一筆」：

```
offset 0  : PUT    a = 1
offset 15 : PUT    b = 2
offset 30 : DELETE a          ← 墓碑：type = 2，value 是空的
```

讀的規則：**一個 key 最後一筆是什麼，就是什麼**。最後一筆是墓碑，這個 key 就是「不存在」。

這正是你第 2 天定義 `TypeDelete = 2` 的原因。

> 刪掉的資料其實還躺在檔案裡，要等第 6 天的 compaction 才會真正消失。PostgreSQL 也一樣：`DELETE` 只是把那一列標成「已刪除」，空間要等 `VACUUM` 回收。這也是為什麼「刪了很多資料，硬碟空間卻沒變小」。

### 1.2 重開時重建索引

索引只是「從檔案算出來的結果」，所以隨時可以重算：

```
index = 空的
off = 0
從檔案開頭一筆一筆 Decode：
    PUT    → index[key] = {off, 這筆的大小}
    DELETE → 從 index 刪掉 key
    off += 這筆的大小
```

一筆紀錄的大小 = `headerSize + len(key) + len(value)`。

這個迴圈和昨天的 `getByScan` 幾乎一樣，只是不是找一個 key，而是把每個 key 都記下來。

### 1.3 寫一半的尾巴

當機（斷電、程式被砍）可能發生在任何時刻，包括 `Write` 寫到一半的時候。這時檔案長這樣：

```
[完整的 PUT a] [完整的 PUT b] [PUT c 的前 7 個位元組]  ← 檔案在這裡結束
```

你的 `Decode` 已經會處理了：讀到 `[PUT c 的前 7 個位元組]` 時回傳 `io.ErrUnexpectedEOF`。CRC 對不上時回傳 `ErrCorrupt`。

遇到這兩種錯誤，`Open` 該怎麼辦？

- ❌ 回傳錯誤、拒絕開啟：資料庫永遠打不開了。
- ❌ 跳過它繼續讀：後面的位元組已經對不齊，會讀出垃圾。
- ✅ **把檔案從這裡切掉（truncate），只保留前面完整的部分。**

被切掉的那一筆，`Put` 當時根本還沒回傳成功（它死在 `Write` 裡），所以呼叫者從來沒被告知「寫入成功」。丟掉它是安全的。

### 1.4 前綴性質：怎麼定義「當機後是對的」？

這是今天最重要的觀念：

> **當機重開後，看到的資料必須等於「前 k 個操作都做完、後面的都沒做」的狀態，k 是某個數字。**

換句話說，當機只能讓你**少掉最後幾個操作**，不能：

- 出現一半的操作（value 只剩一半）
- 跳著少（第 5 個不見、第 6 個卻在）
- 出現從沒寫過的資料

這叫**前綴性質（prefix property）**。今天的 `TestCrashPrefix` 會把檔案在隨機位置截斷 100 次，每次都檢查重開後的狀態是不是某個前綴。

> 你可能會問：那第 k+1 個操作的 `Put` 有回傳成功，資料卻不見了怎麼辦？這就是「寫入成功到底寫到哪裡」的問題，答案在第 5 天（fsync）。

---

## 2. 今天會用到的 Go 知識

### 2.1 ⚠️ Windows 的坑：`O_APPEND` 的檔案不能 Truncate

我先自己做了一遍參考解，在 Windows 上實際試過：

```go
f, _ := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0o644)
err := f.Truncate(5)   // Windows：Access is denied.
```

原因是 Go 在 Windows 上開 `O_APPEND` 的檔案時，只申請「追加」權限，沒有「任意寫入」權限，而截斷需要後者。Linux 上則可以。

解法：**在用 `O_APPEND` 開檔之前**，先把掃描和截斷做完：

```go
// 1. 用唯讀方式開檔，掃描、建索引、算出有效長度 valid
// 2. 關掉
// 3. 如果檔案比 valid 長：os.Truncate(path, valid)   ← 用路徑截斷，不需要開檔
// 4. 再用 O_APPEND 開檔，size = valid
```

這也是寫資料庫時常見的事：**同一份程式在不同作業系統上的行為不一樣**，所以資料庫要在每個平台上測試。

### 2.2 唯讀開檔與「檔案不存在」

```go
f, err := os.Open(path) // 唯讀
if errors.Is(err, os.ErrNotExist) {
	// 第一次使用，還沒有檔案：索引是空的，有效長度 0
}
```

### 2.3 截斷

```go
err := os.Truncate(path, valid) // 把檔案變成只有前 valid 個位元組
```

### 2.4 `rand` 與可重現的隨機

```go
rng := rand.New(rand.NewSource(1))
rng.Intn(8)       // 0~7
rng.Int63n(100)   // 0~99（int64）
```

種子固定為 1，每次跑出來的隨機數字都一樣。隨機測試失敗時，你才能重跑出**同一個** bug 來除錯。

---

## 3. 步驟

| 檔案 | 狀態 |
|---|---|
| `logkv/logkv.go` | ✏️ 寫 `Delete`；改 `getByScan`；改 `Open` |
| `logkv/recovery_test.go` | 輔助工具、`TestDelete` 範例、`TestCrashPrefix` 已寫好；其他填 TODO |
| `logkv/get_test.go` | 拿掉 `TestGetAfterReopen` 的 `t.Skip` |

### 步驟 0（10 分鐘）：昨天的小清理

- `TestGetByScan` 改回測 `getByScan`，Get 的測試搬到 `TestGetIndexed`
- 刪掉已完成的 TODO 註解，`"bufio"` 移到標準函式庫那組 import

### 步驟 1（30 分鐘）：Delete

1. key 不在索引裡 → 直接回傳 nil，**什麼都不寫**（為什麼？提示 1）
2. 寫一筆 `TypeDelete` 的紀錄（Value 留空）
3. 寫入成功後：從索引刪掉 key，更新 size

寫 `TestDeleteMissing`。`TestDelete` 應該會通過。

### 步驟 2（20 分鐘）：getByScan 認得墓碑

掃描時遇到墓碑，要把「找到了」改回「沒找到」。寫 `TestGetByScanSeesTombstone`。

### 步驟 3（60 分鐘）：Open 重建索引並截斷尾巴

照 2.1 節的四個步驟改寫 `Open`。建議把掃描抽成一個函式：

```go
// load 從頭掃描檔案，回傳索引，以及最後一筆完整紀錄的結尾位置。
func load(path string) (map[string]entry, int64, error)
```

完成後：

- 拿掉 `TestGetAfterReopen` 的 `t.Skip`，它應該通過
- 寫 `TestReopenRebuildsIndex`、`TestTruncatedTail`

### 步驟 4（30 分鐘）：當機測試

拿掉 `TestCrashPrefix` 的 `t.Skip`，跑它。它已經寫好了，你的任務是**讀懂它**：

- `ends[i]` 記的是什麼？
- `k` 怎麼算出來的？為什麼 `ends[k] <= cut` 代表第 k 個操作「完整寫進去了」？
- 如果 Open 沒有截斷尾巴，哪一行會失敗？**真的試試看**：把截斷那行註解掉再跑。

### 收尾

- `go vet ./...`、`go test ./...` 全綠
- `NOTES.md` 寫 Day 4
- commit

---

## 4. 卡住時看的提示

<details>
<summary>提示 1：刪除不存在的 key，為什麼不寫墓碑？</summary>

寫了也不會錯，只是浪費空間。更重要的是測試會比較好寫：「刪除不存在的 key 不改變任何東西」很容易檢查（`db.size` 沒變）。
真正的資料庫也常這樣做，例如 PostgreSQL 的 `DELETE ... WHERE id = 999`，找不到就是 `DELETE 0`，什麼都不寫。

</details>

<details>
<summary>提示 2：getByScan 怎麼認墓碑？</summary>

原本：

```go
if bytes.Equal(rec.Key, key) {
	val = rec.Value
	found = true
}
```

只要把 `found = true` 改成 `found = rec.Type == TypePut`：最後一筆是 PUT 就是找到，是 DELETE 就是沒找到。

</details>

<details>
<summary>提示 3：load 的迴圈</summary>

```go
var off int64
for {
	rec, err := Decode(r)
	if errors.Is(err, io.EOF) {
		break // 正常讀完
	}
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, ErrCorrupt) {
		break // 殘缺或損壞：off 就是有效長度，後面的都不要
	}
	if err != nil {
		return nil, 0, err // 其他錯誤（例如磁碟讀取失敗）：真的出事了
	}
	n := headerSize + len(rec.Key) + len(rec.Value)
	// 依 rec.Type 更新 index ...
	off += int64(n)
}
return index, off, nil
```

記得用 `bufio.NewReader` 包起來，昨天量過它有多重要。

</details>

<details>
<summary>提示 4：檔案不存在時怎麼辦？</summary>

`load` 遇到 `os.ErrNotExist` 就回傳空索引和 0。然後 `Open` 用 `O_CREATE` 開檔時會建立它。
截斷前要先比較檔案大小：`os.Stat(path)` 拿到大小，比 valid 大才截斷。

</details>

<details>
<summary>提示 5：TestTruncatedTail 怎麼「製造」寫一半的檔案？</summary>

關掉資料庫之後，自己用 `os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o644)` 開檔，寫入半筆紀錄：

```go
f.Write(Encode(Record{Type: TypePut, Key: []byte("d"), Value: []byte("4")})[:7])
```

然後重開資料庫，檢查：舊資料都在、`d` 不存在、檔案大小被截回去了、而且之後還能正常 Put。

</details>

---

## 5. 想得更深一點（不用寫程式）

1. **損壞在中間怎麼辦？** 今天的做法是「遇到第一筆壞的，後面全丟」。如果是磁碟中間壞了一小塊，後面明明有好資料卻被丟掉了。真正的資料庫會怎麼做？（提示：PostgreSQL 的 WAL 也是遇到第一筆壞的就停止重放，但它的資料檔案還有別的保護。）
2. **重開越來越慢**：檔案 10GB 時，每次 Open 都要掃 10GB。Bitcask 用 hint 檔、PostgreSQL 用 checkpoint 解決，第 6 天和第 22 天會再遇到。
3. **Put 寫一半失敗、程式卻沒當機**（例如磁碟滿了）：檔案尾巴有半筆，`size` 卻沒更新，下一次 Put 的 offset 就錯了。你會怎麼修？（提示：失敗時把檔案截回 `db.size`，或把資料庫標成「壞掉，不能再寫」。）

---

## 6. 自我檢查

1. 為什麼 append-only 的刪除要寫一筆墓碑？
2. 讀到墓碑時，Get 應該回傳什麼？
3. 遇到殘缺的尾巴，為什麼「截斷」比「報錯」和「跳過」好？
4. 什麼是前綴性質？用自己的話說。
5. 為什麼在 Windows 上要先截斷、再用 O_APPEND 開檔？
6. 被截掉的那一筆，呼叫者有沒有被告知「寫入成功」？
