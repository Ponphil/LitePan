package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

type invokeRequest struct {
	Type      string         `json:"type"`
	RequestID string         `json:"request_id"`
	Tool      string         `json:"tool"`
	Input     map[string]any `json:"input"`
}

type wireResult struct {
	Type      string      `json:"type"`
	RequestID string      `json:"request_id,omitempty"`
	Result    *toolResult `json:"result,omitempty"`
	Message   string      `json:"message,omitempty"`
}

type toolResult struct {
	OK    bool   `json:"ok"`
	Title string `json:"title"`
	Data  any    `json:"data,omitempty"`
}

type pluginEnv struct {
	baseURL    string
	token      string
	httpClient *http.Client
	rangeGate  chan struct{}
}

func main() {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSHandshakeTimeout = 20 * time.Second
	env := pluginEnv{
		baseURL:    strings.TrimRight(os.Getenv("LITEPAN_API_BASE_URL"), "/"),
		token:      os.Getenv("LITEPAN_PLUGIN_TOKEN"),
		httpClient: &http.Client{Transport: transport},
	}
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 64<<10), 16<<20)
	writer := json.NewEncoder(os.Stdout)
	for scanner.Scan() {
		var request invokeRequest
		if err := json.Unmarshal(scanner.Bytes(), &request); err != nil || request.Type != "invoke" {
			_ = writer.Encode(wireResult{Type: "error", Message: "请求格式不正确"})
			continue
		}
		result, err := run(env, request)
		if err != nil {
			_ = writer.Encode(wireResult{Type: "error", RequestID: request.RequestID, Message: err.Error()})
			continue
		}
		_ = writer.Encode(wireResult{Type: "result", RequestID: request.RequestID, Result: result})
	}
}

func run(env pluginEnv, request invokeRequest) (*toolResult, error) {
	if env.baseURL == "" || env.token == "" {
		return nil, errors.New("缺少宿主 API 配置")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 105*time.Second)
	defer cancel()
	if env.rangeGate == nil {
		env.rangeGate = make(chan struct{}, maxRangeConcurrency)
	}
	action := textValue(request.Input["action"])
	switch action {
	case "inspect":
		return inspectAction(ctx, env, request.Input)
	case "search":
		return searchAction(ctx, env, request.Input)
	case "preview":
		return previewAction(ctx, env, request.Input)
	case "save":
		return saveAction(ctx, env, request.Input)
	default:
		return nil, fmt.Errorf("未知的字幕查找操作：%s", action)
	}
}

func inspectAction(ctx context.Context, env pluginEnv, input map[string]any) (*toolResult, error) {
	accountID, fileID, err := fileInput(input)
	if err != nil {
		return nil, err
	}
	file, err := env.fileInfo(ctx, accountID, fileID)
	if err != nil {
		return nil, err
	}
	if file.IsDir {
		return nil, errors.New("请选择视频文件")
	}
	hints := parseVideoName(file.Name)
	if fromHost, err := env.parseFilenameFromHost(ctx, file.Name); err == nil {
		hints = fromHost
	}
	hints = keepExplicitEpisodeHints(file.Name, hints)
	media := probeFileMedia(ctx, env, accountID, fileID)
	return &toolResult{OK: true, Title: "字幕查找", Data: inspectData{
		File: file, Hints: hints, Media: media,
	}}, nil
}

func searchAction(ctx context.Context, env pluginEnv, input map[string]any) (*toolResult, error) {
	accountID, fileID, err := fileInput(input)
	if err != nil {
		return nil, err
	}
	title := textValue(input["title"])
	if title == "" {
		return nil, errors.New("请填写片名")
	}
	year := textValue(input["year"])
	season := textValue(input["season"])
	episode := textValue(input["episode"])
	sources, err := sourceList(input["sources"])
	if err != nil {
		return nil, err
	}
	language := textValue(input["language"])
	if language == "" {
		language = "all"
	}
	if language != "all" && language != "simp" && language != "trad" && language != "bilingual" {
		return nil, errors.New("字幕语言筛选无效")
	}
	file, err := env.fileInfo(ctx, accountID, fileID)
	if err != nil {
		return nil, err
	}
	mediaDuration, _ := int64Value(input["duration_ms"])
	if mediaDuration < 0 {
		mediaDuration = 0
	}
	query := buildSearchQuery(title, year, season, episode)
	assrtQuery := buildAssrtSearchQuery(title, year, season, episode)
	assrtToken := strings.TrimSpace(textValue(input["assrt_token"]))

	statusBySource := make(map[string]sourceStatus)
	queryCtx, cancel := context.WithTimeout(ctx, 95*time.Second)
	defer cancel()

	var thunderCID string
	var thunderErr error
	needThunder := contains(sources, "thunder")
	needAssrt := contains(sources, "assrt")
	if needThunder {
		thunderCID, thunderErr = computeThunderCID(queryCtx, env, accountID, fileID, file.Size)
		if thunderErr != nil {
			fmt.Fprintf(os.Stderr, "subtitle-search: thunder CID sample unavailable: %v\n", thunderErr)
		}
	}

	type sourceResult struct {
		key  string
		list []candidate
		err  error
	}
	var allCandidates []candidate
	searchCh := make(chan sourceResult, 2)
	pending := 0
	if needThunder {
		pending++
		go func() {
			list, err := searchThunder(queryCtx, env, query, thunderCID)
			searchCh <- sourceResult{key: "thunder", list: list, err: err}
		}()
	}
	if needAssrt {
		if assrtToken == "" {
			statusBySource["assrt"] = sourceStatus{
				Key: "assrt", Label: sourceLabel("assrt"), Status: "error",
				Message: "未填写 ASSRT Token",
			}
		} else {
			pending++
			go func() {
				list, err := searchAssrt(queryCtx, env, assrtQuery, assrtToken)
				searchCh <- sourceResult{key: "assrt", list: list, err: err}
			}()
		}
	}
	for index := 0; index < pending; index++ {
		result := <-searchCh
		status := sourceStatus{Key: result.key, Label: sourceLabel(result.key), Status: "ok"}
		if result.err != nil {
			status.Status = "error"
			status.Message = "搜索失败：" + errorText(result.err)
		} else {
			filtered := filterByLanguage(result.list, language)
			status.Count = len(filtered)
			if status.Count == 0 {
				status.Status = "empty"
				status.Message = "没有匹配的字幕"
			}
			mergeCandidates(&allCandidates, filtered)
		}
		if result.key == "thunder" && thunderErr != nil {
			status.Message = joinMessage(status.Message, "CID 采样不可用，仅按文件名搜索："+errorText(thunderErr))
		}
		statusBySource[result.key] = status
	}

	// 将结果状态按用户勾选顺序输出，并补充未发出查询的来源。
	var statuses []sourceStatus
	for _, source := range sources {
		status, ok := statusBySource[source]
		if !ok {
			status = sourceStatus{Key: source, Label: sourceLabel(source), Status: "skipped"}
		}
		statuses = append(statuses, status)
	}

	prepareCandidates(allCandidates, mediaDuration, file.Name)
	if len(allCandidates) > maxCandidateResults {
		allCandidates = allCandidates[:maxCandidateResults]
	}

	return &toolResult{OK: true, Title: "字幕查找", Data: searchData{
		Results: allCandidates, Sources: statuses, Query: query, MediaDurationMS: mediaDuration,
	}}, nil
}

func previewAction(ctx context.Context, env pluginEnv, input map[string]any) (*toolResult, error) {
	source := textValue(input["source"])
	url := textValue(input["url"])
	if source == "" || url == "" {
		return nil, errors.New("缺少字幕候选信息")
	}
	data, err := downloadSourceSubtitle(ctx, env, source, url, textValue(input["assrt_token"]))
	if err != nil {
		return nil, err
	}
	preview := buildSubtitlePreview(data)
	return &toolResult{OK: true, Title: "字幕预览", Data: preview}, nil
}

func saveAction(ctx context.Context, env pluginEnv, input map[string]any) (*toolResult, error) {
	accountID, _ := int64Value(input["account_id"])
	if accountID <= 0 {
		return nil, errors.New("account_id 必须是正整数")
	}
	parentID, _ := input["parent_id"].(string)
	filename, err := validateSubtitleFilename(textValue(input["filename"]))
	if err != nil {
		return nil, err
	}
	source := textValue(input["source"])
	url := textValue(input["url"])
	if source == "" || url == "" {
		return nil, errors.New("缺少字幕候选信息")
	}
	data, err := downloadSourceSubtitle(ctx, env, source, url, textValue(input["assrt_token"]))
	if err != nil {
		return nil, err
	}
	if looksLikeHTML(data) {
		return nil, errors.New("字幕源返回了网页内容，无法保存")
	}
	result, err := env.uploadSubtitle(ctx, accountID, parentID, filename, data, boolValue(input["overwrite"]))
	if err != nil {
		return nil, err
	}
	return &toolResult{OK: true, Title: "字幕查找", Data: result}, nil
}

func sourceList(value any) ([]string, error) {
	raw, ok := value.([]any)
	if !ok {
		return nil, errors.New("缺少字幕来源")
	}
	var sources []string
	for _, item := range raw {
		key, _ := item.(string)
		key = strings.TrimSpace(key)
		if key == "thunder" || key == "assrt" {
			if !contains(sources, key) {
				sources = append(sources, key)
			}
		}
	}
	if len(sources) == 0 {
		return nil, errors.New("至少选择一个字幕来源")
	}
	return sources, nil
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return truncateRunes(strings.TrimSpace(err.Error()), 240)
}

func joinMessage(first, second string) string {
	if first == "" {
		return second
	}
	return first + "；" + second
}

func fileInput(input map[string]any) (int64, string, error) {
	accountID, _ := int64Value(input["account_id"])
	if accountID <= 0 {
		return 0, "", errors.New("account_id 必须是正整数")
	}
	fileID, _ := input["file_id"].(string)
	if strings.TrimSpace(fileID) == "" {
		return 0, "", errors.New("缺少 file_id")
	}
	return accountID, fileID, nil
}
