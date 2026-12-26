package rules

import "testing"

func TestTVShowRootMetadataNameWhitelist(t *testing.T) {
	for _, name := range []string{
		"tvshow.nfo", "poster.jpg", "fanart.png", "backdrop.webp",
		"banner.jpg", "logo.png", "clearlogo.png", "season01-poster.jpg",
		"season-specials-poster.png", "SEASON12-POSTER.JPG",
	} {
		if !IsTVShowRootMetadataName(name) {
			t.Fatalf("应识别为电视剧作品根元数据：%q", name)
		}
	}
	for _, name := range []string{
		"movie.nfo", "season.nfo", "notes.nfo", "screenshot.jpg", "cover.jpg",
		"poster.txt", "episode.ass", "folder.jpg.bak",
	} {
		if IsTVShowRootMetadataName(name) {
			t.Fatalf("普通文件不应按扩展名误判为作品根元数据：%q", name)
		}
	}
}

func TestSharedMediaSidecarNameCompatibility(t *testing.T) {
	for _, name := range []string{"movie.nfo", "tvshow.nfo", "season.nfo", "poster.jpg", "season01-poster.jpg"} {
		if !IsSharedMediaSidecarName(name) {
			t.Fatalf("共享元数据白名单丢失 %q", name)
		}
	}
	if IsSharedMediaSidecarName("notes.jpg") {
		t.Fatal("共享元数据白名单不能按图片扩展名泛化")
	}
}
