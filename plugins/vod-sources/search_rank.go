package main

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

const asciiSpace = " \t\n\f\r"

type seasonSuffix struct {
	base     string
	season   int
	explicit bool
}

type preparedQuery struct {
	normalized string
	tokens     []string
	season     *seasonSuffix
}

// normalizeTitle 去掉不影响片名比较的空白、标点和符号，并统一大小写。
func normalizeTitle(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, s)
}

// parseSeasonSuffix 识别标题末尾的季数。查询侧与标题侧的空白规则不同：
// 查询允许「庆余年2」，标题只接受与片名隔开的「电影 2」。
func parseSeasonSuffix(title string, allowAnnotations, bareNeedsSpace bool) *seasonSuffix {
	title = strings.TrimSpace(title)
	if suffix := markedSeasonSuffix(title, allowAnnotations); suffix != nil {
		return suffix
	}
	return bareSeasonSuffix(title, bareNeedsSpace)
}

// markedSeasonSuffix 匹配「片名 第N季」。标题侧允许季后的「粤语」「预告」等附注，
// 查询侧则必须结束在「季」，避免把带附注的完整标题当季数查询。
func markedSeasonSuffix(title string, allowAnnotations bool) *seasonSuffix {
	for from := 0; from < len(title); {
		offset := strings.Index(title[from:], "第")
		if offset < 0 {
			return nil
		}
		marker := from + offset
		base := strings.TrimRight(title[:marker], asciiSpace)
		start := skipASCIISpace(title, marker+len("第"))
		end, season, ok := matchSeasonToken(title, start)
		if ok {
			end = skipASCIISpace(title, end)
			if strings.HasPrefix(title[end:], "季") {
				rest := title[end+len("季"):]
				if allowAnnotations || rest == "" {
					if normalizeTitle(base) == "" {
						return nil
					}
					return &seasonSuffix{base: base, season: season, explicit: true}
				}
			}
		}
		from = marker + len("第")
	}
	return nil
}

func skipASCIISpace(s string, i int) int {
	for i < len(s) && strings.IndexByte(asciiSpace, s[i]) >= 0 {
		i++
	}
	return i
}

func matchSeasonToken(s string, start int) (end, season int, ok bool) {
	if start >= len(s) {
		return 0, 0, false
	}
	if s[start] >= '1' && s[start] <= '9' {
		end = start + 1
		if end < len(s) && isASCIIDigit(s[end]) {
			end++
		}
		if end < len(s) && isASCIIDigit(s[end]) {
			return 0, 0, false
		}
		season = int(s[start] - '0')
		if end-start == 2 {
			season = season*10 + int(s[end-1]-'0')
		}
		return end, season, true
	}

	runes := 0
	for end = start; end < len(s); {
		r, size := utf8.DecodeRuneInString(s[end:])
		if !isSeasonNumeral(r) {
			break
		}
		end += size
		runes++
		if runes > 3 {
			return 0, 0, false
		}
	}
	if runes == 0 {
		return 0, 0, false
	}
	season, ok = chineseSeasonValue([]rune(strings.ReplaceAll(s[start:end], "两", "二")))
	if !ok {
		return 0, 0, false
	}
	return end, season, true
}

var seasonDigits = map[rune]int{
	'一': 1, '二': 2, '三': 3, '四': 4, '五': 5,
	'六': 6, '七': 7, '八': 8, '九': 9,
}

func isSeasonNumeral(r rune) bool {
	return r == '十' || r == '两' || seasonDigits[r] > 0
}

func chineseSeasonValue(chars []rune) (int, bool) {
	switch len(chars) {
	case 1:
		if chars[0] == '十' {
			return 10, true
		}
		n := seasonDigits[chars[0]]
		return n, n > 0
	case 2:
		if chars[0] == '十' {
			unit := seasonDigits[chars[1]]
			return 10 + unit, unit > 0
		}
		if chars[1] == '十' {
			tens := seasonDigits[chars[0]]
			return tens * 10, tens > 0
		}
	case 3:
		if chars[1] == '十' {
			tens, unit := seasonDigits[chars[0]], seasonDigits[chars[2]]
			if tens > 0 && unit > 0 {
				return tens*10 + unit, true
			}
		}
	}
	return 0, false
}

func bareSeasonSuffix(title string, needsSpace bool) *seasonSuffix {
	digitsAt := len(title)
	for digitsAt > 0 && isASCIIDigit(title[digitsAt-1]) {
		digitsAt--
	}
	width := len(title) - digitsAt
	if width == 0 || width > 2 || title[digitsAt] == '0' {
		return nil
	}
	baseEnd := digitsAt
	if needsSpace {
		if baseEnd == 0 || !isASCIISpace(title[baseEnd-1]) {
			return nil
		}
	}
	for baseEnd > 0 && isASCIISpace(title[baseEnd-1]) {
		baseEnd--
	}
	if baseEnd == 0 {
		return nil
	}
	base := title[:baseEnd]
	if normalizeTitle(base) == "" {
		return nil
	}
	season := int(title[digitsAt] - '0')
	if width == 2 {
		season = season*10 + int(title[digitsAt+1]-'0')
	}
	return &seasonSuffix{base: base, season: season}
}

func isASCIISpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\f' || b == '\r'
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func isASCIIDigitAtStart(s string) bool {
	return s != "" && isASCIIDigit(s[0])
}

func isASCIIDigitAtEnd(s string) bool {
	return s != "" && isASCIIDigit(s[len(s)-1])
}

// includesKeyword 检查完整词片段，并保证数字片段不会误命中 12、20 这类更长数字的内部。
func includesKeyword(title, keyword string) bool {
	if title == "" || keyword == "" {
		return false
	}
	checkLeft := isASCIIDigitAtStart(keyword)
	checkRight := isASCIIDigitAtEnd(keyword)
	for from := 0; from+len(keyword) <= len(title); {
		offset := strings.Index(title[from:], keyword)
		if offset < 0 {
			return false
		}
		start := from + offset
		end := start + len(keyword)
		if checkLeft && start > 0 {
			r, _ := utf8.DecodeLastRuneInString(title[:start])
			if r >= '0' && r <= '9' {
				from = end
				continue
			}
		}
		if checkRight && end < len(title) {
			r, _ := utf8.DecodeRuneInString(title[end:])
			if r >= '0' && r <= '9' {
				from = end
				continue
			}
		}
		return true
	}
	return false
}

func prepareQuery(wd string) *preparedQuery {
	normalized := normalizeTitle(wd)
	if normalized == "" {
		return nil
	}
	q := &preparedQuery{normalized: normalized, season: parseSeasonSuffix(wd, false, false)}
	for _, field := range strings.Fields(wd) {
		if token := normalizeTitle(field); token != "" {
			q.tokens = append(q.tokens, token)
		}
	}
	return q
}

func matchesPrepared(nName string, q *preparedQuery) bool {
	if includesKeyword(nName, q.normalized) {
		return true
	}
	if len(q.tokens) < 2 {
		return false
	}
	for _, token := range q.tokens {
		if !includesKeyword(nName, token) {
			return false
		}
	}
	return true
}

func isRelevantPrepared(name string, q *preparedQuery) bool {
	nName := normalizeTitle(name)
	if nName == "" {
		return false
	}
	titleSeason := parseSeasonSuffix(name, true, true)
	if q.season == nil || titleSeason == nil {
		return matchesPrepared(nName, q)
	}
	if q.season.season != titleSeason.season {
		return false
	}
	if q.season.explicit || titleSeason.explicit {
		baseQuery := prepareQuery(q.season.base)
		if baseQuery != nil {
			return matchesPrepared(normalizeTitle(titleSeason.base), baseQuery)
		}
	}
	return matchesPrepared(nName, q)
}

func filterRelevantHits(hits []cmsSearchHit, keyword string) []cmsSearchHit {
	q := prepareQuery(keyword)
	if q == nil {
		return hits
	}
	out := make([]cmsSearchHit, 0, len(hits))
	for _, hit := range hits {
		if isRelevantPrepared(hit.Title, q) {
			out = append(out, hit)
		}
	}
	return out
}

func dedupeSearchHits(hits []cmsSearchHit) []cmsSearchHit {
	type hitKey struct {
		sourceID string
		vodID    string
	}
	seen := make(map[hitKey]struct{}, len(hits))
	out := make([]cmsSearchHit, 0, len(hits))
	for _, hit := range hits {
		key := hitKey{sourceID: hit.SourceID, vodID: hit.VodID}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, hit)
	}
	return out
}

// sortSearchHits 精确命中优先，再按中文片名和来源名称排序。
func sortSearchHits(hits []cmsSearchHit, keyword string) {
	exact := normalizeTitle(keyword)
	titleOrder := collate.New(language.Make("zh-Hans-CN"))
	slices.SortStableFunc(hits, func(a, b cmsSearchHit) int {
		aExact, bExact := normalizeTitle(a.Title) == exact, normalizeTitle(b.Title) == exact
		if aExact != bExact {
			if aExact {
				return -1
			}
			return 1
		}
		if order := titleOrder.CompareString(a.Title, b.Title); order != 0 {
			return order
		}
		if order := titleOrder.CompareString(a.SourceName, b.SourceName); order != 0 {
			return order
		}
		return strings.Compare(a.SourceID, b.SourceID)
	})
}
