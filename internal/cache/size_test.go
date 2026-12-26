package cache

import (
	"strings"
	"testing"

	"litepan/internal/domain"
)

func TestFileListPayloadCountsWithoutSerializing(t *testing.T) {
	list := []domain.FileItem{{
		ID:   "id",
		Name: "name",
		Hash: map[domain.HashType]string{domain.HashMD5: "0123456789abcdef"},
	}}
	if got := fileListPayload(list); got <= int64(len(list))*104 {
		t.Fatalf("文件列表估算漏掉了字符串或哈希内容：%d", got)
	}
	if allocs := testing.AllocsPerRun(100, func() { _ = fileListPayload(list) }); allocs != 0 {
		t.Fatalf("fileListPayload 应不再分配序列化内存，实际 %.1f allocs/run", allocs)
	}
}

func TestFileListPayloadGrowsWithLongNames(t *testing.T) {
	short := fileListPayload([]domain.FileItem{{Name: "电影.mkv"}})
	long := fileListPayload([]domain.FileItem{{Name: "电影" + strings.Repeat("长", 1000) + ".mkv"}})
	if long-short < 3000 {
		t.Fatalf("名字增长应反映在内存估算中：short=%d long=%d", short, long)
	}
}
