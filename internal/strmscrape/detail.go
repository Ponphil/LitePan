package strmscrape

import (
	"context"
	"encoding/xml"
	"io"
	"io/fs"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"litepan/internal/domain"
)

const maxDetailNFOSize = 1 << 20

type WorkArtwork struct {
	BackdropURL string `json:"backdrop_url,omitempty"`
	LogoURL     string `json:"logo_url,omitempty"`
}

type FeaturedWork struct {
	Item Item `json:"item"`
	WorkArtwork
}

type CastMember struct {
	Name     string `json:"name"`
	Role     string `json:"role,omitempty"`
	ThumbURL string `json:"thumb_url,omitempty"`
}

type WorkSeason struct {
	Number int `json:"number"`
	Count  int `json:"count"`
}

type WorkEpisode struct {
	Number   int    `json:"number"`
	Title    string `json:"title,omitempty"`
	Scraped  bool   `json:"scraped"`
	ThumbURL string `json:"thumb_url,omitempty"`
	PlayURL  string `json:"play_url,omitempty"`
}

type WorkPlayFile struct {
	Name    string `json:"name"`
	PlayURL string `json:"play_url"`
}

type WorkDetail struct {
	WorkArtwork
	Item      Item           `json:"item"`
	PlayURL   string         `json:"play_url,omitempty"`
	PlayFiles []WorkPlayFile `json:"play_files,omitempty"`
	Plot      string         `json:"plot,omitempty"`
	Rating    float64        `json:"rating,omitempty"`
	Genres    []string       `json:"genres,omitempty"`
	Tags      []string       `json:"tags,omitempty"`
	Actors    []CastMember   `json:"actors,omitempty"`
	Seasons   []WorkSeason   `json:"seasons,omitempty"`
	Season    *int           `json:"season,omitempty"`
	Episodes  []WorkEpisode  `json:"episodes,omitempty"`
}

func (s *Service) FeaturedWorks(ctx context.Context, taskID int64) ([]FeaturedWork, error) {
	rootPath, items, err := s.indexedDetailItems(ctx, taskID, "")
	if err != nil {
		return nil, err
	}
	works := make([]FeaturedWork, 0, len(items))
	if len(items) == 0 {
		return works, nil
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	for _, item := range items {
		group, err := detailWorkLocation(item)
		if err == nil {
			works = append(works, FeaturedWork{Item: item, WorkArtwork: workArtwork(root.FS(), taskID, group)})
		}
	}
	return works, nil
}

func (s *Service) GetWorkDetail(ctx context.Context, taskID int64, itemID string, season *int) (WorkDetail, error) {
	if strings.TrimSpace(itemID) == "" {
		return WorkDetail{}, domain.Errorf(domain.CodeValidation, "缺少作品 ID")
	}
	rootPath, items, err := s.indexedDetailItems(ctx, taskID, itemID)
	if err != nil {
		return WorkDetail{}, err
	}
	if len(items) == 0 {
		return WorkDetail{}, domain.Errorf(domain.CodeNotFound, "作品不存在，请刷新刮削索引")
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return WorkDetail{}, err
	}
	defer root.Close()
	return readWorkDetail(ctx, root, s.GetScope(taskID), items[0], season, s.GetSettings().TmdbImageHost)
}

func readWorkDetail(ctx context.Context, root *os.Root, scope Scope, item Item, season *int, imageHost string) (WorkDetail, error) {
	g, err := detailWorkLocation(item)
	if err != nil {
		return WorkDetail{}, err
	}
	if scope.excludes(g.absDir) {
		return WorkDetail{}, domain.Errorf(domain.CodeNotFound, "作品不在当前刮削范围内")
	}
	taskID := scope.StrmTaskID
	store := root.FS()
	out := WorkDetail{Item: item, WorkArtwork: workArtwork(store, taskID, g)}
	if err := scope.loadDetailEntries(ctx, root, &g, item.MediaType == MediaTypeTV); err != nil {
		return WorkDetail{}, err
	}
	if item.MediaType == MediaTypeMovie {
		for _, entry := range g.entries {
			if err := ctx.Err(); err != nil {
				return WorkDetail{}, err
			}
			if playURL := readStrmPlayURL(store, entry.absPath); playURL != "" {
				name := strings.TrimSuffix(filepath.Base(entry.absPath), filepath.Ext(entry.absPath))
				out.PlayFiles = append(out.PlayFiles, WorkPlayFile{Name: name, PlayURL: playURL})
			}
		}
		if len(out.PlayFiles) > 0 {
			out.PlayURL = out.PlayFiles[0].PlayURL
		}
	}
	if item.HasNFO && !item.ManualDone {
		nfo := readDetailWorkNFO(store, g, item.MediaType)
		out.Plot = strings.TrimSpace(nfo.Plot)
		out.Rating = workDetailRating(nfo)
		out.Genres = detailLabels(nfo.Genres)
		out.Tags = detailLabels(nfo.Tags)
		for _, actor := range nfo.Actors {
			name := strings.TrimSpace(actor.Name)
			if name == "" || len(out.Actors) >= 20 {
				continue
			}
			out.Actors = append(out.Actors, CastMember{
				Name: name, Role: strings.TrimSpace(actor.Role),
				ThumbURL: actorThumbURL(store, taskID, g.absDir, actor.Thumb, imageHost),
			})
		}
	}
	if item.MediaType == MediaTypeTV {
		if err := loadDetailEpisodes(ctx, store, taskID, g, season, &out); err != nil {
			return WorkDetail{}, err
		}
	}
	return out, nil
}

func detailWorkLocation(item Item) (workGroup, error) {
	dir := filepath.Clean(filepath.FromSlash(item.RelDir))
	if !filepath.IsLocal(dir) {
		return workGroup{}, domain.Errorf(domain.CodeValidation, "作品目录无效")
	}
	g := workGroup{absDir: dir}
	if item.StrmName != "" && filepath.Base(item.StrmName) == item.StrmName {
		flat := filepath.Join(dir, item.StrmName)
		if pathToItemID(flat) == item.ID {
			g.flatFile = flat
			return g, nil
		}
	}
	if dir == "." || pathToItemID(dir) != item.ID {
		return workGroup{}, domain.Errorf(domain.CodeValidation, "作品目录与索引不一致")
	}
	return g, nil
}

func workArtwork(store fs.FS, taskID int64, g workGroup) WorkArtwork {
	return WorkArtwork{
		BackdropURL: firstDetailImage(store, taskID, workFanartCandidates(g)...),
		LogoURL:     firstDetailImage(store, taskID, workClearLogoPath(g)),
	}
}

func firstDetailImage(store fs.FS, taskID int64, candidates ...string) string {
	for _, candidate := range candidates {
		if !filepath.IsLocal(candidate) || !supportedArtwork(candidate) {
			continue
		}
		if info, err := fs.Stat(store, filepath.ToSlash(candidate)); err == nil && info.Mode().IsRegular() {
			return posterURLFromRel(taskID, filepath.ToSlash(candidate))
		}
	}
	return ""
}

func supportedArtwork(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".webp":
		return true
	default:
		return false
	}
}

func (scope Scope) loadDetailEntries(ctx context.Context, root *os.Root, g *workGroup, recursive bool) error {
	store := root.FS()
	if g.flatFile != "" {
		if info, err := fs.Stat(store, filepath.ToSlash(g.flatFile)); err != nil || !info.Mode().IsRegular() {
			return domain.Errorf(domain.CodeNotFound, "作品文件不存在，请刷新刮削索引")
		}
		g.entries = []strmEntry{{absPath: g.flatFile}}
		return nil
	}
	err := fs.WalkDir(store, filepath.ToSlash(g.absDir), func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() {
			if name == filepath.ToSlash(g.absDir) {
				return nil
			}
			if !recursive || scope.excludes(name) || !scope.isStructuralWorkSubdir(root.Name(), filepath.Join(root.Name(), filepath.FromSlash(name))) {
				return fs.SkipDir
			}
		} else if strings.EqualFold(filepath.Ext(name), ".strm") && entry.Type().IsRegular() {
			g.entries = append(g.entries, strmEntry{absPath: filepath.FromSlash(name)})
		}
		return nil
	})
	if os.IsNotExist(err) {
		return domain.Errorf(domain.CodeNotFound, "作品目录不存在，请刷新刮削索引")
	}
	return err
}

const maxStrmPlayURLSize = 8 << 10

// readStrmPlayURL 读取 .strm 第一行可用的播放地址；相对路径由前端补全 origin。
func readStrmPlayURL(store fs.FS, path string) string {
	if !filepath.IsLocal(filepath.FromSlash(path)) {
		return ""
	}
	file, err := store.Open(filepath.ToSlash(path))
	if err != nil {
		return ""
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxStrmPlayURLSize {
		return ""
	}
	data, err := io.ReadAll(io.LimitReader(file, maxStrmPlayURLSize))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimPrefix(strings.TrimSpace(line), "\ufeff")
		if line == "" {
			continue
		}
		u, err := url.Parse(line)
		if err != nil || strings.Contains(line, `\`) {
			return ""
		}
		if (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" ||
			u.Scheme == "" && strings.HasPrefix(line, "/") && (!strings.HasPrefix(line, "//") || u.Hostname() != "") {
			return line
		}
		return ""
	}
	return ""
}

func readDetailNFO(store fs.FS, path string, out any) bool {
	file, err := store.Open(filepath.ToSlash(path))
	if err != nil {
		return false
	}
	defer file.Close()
	info, err := file.Stat()
	return err == nil && info.Mode().IsRegular() && info.Size() <= maxDetailNFOSize &&
		xml.NewDecoder(io.LimitReader(file, maxDetailNFOSize)).Decode(out) == nil
}

func readDetailWorkNFO(store fs.FS, g workGroup, mediaType string) workNFO {
	for _, candidate := range workNFOCandidates(g, mediaType) {
		var nfo workNFO
		if readDetailNFO(store, candidate, &nfo) && (nfo.XMLName.Local == "movie" && mediaType == MediaTypeMovie ||
			nfo.XMLName.Local == "tvshow" && mediaType == MediaTypeTV) {
			return nfo
		}
	}
	return workNFO{}
}

func workDetailRating(nfo workNFO) float64 {
	var fallback float64
	if nfo.Ratings != nil {
		for _, rating := range nfo.Ratings.Entries {
			score := ratingOutOfTen(rating.Value, rating.Max)
			if score == 0 {
				continue
			}
			if strings.EqualFold(rating.Default, "true") {
				return score
			}
			if fallback == 0 {
				fallback = score
			}
		}
	}
	if fallback > 0 {
		return fallback
	}
	return ratingOutOfTen(nfo.Rating, "")
}

func ratingOutOfTen(value, maxValue string) float64 {
	score, _ := strconv.ParseFloat(strings.TrimSpace(value), 64)
	maximum := 10.0
	if maxValue != "" {
		maximum, _ = strconv.ParseFloat(strings.TrimSpace(maxValue), 64)
	}
	if score > 0 && maximum >= score && !math.IsInf(maximum, 0) {
		return score / maximum * 10
	}
	return 0
}

func detailLabels(values []string) []string {
	var labels []string
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			labels = append(labels, value)
		}
	}
	return labels
}

func actorThumbURL(store fs.FS, taskID int64, dir, thumb, imageHost string) string {
	thumb = strings.TrimSpace(thumb)
	u, err := url.Parse(thumb)
	if err != nil || thumb == "" {
		return ""
	}
	if u.Host != "" || u.Scheme != "" {
		if !strings.Contains(imageHost, "://") {
			imageHost = "https://" + imageHost
		}
		configured, _ := url.Parse(imageHost)
		if u.User == nil && (u.Scheme == "https" || u.Scheme == "http") &&
			(strings.EqualFold(u.Host, "image.tmdb.org") || configured != nil && strings.EqualFold(u.Host, configured.Host)) {
			return u.String()
		}
		return ""
	}
	local := filepath.FromSlash(u.Path)
	if !filepath.IsLocal(local) {
		return ""
	}
	return firstDetailImage(store, taskID, filepath.Join(dir, local))
}

func loadDetailEpisodes(ctx context.Context, store fs.FS, taskID int64, g workGroup, requested *int, out *WorkDetail) error {
	_, files := indexLocalTVFiles(g, nil)
	bySeason := make(map[int][]int)
	for key := range files {
		bySeason[key[0]] = append(bySeason[key[0]], key[1])
	}
	seasonNumbers := make([]int, 0, len(bySeason))
	for season := range bySeason {
		seasonNumbers = append(seasonNumbers, season)
	}
	slices.Sort(seasonNumbers)
	for _, season := range seasonNumbers {
		out.Seasons = append(out.Seasons, WorkSeason{Number: season, Count: len(bySeason[season])})
	}
	if len(seasonNumbers) == 0 {
		return nil
	}
	season := seasonNumbers[0]
	if requested != nil && slices.Contains(seasonNumbers, *requested) {
		season = *requested
	} else if requested == nil && season == 0 && len(seasonNumbers) > 1 {
		season = seasonNumbers[1]
	}
	out.Season = &season
	episodes := bySeason[season]
	slices.Sort(episodes)
	for _, episode := range episodes {
		if err := ctx.Err(); err != nil {
			return err
		}
		path := files[[2]int{season, episode}]
		stem := strings.TrimSuffix(path, filepath.Ext(path))
		var nfo episodeNFO
		scraped := readDetailNFO(store, stem+".nfo", &nfo)
		out.Episodes = append(out.Episodes, WorkEpisode{
			Number: episode, Title: strings.TrimSpace(nfo.Title), Scraped: scraped,
			ThumbURL: firstDetailImage(store, taskID, stem+"-thumb.jpg"),
			PlayURL:  readStrmPlayURL(store, path),
		})
	}
	return nil
}
