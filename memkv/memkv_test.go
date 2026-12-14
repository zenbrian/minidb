package memkv

import (
	"testing"

	"minidb"
	"minidb/kvtest"
)

// 用共用測試套件測 MemKV。之後每個引擎都會有一個這樣的檔案。
func TestSuite(t *testing.T) {
	kvtest.RunSuite(t, func() minidb.KV { return New() })
}
