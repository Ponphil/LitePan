package embyproxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"litepan/internal/domain"
)

const (
	embyMediaInfoPageSize    = 200
	embyMediaInfoConcurrency = 2
	embyMediaInfoRecheckWait = time.Second
	embyMediaInfoDispatchGap = time.Second
)

type CompleteMediaInfoRequest struct {
	ConfigID  string `json:"config_id"`
	Mode      string `json:"mode"`
	LibraryID string `json:"library_id"`
}

type CompleteMediaInfoResult struct {
	ConfigID    string   `json:"config_id"`
	ConfigName  string   `json:"config_name"`
	Mode        string   `json:"mode"`
	LibraryID   string   `json:"library_id,omitempty"`
	LibraryName string   `json:"library_name,omitempty"`
	Scanned     int      `json:"scanned"`
	Missing     int      `json:"missing"`
	Completed   int      `json:"completed"`
	TimedOut    int      `json:"timed_out"`
	Failed      int      `json:"failed"`
	Unchanged   int      `json:"unchanged"`
	FailedItems []string `json:"failed_items,omitempty"`
}

type embyMediaStream struct {
	Type string `json:"Type"`
}

type embyMediaInfoSource struct {
	ID           string            `json:"Id"`
	Name         string            `json:"Name"`
	Path         string            `json:"Path"`
	MediaStreams []embyMediaStream `json:"MediaStreams"`
}

type embyMediaInfoItem struct {
	ID           string                `json:"Id"`
	Name         string                `json:"Name"`
	Path         string                `json:"Path"`
	MediaStreams []embyMediaStream     `json:"MediaStreams"`
	MediaSources []embyMediaInfoSource `json:"MediaSources"`
}

type mediaInfoKey struct {
	itemID, sourceID string
}

func (key mediaInfoKey) normalized() mediaInfoKey {
	key.sourceID = strings.ToLower(key.sourceID)
	return key
}

type mediaInfoTarget struct {
	key       mediaInfoKey
	name      string
	complete  bool
	supported bool
}

type embyMediaInfoPage struct {
	Items            []embyMediaInfoItem `json:"Items"`
	TotalRecordCount int                 `json:"TotalRecordCount"`
}

func (s *Service) CompleteMediaInfo(ctx context.Context, req CompleteMediaInfoRequest) (CompleteMediaInfoResult, error) {
	cfg, err := s.resolveConfig(req.ConfigID)
	if err != nil {
		return CompleteMediaInfoResult{}, err
	}
	if strings.TrimSpace(cfg.EmbyURL) == "" || strings.TrimSpace(cfg.APIKey) == "" {
		return CompleteMediaInfoResult{}, domain.Errorf(domain.CodeValidation, "请先完善 Emby/Jellyfin 地址和 API Key")
	}
	result := CompleteMediaInfoResult{ConfigID: cfg.ID, ConfigName: cfg.Name, Mode: strings.TrimSpace(req.Mode)}
	if result.Mode == "" {
		result.Mode = "global"
	}
	if result.Mode != "global" && result.Mode != "library" {
		return CompleteMediaInfoResult{}, domain.Errorf(domain.CodeValidation, "Emby/Jellyfin 执行范围无效")
	}
	if result.Mode == "library" {
		result.LibraryID = strings.TrimSpace(req.LibraryID)
		if result.LibraryID == "" {
			return CompleteMediaInfoResult{}, domain.Errorf(domain.CodeValidation, "请选择 Emby/Jellyfin 媒体库")
		}
		libraries, listErr := s.listLibraries(ctx, cfg)
		if listErr != nil {
			return CompleteMediaInfoResult{}, listErr
		}
		for _, library := range libraries {
			if library.ID == result.LibraryID {
				result.LibraryName = library.Name
				break
			}
		}
		if result.LibraryName == "" {
			return CompleteMediaInfoResult{}, domain.Errorf(domain.CodeValidation, "所选 Emby/Jellyfin 媒体库不存在")
		}
	}

	base := strings.TrimRight(cfg.EmbyURL, "/")
	var recheckItems []mediaInfoProbeResult
	for start := 0; ; start += embyMediaInfoPageSize {
		page, listErr := s.listMediaInfoItems(ctx, base, cfg.APIKey, result.LibraryID, start)
		if listErr != nil {
			return CompleteMediaInfoResult{}, listErr
		}
		s.discoverMediaInfoSources(ctx, base, cfg.APIKey, page.Items, func(item embyMediaInfoItem) bool {
			if len(item.MediaSources) == 0 {
				return item.Path != "" && mediaInfoPathSupported(item.Path)
			}
			return len(item.MediaSources) == 1 && (item.Path != "" || item.MediaSources[0].ID != "") &&
				mediaInfoPathSupported(item.Path) && mediaInfoPathSupported(item.MediaSources[0].Path)
		})
		if err := ctx.Err(); err != nil {
			return result, err
		}
		var missing []mediaInfoTarget
		for _, item := range page.Items {
			for _, target := range mediaInfoTargets(item) {
				result.Scanned++
				if target.complete || !target.supported {
					continue
				}
				result.Missing++
				missing = append(missing, target)
			}
		}
		for probe := range s.probeMediaInfoItems(ctx, base, cfg.APIKey, missing) {
			if probe.err == nil || probe.timedOut {
				if probe.timedOut {
					result.TimedOut++
				}
				recheckItems = append(recheckItems, probe)
				continue
			}
			result.Failed++
			result.FailedItems = append(result.FailedItems, probe.target.name)
			s.log.Warn("Emby/Jellyfin 补全媒体信息失败", "config_id", cfg.ID, "item_id", probe.target.key.itemID,
				"media_source_id", probe.target.key.sourceID, "item_name", probe.target.name, "error", probe.err)
		}
		if len(page.Items) < embyMediaInfoPageSize || (page.TotalRecordCount > 0 && start+len(page.Items) >= page.TotalRecordCount) {
			break
		}
	}
	if len(recheckItems) > 0 && ctx.Err() == nil {
		timer := time.NewTimer(embyMediaInfoRecheckWait)
		defer timer.Stop()
		select {
		case <-ctx.Done():
		case <-timer.C:
			completed, err := s.recheckMediaInfoItems(ctx, base, cfg.APIKey, recheckItems)
			if err != nil {
				return CompleteMediaInfoResult{}, err
			}
			for _, probe := range recheckItems {
				if completed[probe.target.key.normalized()] {
					result.Completed++
					if probe.timedOut {
						result.TimedOut--
					}
				} else if !probe.timedOut {
					result.Unchanged++
				}
			}
		}
	}
	s.log.Info("Emby/Jellyfin 补全媒体信息完成", "config_id", cfg.ID, "library_id", result.LibraryID, "scanned", result.Scanned, "missing", result.Missing, "completed", result.Completed, "timed_out", result.TimedOut, "unchanged", result.Unchanged, "failed", result.Failed)
	return result, nil
}

func (s *Service) recheckMediaInfoItems(ctx context.Context, base, apiKey string, probes []mediaInfoProbeResult) (map[mediaInfoKey]bool, error) {
	wanted := make(map[string][]string)
	var ids []string
	for _, probe := range probes {
		key := probe.target.key
		if _, exists := wanted[key.itemID]; !exists {
			ids = append(ids, key.itemID)
		}
		wanted[key.itemID] = append(wanted[key.itemID], key.sourceID)
	}
	completed := make(map[mediaInfoKey]bool)
	for start := 0; start < len(ids); start += 100 {
		end := min(start+100, len(ids))
		page, err := s.queryMediaInfoItems(ctx, base, apiKey, url.Values{"Ids": {strings.Join(ids[start:end], ",")}})
		if err != nil {
			return nil, err
		}
		s.discoverMediaInfoSources(ctx, base, apiKey, page.Items, func(item embyMediaInfoItem) bool {
			for _, id := range wanted[item.ID] {
				if id != "" && !slices.ContainsFunc(item.MediaSources, func(source embyMediaInfoSource) bool {
					return strings.EqualFold(id, source.ID)
				}) {
					return true
				}
			}
			return false
		})
		for _, item := range page.Items {
			targets := mediaInfoTargets(item)
			for _, target := range targets {
				completed[target.key.normalized()] = target.complete
			}
			if len(targets) == 1 {
				// 兼容首次列表未返回 MediaSources、复查时补齐单一来源的服务端。
				completed[mediaInfoKey{itemID: item.ID}] = targets[0].complete
			}
		}
	}
	return completed, nil
}

func (s *Service) listMediaInfoItems(ctx context.Context, base, apiKey, libraryID string, start int) (embyMediaInfoPage, error) {
	query := make(url.Values)
	query.Set("Recursive", "true")
	query.Set("IncludeItemTypes", "Movie,Video,Episode")
	query.Set("StartIndex", strconv.Itoa(start))
	query.Set("Limit", strconv.Itoa(embyMediaInfoPageSize))
	if libraryID != "" {
		query.Set("ParentId", libraryID)
	}
	return s.queryMediaInfoItems(ctx, base, apiKey, query)
}

func (s *Service) queryMediaInfoItems(ctx context.Context, base, apiKey string, query url.Values) (embyMediaInfoPage, error) {
	for key, value := range mediaServerQuery(apiKey) {
		query[key] = value
	}
	query.Set("Fields", "MediaStreams,MediaSources,Path")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/Items?"+query.Encode(), nil)
	if err != nil {
		return embyMediaInfoPage{}, domain.Wrap(domain.CodeInternal, err)
	}
	setMediaServerAuth(req, apiKey)
	resp, err := s.client.Do(req)
	if err != nil {
		return embyMediaInfoPage{}, embyTestConnectError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= http.StatusBadRequest {
		return embyMediaInfoPage{}, embyTestHTTPError(resp.StatusCode)
	}
	var page embyMediaInfoPage
	if err := json.NewDecoder(resp.Body).Decode(&page); err != nil {
		return embyMediaInfoPage{}, domain.Wrap(domain.CodeInternal, err)
	}
	return page, nil
}

func mediaInfoTargets(item embyMediaInfoItem) []mediaInfoTarget {
	if len(item.MediaSources) == 0 || (len(item.MediaSources) == 1 && item.MediaSources[0].ID == "") {
		target := mediaInfoTarget{key: mediaInfoKey{itemID: item.ID}, name: item.Name,
			complete: countNonSubtitleStreams(item.MediaStreams) >= 2, supported: mediaInfoPathSupported(item.Path)}
		if len(item.MediaSources) > 0 {
			source := item.MediaSources[0]
			target.supported = target.supported && mediaInfoPathSupported(source.Path)
			target.complete = target.complete || countNonSubtitleStreams(source.MediaStreams) >= 2
		}
		return []mediaInfoTarget{target}
	}

	targets := make([]mediaInfoTarget, 0, len(item.MediaSources))
	seen := make(map[string]struct{})
	for _, source := range item.MediaSources {
		sourceID := strings.TrimSpace(source.ID)
		if sourceID == "" {
			continue
		}
		key := strings.ToLower(sourceID)
		if _, duplicate := seen[key]; duplicate {
			continue
		}
		seen[key] = struct{}{}
		primary := len(item.MediaSources) == 1 || strings.EqualFold(sourceID, item.ID) || (source.Path != "" && source.Path == item.Path)
		target := mediaInfoTarget{
			key: mediaInfoKey{item.ID, sourceID}, name: item.Name,
			supported: mediaInfoPathSupported(source.Path) && (!primary || mediaInfoPathSupported(item.Path)),
			complete: countNonSubtitleStreams(source.MediaStreams) >= 2 ||
				(primary && source.MediaStreams == nil && countNonSubtitleStreams(item.MediaStreams) >= 2),
		}
		if len(item.MediaSources) > 1 {
			name := strings.TrimSpace(source.Name)
			if name == "" {
				name = sourceID
			}
			target.name += " · " + name
		}
		targets = append(targets, target)
	}
	return targets
}

func countNonSubtitleStreams(streams []embyMediaStream) int {
	nonSubtitleStreams := 0
	for _, stream := range streams {
		if !strings.EqualFold(strings.TrimSpace(stream.Type), "Subtitle") {
			nonSubtitleStreams++
		}
	}
	return nonSubtitleStreams
}

func mediaInfoPathSupported(rawPath string) bool {
	path := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(rawPath), "\\", "/"))
	if parsed, err := url.Parse(path); err == nil && parsed.Path != "" {
		path = parsed.Path
	}
	path = strings.TrimSuffix(path, ".strm")
	return !strings.HasSuffix(path, ".iso") && !strings.Contains(path, "/bdmv/") && !strings.Contains(path, "/video_ts/")
}

func (s *Service) discoverMediaInfoSources(ctx context.Context, base, apiKey string, items []embyMediaInfoItem, needsDetails func(embyMediaInfoItem) bool) {
	var group errgroup.Group
	group.SetLimit(embyMediaInfoConcurrency)
	for index, item := range items {
		if ctx.Err() != nil {
			break
		}
		if item.ID == "" || !needsDetails(item) {
			continue
		}
		group.Go(func() error {
			resp, err := s.requestMediaInfo(ctx, base, apiKey, http.MethodGet, mediaInfoKey{itemID: item.ID})
			if err != nil {
				return nil
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				return nil
			}
			var detail struct {
				MediaSources []embyMediaInfoSource `json:"MediaSources"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&detail); err != nil {
				return nil
			}
			for _, source := range detail.MediaSources {
				if source.ID != "" && !slices.ContainsFunc(item.MediaSources, func(known embyMediaInfoSource) bool {
					return strings.EqualFold(source.ID, known.ID)
				}) {
					item.MediaSources = append(item.MediaSources, source)
				}
			}
			items[index] = item
			return nil
		})
	}
	_ = group.Wait()
}

type mediaInfoProbeResult struct {
	target   mediaInfoTarget
	timedOut bool
	err      error
}

func (s *Service) probeMediaInfoItems(ctx context.Context, base, apiKey string, items []mediaInfoTarget) <-chan mediaInfoProbeResult {
	results := make(chan mediaInfoProbeResult, len(items))
	if len(items) == 0 {
		close(results)
		return results
	}
	jobs := make(chan mediaInfoTarget, len(items))
	for _, item := range items {
		jobs <- item
	}
	close(jobs)
	workers := min(embyMediaInfoConcurrency, len(items))
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			first := true
			for item := range jobs {
				if !first {
					timer := time.NewTimer(embyMediaInfoDispatchGap)
					select {
					case <-ctx.Done():
						timer.Stop()
					case <-timer.C:
					}
				}
				first = false
				timedOut, err := s.probeMediaInfo(ctx, base, apiKey, item.key)
				results <- mediaInfoProbeResult{target: item, timedOut: timedOut, err: err}
			}
		}()
	}
	go func() {
		wg.Wait()
		close(results)
	}()
	return results
}

func (s *Service) probeMediaInfo(ctx context.Context, base, apiKey string, key mediaInfoKey) (bool, error) {
	if strings.TrimSpace(key.itemID) == "" {
		return false, domain.Errorf(domain.CodeValidation, "Emby/Jellyfin 条目 ID 为空")
	}
	resp, err := s.requestMediaInfo(ctx, base, apiKey, http.MethodPost, key)
	if err != nil {
		var netErr net.Error
		if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
			return true, errors.New("等待 Emby/Jellyfin 媒体信息提取超时")
		}
		return false, embyTestConnectError(err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return false, fmt.Errorf("媒体信息提取失败，Emby/Jellyfin 返回 HTTP %d", resp.StatusCode)
	}
	return false, nil
}

func (s *Service) requestMediaInfo(ctx context.Context, base, apiKey, method string, key mediaInfoKey) (*http.Response, error) {
	var body io.Reader
	if key.sourceID != "" {
		data, err := json.Marshal(struct{ MediaSourceId string }{key.sourceID})
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(data)
	}
	query := mediaServerQuery(apiKey)
	if key.sourceID != "" {
		query.Set("MediaSourceId", key.sourceID)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+"/Items/"+url.PathEscape(key.itemID)+"/PlaybackInfo?"+query.Encode(), body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	setMediaServerAuth(req, apiKey)
	return s.client.Do(req)
}
