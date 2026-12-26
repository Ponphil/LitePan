package strmscrape

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"litepan/internal/mediaorganize/rules"
	"litepan/internal/mediaorganize/tmdb"
	"litepan/internal/startupwait"
)

type tmdbSeasonDetail struct {
	Name       string
	Overview   string
	PosterPath string
	AirDate    string
	Episodes   []tmdbEpisodeDetail
}

type tmdbEpisodeDetail struct {
	EpisodeNumber int
	Name          string
	Overview      string
	AirDate       string
	StillPath     string
	EpisodeType   string // standard|mid_season|finale 等
	ID            int
}

type tmdbImageDownloader interface {
	DownloadImage(ctx context.Context, imagePath, size string) ([]byte, error)
}

type scrapeOutput struct {
	*Service
	writes scrapeWrites
}

// writeOptionalArtwork 将图片下载故障降为警告，但保留取消和本地写入错误。
func (s scrapeOutput) writeOptionalArtwork(ctx context.Context, client tmdbImageDownloader, imagePath, size, outputPath, label string) (bool, error) {
	imagePath = strings.TrimSpace(imagePath)
	if imagePath == "" {
		return false, nil
	}
	data, err := client.DownloadImage(ctx, imagePath, size)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return false, ctxErr
		}
		if s.Service != nil && s.log != nil {
			s.log.Warn("STRM 刮削可选图片下载失败，已跳过",
				"artwork", label,
				"output", outputPath,
				"error", err.Error(),
			)
		}
		return false, nil
	}
	if err := s.writes.write(outputPath, data); err != nil {
		return false, fmt.Errorf("写入%s：%w", label, err)
	}
	return true, nil
}

// tvSeasonData 仅复用本次刮削中成功取回的季数据。
type tvSeasonData struct {
	client    *tmdb.Client
	tmdbID    string
	summaries []json.RawMessage
	details   map[int]*tmdbSeasonDetail
}

func (d *tvSeasonData) seasonSummaries(ctx context.Context) ([]json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if d.summaries != nil {
		return d.summaries, nil
	}
	seasons, err := d.client.FetchTVSeasons(ctx, d.tmdbID)
	if err == nil {
		d.summaries = seasons
	}
	return seasons, err
}

func (d *tvSeasonData) seasonDetail(ctx context.Context, season int) (*tmdbSeasonDetail, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if detail := d.details[season]; detail != nil {
		return detail, nil
	}
	detail, err := fetchSeasonDetail(ctx, d.client, d.tmdbID, season)
	if err == nil {
		if d.details == nil {
			d.details = make(map[int]*tmdbSeasonDetail)
		}
		d.details[season] = detail
	}
	return detail, err
}

func (s scrapeOutput) writeTVExtras(ctx context.Context, data *tvSeasonData, g workGroup, title string, overwrite bool) error {
	interval := time.Duration(s.GetSettings().TmdbRequestIntervalMS) * time.Millisecond
	if interval < 200*time.Millisecond {
		interval = 300 * time.Millisecond
	}
	seasonDirs := g.seasonDirs()
	if err := s.writeSeasonPosters(ctx, data, g, overwrite, seasonDirs); err != nil {
		return err
	}
	seasonPaths, episodeFiles := indexLocalTVFiles(g, seasonDirs)
	nums := make([]int, 0, len(seasonPaths))
	for n := range seasonPaths {
		nums = append(nums, n)
	}
	sort.Ints(nums)

	show := strings.TrimSpace(title)
	if show == "" {
		show = workDisplayName(g)
	}
	for i, season := range nums {
		if err := ctx.Err(); err != nil {
			return err
		}
		s.setProgress(func(p *Progress) {
			p.Message = fmt.Sprintf("正在刮削：%s · 第 %d 季", show, season)
		})
		if i > 0 {
			if !startupwait.Delay(ctx, interval) {
				return ctx.Err()
			}
		}
		detail, err := data.seasonDetail(ctx, season)
		if err != nil {
			return fmt.Errorf("获取第 %d 季详情：%w", season, err)
		}
		if dir := seasonPaths[season]; dir != "" {
			if err := s.writeSeasonMetadata(ctx, data.client, dir, season, detail, overwrite); err != nil {
				return err
			}
		}
		if err := s.writeSeasonEpisodes(ctx, data.client, title, season, detail.Episodes, episodeFiles, overwrite, interval); err != nil {
			return err
		}
	}
	return nil
}

func indexLocalTVFiles(g workGroup, seasonDirs []seasonDir) (map[int]string, map[[2]int]string) {
	seasonPaths := make(map[int]string, len(seasonDirs))
	for _, dir := range seasonDirs {
		seasonPaths[dir.number] = dir.absPath
	}
	episodeFiles := map[[2]int]string{}
	for _, entry := range g.entries {
		season, episode := parseStrmSeasonEpisode(entry.absPath)
		if season == nil || seasonDirConflictsFilename(entry.absPath, *season) {
			continue
		}
		if _, ok := seasonPaths[*season]; !ok {
			seasonPaths[*season] = ""
		}
		if episode == nil {
			continue
		}
		key := [2]int{*season, *episode}
		if _, exists := episodeFiles[key]; !exists {
			episodeFiles[key] = entry.absPath
		}
	}
	return seasonPaths, episodeFiles
}

func (s scrapeOutput) writeSeasonMetadata(ctx context.Context, client *tmdb.Client, seasonDir string, season int, detail *tmdbSeasonDetail, overwrite bool) error {
	seasonNFO := filepath.Join(seasonDir, "season.nfo")
	if overwrite || !fileExists(seasonNFO) {
		if err := s.writes.writeSeasonNFO(seasonNFO, season, detail.Name, detail.Overview, detail.AirDate); err != nil {
			return fmt.Errorf("写入第 %d 季 NFO：%w", season, err)
		}
	}
	seasonPoster := filepath.Join(seasonDir, "poster.jpg")
	if (overwrite || !fileExists(seasonPoster)) && detail.PosterPath != "" {
		if _, err := s.writeOptionalArtwork(ctx, client, detail.PosterPath, "original", seasonPoster, fmt.Sprintf("第 %d 季目录海报", season)); err != nil {
			return err
		}
	}
	return nil
}

func (s scrapeOutput) writeSeasonEpisodes(
	ctx context.Context,
	client *tmdb.Client,
	title string,
	season int,
	episodes []tmdbEpisodeDetail,
	episodeFiles map[[2]int]string,
	overwrite bool,
	interval time.Duration,
) error {
	for _, ep := range episodes {
		if err := ctx.Err(); err != nil {
			return err
		}
		strmPath, ok := episodeFiles[[2]int{season, ep.EpisodeNumber}]
		if !ok {
			continue
		}
		stem := strings.TrimSuffix(strmPath, filepath.Ext(strmPath))
		epNFO := stem + ".nfo"
		if overwrite || !fileExists(epNFO) {
			tmdbEpID := ""
			if ep.ID > 0 {
				tmdbEpID = fmt.Sprintf("%d", ep.ID)
			}
			episodeTitle := ep.Name
			if episodeTitle == "" {
				episodeTitle = fmt.Sprintf("第 %d 集", ep.EpisodeNumber)
			}
			if err := s.writes.writeEpisodeNFO(epNFO, episodeTitle, title, ep.Overview, ep.AirDate, tmdbEpID, season, ep.EpisodeNumber); err != nil {
				return fmt.Errorf("写入 S%02dE%02d NFO：%w", season, ep.EpisodeNumber, err)
			}
		}
		thumb := stem + "-thumb.jpg"
		if (overwrite || !fileExists(thumb)) && ep.StillPath != "" {
			if _, err := s.writeOptionalArtwork(ctx, client, ep.StillPath, "w500", thumb, fmt.Sprintf("S%02dE%02d 缩略图", season, ep.EpisodeNumber)); err != nil {
				return err
			}
			if !startupwait.Delay(ctx, interval) {
				return ctx.Err()
			}
		}
	}
	return nil
}

func (s scrapeOutput) writeSeasonPosters(ctx context.Context, data *tvSeasonData, g workGroup, overwrite bool, seasonDirs []seasonDir) error {
	showDir := g.absDir
	seasons := seasonNumbersFromDirs(seasonDirs)
	if len(seasons) == 0 {
		return nil
	}
	rawSeasons, err := data.seasonSummaries(ctx)
	if err != nil {
		return err
	}
	byNum := map[int]string{}
	for _, raw := range rawSeasons {
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			continue
		}
		num := asInt(m["season_number"])
		if num == nil {
			continue
		}
		poster := strings.TrimSpace(anyString(m["poster_path"]))
		if poster == "" {
			continue
		}
		byNum[*num] = poster
	}
	for _, season := range seasons {
		posterPath := byNum[season]
		if posterPath == "" {
			continue
		}
		out := seasonPosterPath(showDir, season)
		if !overwrite && fileExists(out) {
			continue
		}
		if _, err := s.writeOptionalArtwork(ctx, data.client, posterPath, "original", out, fmt.Sprintf("第 %d 季海报", season)); err != nil {
			return err
		}
	}
	return nil
}

type seasonDir struct {
	number  int
	absPath string
}

// seasonDirs 只取当前作品的 STRM 实际关联的直属季目录，避免重新枚举时越过排除范围。
func (g workGroup) seasonDirs() []seasonDir {
	if g.flatFile != "" {
		return nil
	}
	var out []seasonDir
	seen := map[string]bool{}
	prefix := g.relKey + "/"
	for _, entry := range g.entries {
		rel, underWork := strings.CutPrefix(filepath.ToSlash(entry.relPath), prefix)
		name, _, nested := strings.Cut(rel, "/")
		if !underWork || !nested || seen[name] {
			continue
		}
		seen[name] = true
		if n := rules.ParseSeasonDirNumber(name); n != nil {
			out = append(out, seasonDir{number: *n, absPath: filepath.Join(g.absDir, name)})
		}
	}
	return out
}

func parseStrmSeasonEpisode(strmPath string) (season, episode *int) {
	stem := strings.TrimSuffix(filepath.Base(strmPath), filepath.Ext(strmPath))
	parsed := rules.NormalizeParsedMedia(rules.ParseFilenameStrict(stem + ".mkv"))
	season, episode = parsed.Season, parsed.Episode
	if season == nil {
		parent := filepath.Base(filepath.Dir(strmPath))
		if n := rules.ParseSeasonDirNumber(parent); n != nil {
			season = n
		}
	}
	return season, episode
}

func fetchSeasonDetail(ctx context.Context, client *tmdb.Client, tmdbID string, season int) (*tmdbSeasonDetail, error) {
	raw, err := client.FetchTVSeason(ctx, tmdbID, season)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	out := &tmdbSeasonDetail{
		Name:       strings.TrimSpace(anyString(m["name"])),
		Overview:   strings.TrimSpace(anyString(m["overview"])),
		PosterPath: strings.TrimSpace(anyString(m["poster_path"])),
		AirDate:    strings.TrimSpace(anyString(m["air_date"])),
	}
	rawEps, _ := m["episodes"].([]any)
	for _, item := range rawEps {
		em, ok := item.(map[string]any)
		if !ok {
			continue
		}
		en := asInt(em["episode_number"])
		if en == nil {
			continue
		}
		ep := tmdbEpisodeDetail{
			EpisodeNumber: *en,
			Name:          strings.TrimSpace(anyString(em["name"])),
			Overview:      strings.TrimSpace(anyString(em["overview"])),
			AirDate:       strings.TrimSpace(anyString(em["air_date"])),
			StillPath:     strings.TrimSpace(anyString(em["still_path"])),
			EpisodeType:   strings.ToLower(strings.TrimSpace(anyString(em["episode_type"]))),
		}
		if id := asInt(em["id"]); id != nil {
			ep.ID = *id
		}
		out.Episodes = append(out.Episodes, ep)
	}
	return out, nil
}
