package pan115open

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"litepan/internal/domain"
	"litepan/internal/driver"
)

const (
	fullListPageSize       = 1150
	fullListEmptyRetryWait = 250 * time.Millisecond
)

// ListAllFiles 使用 cur=0 让服务端递归展开 rootID 下全部文件，分页拉取。
// 该模式不返回文件夹，条目自带 pid，由上层结合 pid→路径 缓存还原目录结构。
// 分页以复查后的空页结束。总数变化或条目异常时保留可用结果，并标记清单不完整。
func (d *Driver) ListAllFiles(ctx context.Context, rootID string) (driver.FullListResult, error) {
	root := d.normalizeParent(rootID)
	return collectFullListPages(ctx, func(ctx context.Context, offset, limit int) (fullListPage, error) {
		query := urlValues(map[string]string{
			"cid":      root,
			"limit":    strconv.Itoa(limit),
			"offset":   strconv.Itoa(offset),
			"show_dir": "0",
			"cur":      "0",
		})
		var page fullListPage
		if err := d.apiCallFull(ctx, http.MethodGet, pathList, query, nil, &page); err != nil {
			return fullListPage{}, err
		}
		return page, nil
	})
}

type fullListPage struct {
	Count *int64      `json:"count"`
	Data  []fileEntry `json:"data"`
}

type fullListPageFetcher func(context.Context, int, int) (fullListPage, error)

func collectFullListPages(ctx context.Context, fetch fullListPageFetcher) (driver.FullListResult, error) {
	var result driver.FullListResult
	offset := 0
	var expected *int64
	seen := make(map[string]struct{})
	blockCleanup := func(reason string) {
		if result.IncompleteReason == "" {
			result.IncompleteReason = "115 全量清单无法确认完整：" + reason
		}
	}
	for {
		if err := ctx.Err(); err != nil {
			return driver.FullListResult{}, err
		}
		page, err := fetch(ctx, offset, fullListPageSize)
		if err != nil {
			return driver.FullListResult{}, err
		}
		if len(page.Data) == 0 {
			timer := time.NewTimer(fullListEmptyRetryWait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return driver.FullListResult{}, ctx.Err()
			case <-timer.C:
			}
			page, err = fetch(ctx, offset, fullListPageSize)
			if err != nil {
				return driver.FullListResult{}, err
			}
		}
		switch {
		case page.Count == nil || *page.Count < 0:
			blockCleanup(fmt.Sprintf("偏移 %d 的文件总数缺失或无效", offset))
		case expected == nil:
			expected = page.Count
		case *page.Count != *expected:
			blockCleanup(fmt.Sprintf("分页期间文件总数由 %d 变为 %d（偏移 %d）", *expected, *page.Count, offset))
		}
		if len(page.Data) == 0 {
			if expected != nil && *expected != int64(len(seen)) {
				blockCleanup(fmt.Sprintf("声明 %d 个文件，实际获取 %d 个不同文件", *expected, len(seen)))
			}
			break
		}
		before := len(seen)
		for _, f := range page.Data {
			fileID := f.entryID()
			if fileID == "" {
				blockCleanup(fmt.Sprintf("偏移 %d 的条目缺少文件 ID", offset))
				continue
			}
			if _, duplicate := seen[fileID]; duplicate {
				blockCleanup(fmt.Sprintf("文件 ID %s 在偏移 %d 重复出现", fileID, offset))
				continue
			}
			seen[fileID] = struct{}{}
			if isTrashed(f) {
				continue
			}
			name, parentID := f.entryName(), f.parentID()
			if name == "" || parentID == "" || f.isDirectory() {
				blockCleanup(fmt.Sprintf("偏移 %d 的条目 %s 缺少有效文件名或父目录，或返回了目录", offset, fileID))
				continue
			}
			result.Entries = append(result.Entries, driver.FullListEntry{
				FileID:   fileID,
				ParentID: parentID,
				Name:     name,
				Size:     f.entrySize(),
				Sha1:     strings.TrimSpace(f.Sha1),
				PickCode: f.pickCode(),
				MTime:    f.entryMTime(),
			})
		}
		if len(seen) == before {
			break
		}
		offset += len(page.Data)
	}
	return result, nil
}

// ResolveDirPath 通过 /open/folder/get_info 拼出相对于账号挂载根的目录路径。
func (d *Driver) ResolveDirPath(ctx context.Context, dirID string) (domain.RemoteDirPath, error) {
	id := strings.TrimSpace(dirID)
	rootID := d.rootID()
	if id == rootID {
		return domain.RemoteDirPath{AncestorIDs: []string{rootID}}, nil
	}
	query := urlValues(map[string]string{"file_id": id})
	var info fileEntry
	if err := d.apiCall(ctx, http.MethodGet, pathFileInfo, query, nil, &info); err != nil {
		return domain.RemoteDirPath{}, err
	}
	if info.entryID() == "" {
		return domain.RemoteDirPath{}, domain.Errf(domain.CodeNotFound)
	}
	if info.entryID() != id {
		return domain.RemoteDirPath{}, domain.Errorf(domain.CodeDriverError, "115 返回的目录 ID 与请求不一致")
	}
	path, ok := buildDirPath(info.Paths, id, info.entryName(), rootID)
	if !ok {
		return domain.RemoteDirPath{}, domain.Errorf(domain.CodeDriverError, "115 目录祖先信息不完整或不在账号挂载根下")
	}
	return path, nil
}

func buildDirPath(paths []dirPathEntry, dirID, selfName, rootID string) (domain.RemoteDirPath, bool) {
	segs := make([]string, 0, len(paths)+1)
	ids := []string{rootID}
	seen := map[string]struct{}{rootID: {}, dirID: {}}
	foundRoot := rootID == "0"
	for i, p := range paths {
		id := strings.TrimSpace(p.FileID.String())
		if id == rootID {
			if len(segs) != 0 {
				return domain.RemoteDirPath{}, false
			}
			foundRoot = true
			continue
		}
		if id == "0" || !foundRoot {
			continue
		}
		if id == dirID && i == len(paths)-1 {
			break
		}
		name := pathSegmentName(p.FileName)
		if _, duplicate := seen[id]; duplicate || id == "" || name == "" {
			return domain.RemoteDirPath{}, false
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
		segs = append(segs, name)
	}
	name := pathSegmentName(selfName)
	if !foundRoot || name == "" {
		return domain.RemoteDirPath{}, false
	}
	return domain.RemoteDirPath{Path: strings.Join(append(segs, name), "/"), AncestorIDs: append(ids, dirID)}, true
}

// pathSegmentName 把目录名里会被误当成层级的分隔符替换掉。
//
// 网盘目录名允许包含 "/"。直接把名字拼进以 "/" 分隔的路径里，上层（STRM 扫描）
// 就再也分不清「一个名字带斜杠的目录」和「多层目录」，会把本地 strm 建到错误的多层
// 目录下，并把正确位置的文件当成过期清理掉。段内去掉分隔符即可杜绝伪造层级。
func pathSegmentName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	name = strings.ReplaceAll(name, "/", "_")
	return strings.ReplaceAll(name, "\\", "_")
}

var (
	_ driver.FullListLister = (*Driver)(nil)
)
