package strmscrape

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type workNFO struct {
	XMLName xml.Name
	Title   string      `xml:"title"`
	Year    string      `xml:"year,omitempty"`
	TMDBID  string      `xml:"tmdbid,omitempty"`
	Plot    string      `xml:"plot,omitempty"`
	Rating  string      `xml:"rating,omitempty"`
	Ratings *nfoRatings `xml:"ratings,omitempty"`
	Genres  []string    `xml:"genre,omitempty"`
	Tags    []string    `xml:"tag,omitempty"`
	Actors  []nfoActor  `xml:"actor,omitempty"`
}

type nfoRatings struct {
	XMLName xml.Name    `xml:"ratings"`
	Entries []nfoRating `xml:"rating"`
}

type nfoRating struct {
	Name    string `xml:"name,attr"`
	Max     string `xml:"max,attr,omitempty"`
	Default string `xml:"default,attr,omitempty"`
	Value   string `xml:"value"`
}

type nfoActor struct {
	XMLName xml.Name `xml:"actor"`
	Name    string   `xml:"name"`
	Role    string   `xml:"role,omitempty"`
	Order   int      `xml:"order"`
	Thumb   string   `xml:"thumb,omitempty"`
}

type seasonNFO struct {
	XMLName      xml.Name `xml:"season"`
	Title        string   `xml:"title,omitempty"`
	SeasonNumber string   `xml:"seasonnumber"`
	Plot         string   `xml:"plot,omitempty"`
	Premiered    string   `xml:"premiered,omitempty"`
}

type episodeNFO struct {
	XMLName   xml.Name `xml:"episodedetails"`
	Title     string   `xml:"title"`
	Season    string   `xml:"season"`
	Episode   string   `xml:"episode"`
	Plot      string   `xml:"plot,omitempty"`
	Aired     string   `xml:"aired,omitempty"`
	TMDBID    string   `xml:"tmdbid,omitempty"`
	ShowTitle string   `xml:"showtitle,omitempty"`
}

var nfoRootCloseRe = regexp.MustCompile(`(?i)</(?:movie|tvshow)\s*>`)

// 仅保留作品级 NFO，压制组的 MediaInfo 文本仍按缺失处理。
func readStandardNFO(path string, overwrite bool) []byte {
	if overwrite {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	lower := bytes.ToLower(data)
	if bytes.Contains(lower, []byte("<movie")) || bytes.Contains(lower, []byte("<tvshow")) {
		return data
	}
	return nil
}

// workMetaPaths 返回电影或剧集的兼容元数据路径。
func workMetaPaths(g workGroup, mediaType string) (nfoPath, posterPath string) {
	if mediaType == MediaTypeTV && g.flatFile == "" {
		return filepath.Join(g.absDir, "tvshow.nfo"), filepath.Join(g.absDir, "poster.jpg")
	}
	stemPath := primaryStrmStem(g)
	if stemPath == "" {
		return filepath.Join(g.absDir, "movie.nfo"), filepath.Join(g.absDir, "poster.jpg")
	}
	nfoPath = stemPath + ".nfo"
	if g.flatFile != "" {
		return nfoPath, stemPath + "-poster.jpg"
	}
	return nfoPath, filepath.Join(g.absDir, "poster.jpg")
}

func primaryStrmStem(g workGroup) string {
	if g.flatFile != "" {
		return strings.TrimSuffix(g.flatFile, filepath.Ext(g.flatFile))
	}
	if len(g.entries) == 0 {
		return ""
	}
	return strings.TrimSuffix(g.entries[0].absPath, filepath.Ext(g.entries[0].absPath))
}

func workHasNFO(g workGroup, mediaType string) bool {
	for _, p := range workNFOCandidates(g, mediaType) {
		if readStandardNFO(p, false) != nil {
			return true
		}
	}
	return false
}

func workHasActors(g workGroup, mediaType string) bool {
	for _, path := range workNFOCandidates(g, mediaType) {
		if nfoHasActors(readStandardNFO(path, false)) {
			return true
		}
	}
	return false
}

func workHasPoster(g workGroup, mediaType string) bool {
	for _, p := range workPosterCandidates(g, mediaType) {
		if fileExists(p) {
			return true
		}
	}
	return false
}

func workNFOCandidates(g workGroup, mediaType string) []string {
	if mediaType == MediaTypeTV && g.flatFile == "" {
		return []string{filepath.Join(g.absDir, "tvshow.nfo")}
	}
	out := make([]string, 0, len(g.entries)+2)
	if g.flatFile != "" {
		stem := strings.TrimSuffix(g.flatFile, filepath.Ext(g.flatFile))
		return []string{stem + ".nfo"}
	}
	for _, e := range g.entries {
		stem := strings.TrimSuffix(e.absPath, filepath.Ext(e.absPath))
		out = append(out, stem+".nfo")
	}
	// 兼容上一版误写的 movie.nfo
	out = append(out, filepath.Join(g.absDir, "movie.nfo"))
	return out
}

func workPosterCandidates(g workGroup, mediaType string) []string {
	_ = mediaType
	if g.flatFile != "" {
		stem := strings.TrimSuffix(g.flatFile, filepath.Ext(g.flatFile))
		return []string{stem + "-poster.jpg", stem + ".jpg"}
	}
	out := []string{
		filepath.Join(g.absDir, "poster.jpg"),
		filepath.Join(g.absDir, "folder.jpg"),
		filepath.Join(g.absDir, "cover.jpg"),
	}
	for _, e := range g.entries {
		stem := strings.TrimSuffix(e.absPath, filepath.Ext(e.absPath))
		out = append(out, stem+"-poster.jpg", stem+".jpg")
	}
	return out
}

func workPosterFile(g workGroup, mediaType string) string {
	for _, p := range workPosterCandidates(g, mediaType) {
		if fileExists(p) {
			return p
		}
	}
	_, poster := workMetaPaths(g, mediaType)
	return poster
}

func workFanartPath(g workGroup) string {
	if g.flatFile != "" {
		return primaryStrmStem(g) + "-fanart.jpg"
	}
	return filepath.Join(g.absDir, "fanart.jpg")
}

func workFanartCandidates(g workGroup) []string {
	if g.flatFile != "" {
		stem := primaryStrmStem(g)
		return []string{stem + "-fanart.jpg", stem + "-fanart.png"}
	}
	names := []string{"fanart.jpg", "fanart.png", "backdrop.jpg", "backdrop.png", "background.jpg", "background.png"}
	for i, name := range names {
		names[i] = filepath.Join(g.absDir, name)
	}
	return names
}

func workHasFanart(g workGroup) bool {
	for _, candidate := range workFanartCandidates(g) {
		if fileExists(candidate) {
			return true
		}
	}
	return false
}

func workClearLogoPath(g workGroup) string {
	if g.flatFile != "" {
		return primaryStrmStem(g) + "-clearlogo.png"
	}
	return filepath.Join(g.absDir, "clearlogo.png")
}

func workHasClearLogo(g workGroup) bool {
	if g.flatFile != "" {
		return fileExists(primaryStrmStem(g) + "-clearlogo.png")
	}
	return fileExists(filepath.Join(g.absDir, "clearlogo.png"))
}

func seasonPosterPath(showDir string, season int) string {
	if season <= 0 {
		return filepath.Join(showDir, "season-specials-poster.jpg")
	}
	return filepath.Join(showDir, fmt.Sprintf("season%02d-poster.jpg", season))
}

func seasonNumbersFromDirs(dirs []seasonDir) []int {
	seen := map[int]struct{}{}
	var out []int
	for _, dir := range dirs {
		if _, ok := seen[dir.number]; ok {
			continue
		}
		seen[dir.number] = struct{}{}
		out = append(out, dir.number)
	}
	return out
}

func (w scrapeWrites) writeWorkNFO(path, mediaType string, info tmdbInfo, actors []nfoActor) error {
	root := "movie"
	if mediaType == MediaTypeTV {
		root = "tvshow"
	}
	nfo := workNFO{
		XMLName: xml.Name{Local: root},
		Title:   strings.TrimSpace(info.Title),
		TMDBID:  strings.TrimSpace(info.TMDBID),
		Plot:    strings.TrimSpace(info.Plot),
		Genres:  info.Genres,
		Actors:  actors,
	}
	if info.Year != nil && *info.Year > 0 {
		nfo.Year = strconv.Itoa(*info.Year)
	}
	nfo.Ratings = tmdbRatings(info.Rating)
	return w.writeXML(path, nfo)
}

func tmdbRatings(score float64) *nfoRatings {
	if score <= 0 || score > 10 {
		return nil
	}
	return &nfoRatings{Entries: []nfoRating{{Name: "tmdb", Max: "10", Default: "true", Value: strconv.FormatFloat(score, 'f', -1, 64)}}}
}

func nfoHasActors(data []byte) bool {
	return bytes.Contains(bytes.ToLower(data), []byte("<actor>"))
}

// 只插入缺失字段，保留原 XML 的格式和自定义节点。
func (w scrapeWrites) patchWorkNFO(path string, data []byte, actors []nfoActor, ratings *nfoRatings) error {
	matches := nfoRootCloseRe.FindAllIndex(data, -1)
	if len(matches) == 0 {
		return fmt.Errorf("NFO 缺少 movie/tvshow 根节点")
	}
	var fragment bytes.Buffer
	enc := xml.NewEncoder(&fragment)
	enc.Indent("  ", "  ")
	if err := enc.Encode(actors); err != nil {
		return err
	}
	if err := enc.Encode(ratings); err != nil {
		return err
	}
	fragment.WriteByte('\n')
	idx := matches[len(matches)-1][0]
	return w.write(path, slices.Concat(data[:idx], fragment.Bytes(), data[idx:]))
}

func (w scrapeWrites) writeSeasonNFO(path string, season int, title, plot, premiered string) error {
	nfo := seasonNFO{
		Title:        strings.TrimSpace(title),
		SeasonNumber: fmt.Sprintf("%d", season),
		Plot:         strings.TrimSpace(plot),
		Premiered:    strings.TrimSpace(premiered),
	}
	return w.writeXML(path, nfo)
}

func (w scrapeWrites) writeEpisodeNFO(path, title, showTitle, plot, aired, tmdbID string, season, episode int) error {
	nfo := episodeNFO{
		Title:     strings.TrimSpace(title),
		Season:    fmt.Sprintf("%d", season),
		Episode:   fmt.Sprintf("%d", episode),
		Plot:      strings.TrimSpace(plot),
		Aired:     strings.TrimSpace(aired),
		TMDBID:    strings.TrimSpace(tmdbID),
		ShowTitle: strings.TrimSpace(showTitle),
	}
	return w.writeXML(path, nfo)
}

func (w scrapeWrites) writeXML(path string, v any) error {
	data, err := xml.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	body := append([]byte(xml.Header), data...)
	body = append(body, '\n')
	return w.write(path, body)
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}
