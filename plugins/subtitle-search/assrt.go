package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nwaples/rardecode/v2"
	"golang.org/x/text/encoding/simplifiedchinese"
)

var assrtAPIBase = "https://api.assrt.net/v1"

type assrtEnvelope struct {
	Status int             `json:"status"`
	Errmsg string          `json:"errmsg"`
	Sub    json.RawMessage `json:"sub"`
}

type assrtSearchResult struct {
	Subs json.RawMessage `json:"subs"`
}

type assrtSearchSub struct {
	ID         json.RawMessage `json:"id"`
	FileID     json.RawMessage `json:"fileid"`
	NativeName string          `json:"native_name"`
	MTitle     string          `json:"m_title"`
	MTitleBot  string          `json:"m_title_bot"`
	Videoname  string          `json:"videoname"`
	MVideoName string          `json:"m_videoname"`
	SubName    string          `json:"sub_name"`
	Subtype    string          `json:"subtype"`
	MSubtype   string          `json:"m_subtype"`
	MLang      string          `json:"m_lang"`
	MLangN     json.RawMessage `json:"m_langn"`
	MIsPack    json.RawMessage `json:"m_is_pack"`
	Lang       struct {
		Desc     string          `json:"desc"`
		LangList map[string]bool `json:"langlist"`
	} `json:"lang"`
}

type assrtDetailResult struct {
	Subs json.RawMessage `json:"subs"`
}

type assrtDetailSub struct {
	ID       int             `json:"id"`
	Filename string          `json:"filename"`
	URL      string          `json:"url"`
	FileList []assrtFileItem `json:"filelist"`
}

type assrtFileItem struct {
	Name string `json:"f"`
	URL  string `json:"url"`
}

func assrtError(status int, message string) error {
	switch status {
	case 20001:
		return errors.New("ASSRT Token 无效，请检查 Token")
	case 30900:
		return errors.New("ASSRT 请求超过每分钟配额，请稍后再试")
	case 101:
		return errors.New("ASSRT 搜索词至少需要 3 个字符")
	}
	message = strings.TrimSpace(message)
	if message != "" {
		return fmt.Errorf("ASSRT 接口返回错误（%d）：%s", status, message)
	}
	return fmt.Errorf("ASSRT 接口返回错误（%d）", status)
}

func assrtRequest(ctx context.Context, env pluginEnv, path, token string, params url.Values) (*assrtEnvelope, error) {
	requestCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	endpoint := strings.TrimRight(assrtAPIBase, "/") + path
	if len(params) > 0 {
		endpoint += "?" + params.Encode()
	}
	request, err := http.NewRequestWithContext(requestCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, errors.New("ASSRT 请求地址无效")
	}
	request.Header.Set("User-Agent", externalUserAgent)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := env.httpClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("连接 ASSRT 接口失败：%w", err)
	}
	defer response.Body.Close()
	raw, err := readBody(response.Body, 4<<20)
	if err != nil {
		return nil, fmt.Errorf("读取 ASSRT 响应失败：%w", err)
	}
	var envelope assrtEnvelope
	decodeErr := json.Unmarshal(raw, &envelope)
	if decodeErr == nil && envelope.Status != 0 {
		return nil, assrtError(envelope.Status, envelope.Errmsg)
	}
	if response.StatusCode == http.StatusTooManyRequests || response.StatusCode == 509 {
		return nil, errors.New("ASSRT 请求过于频繁，请稍后再试")
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ASSRT 接口 HTTP %d", response.StatusCode)
	}
	if decodeErr != nil {
		return nil, fmt.Errorf("ASSRT 响应无法解析：%w", decodeErr)
	}
	return &envelope, nil
}

// ASSRT 的空结果里 subs 会是对象而不是数组，统一把非数组视为空列表。
func decodeAssrtList(raw json.RawMessage, dst any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil
	}
	return json.Unmarshal(trimmed, dst)
}

func searchAssrt(ctx context.Context, env pluginEnv, query, token string) ([]candidate, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("请填写 ASSRT Token")
	}
	query = strings.TrimSpace(query)
	if utf8.RuneCountInString(query) < 3 {
		return nil, errors.New("ASSRT 搜索词至少需要 3 个字符")
	}
	envelope, err := assrtRequest(ctx, env, "/sub/search", token, url.Values{
		"q": {query}, "cnt": {"15"}, "pos": {"0"},
	})
	if err != nil {
		return nil, err
	}
	var payload assrtSearchResult
	if err := json.Unmarshal(envelope.Sub, &payload); err != nil {
		return nil, fmt.Errorf("ASSRT 搜索结果无法解析：%w", err)
	}
	var subs []assrtSearchSub
	if err := decodeAssrtList(payload.Subs, &subs); err != nil {
		return nil, fmt.Errorf("ASSRT 搜索结果无法解析：%w", err)
	}
	out := make([]candidate, 0, len(subs))
	for _, item := range subs {
		if assrtIsPack(item) {
			continue
		}
		id := assrtSearchItemID(item)
		if id <= 0 {
			continue
		}
		subtype := item.MSubtype
		if strings.TrimSpace(subtype) == "" {
			subtype = item.Subtype
		}
		format := assrtSubtypeFormat(subtype)
		if format == "" {
			if ext := normalizeSubtitleExt("", item.SubName); ext == "srt" || ext == "ass" || ext == "ssa" {
				format = strings.ToUpper(ext)
			}
		}
		if format == "" {
			continue
		}
		release := assrtReleaseName(item)
		if release == "" {
			continue
		}
		language, langKey := assrtLanguage(item)
		link := assrtCandidateLink(id, format, release)
		out = append(out, candidate{
			ID:         candidateID("assrt", link),
			Source:     "assrt",
			SourceName: sourceLabel("assrt"),
			Release:    release,
			Language:   language,
			LangKey:    langKey,
			Format:     format,
			URL:        link,
			Match:      "名称搜索",
		})
	}
	return out, nil
}

func assrtPreferredChineseTitle(title string) string {
	hasHan, hasLatin := false, false
	for _, char := range title {
		if unicode.Is(unicode.Han, char) {
			hasHan = true
		}
		if char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' {
			hasLatin = true
		}
	}
	if !hasHan || !hasLatin {
		return title
	}
	runes := []rune(title)
	start := -1
	for index, char := range runes {
		if unicode.Is(unicode.Han, char) {
			start = index
			break
		}
	}
	if start < 0 {
		return title
	}
	end := len(runes)
	for index := start; index < len(runes); index++ {
		char := runes[index]
		if char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' {
			end = index
			break
		}
	}
	candidate := strings.Trim(strings.TrimSpace(string(runes[start:end])), " .,_-:：·，、()（）[]【】")
	if utf8.RuneCountInString(candidate) < 2 {
		return title
	}
	return candidate
}

func buildAssrtSearchQuery(title, year, season, episode string) string {
	title = strings.TrimSpace(title)
	if index := strings.Index(title, "："); index > 0 {
		if prefix := strings.TrimSpace(title[:index]); utf8.RuneCountInString(prefix) >= 3 {
			title = prefix
		}
	} else {
		title = assrtPreferredChineseTitle(title)
	}
	return buildSearchQuery(title, year, season, episode)
}

func assrtIsPack(item assrtSearchSub) bool {
	value := strings.Trim(strings.TrimSpace(string(item.MIsPack)), "\"")
	return value == "1" || strings.EqualFold(value, "true")
}

func assrtSearchItemID(item assrtSearchSub) int {
	for _, raw := range []json.RawMessage{item.ID, item.FileID} {
		value := strings.TrimSpace(string(raw))
		if value == "" || value == "null" {
			continue
		}
		value = strings.Trim(value, "\"")
		if id, err := strconv.Atoi(value); err == nil && id > 0 {
			return id
		}
	}
	return 0
}

func assrtReleaseName(item assrtSearchSub) string {
	for _, value := range []string{item.NativeName, item.MTitle, item.MTitleBot, item.Videoname, item.MVideoName, item.SubName} {
		if value = strings.TrimSpace(html.UnescapeString(value)); value != "" {
			return value
		}
	}
	return ""
}

func assrtSubtypeFormat(subtype string) string {
	lower := strings.ToLower(strings.TrimSpace(subtype))
	compact := strings.NewReplacer(" ", "", "_", "", "-", "").Replace(lower)
	switch {
	case strings.Contains(lower, "subrip"), strings.Contains(lower, "srt"):
		return "SRT"
	case strings.Contains(compact, "ssa"), strings.Contains(compact, "ass"), strings.Contains(compact, "substationalpha"):
		return "ASS"
	default:
		return ""
	}
}

func assrtLanguageNames(raw json.RawMessage) []string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	var list []string
	if json.Unmarshal(trimmed, &list) == nil {
		return list
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(trimmed, &object) == nil {
		out := make([]string, 0, len(object))
		for key, value := range object {
			if assrtFlagIsTruthy(value) {
				out = append(out, key)
			}
		}
		return out
	}
	var single string
	if json.Unmarshal(trimmed, &single) == nil {
		return strings.FieldsFunc(single, func(char rune) bool { return char == ',' || unicode.IsSpace(char) })
	}
	return nil
}

func assrtFlagIsTruthy(raw json.RawMessage) bool {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return false
	}
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case string:
		text := strings.TrimSpace(strings.ToLower(typed))
		return text != "" && text != "0" && text != "false"
	case float64:
		return typed != 0
	case []any:
		return len(typed) > 0
	case map[string]any:
		return len(typed) > 0
	default:
		return true
	}
}

func assrtLanguage(item assrtSearchSub) (string, string) {
	parts := make([]string, 0, 8)
	for _, value := range []string{item.Lang.Desc, item.MLang} {
		if desc := strings.Join(strings.Fields(html.UnescapeString(value)), " "); desc != "" {
			parts = append(parts, desc)
			if strings.Contains(desc, "简") {
				parts = append(parts, "简体")
			}
			if strings.Contains(desc, "繁") {
				parts = append(parts, "繁体")
			}
			if strings.Contains(desc, "英") {
				parts = append(parts, "英文")
			}
			if strings.Contains(desc, "双") {
				parts = append(parts, "双语")
			}
		}
	}
	flags := item.Lang.LangList
	hasCHS := flags["langchs"]
	hasCHT := flags["langcht"]
	hasENG := flags["langeng"]
	hasDou := flags["langdou"]
	for _, raw := range assrtLanguageNames(item.MLangN) {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "langchs":
			hasCHS = true
		case "langcht":
			hasCHT = true
		case "langeng":
			hasENG = true
		case "langdou":
			hasDou = true
		}
	}
	if hasCHS {
		parts = append(parts, "简体")
	}
	if hasCHT {
		parts = append(parts, "繁体")
	}
	if hasENG {
		parts = append(parts, "英文")
	}
	if hasDou {
		parts = append(parts, "双语")
	}
	label, key := classifySubtitleLanguage(parts, item.NativeName+" "+item.MTitle+" "+item.Videoname)
	if key == "unknown" && strings.Contains(strings.Join(parts, " "), "双语") {
		key = "bilingual"
	}
	return label, key
}

func assrtCandidateLink(id int, format, hint string) string {
	link := fmt.Sprintf("assrt://%d/%s", id, strings.ToLower(format))
	if hint = strings.TrimSpace(hint); hint != "" {
		link += "?name=" + url.QueryEscape(hint)
	}
	return link
}

func parseAssrtCandidateLink(link string) (int, string, string, error) {
	parsed, err := url.Parse(link)
	if err != nil || parsed.Scheme != "assrt" || parsed.Host == "" {
		return 0, "", "", errors.New("ASSRT 字幕地址无效")
	}
	id, err := strconv.Atoi(parsed.Host)
	if err != nil || id <= 0 {
		return 0, "", "", errors.New("ASSRT 字幕地址无效")
	}
	format := strings.ToUpper(strings.Trim(strings.TrimSpace(parsed.Path), "/"))
	return id, format, parsed.Query().Get("name"), nil
}

func assrtNormalize(value string) string {
	var builder strings.Builder
	for _, char := range strings.ToLower(value) {
		if unicode.IsLetter(char) || unicode.IsDigit(char) {
			builder.WriteRune(char)
		}
	}
	return builder.String()
}

func assrtMatchScore(hint, name string) int {
	hintKey := assrtNormalize(hint)
	nameKey := assrtNormalize(name)
	if hintKey == "" || nameKey == "" {
		return 0
	}
	if strings.Contains(nameKey, hintKey) {
		return 10000 + len(hintKey)
	}
	if len(hintKey) >= 8 && strings.Contains(hintKey, nameKey) {
		return 8000 + len(nameKey)
	}
	runes := []rune(hintKey)
	if len(runes) >= 4 {
		seen := make(map[string]bool, len(runes))
		for index := 0; index+1 < len(runes); index++ {
			seen[string(runes[index:index+2])] = true
		}
		common := 0
		for pair := range seen {
			if strings.Contains(nameKey, pair) {
				common++
			}
		}
		if common >= 4 && common*100 >= len(seen)*70 {
			return common * 100 / len(seen)
		}
	}
	return 0
}

func assrtMatchFileScore(hint, name string) int {
	best := assrtMatchScore(hint, name)
	for _, part := range strings.Split(hint, "/") {
		if score := assrtMatchScore(part, name); score > best {
			best = score
		}
	}
	return best
}

func assrtFileExt(file assrtFileItem) string {
	ext := normalizeSubtitleExt("", file.Name)
	if ext == "" {
		ext = normalizeSubtitleExt("", file.URL)
	}
	if ext != "srt" && ext != "ass" && ext != "ssa" {
		return ""
	}
	return ext
}

func assrtPickFile(sub assrtDetailSub, expectedFormat, hint string) (assrtFileItem, bool) {
	hasHint := strings.TrimSpace(hint) != ""
	bestScore := 0
	best := assrtFileItem{}
	for _, file := range sub.FileList {
		if strings.TrimSpace(file.URL) == "" {
			continue
		}
		ext := assrtFileExt(file)
		if ext == "" {
			continue
		}
		score := 1
		if hasHint {
			score = assrtMatchFileScore(hint, file.Name)
			if score == 0 {
				continue
			}
		}
		if strings.EqualFold(ext, expectedFormat) {
			score += 5
		}
		if score > bestScore {
			bestScore = score
			best = file
		}
	}
	return best, bestScore > 0
}

func assrtArchiveEntryScore(name, wanted, hint, expectedFormat string) int {
	ext := normalizeSubtitleExt("", name)
	if ext != "srt" && ext != "ass" && ext != "ssa" {
		return 0
	}
	score := 1
	if wanted != "" && assrtBaseName(name) == assrtBaseName(wanted) {
		score = 10000
	} else if strings.TrimSpace(hint) != "" {
		score = assrtMatchFileScore(hint, name)
		if score == 0 {
			return 0
		}
	}
	if strings.EqualFold(ext, expectedFormat) {
		score += 5
	}
	return score
}

func assrtBaseName(name string) string {
	return path.Base(strings.ReplaceAll(name, "\\", "/"))
}

func assrtExtractFromArchive(data []byte, wanted, hint, expectedFormat string) ([]byte, error) {
	if bytes.HasPrefix(data, []byte("PK\x03\x04")) || bytes.HasPrefix(data, []byte("PK\x05\x06")) || bytes.HasPrefix(data, []byte("PK\x07\x08")) {
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return nil, fmt.Errorf("读取 ASSRT ZIP 压缩包失败：%w", err)
		}
		bestScore := 0
		var best *zip.File
		for _, file := range zr.File {
			if file.FileInfo().IsDir() {
				continue
			}
			name := file.Name
			if !utf8.ValidString(name) {
				if decoded, err := simplifiedchinese.GB18030.NewDecoder().Bytes([]byte(name)); err == nil {
					name = string(decoded)
				}
			}
			score := assrtArchiveEntryScore(name, wanted, hint, expectedFormat)
			if score > bestScore {
				bestScore = score
				best = file
			}
		}
		if best == nil {
			return nil, errors.New("ASSRT ZIP 压缩包内没有匹配当前影片的字幕文件")
		}
		reader, err := best.Open()
		if err != nil {
			return nil, fmt.Errorf("读取 ASSRT ZIP 字幕文件失败：%w", err)
		}
		defer reader.Close()
		result, err := readBody(reader, maxSubtitleBytes)
		if err != nil {
			return nil, fmt.Errorf("读取 ASSRT ZIP 字幕文件失败：%w", err)
		}
		return result, nil
	}
	if bytes.HasPrefix(data, []byte("Rar!\x1a\x07")) {
		reader, err := rardecode.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("读取 ASSRT RAR 压缩包失败：%w", err)
		}
		bestScore := 0
		var best []byte
		for {
			header, err := reader.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return nil, fmt.Errorf("读取 ASSRT RAR 压缩包失败：%w", err)
			}
			if header.IsDir || header.Encrypted || header.HeaderEncrypted {
				continue
			}
			score := assrtArchiveEntryScore(header.Name, wanted, hint, expectedFormat)
			if score <= bestScore {
				continue
			}
			content, err := readBody(reader, maxSubtitleBytes)
			if err != nil {
				continue
			}
			bestScore = score
			best = content
		}
		if best == nil {
			return nil, errors.New("ASSRT RAR 压缩包内没有匹配当前影片的字幕文件")
		}
		return best, nil
	}
	return nil, errors.New("ASSRT 整包不是可识别的 ZIP / RAR 压缩包")
}

// 预览和保存前才去获取 ASSRT 详情，避免搜索时对每条结果都消耗详情请求配额。
func downloadSourceSubtitle(ctx context.Context, env pluginEnv, source, link, assrtToken string) ([]byte, error) {
	if source == "assrt" {
		return downloadAssrt(ctx, env, link, assrtToken)
	}
	return downloadSubtitle(ctx, source, link)
}

func downloadAssrt(ctx context.Context, env pluginEnv, link, token string) ([]byte, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("请填写 ASSRT Token")
	}
	id, expectedFormat, hint, err := parseAssrtCandidateLink(link)
	if err != nil {
		return nil, err
	}
	envelope, err := assrtRequest(ctx, env, "/sub/detail", token, url.Values{"id": {strconv.Itoa(id)}})
	if err != nil {
		return nil, err
	}
	var payload assrtDetailResult
	if err := json.Unmarshal(envelope.Sub, &payload); err != nil {
		return nil, fmt.Errorf("ASSRT 字幕详情无法解析：%w", err)
	}
	var subs []assrtDetailSub
	if err := decodeAssrtList(payload.Subs, &subs); err != nil {
		return nil, fmt.Errorf("ASSRT 字幕详情无法解析：%w", err)
	}
	if len(subs) == 0 {
		return nil, errors.New("ASSRT 未返回该字幕的详情")
	}
	var lastErr error
	for _, sub := range subs {
		chosen, ok := assrtPickFile(sub, expectedFormat, hint)
		if !ok {
			continue
		}
		if chosen.URL != "" {
			data, err := downloadSubtitle(ctx, "assrt", chosen.URL)
			if err == nil {
				return data, nil
			}
			lastErr = err
		}
		if sub.URL != "" {
			archiveData, err := downloadSubtitle(ctx, "assrt", sub.URL)
			if err != nil {
				lastErr = fmt.Errorf("ASSRT 单文件下载失败，整包下载也失败：%v；%v", lastErr, err)
				continue
			}
			data, err := assrtExtractFromArchive(archiveData, chosen.Name, hint, expectedFormat)
			if err == nil {
				return data, nil
			}
			lastErr = err
		}
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, errors.New("ASSRT 字幕包内没有匹配当前影片的字幕文件")
}
