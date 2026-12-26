package main

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

const (
	maxCandidateResults = 30
	externalUserAgent   = "LitePan-SubtitleSearch/1.0"
)

var (
	thunderSearchAPI = "https://api-shoulei-ssl.xunlei.com/oracle/subtitle"
)

type candidate struct {
	ID         string `json:"id"`
	Source     string `json:"source"`
	SourceName string `json:"source_name"`
	Release    string `json:"release"`
	Language   string `json:"language"`
	LangKey    string `json:"lang_key"`
	Format     string `json:"format"`
	URL        string `json:"url"`
	DurationMS int64  `json:"duration_ms"`
	HashMatch  bool   `json:"hash_match"`
	Match      string `json:"match"`
	Score      int    `json:"score"`
	SaveName   string `json:"save_name"`
	Warning    string `json:"warning,omitempty"`
}

type sourceStatus struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	Status  string `json:"status"`
	Count   int    `json:"count"`
	Message string `json:"message,omitempty"`
}

type inspectData struct {
	File  hostFile      `json:"file"`
	Hints filenameHints `json:"hints"`
	Media mediaInfo     `json:"media"`
}

type searchData struct {
	Results         []candidate    `json:"results"`
	Sources         []sourceStatus `json:"sources"`
	Query           string         `json:"query"`
	MediaDurationMS int64          `json:"media_duration_ms"`
}

type thunderResponse struct {
	Code   int           `json:"code"`
	Result string        `json:"result"`
	Data   []thunderItem `json:"data"`
}

type thunderItem struct {
	GCID       string   `json:"gcid"`
	CID        string   `json:"cid"`
	URL        string   `json:"url"`
	Ext        string   `json:"ext"`
	Name       string   `json:"name"`
	SimpleName string   `json:"simple_name"`
	Duration   int64    `json:"duration"`
	Languages  []string `json:"languages"`
}

func sourceLabel(source string) string {
	switch source {
	case "thunder":
		return "迅雷字幕"
	case "assrt":
		return "ASSRT"
	default:
		return source
	}
}

func searchThunder(ctx context.Context, env pluginEnv, query, expectedCID string) ([]candidate, error) {
	requestCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	endpoint := thunderSearchAPI + "?" + url.Values{"name": {query}}.Encode()
	request, err := http.NewRequestWithContext(requestCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", externalUserAgent)
	request.Header.Set("Accept", "application/json")
	response, err := env.httpClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("连接迅雷字幕接口失败：%w", err)
	}
	defer response.Body.Close()
	raw, err := readBody(response.Body, 8<<20)
	if err != nil {
		return nil, fmt.Errorf("读取迅雷字幕响应失败：%w", err)
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("迅雷字幕接口 HTTP %d", response.StatusCode)
	}
	var payload thunderResponse
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("迅雷字幕响应无法解析：%w", err)
	}
	if payload.Code != 0 {
		if payload.Result != "" {
			return nil, fmt.Errorf("迅雷字幕接口返回错误：%s", payload.Result)
		}
		return nil, fmt.Errorf("迅雷字幕接口返回错误码 %d", payload.Code)
	}

	out := make([]candidate, 0, len(payload.Data))
	seen := make(map[string]bool)
	for _, item := range payload.Data {
		link := strings.TrimSpace(item.URL)
		ext := normalizeSubtitleExt(item.Ext, link)
		if link == "" || ext == "" || seen[link] {
			continue
		}
		seen[link] = true
		release := strings.TrimSpace(item.Name)
		if release == "" {
			release = strings.TrimSpace(item.SimpleName)
		}
		if release == "" {
			continue
		}
		display, langKey := classifySubtitleLanguage(item.Languages, item.SimpleName+" "+item.Name)
		match := false
		if expectedCID != "" {
			match = strings.EqualFold(strings.TrimSpace(expectedCID), strings.TrimSpace(item.CID)) ||
				strings.EqualFold(strings.TrimSpace(expectedCID), strings.TrimSpace(item.GCID))
		}
		out = append(out, candidate{
			ID: candidateID("thunder", link), Source: "thunder", SourceName: sourceLabel("thunder"),
			Release: release, Language: display, LangKey: langKey, Format: strings.ToUpper(ext),
			URL: link, DurationMS: maxInt64(0, item.Duration), HashMatch: match, Match: "名称搜索",
		})
	}
	return out, nil
}

func normalizeSubtitleExt(ext, link string) string {
	ext = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ext)), ".")
	if ext == "" {
		path := strings.ToLower(strings.TrimSpace(link))
		if index := strings.IndexByte(path, '?'); index >= 0 {
			path = path[:index]
		}
		if index := strings.LastIndexByte(path, '.'); index >= 0 {
			ext = path[index+1:]
		}
	}
	switch ext {
	case "srt", "ass", "ssa", "vtt", "sub":
		return ext
	default:
		return ""
	}
}

func classifySubtitleLanguage(languages []string, text string) (string, string) {
	joined := strings.TrimSpace(strings.Join(languages, " / "))
	haystack := strings.ToLower(joined + " " + text)
	hasEnglish := strings.Contains(haystack, "英文") || strings.Contains(haystack, "english")
	hasSimplified := strings.Contains(haystack, "简体") || strings.Contains(haystack, "简中") || strings.Contains(haystack, "简英")
	hasTraditional := strings.Contains(haystack, "繁体") || strings.Contains(haystack, "繁體") || strings.Contains(haystack, "繁中") || strings.Contains(haystack, "繁英")
	if hasEnglish && (hasSimplified || hasTraditional) {
		return "中英双语", "bilingual"
	}
	if hasSimplified && hasTraditional {
		return "简繁中文", "unknown"
	}
	if hasSimplified {
		return "简体中文", "simp"
	}
	if hasTraditional {
		return "繁体中文", "trad"
	}
	if joined != "" {
		return joined, "unknown"
	}
	if strings.Contains(haystack, "中文") || strings.Contains(haystack, "中字") {
		return "中文", "unknown"
	}
	return "未知语言", "unknown"
}

func candidateID(source, link string) string {
	digest := sha1.Sum([]byte(source + "\n" + link))
	return hex.EncodeToString(digest[:])
}

func filterByLanguage(list []candidate, language string) []candidate {
	if language == "all" || language == "" {
		return list
	}
	out := make([]candidate, 0, len(list))
	for _, item := range list {
		if item.LangKey == language {
			out = append(out, item)
		}
	}
	return out
}

func mergeCandidates(dst *[]candidate, src []candidate) {
	*dst = append(*dst, src...)
}

func prepareCandidates(list []candidate, mediaDurationMS int64, videoName string) {
	for index := range list {
		item := &list[index]
		item.Match = candidateMatch(*item)
		item.Score = candidateScore(*item, mediaDurationMS)
		item.SaveName = subtitleSaveName(videoName, *item)
		if item.DurationMS > 0 && mediaDurationMS > 0 {
			diff := item.DurationMS - mediaDurationMS
			if diff < 0 {
				diff = -diff
			}
			if diff > 120000 {
				item.Warning = "字幕时长与视频相差 " + formatDuration(diff) + "，可能不是同一版本。"
			}
		}
	}
	sortCandidates(list)
}

func candidateMatch(item candidate) string {
	if item.HashMatch {
		return "CID 匹配"
	}
	return "名称搜索"
}

func candidateScore(item candidate, mediaDurationMS int64) int {
	score := 55
	if item.HashMatch {
		score = 96
		if item.DurationMS > 0 && mediaDurationMS > 0 {
			diff := absInt64(item.DurationMS - mediaDurationMS)
			if diff <= 1000 {
				score = 99
			} else if diff > 120000 {
				score = 60
			}
		}
		return score
	}
	if item.DurationMS > 0 && mediaDurationMS > 0 {
		diff := absInt64(item.DurationMS - mediaDurationMS)
		switch {
		case diff <= 1000:
			score = 92
		case diff <= 3000:
			score = 84
		case diff <= 10000:
			score = 72
		case diff <= 30000:
			score = 62
		case diff <= 120000:
			score = 45
		default:
			score = 25
		}
	}
	return score
}

func sortCandidates(list []candidate) {
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Score != list[j].Score {
			return list[i].Score > list[j].Score
		}
		if list[i].HashMatch != list[j].HashMatch {
			return list[i].HashMatch
		}
		if chineseI, chineseJ := isChineseCandidate(list[i]), isChineseCandidate(list[j]); chineseI != chineseJ {
			return chineseI
		}
		return list[i].DurationMS > list[j].DurationMS
	})
}

func isChineseCandidate(item candidate) bool {
	if item.LangKey == "simp" || item.LangKey == "trad" || item.LangKey == "bilingual" {
		return true
	}
	return strings.Contains(item.Language, "中文") || strings.Contains(item.Language, "双语")
}

func absInt64(value int64) int64 {
	if value < 0 {
		return -value
	}
	return value
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func formatDuration(ms int64) string {
	seconds := ms / 1000
	hour := seconds / 3600
	minute := (seconds % 3600) / 60
	second := seconds % 60
	if hour > 0 {
		return fmt.Sprintf("%d:%02d:%02d", hour, minute, second)
	}
	return fmt.Sprintf("%d:%02d", minute, second)
}
