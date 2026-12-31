package pan115open

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"litepan/internal/domain"
	"litepan/internal/driver"
)

const maxPickCodeCacheEntries = 100_000

func normalizeIDs(fileIDs []string) []string {
	out := make([]string, 0, len(fileIDs))
	for _, id := range fileIDs {
		if id = strings.TrimSpace(id); id != "" {
			out = append(out, id)
		}
	}
	return out
}

func joinIDs(ids []string) string { return strings.Join(ids, ",") }

func (d *Driver) ResolveDownload(ctx context.Context, req driver.DownloadRequest) (*domain.DownloadInfo, error) {
	fileID := strings.TrimSpace(req.FileID)
	if fileID == "" {
		return nil, domain.Errorf(domain.CodeValidation, "file_id 不能为空")
	}

	var entry fileEntry
	pickCode := d.cachedPickCode(fileID)
	if pickCode == "" {
		query := urlValues(map[string]string{"file_id": fileID})
		if err := d.apiCall(ctx, http.MethodGet, pathFileInfo, query, nil, &entry); err != nil {
			return nil, err
		}
		d.rememberPickCode(entry)
		pickCode = entry.pickCode()
	}
	if pickCode == "" {
		name := entry.entryName()
		if name == "" {
			name = fileID
		}
		return nil, domain.Errorf(domain.CodeDriverError, "文件 %s 缺少 pick_code，无法获取下载链接", name)
	}

	ua := strings.TrimSpace(req.UA)
	if ua == "" {
		ua = defaultUA
	}
	form := urlValues(map[string]string{"pick_code": pickCode})
	var data json.RawMessage
	if err := d.apiCallWithHeaders(ctx, http.MethodPost, pathDownload, nil, form, map[string]string{
		"User-Agent": ua,
	}, &data); err != nil {
		return nil, err
	}
	downloadURL, size, name, err := parseDownloadURL(data, fileID)
	if err != nil {
		return nil, err
	}
	if size <= 0 {
		size = entry.entrySize()
	}
	if name == "" {
		name = entry.entryName()
	}
	headers := buildDownloadHeaders(ua)
	mode := domain.DownloadRedirect
	info := &domain.DownloadInfo{
		URL:         downloadURL,
		Mode:        mode,
		Size:        size,
		FileName:    name,
		Headers:     headers,
		ChunkSize:   downloadPartSize,
		Concurrency: downloadConcurrency,
		// 完整下载和跨盘使用大分片，减少长时下载的请求次数。
		TransferChunkSize: 128 << 20,
		// 多个下载区间并发读取同一文件时，CDN 可能返回 403。
		SerialProxyDownload: true,
		// redirect 与 proxy 共用临时直链有效期。
		Expiration: downloadLinkTTL,
	}
	if strings.EqualFold(strings.TrimSpace(d.add.DownloadMode), "proxy") {
		info.Mode = domain.DownloadProxy
		info.ForceProxy = true
	}
	return info, nil
}

func buildDownloadHeaders(ua string) http.Header {
	if ua == "" {
		ua = defaultUA
	}
	h := http.Header{}
	h.Set("User-Agent", ua)
	h.Set("Accept", "*/*")
	h.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
	h.Set("Accept-Encoding", "identity")
	h.Set("Connection", "keep-alive")
	h.Set("Cache-Control", "no-cache")
	h.Set("Pragma", "no-cache")
	return h
}

func (d *Driver) rememberPickCode(entry fileEntry) {
	id := entry.entryID()
	pc := entry.pickCode()
	if id == "" || pc == "" {
		return
	}
	d.pickMu.Lock()
	if d.pickBy == nil {
		d.pickBy = make(map[string]string)
	}
	if _, exists := d.pickBy[id]; !exists && len(d.pickBy) >= maxPickCodeCacheEntries {
		clear(d.pickBy)
	}
	d.pickBy[id] = pc
	d.pickMu.Unlock()
}

func (d *Driver) cachedPickCode(fileID string) string {
	id := strings.TrimSpace(fileID)
	if id == "" {
		return ""
	}
	d.pickMu.RLock()
	pc := d.pickBy[id]
	d.pickMu.RUnlock()
	return pc
}

func (d *Driver) DeletesToTrash() bool { return d.deleteMode() != "delete" }

func (d *Driver) DeleteFiles(ctx context.Context, fileIDs []string) error {
	ids := normalizeIDs(fileIDs)
	if len(ids) == 0 {
		return nil
	}
	var err error
	if d.DeletesToTrash() {
		err = d.trashFiles(ctx, ids)
	} else {
		err = d.permanentDelete(ctx, ids)
	}
	if err == nil {
		d.pickMu.Lock()
		for _, id := range ids {
			delete(d.pickBy, id)
		}
		d.pickMu.Unlock()
	}
	return err
}

func (d *Driver) trashFiles(ctx context.Context, ids []string) error {
	form := urlValues(map[string]string{"file_ids": joinIDs(ids)})
	return d.apiCall(ctx, http.MethodPost, pathDelete, nil, form, nil)
}

func (d *Driver) permanentDelete(ctx context.Context, ids []string) error {
	// 回收站列表单页最多 200 条。分批移入，未匹配的批次不执行永久删除。
	for batch := range slices.Chunk(ids, 200) {
		codes := make(map[string]bool, len(batch))
		for _, id := range batch {
			code := d.cachedPickCode(id)
			if code == "" {
				if _, err := d.GetFileInfo(ctx, id); err != nil {
					return err
				}
				code = d.cachedPickCode(id)
			}
			if code == "" || codes[code] {
				return domain.Errorf(domain.CodeDriverError, "无法确认文件提取码，已停止永久删除")
			}
			codes[code] = true
		}
		if err := d.trashFiles(ctx, batch); err != nil {
			return err
		}
		if err := d.deleteRecycled(ctx, codes); err != nil {
			return err
		}
	}
	return nil
}

func (d *Driver) deleteRecycled(ctx context.Context, codes map[string]bool) error {
	for attempt := 0; attempt < 8; attempt++ {
		delay := 300 * time.Millisecond
		if attempt == 0 {
			delay = 500 * time.Millisecond
		} else if attempt >= 5 {
			delay = 800 * time.Millisecond
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
		query := urlValues(map[string]string{"limit": "200", "offset": "0"})
		var records map[string]json.RawMessage
		if err := d.apiCall(ctx, http.MethodGet, pathRecycleList, query, nil, &records); err != nil {
			return err
		}
		matched := make(map[string]string, len(codes))
		for key, data := range records {
			var f recycleFile
			if json.Unmarshal(data, &f) != nil || !codes[f.PickCode] || f.Status != "0" || f.ID == "" || f.ID != key {
				continue
			}
			if matched[f.PickCode] != "" {
				return domain.Errorf(domain.CodeDriverError, "115 回收站匹配不唯一，文件已保留在回收站")
			}
			matched[f.PickCode] = f.ID
		}
		if len(matched) == len(codes) && len(matched) > 0 {
			tids := make([]string, 0, len(matched))
			for _, id := range matched {
				tids = append(tids, id)
			}
			return d.apiCall(ctx, http.MethodPost, pathRecycleDel, nil, urlValues(map[string]string{"tid": joinIDs(tids)}), nil)
		}
	}
	return domain.Errorf(domain.CodeDriverError, "115 回收站记录未完整匹配，文件已保留在回收站")
}

func (d *Driver) MoveFiles(ctx context.Context, fileIDs []string, targetParentID, _ string) error {
	ids := normalizeIDs(fileIDs)
	if len(ids) == 0 {
		return nil
	}
	form := urlValues(map[string]string{
		"file_ids": joinIDs(ids),
		"to_cid":   d.normalizeParent(targetParentID),
	})
	return d.apiCall(ctx, http.MethodPost, pathMove, nil, form, nil)
}

func (d *Driver) CopyFiles(ctx context.Context, fileIDs []string, targetParentID string) error {
	ids := normalizeIDs(fileIDs)
	if len(ids) == 0 {
		return nil
	}
	form := urlValues(map[string]string{
		"file_id": joinIDs(ids),
		"pid":     d.normalizeParent(targetParentID),
		"nodupli": "0",
	})
	return d.apiCall(ctx, http.MethodPost, pathCopy, nil, form, nil)
}

func (d *Driver) RenameFile(ctx context.Context, fileID, newName string) error {
	id := strings.TrimSpace(fileID)
	name := strings.TrimSpace(newName)
	if id == "" {
		return domain.Errorf(domain.CodeValidation, "file_id 不能为空")
	}
	if name == "" {
		return domain.Errorf(domain.CodeValidation, "新名称不能为空")
	}
	form := urlValues(map[string]string{
		"file_id":   id,
		"file_name": name,
	})
	return d.apiCall(ctx, http.MethodPost, pathRename, nil, form, nil)
}

func (d *Driver) CreateFolder(ctx context.Context, parentID, name string) (*domain.FileItem, error) {
	folderName := strings.TrimSpace(name)
	if folderName == "" {
		return nil, domain.Errorf(domain.CodeValidation, "文件夹名称不能为空")
	}
	form := urlValues(map[string]string{
		"pid":       d.normalizeParent(parentID),
		"file_name": folderName,
	})
	var out mkdirResp
	if err := d.apiCall(ctx, http.MethodPost, pathMkdir, nil, form, &out); err != nil {
		return nil, err
	}
	folderID := strings.TrimSpace(out.Cid)
	if folderID == "" {
		folderID = strings.TrimSpace(out.FileID)
	}
	return &domain.FileItem{
		ID:     folderID,
		Name:   folderName,
		IsDir:  true,
		IDKind: domain.IDStable,
	}, nil
}
