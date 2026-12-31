package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
)

const maxSubtitleBytes = 8 << 20

type previewLine struct {
	Time string `json:"time"`
	Text string `json:"text"`
}

type previewData struct {
	Encoding  string        `json:"encoding"`
	ByteSize  int           `json:"byte_size"`
	LineCount int           `json:"line_count"`
	Lines     []previewLine `json:"lines"`
	Warning   string        `json:"warning,omitempty"`
}

var subtitleDownloadClient = &http.Client{Timeout: 25 * time.Second}

func downloadSubtitle(ctx context.Context, source, link string) ([]byte, error) {
	if source != "thunder" && source != "assrt" {
		return nil, fmt.Errorf("未知的字幕来源：%s", source)
	}
	parsed, err := url.Parse(link)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
		return nil, fmt.Errorf("字幕下载地址无效")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, fmt.Errorf("字幕下载地址无效：%w", err)
	}
	request.Header.Set("User-Agent", externalUserAgent)
	if source == "assrt" {
		request.Header.Set("Referer", "https://assrt.net/")
	}
	response, err := subtitleDownloadClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("下载字幕失败：%w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载字幕失败（HTTP %d）", response.StatusCode)
	}
	if response.ContentLength > maxSubtitleBytes {
		return nil, errors.New("字幕文件超过 8 MiB")
	}
	data, err := readBody(response.Body, maxSubtitleBytes)
	if err != nil {
		if strings.Contains(err.Error(), "大小限制") {
			return nil, errors.New("字幕文件超过 8 MiB")
		}
		return nil, fmt.Errorf("读取字幕失败：%w", err)
	}
	if len(data) == 0 {
		return nil, errors.New("字幕内容为空")
	}
	return data, nil
}

func buildSubtitlePreview(data []byte) previewData {
	text, encodingName := decodeSubtitleText(data)
	lines, count := parseSubtitlePreview(text)
	preview := previewData{
		Encoding: encodingName, ByteSize: len(data), LineCount: count, Lines: lines,
	}
	if len(lines) == 0 {
		preview.Warning = "未识别到 SRT / ASS 字幕文本，可能不是可预览的字幕格式。"
	}
	if strings.Contains(text, "\uFFFD") {
		preview.Warning = "字幕文本已损坏（含 U+FFFD 乱码字符），无法预览，请换一条候选。"
		preview.Lines = nil
	}
	if looksLikeHTML(data) {
		preview.Warning = "字幕源返回的是网页内容，不是实际字幕。"
	}
	return preview
}

func decodeSubtitleText(data []byte) (string, string) {
	if bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}) {
		return string(data[3:]), "UTF-8 BOM"
	}
	if bytes.HasPrefix(data, []byte{0xFF, 0xFE}) {
		if decoded, err := unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM).NewDecoder().Bytes(data[2:]); err == nil {
			return string(decoded), "UTF-16 LE"
		}
	}
	if bytes.HasPrefix(data, []byte{0xFE, 0xFF}) {
		if decoded, err := unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM).NewDecoder().Bytes(data[2:]); err == nil {
			return string(decoded), "UTF-16 BE"
		}
	}
	if utf8.Valid(data) {
		return string(data), "UTF-8"
	}
	if decoded, err := simplifiedchinese.GB18030.NewDecoder().Bytes(data); err == nil {
		return string(decoded), "GB18030"
	}
	return string(data), "未知编码"
}

var (
	srtTimingPattern = regexp.MustCompile(`^\s*\d{1,2}:\d{2}:\d{2}[,.]\d{1,3}\s*-->\s*\d{1,2}:\d{2}:\d{2}[,.]\d{1,3}`)
	subtitleTags     = regexp.MustCompile(`<[^>]*>|\{[^}]*\}`)
)

func parseSubtitlePreview(text string) ([]previewLine, int) {
	normalized := strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	if strings.Contains(normalized, "-->") {
		return parseSRTPreview(normalized)
	}
	if strings.Contains(normalized, "[Events]") || strings.Contains(normalized, "Dialogue:") {
		return parseASSPreview(normalized)
	}
	return nil, 0
}

func parseSRTPreview(text string) ([]previewLine, int) {
	blocks := regexp.MustCompile(`\n{2,}`).Split(text, -1)
	lines := make([]previewLine, 0, 3)
	count := 0
	for _, block := range blocks {
		raw := strings.Split(block, "\n")
		for index := 0; index < len(raw); index++ {
			if !srtTimingPattern.MatchString(raw[index]) {
				continue
			}
			var textLines []string
			for next := index + 1; next < len(raw); next++ {
				line := strings.TrimSpace(raw[next])
				if line == "" {
					break
				}
				textLines = append(textLines, line)
			}
			content := cleanSubtitleText(strings.Join(textLines, " "))
			if content != "" {
				count++
				if len(lines) < 3 {
					lines = append(lines, previewLine{Time: strings.TrimSpace(raw[index]), Text: content})
				}
			}
			break
		}
	}
	return lines, count
}

func parseASSPreview(text string) ([]previewLine, int) {
	inEvents := false
	fields := []string{}
	lines := make([]previewLine, 0, 3)
	count := 0
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			inEvents = strings.EqualFold(line, "[Events]")
			continue
		}
		if !inEvents {
			continue
		}
		if strings.HasPrefix(strings.ToLower(line), "format:") {
			for _, name := range strings.Split(strings.TrimSpace(line[len("format:"):]), ",") {
				fields = append(fields, strings.TrimSpace(name))
			}
			continue
		}
		if !strings.HasPrefix(strings.ToLower(line), "dialogue:") {
			continue
		}
		parts := strings.SplitN(strings.TrimSpace(line[len("dialogue:"):]), ",", len(fields))
		if len(fields) < 3 || len(parts) < len(fields) {
			continue
		}
		startIndex, endIndex, textIndex := -1, -1, -1
		for index, name := range fields {
			switch strings.ToLower(name) {
			case "start":
				startIndex = index
			case "end":
				endIndex = index
			case "text":
				textIndex = index
			}
		}
		if startIndex < 0 || endIndex < 0 || textIndex < 0 {
			continue
		}
		content := cleanSubtitleText(parts[textIndex])
		if content == "" {
			continue
		}
		count++
		if len(lines) < 3 {
			lines = append(lines, previewLine{Time: parts[startIndex] + " → " + parts[endIndex], Text: content})
		}
	}
	return lines, count
}

func truncateRunes(text string, limit int) string {
	if limit <= 0 {
		return ""
	}
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + "…"
}

func cleanSubtitleText(value string) string {
	value = subtitleTags.ReplaceAllString(value, "")
	value = strings.NewReplacer(`\N`, " ", `\n`, " ").Replace(value)
	value = html.UnescapeString(value)
	value = strings.Join(strings.Fields(value), " ")
	return truncateRunes(value, 200)
}

func looksLikeHTML(data []byte) bool {
	value := strings.ToLower(strings.TrimSpace(string(data)))
	if len(value) > 2048 {
		value = value[:2048]
	}
	return strings.HasPrefix(value, "<!doctype html") || strings.HasPrefix(value, "<html") ||
		strings.Contains(value, "<head") && strings.Contains(value, "<body")
}
