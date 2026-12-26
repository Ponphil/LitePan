package main

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

type filenameHints struct {
	Title   string `json:"title"`
	Year    string `json:"year"`
	Season  string `json:"season"`
	Episode string `json:"episode"`
}

var (
	seasonEpisodePattern         = regexp.MustCompile(`(?i)S(\d{1,2})[ ._-]?E(\d{1,3})`)
	seasonWordPattern            = regexp.MustCompile(`第\s*(\d+)\s*季`)
	episodeWordPattern           = regexp.MustCompile(`第\s*(\d+)\s*集`)
	episodeOnlyPattern           = regexp.MustCompile(`(?i)(?:^|[ ._\-\[(])E(?:P)?(\d{1,3})(?:[ ._\-\[\])]|$)`)
	yearPattern                  = regexp.MustCompile(`(?:^|[^0-9])((?:19|20)\d{2})`)
	releaseNoisePattern          = regexp.MustCompile(`(?i)(?:^|[ ._\-\[(])(?:2160p|1080p|720p|480p|4k|web[- ]?dl|webrip|web-rip|bluray|blu-ray|remux|hdtv|dvdrip|x264|x265|h264|h265|hevc|avc|hdr|hdr10|dolby|atmos|aac|ac3|dts|truehd|10bit|8bit)(?:$|[ ._\-\[\])]|$)`)
	explicitSeasonEpisodePattern = regexp.MustCompile(`(?i)(?:^|[\s._\-\[(])(?:S\s*\d{1,2}[ ._-]?E\s*\d{1,3}|\d{1,2}\s*[xX]\s*\d{1,3}|(?:Season|Series)[ ._-]*\d{1,3}[ ._-]*(?:Episode|Ep|E)[ ._-]*\d{1,3}|第\s*(?:\d{1,3}|[零〇一二两三四五六七八九十百]+)\s*季\s*第\s*(?:\d{1,3}|[零〇一二两三四五六七八九十百]+)\s*[集话話回])(?:$|[\s._\-\])])`)
	explicitSeasonPattern        = regexp.MustCompile(`(?i)(?:^|[\s._\-\[(])(?:S\s*\d{1,2}|(?:Season|Series)[ ._-]*\d{1,3}|第\s*(?:\d{1,3}|[零〇一二两三四五六七八九十百]+)\s*季)(?:$|[\s._\-\])])`)
	explicitEpisodePattern       = regexp.MustCompile(`(?i)(?:^|[\s._\-\[(])(?:Episode[ ._-]*\d{1,3}|EP[ ._-]?\d{1,3}|E[ ._-]?\d{1,3}|第\s*(?:\d{1,3}|[零〇一二两三四五六七八九十百]+)\s*[集话話回期])(?:$|[\s._\-\])])`)
)

func parseVideoName(name string) filenameHints {
	base := strings.TrimSuffix(name, filepath.Ext(name))
	hints := filenameHints{}
	markerStart := -1

	if match := seasonEpisodePattern.FindStringSubmatchIndex(base); len(match) >= 4 {
		hints.Season = trimLeadingZeros(base[match[2]:match[3]])
		hints.Episode = trimLeadingZeros(base[match[4]:match[5]])
		markerStart = match[0]
	}
	if hints.Season == "" {
		if match := seasonWordPattern.FindStringSubmatchIndex(base); len(match) >= 4 {
			hints.Season = trimLeadingZeros(base[match[2]:match[3]])
			if markerStart < 0 || match[0] < markerStart {
				markerStart = match[0]
			}
		}
	}
	if hints.Episode == "" {
		if match := episodeWordPattern.FindStringSubmatchIndex(base); len(match) >= 4 {
			hints.Episode = trimLeadingZeros(base[match[2]:match[3]])
			if markerStart < 0 || match[0] < markerStart {
				markerStart = match[0]
			}
		}
	}
	if hints.Episode == "" && hints.Season == "" {
		if match := episodeOnlyPattern.FindStringSubmatchIndex(base); len(match) >= 4 {
			hints.Episode = trimLeadingZeros(base[match[2]:match[3]])
			markerStart = match[0]
		}
	}

	yearStart := -1
	for _, match := range yearPattern.FindAllStringSubmatchIndex(base, -1) {
		if hasNonEmptyPrefix(base[:match[2]]) {
			hints.Year = base[match[2]:match[3]]
			yearStart = match[2]
			break
		}
	}

	cut := len(base)
	if markerStart >= 0 && markerStart < cut {
		cut = markerStart
	}
	if yearStart >= 0 && yearStart < cut {
		cut = yearStart
	}
	title := cleanTitle(base[:cut])
	if title == "" {
		title = cleanTitle(base)
	}
	hints.Title = title
	return hints
}

func trimLeadingZeros(value string) string {
	trimmed := strings.TrimLeft(value, "0")
	if trimmed == "" {
		return value
	}
	return trimmed
}

func hasNonEmptyPrefix(prefix string) bool {
	return strings.Trim(prefix, " ._-[](){}（）【】") != ""
}

func cleanTitle(value string) string {
	value = strings.TrimSpace(value)
	value = strings.Trim(value, " ._-[](){}（）【】")
	value = strings.NewReplacer("_", " ", ".", " ").Replace(value)
	value = strings.Join(strings.Fields(value), " ")
	if value == "" {
		return ""
	}
	if match := releaseNoisePattern.FindStringIndex(value); match != nil && match[0] > 0 {
		trimmed := strings.Trim(value[:match[0]], " ._-[](){}（）【】")
		if trimmed != "" {
			value = trimmed
		}
	}
	return strings.TrimSpace(value)
}

// 字幕查找只看文件名时，解析器可能把电影续集数字误认成集号；只有文件名里明确写出季集标记才沿用 Season/Episode。
func keepExplicitEpisodeHints(name string, hints filenameHints) filenameHints {
	explicitSpan := explicitSeasonEpisodePattern.MatchString(name)
	if !explicitSpan && !explicitSeasonPattern.MatchString(name) {
		hints.Season = ""
	}
	if !explicitSpan && !explicitEpisodePattern.MatchString(name) {
		hints.Episode = ""
	}
	return hints
}

func buildSearchQuery(title, year, season, episode string) string {
	title = strings.TrimSpace(title)
	year = strings.TrimSpace(year)
	if season != "" || episode != "" {
		suffix := ""
		if season != "" {
			suffix += fmt.Sprintf("S%02d", atoiOrZero(season))
		}
		if episode != "" {
			suffix += fmt.Sprintf("E%02d", atoiOrZero(episode))
		}
		query := strings.TrimSpace(title + " " + suffix)
		if year != "" {
			query = strings.TrimSpace(query + " " + year)
		}
		return query
	}
	return strings.TrimSpace(title + " " + year)
}

func atoiOrZero(value string) int {
	number, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || number < 0 {
		return 0
	}
	return number
}

func subtitleSaveName(videoName string, candidate candidate) string {
	base := strings.TrimSuffix(videoName, filepath.Ext(videoName))
	suffix := "zh"
	switch candidate.LangKey {
	case "simp":
		suffix = "chs"
	case "trad":
		suffix = "cht"
	case "bilingual":
		suffix = "zh-en"
	}
	extension := strings.ToLower(candidate.Format)
	if extension == "" {
		extension = "srt"
	}
	return base + "." + suffix + "." + extension
}

func validateSubtitleFilename(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("请填写保存文件名")
	}
	if name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
		return "", fmt.Errorf("保存文件名不能包含目录路径")
	}
	for _, char := range name {
		if char < 0x20 || char == 0x7f {
			return "", fmt.Errorf("保存文件名包含无效字符")
		}
	}
	switch strings.ToLower(strings.TrimPrefix(filepath.Ext(name), ".")) {
	case "srt", "ass", "ssa", "vtt", "sub":
		return name, nil
	default:
		return "", fmt.Errorf("请保留 .srt / .ass 等字幕扩展名")
	}
}
