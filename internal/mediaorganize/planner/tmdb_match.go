package planner

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"litepan/internal/mediaorganize/rules"
	"litepan/internal/mediaorganize/tmdb"
)

type tmdbCandidate struct {
	title string
	year  string
}

type tmdbMatchResult struct {
	tmdbID         string
	tmdbTitle      string
	tmdbOriginal   string
	title          string
	year           *int
	raw            map[string]any
	confidence     float64
	inferredSeason any
	ambiguous      bool
	candidates     []tmdbCandidate
}

func (r tmdbMatchResult) confidenceOr(defaultVal float64, tmdbID string) float64 {
	if r.confidence > 0 {
		return r.confidence
	}
	if tmdbID != "" {
		return defaultVal
	}
	return 0.4
}

type tmdbLookupKey struct {
	id        string
	mediaType string
}

type taggedTMDBLookup struct {
	tmdbMatchResult
	notFound bool
}

func (p *Planner) lookupTaggedTMDB(id, mediaType string) taggedTMDBLookup {
	id = strings.TrimLeft(id, "0")
	if id == "" {
		return taggedTMDBLookup{}
	}
	key := tmdbLookupKey{id: id, mediaType: mediaType}
	if cached, ok := p.tmdbLookupCache[key]; ok {
		return cached
	}
	raw, err := p.tmdb.Lookup(p.ctx, id, mediaType)
	p.sleepTMDB()
	result := taggedTMDBLookup{notFound: errors.Is(err, tmdb.ErrNotFound)}
	if err == nil {
		info := rules.RawJSONToMap(raw)
		foundID, title, original, year := rules.ExtractTMDBDisplayFields(info, mediaType)
		if foundID == id {
			result.tmdbMatchResult = tmdbMatchResult{
				tmdbID: foundID, tmdbTitle: title, tmdbOriginal: original,
				title: title, year: year, confidence: 0.99, raw: info,
			}
		}
	}
	if p.tmdbLookupCache == nil {
		p.tmdbLookupCache = make(map[tmdbLookupKey]taggedTMDBLookup)
	}
	p.tmdbLookupCache[key] = result
	return result
}

func (p *Planner) resolveTaggedGroupType(key, tvKey groupKey, entry batchEntry, parsedFile rules.ParsedMedia) groupKey {
	id, name, fromFile := taggedTMDBName(entry)
	if id == "" || p.isAlreadyOrganizedRenameGroup(key, []batchEntry{entry}) {
		return key
	}
	movie := p.lookupTaggedTMDB(id, "movie")
	if p.checkStop() != nil {
		return key
	}
	tv := p.lookupTaggedTMDB(id, "tv")
	movieFound, tvFound := movie.tmdbID != "", tv.tmdbID != ""
	var mediaKind string
	switch {
	case movieFound && tv.notFound:
		mediaKind = "movie"
	case tvFound && movie.notFound:
		mediaKind = "tv"
	case movieFound && tvFound:
		identity := taggedTMDBIdentity(name, fromFile, parsedFile, entry.fileParsed)
		movieScore := taggedTMDBIdentityScore(identity, movie.tmdbMatchResult)
		tvScore := taggedTMDBIdentityScore(identity, tv.tmdbMatchResult)
		switch {
		case movieScore > tvScore:
			mediaKind = "movie"
		case tvScore > movieScore:
			mediaKind = "tv"
		case key.mediaKind != "tv":
			key.tmdbTypeIssue = "无法确认指定 TMDB ID 是电影还是剧集，请手动匹配"
		}
	case movieFound || tvFound || movie.notFound != tv.notFound:
		key.tmdbTypeIssue = "TMDB 暂时无法确认指定 ID 的媒体类型，请稍后重试"
	}
	if mediaKind == "tv" {
		return tvKey
	}
	if mediaKind == "movie" && key.mediaKind == "tv" {
		return movieGroupKey(entry.ancestors, entry.fileParsed, false, "")
	}
	return key
}

func taggedTMDBIdentity(name string, fromFile bool, parsedFile, merged rules.ParsedMedia) rules.ParsedMedia {
	if !fromFile {
		return rules.NormalizeParsedMedia(rules.ParseDirName(name))
	}
	if parsedFile.Title == "" {
		return merged
	}
	if parsedFile.Year == nil {
		parsedFile.Year = merged.Year
	}
	return parsedFile
}

func taggedTMDBIdentityScore(identity rules.ParsedMedia, match tmdbMatchResult) int {
	score := 0
	if rules.IsSameTMDBTitle(identity.Title, match.tmdbTitle, match.tmdbOriginal) {
		score = 2
	}
	if identity.Year != nil && match.year != nil && *identity.Year == *match.year {
		score++
	}
	return score
}

func (p *Planner) matchTaggedTMDB(id, mediaKind string) (tmdbMatchResult, error) {
	result := p.lookupTaggedTMDB(id, mediaKind)
	if result.tmdbID != "" {
		p.log(fmt.Sprintf("[计划] TMDB ID 直查命中: tmdb-%s -> %s", result.tmdbID, result.tmdbTitle))
	} else {
		p.log(fmt.Sprintf("[计划] TMDB ID 直查未命中: tmdb-%s (%s)", id, mediaKind))
	}
	return result.tmdbMatchResult, p.checkStop()
}

func (p *Planner) matchTMDBForGroup(key groupKey, items []batchEntry) (tmdbMatchResult, error) {
	title := strings.TrimSpace(key.title)
	if title == "" {
		return tmdbMatchResult{}, nil
	}
	groupMediaType := key.mediaKind

	fileParses := make([]rules.ParsedMedia, len(items))
	for i, entry := range items {
		fileParses[i] = entry.fileParsed
	}
	var attempts []rules.TMDBMatchAttempt
	keyYear := key.yearPtr()
	if groupMediaType == "tv" {
		attempts = rules.BuildTVShowMatchAttempts(title, keyYear, key.dirName)
	} else {
		attempts = rules.BuildTMDBMatchAttempts(title, keyYear, key.dirName, fileParses)
	}

	chosenTitle := title
	chosenYear := keyYear
	if len(attempts) > 0 {
		chosenTitle = attempts[0].Title
		chosenYear = attempts[0].Year
	}

	ambiguityTitle := chosenTitle
	if chosenYear == nil {
		results, err := p.tmdb.Search(p.ctx, ambiguityTitle, nil, groupMediaType)
		if err == nil {
			maps := rules.RawJSONListToMaps(results)
			if ambiguity := p.detectMultiVersionAmbiguity(maps, ambiguityTitle, groupMediaType); len(ambiguity) > 0 {
				cands := make([]tmdbCandidate, 0, len(ambiguity))
				for _, hit := range ambiguity {
					_, ht, _, hy := rules.ExtractTMDBDisplayFields(hit, groupMediaType)
					yearStr := ""
					if hy != nil {
						yearStr = fmt.Sprintf("%d", *hy)
					}
					cands = append(cands, tmdbCandidate{title: ht, year: yearStr})
				}
				p.log(fmt.Sprintf("[计划] TMDB「%s」存在多个版本，缺少年份无法精确匹配", ambiguityTitle))
				return tmdbMatchResult{ambiguous: true, candidates: cands}, nil
			}
		}
	}

	var selected map[string]any
	var inferredSeason *int
	seasonAwareMatched := false
	if groupMediaType == "tv" {
		season := explicitLaterTVSeason(key, items)
		if season != nil && keyYear != nil {
			var err error
			selected, err = p.matchTVBySeasonYear(attempts, *season, *keyYear)
			if err != nil {
				p.log(fmt.Sprintf("[计划] TMDB 季度校验异常 %s: %v", title, err))
				return tmdbMatchResult{}, nil
			}
			if selected == nil {
				p.log(fmt.Sprintf("[计划] TMDB 未找到标题、第 %d 季与 %d 年同时匹配的剧集，留待 AI/手动匹配", *season, *keyYear))
				return tmdbMatchResult{}, nil
			}
			inferredSeason = season
			seasonAwareMatched = true
			chosenYear = nil // 目录年份是季度年份，不是整剧首播年份。
			p.log(fmt.Sprintf("[计划] TMDB 季度校验匹配: %s | Season %02d (%d) -> tmdb-%v", title, *season, *keyYear, selected["id"]))
		}
	}

	for _, attempt := range attempts {
		if selected != nil {
			break
		}
		hit, err := p.tmdbTryMatch(attempt.Title, attempt.Year, groupMediaType)
		if err != nil {
			p.log(fmt.Sprintf("[计划] TMDB 查询异常 %s: %v", title, err))
			break
		}
		if hit == nil {
			continue
		}
		selected = hit
		chosenTitle = attempt.Title
		chosenYear = attempt.Year
		p.log(fmt.Sprintf("[计划] TMDB %s匹配: %s (%v) -> tmdb-%v", attempt.Source, attempt.Title, attempt.Year, hit["id"]))
		break
	}

	if selected == nil && groupMediaType == "tv" {
		for _, attempt := range attempts {
			stripped, trailing := rules.StripTrailingNumber(attempt.Title)
			if stripped == "" || stripped == attempt.Title {
				continue
			}
			hit, err := p.tmdbTryMatch(stripped, attempt.Year, groupMediaType)
			if err != nil {
				p.log(fmt.Sprintf("[计划] TMDB 查询异常 %s: %v", title, err))
				break
			}
			if hit == nil {
				continue
			}
			selected = hit
			chosenTitle = stripped
			chosenYear = attempt.Year
			if trailing != nil && *trailing >= 1 && *trailing <= 50 {
				inferredSeason = trailing
			}
			p.log(fmt.Sprintf("[计划] TMDB 模糊匹配（剥离尾数字 %d）: %s -> %s", derefInt(trailing), attempt.Title, stripped))
			break
		}
	}

	p.sleepTMDB()

	if selected == nil {
		p.log(fmt.Sprintf("[计划] TMDB 未找到: %s (%v)，使用 guessit 识别结果", chosenTitle, chosenYear))
		return tmdbMatchResult{}, nil
	}

	tmdbID, tmdbTitle, tmdbOriginal, tmdbYear := rules.ExtractTMDBDisplayFields(selected, groupMediaType)
	var displayYear *int
	confidence := 0.5
	if groupMediaType == "tv" {
		displayYear = rules.ResolveTMDBTVSeriesYear(selected, nil)
		if displayYear == nil {
			displayYear = tmdbYear
		}
		declared := chosenYear
		if declared == nil {
			declared = keyYear
		}
		if declared != nil && displayYear != nil && *declared == *displayYear {
			confidence = 0.9
		} else if displayYear != nil {
			confidence = 0.65
		}
		if seasonAwareMatched {
			confidence = 0.95
		}
	} else {
		displayYear = chosenYear
		if displayYear == nil {
			displayYear = tmdbYear
		}
		if chosenYear != nil && tmdbYear != nil && *chosenYear == *tmdbYear {
			confidence = 0.9
		} else if tmdbYear != nil {
			confidence = 0.65
		}
	}

	out := tmdbMatchResult{
		tmdbID:       tmdbID,
		tmdbTitle:    tmdbTitle,
		tmdbOriginal: tmdbOriginal,
		title:        chosenTitle,
		year:         displayYear,
		raw:          selected,
		confidence:   confidence,
	}
	// 目录名季号回退：文件名无 S/E 但目录名形如「某剧 第2季」时仍能推断季号
	if inferredSeason == nil && groupMediaType == "tv" && key.dirName != "" {
		dirParsed := rules.NormalizeParsedMedia(rules.ParseDirName(key.dirName))
		if dirParsed.Season != nil {
			inferredSeason = dirParsed.Season
		}
	}
	if inferredSeason != nil {
		out.inferredSeason = *inferredSeason
	}
	return out, nil
}

// explicitLaterTVSeason 只在文件或目录明确表达第二季及以后时启用季度年份匹配。
// Season 01 容易是“有集无季”的默认值，不能据此重解释年份。
func explicitLaterTVSeason(key groupKey, items []batchEntry) *int {
	seasons := make(map[int]struct{})
	if key.hasSeason && key.season > 1 {
		seasons[key.season] = struct{}{}
	}
	if _, season := rules.StripSeasonSuffix(key.dirName); season != nil && *season > 1 {
		seasons[*season] = struct{}{}
	}
	for _, entry := range items {
		if entry.fileParsed.Season == nil || *entry.fileParsed.Season <= 1 {
			continue
		}
		if rules.HasExplicitSeasonToken(entry.item.Name) || rules.IsSeasonDirName(entry.sourceDirName) {
			seasons[*entry.fileParsed.Season] = struct{}{}
		}
	}
	if len(seasons) != 1 {
		return nil
	}
	for season := range seasons {
		value := season
		return &value
	}
	return nil
}

func (p *Planner) matchTVBySeasonYear(attempts []rules.TMDBMatchAttempt, season, seasonYear int) (map[string]any, error) {
	queries := make([]string, 0, len(attempts)*2)
	seenQueries := make(map[string]struct{})
	addQuery := func(title string) {
		title = strings.TrimSpace(title)
		if title == "" {
			return
		}
		key := strings.ToLower(title)
		if _, ok := seenQueries[key]; ok {
			return
		}
		seenQueries[key] = struct{}{}
		queries = append(queries, title)
	}
	for _, attempt := range attempts {
		baseTitle, declaredSeason := rules.StripSeasonSuffix(attempt.Title)
		if declaredSeason == nil || *declaredSeason == season {
			addQuery(baseTitle)
		}
		stripped, trailing := rules.StripTrailingNumber(baseTitle)
		if trailing != nil && *trailing == season {
			addQuery(stripped)
		}
	}

	matches := make(map[string]map[string]any)
	for _, query := range queries {
		results, err := p.tmdb.Search(p.ctx, query, nil, "tv")
		if err != nil {
			return nil, err
		}
		for index, candidate := range rules.RawJSONListToMaps(results) {
			if index >= 10 {
				break
			}
			id, title, original, seriesYear := rules.ExtractTMDBDisplayFields(candidate, "tv")
			if id == "" || seriesYear != nil && *seriesYear > seasonYear {
				continue
			}
			if !rules.IsTMDBTitleCompatible(query, title, original) {
				continue
			}
			seasons, err := p.getTVSeasons(id)
			if err != nil {
				return nil, err
			}
			if tvSeasonAiredInYear(seasons, season, seasonYear) {
				matches[id] = candidate
			}
		}
	}
	if len(matches) != 1 {
		return nil, nil
	}
	for _, match := range matches {
		return match, nil
	}
	return nil, nil
}

func tvSeasonAiredInYear(seasons []map[string]any, expectedSeason, expectedYear int) bool {
	for _, season := range seasons {
		number := rules.AsFirstInt(season["season_number"])
		if number == nil || *number != expectedSeason {
			continue
		}
		airDate := strings.TrimSpace(fmt.Sprint(season["air_date"]))
		return len(airDate) >= 4 && airDate[:4] == fmt.Sprintf("%04d", expectedYear)
	}
	return false
}

func (p *Planner) tmdbTryMatch(title string, year *int, mediaType string) (map[string]any, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return nil, nil
	}
	results, err := p.tmdb.Search(p.ctx, title, year, mediaType)
	if err != nil {
		return nil, err
	}
	maps := rules.RawJSONListToMaps(results)
	selected := rules.PickTMDBSearchMatchForYear(maps, year, mediaType, title)
	if selected != nil {
		return selected, nil
	}
	if year != nil {
		resultsNoYear, err := p.tmdb.Search(p.ctx, title, nil, mediaType)
		if err != nil {
			return nil, err
		}
		mapsNoYear := rules.RawJSONListToMaps(resultsNoYear)
		if selected2 := rules.PickTMDBSearchMatchForYear(mapsNoYear, year, mediaType, title); selected2 != nil {
			return selected2, nil
		}
		return nil, nil
	}
	return nil, nil
}

func (p *Planner) detectMultiVersionAmbiguity(results []map[string]any, queryTitle, groupMediaType string) []map[string]any {
	qt := strings.TrimSpace(strings.ToLower(queryTitle))
	if qt == "" || len(results) < 2 {
		return nil
	}
	relevant := make([]map[string]any, 0)
	years := map[int]struct{}{}
	for i, hit := range results {
		if i >= 10 {
			break
		}
		_, t, original, y := rules.ExtractTMDBDisplayFields(hit, groupMediaType)
		if y == nil {
			continue
		}
		tt := strings.TrimSpace(strings.ToLower(t))
		ot := strings.TrimSpace(strings.ToLower(original))
		if qt == tt || qt == ot {
			relevant = append(relevant, hit)
			years[*y] = struct{}{}
		}
	}
	if len(relevant) >= 2 && len(years) >= 2 {
		return relevant
	}
	return nil
}

func (p *Planner) getTVSeasons(tmdbID string) ([]map[string]any, error) {
	key := tmdbID
	if cached, ok := p.tvSeasonsCache[key]; ok {
		return cached, nil
	}
	detail := p.tmdbLookupCache[tmdbLookupKey{id: tmdbID, mediaType: "tv"}]
	if entries, ok := detail.raw["seasons"].([]any); ok {
		seasons := make([]map[string]any, 0, len(entries))
		for _, entry := range entries {
			if season, ok := entry.(map[string]any); ok {
				seasons = append(seasons, season)
			}
		}
		p.tvSeasonsCache[key] = seasons
		return seasons, nil
	}
	raw, err := p.tmdb.FetchTVSeasons(p.ctx, tmdbID)
	if err != nil {
		p.log(fmt.Sprintf("[计划] TMDB 季信息获取失败 tmdb-%s: %v", tmdbID, err))
		empty := []map[string]any{}
		p.tvSeasonsCache[key] = empty
		return empty, nil
	}
	seasons := rules.RawJSONListToMaps(raw)
	p.sleepTMDB()
	p.tvSeasonsCache[key] = seasons
	return seasons, nil
}

func (p *Planner) sleepTMDB() {
	if p.tmdbInterval > 0 {
		select {
		case <-p.ctx.Done():
		case <-time.After(p.tmdbInterval):
		}
	}
}

func derefInt(v *int) int {
	if v == nil {
		return 0
	}
	return *v
}
