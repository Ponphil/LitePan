package main

import "testing"

func TestParseVideoName(t *testing.T) {
	cases := []struct {
		name  string
		title string
		year  string
		se    string
		ep    string
	}{
		{"沙丘2.2024.2160p.WEB-DL.H265.HDR.mkv", "沙丘2", "2024", "", ""},
		{"三体.S01E01.2023.1080p.WEB-DL.H265.mkv", "三体", "2023", "1", "1"},
		{"三体 第1季 第2集.mp4", "三体", "", "1", "2"},
		{"Dune.Part.Two.2024.2160p.WEB-DL.H265.HDR.mkv", "Dune Part Two", "2024", "", ""},
		{"2012.2009.1080p.mkv", "2012", "2009", "", ""},
		{"没有年份的片名.mkv", "没有年份的片名", "", "", ""},
		{"Show.S02E03.1080p.mkv", "Show", "", "2", "3"},
	}
	for _, item := range cases {
		got := parseVideoName(item.name)
		if got.Title != item.title || got.Year != item.year || got.Season != item.se || got.Episode != item.ep {
			t.Errorf("parseVideoName(%q) = %+v, want title=%q year=%q season=%q episode=%q",
				item.name, got, item.title, item.year, item.se, item.ep)
		}
	}
}

func TestBuildSearchQuery(t *testing.T) {
	if got := buildSearchQuery("沙丘2", "2024", "", ""); got != "沙丘2 2024" {
		t.Fatalf("movie query = %q", got)
	}
	if got := buildSearchQuery("三体", "2023", "1", "2"); got != "三体 S01E02 2023" {
		t.Fatalf("tv query = %q", got)
	}
	if got := buildSearchQuery("三体", "", "1", ""); got != "三体 S01" {
		t.Fatalf("season-only query = %q", got)
	}
}

func TestValidateSubtitleFilename(t *testing.T) {
	for _, name := range []string{"沙丘2.chs.srt", "movie.zh-en.ass", "字幕.vtt"} {
		if got, err := validateSubtitleFilename(name); err != nil || got != name {
			t.Fatalf("validateSubtitleFilename(%q) = %q, %v", name, got, err)
		}
	}
	for _, name := range []string{"", "../x.srt", "dir/movie.srt", "movie.txt", "movie", "a\nb.srt"} {
		if _, err := validateSubtitleFilename(name); err == nil {
			t.Fatalf("validateSubtitleFilename(%q) 应该失败", name)
		}
	}
}

func TestKeepExplicitEpisodeHints(t *testing.T) {
	movie := filenameHints{Title: "敢死队2 The Expendables 2", Year: "2012", Season: "1", Episode: "2"}
	got := keepExplicitEpisodeHints("敢死队2.The.Expendables.2.2012.1080p.BluRay.x264.mkv", movie)
	if got.Season != "" || got.Episode != "" {
		t.Fatalf("片名中的续集数字不是季集，应清掉：%+v", got)
	}
	if got.Title != movie.Title || got.Year != movie.Year {
		t.Fatalf("不应改动标题和年份：%+v", got)
	}
	for _, tt := range []struct {
		name    string
		season  string
		episode string
	}{
		{"三体.S01E01.2023.1080p.mkv", "1", "1"},
		{"三体 第1季 第2集.mp4", "1", "2"},
		{"三体 第一季 第1集.mp4", "1", "1"},
		{"Show.Season 1 Episode 2.1080p.mkv", "1", "2"},
		{"Show.1x02.1080p.mkv", "1", "2"},
		{"Show.S02.1080p.mkv", "2", ""},
		{"Show.E03.1080p.mkv", "", "3"},
		{"Show.EP04.1080p.mkv", "", "4"},
	} {
		got := keepExplicitEpisodeHints(tt.name, filenameHints{Season: tt.season, Episode: tt.episode})
		if got.Season != tt.season || got.Episode != tt.episode {
			t.Errorf("%q 的显式季集不应被清掉，得到 %+v", tt.name, got)
		}
	}
}
