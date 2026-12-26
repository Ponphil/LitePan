package rules

import "testing"

func TestMergeThreeLayerParsedFillsSeasonForFileAndEpisode(t *testing.T) {
	for _, mediaType := range []string{"movie", "episode"} {
		got := MergeThreeLayerParsed(
			ParsedMedia{Title: "文件标题", Type: mediaType},
			ParsedMedia{Season: intPtr(2)},
			ParsedMedia{},
		)
		if got.Season == nil || *got.Season != 2 {
			t.Fatalf("%s 应继承目录季号，实际 %+v", mediaType, got)
		}
	}
}

func TestPreprocessDottedFilenameStillReplacesDotsBeforeYear(t *testing.T) {
	if got, want := PreprocessDottedFilename("Movie.2020.1080p.mkv"), "Movie 2020.1080p.mkv"; got != want {
		t.Fatalf("PreprocessDottedFilename=%q，期望 %q", got, want)
	}
}

func TestBuildMediaInfoTagsDeduplicatesFrameRate(t *testing.T) {
	got := BuildMediaInfoTags(
		ParsedMedia{ScreenSize: "1080p", FrameRate: "24fps"},
		[]string{"frame_rate", "frame_rate", "screen_size"},
	)
	if got != "[24fps 1080p]" {
		t.Fatalf("媒体标签=%q，期望 [24fps 1080p]", got)
	}
}

func TestMetaFileExtensionStillMatchesCombinedSuffix(t *testing.T) {
	exts := map[string]struct{}{"zh.ass": {}}
	if got := metaFileExtension("Movie.zh.ass", exts); got != "zh.ass" {
		t.Fatalf("metaFileExtension=%q，期望 zh.ass", got)
	}
}
