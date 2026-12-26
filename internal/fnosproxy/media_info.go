package fnosproxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"litepan/internal/domain"
)

const (
	fnosMediaInfoPageSize  = 30
	fnosMediaInfoUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
)

var (
	fnosMediaInfoProbeTimeout    = 60 * time.Second
	fnosMediaInfoRecheckTimeout  = 15 * time.Second
	fnosMediaInfoRecheckInterval = 500 * time.Millisecond
)

type CompleteMediaInfoRequest struct {
	LibraryID string `json:"library_id"`
}

type CompleteMediaInfoResult struct {
	LibraryID       string   `json:"library_id"`
	LibraryName     string   `json:"library_name,omitempty"`
	Libraries       int      `json:"libraries"`
	Scanned         int      `json:"scanned"`
	AlreadyComplete int      `json:"already_complete"`
	Missing         int      `json:"missing"`
	Completed       int      `json:"completed"`
	TimedOut        int      `json:"timed_out"`
	Failed          int      `json:"failed"`
	Unchanged       int      `json:"unchanged"`
	Skipped         int      `json:"skipped"`
	FailedItems     []string `json:"failed_items,omitempty"`
}

type fnosMediaInfoItem struct {
	GUID        string          `json:"guid"`
	Type        string          `json:"type"`
	Title       string          `json:"title"`
	TVTitle     string          `json:"tv_title"`
	Name        string          `json:"name"`
	MediaStream json.RawMessage `json:"media_stream"`
}

type fnosMediaInfoPage struct {
	List       []fnosMediaInfoItem `json:"list"`
	Total      json.RawMessage     `json:"total"`
	TotalCount json.RawMessage     `json:"total_count"`
}

type fnosPlayInfo struct {
	MediaGUID string `json:"media_guid"`
}

func (s *Service) CompleteMediaInfo(ctx context.Context, req CompleteMediaInfoRequest) (CompleteMediaInfoResult, error) {
	libraryID := strings.TrimSpace(req.LibraryID)
	if s == nil {
		return CompleteMediaInfoResult{}, domain.Errorf(domain.CodeInternal, "飞牛影视服务未就绪")
	}
	if !s.beginMediaInfoCompletion(libraryID) {
		return CompleteMediaInfoResult{}, domain.Errorf(domain.CodeValidation, "飞牛影视媒体信息补全正在进行，请稍后再试")
	}
	defer s.endMediaInfoCompletion(libraryID)

	result := CompleteMediaInfoResult{LibraryID: libraryID}
	token, err := s.loginManagement(ctx, ManagementUpdateRequest{})
	if err != nil {
		return result, err
	}
	libraries, err := s.listLibrariesWithToken(ctx, token)
	if err != nil {
		return result, err
	}
	var targets []MediaLibrary
	if libraryID == "" {
		targets = libraries
		result.LibraryName = "全部媒体库"
		if len(targets) == 0 {
			return result, domain.Errorf(domain.CodeValidation, "没有可用的飞牛影视媒体库")
		}
	} else {
		for _, library := range libraries {
			if library.ID == libraryID {
				targets = []MediaLibrary{library}
				result.LibraryName = library.Name
				break
			}
		}
		if len(targets) == 0 {
			return result, domain.Errorf(domain.CodeValidation, "所选飞牛影视媒体库不存在")
		}
	}
	result.Libraries = len(targets)

	var libraryErrors []string
	for _, library := range targets {
		if err := s.completeFnosMediaInfoLibrary(ctx, token, library, &result); err != nil {
			if ctx.Err() != nil {
				return result, ctx.Err()
			}
			if len(targets) == 1 {
				return result, err
			}
			libraryErrors = append(libraryErrors, fmt.Sprintf("%s: %v", library.Name, err))
			s.log.Warn("飞牛影视补全媒体信息时单个媒体库处理失败", "library_id", library.ID, "library_name", library.Name, "err", err)
			continue
		}
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
	}
	if len(libraryErrors) > 0 {
		return result, domain.Errorf(domain.CodeDriverError, "飞牛影视补全部分媒体库失败：%s", strings.Join(libraryErrors, "；"))
	}
	s.log.Info("飞牛影视补全媒体信息完成",
		"library_id", libraryID, "library_name", result.LibraryName,
		"libraries", result.Libraries, "scanned", result.Scanned,
		"already_complete", result.AlreadyComplete, "missing", result.Missing,
		"completed", result.Completed, "timed_out", result.TimedOut,
		"failed", result.Failed, "unchanged", result.Unchanged, "skipped", result.Skipped)
	return result, nil
}

func (s *Service) completeFnosMediaInfoLibrary(ctx context.Context, token string, library MediaLibrary, result *CompleteMediaInfoResult) error {
	seen := make(map[string]struct{})
	fetched := 0
	total := 0
	for page := 1; ; page++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		pageData, listErr := s.listFnosMediaInfoItems(ctx, token, library.ID, page)
		if listErr != nil {
			return listErr
		}
		if len(pageData.List) == 0 {
			break
		}
		fetched += len(pageData.List)
		if total == 0 {
			total = fnosJSONInt(pageData.Total)
			if total == 0 {
				total = fnosJSONInt(pageData.TotalCount)
			}
		}
		for _, item := range pageData.List {
			GUID := strings.TrimSpace(item.GUID)
			if GUID == "" {
				continue
			}
			if _, ok := seen[GUID]; ok {
				continue
			}
			seen[GUID] = struct{}{}
			result.Scanned++
			if !fnosMediaInfoTypeSupported(item.Type) {
				result.Skipped++
				continue
			}
			if fnosMediaStreamHasResolutions(item.MediaStream) {
				result.AlreadyComplete++
				continue
			}
			result.Missing++
			s.completeOneFnosMediaInfo(ctx, token, library.ID, item, result)
			if ctx.Err() != nil {
				return ctx.Err()
			}
		}
		if total > 0 {
			if fetched >= total {
				break
			}
		} else if len(pageData.List) < fnosMediaInfoPageSize {
			break
		}
		if page >= 10000 {
			return domain.Errorf(domain.CodeInternal, "飞牛影视媒体条目分页超出限制")
		}
	}
	return nil
}

func (s *Service) completeOneFnosMediaInfo(ctx context.Context, token, libraryID string, item fnosMediaInfoItem, result *CompleteMediaInfoResult) {
	itemCtx, cancel := context.WithTimeout(ctx, fnosMediaInfoProbeTimeout)
	defer cancel()

	var play fnosPlayInfo
	if err := s.managementRequest(itemCtx, token, http.MethodPost, "/play/info", map[string]any{
		"item_guid": item.GUID,
	}, &play); err != nil {
		s.recordFnosMediaInfoFailure(ctx, itemCtx, libraryID, item, err, result)
		return
	}
	mediaGUID := strings.TrimSpace(play.MediaGUID)
	if mediaGUID == "" {
		result.Skipped++
		return
	}
	if err := s.managementRequest(itemCtx, token, http.MethodPost, "/stream", map[string]any{
		"media_guid": mediaGUID,
		"ip":         "127.0.0.1",
		"header": map[string]any{
			"User-Agent": []string{fnosMediaInfoUserAgent},
		},
	}, nil); err != nil {
		s.recordFnosMediaInfoFailure(ctx, itemCtx, libraryID, item, err, result)
		return
	}
	completed, err := s.confirmFnosMediaInfo(itemCtx, token, item.GUID)
	if err != nil {
		s.recordFnosMediaInfoFailure(ctx, itemCtx, libraryID, item, err, result)
		return
	}
	if !completed {
		result.Unchanged++
		return
	}
	result.Completed++
	var streamList json.RawMessage
	if err := s.managementRequest(itemCtx, token, http.MethodGet,
		"/stream/list/"+url.PathEscape(item.GUID), nil, &streamList); err == nil {
		if !fnosJSONNonEmpty(streamList) {
			s.log.Warn("飞牛影视补全后媒体流列表仍为空", "library_id", libraryID, "item_guid", item.GUID)
		}
	} else {
		s.log.Warn("飞牛影视补全后核对媒体流列表失败", "library_id", libraryID, "item_guid", item.GUID, "err", err)
	}
}

func (s *Service) recordFnosMediaInfoFailure(parentCtx, itemCtx context.Context, libraryID string, item fnosMediaInfoItem, err error, result *CompleteMediaInfoResult) {
	if parentCtx.Err() != nil {
		return
	}
	if errors.Is(itemCtx.Err(), context.DeadlineExceeded) {
		result.TimedOut++
		return
	}
	result.Failed++
	result.FailedItems = append(result.FailedItems, fnosMediaInfoLabel(item))
	s.log.Warn("飞牛影视补全媒体信息失败",
		"library_id", libraryID, "item_guid", item.GUID,
		"item_name", fnosMediaInfoLabel(item), "err", err)
}

func (s *Service) confirmFnosMediaInfo(ctx context.Context, token, itemGUID string) (bool, error) {
	deadline := time.NewTimer(fnosMediaInfoRecheckTimeout)
	defer deadline.Stop()
	ticker := time.NewTicker(fnosMediaInfoRecheckInterval)
	defer ticker.Stop()
	for {
		var item fnosMediaInfoItem
		if err := s.managementRequest(ctx, token, http.MethodGet, "/item/"+url.PathEscape(itemGUID), nil, &item); err != nil {
			return false, err
		}
		if fnosMediaStreamHasResolutions(item.MediaStream) {
			return true, nil
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-deadline.C:
			return false, nil
		case <-ticker.C:
		}
	}
}

func (s *Service) listFnosMediaInfoItems(ctx context.Context, token, libraryID string, page int) (fnosMediaInfoPage, error) {
	var data fnosMediaInfoPage
	err := s.managementRequest(ctx, token, http.MethodPost, "/item/list", map[string]any{
		"ancestor_guid": libraryID,
		"page":          page,
		"page_size":     fnosMediaInfoPageSize,
	}, &data)
	return data, err
}

func fnosMediaInfoTypeSupported(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "movie", "tv":
		return true
	default:
		return false
	}
}

func fnosMediaInfoLabel(item fnosMediaInfoItem) string {
	for _, value := range []string{item.Title, item.TVTitle, item.Name, item.GUID} {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return "未命名条目"
}

func fnosMediaStreamHasResolutions(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var value any
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	if decoder.Decode(&value) != nil {
		return false
	}
	return fnosHasNonEmptyResolutions(value)
}

func fnosHasNonEmptyResolutions(value any) bool {
	switch typed := value.(type) {
	case map[string]any:
		for key, child := range typed {
			if strings.EqualFold(key, "resolutions") && fnosJSONNonEmptyValue(child) {
				return true
			}
		}
		for _, child := range typed {
			if fnosHasNonEmptyResolutions(child) {
				return true
			}
		}
	case []any:
		for _, child := range typed {
			if fnosHasNonEmptyResolutions(child) {
				return true
			}
		}
	}
	return false
}

func fnosJSONNonEmpty(raw json.RawMessage) bool {
	var value any
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	if decoder.Decode(&value) != nil {
		return false
	}
	return fnosJSONNonEmptyValue(value)
}

func fnosJSONNonEmptyValue(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(typed) != ""
	case []any:
		return len(typed) > 0
	case map[string]any:
		return len(typed) > 0
	case json.Number:
		return typed.String() != ""
	default:
		return true
	}
}

func fnosJSONInt(raw json.RawMessage) int {
	if len(raw) == 0 {
		return 0
	}
	var number json.Number
	if json.Unmarshal(raw, &number) == nil {
		if value, err := strconv.Atoi(number.String()); err == nil {
			return value
		}
	}
	var value string
	if json.Unmarshal(raw, &value) == nil {
		value = strings.TrimSpace(value)
		if number, err := strconv.Atoi(value); err == nil {
			return number
		}
	}
	return 0
}

func (s *Service) beginMediaInfoCompletion(libraryID string) bool {
	s.mediaInfoMu.Lock()
	defer s.mediaInfoMu.Unlock()
	if s.mediaInfoRunning == nil {
		s.mediaInfoRunning = make(map[string]struct{})
	}
	if libraryID == "" {
		if len(s.mediaInfoRunning) > 0 {
			return false
		}
	} else {
		if _, running := s.mediaInfoRunning[""]; running {
			return false
		}
		if _, running := s.mediaInfoRunning[libraryID]; running {
			return false
		}
	}
	s.mediaInfoRunning[libraryID] = struct{}{}
	return true
}

func (s *Service) endMediaInfoCompletion(libraryID string) {
	s.mediaInfoMu.Lock()
	delete(s.mediaInfoRunning, libraryID)
	s.mediaInfoMu.Unlock()
}
