package strm

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLocalRelPathKeepsExistingNamingWhenISOCompatibilityDisabled(t *testing.T) {
	got := LocalRelPath("影音库", []string{"电影"}, "电影.iso", false)
	want := "影音库/电影/电影.strm"
	if got != want {
		t.Fatalf("LocalRelPath() = %q, want %q", got, want)
	}
}

func TestNormalizeGroupDir(t *testing.T) {
	cases := map[string]string{
		"":          "",
		"电影":        "电影",
		"/电影":       "电影",
		"电影/":       "电影",
		"/电影/港台":    "电影/港台",
		"电影//港台":    "电影/港台",
		"电影/../港台":  "电影/港台",
		"电影\\港台":    "电影/港台",
		" 电影 / 港台 ": "电影/港台",
	}
	for in, want := range cases {
		if got := NormalizeGroupDir(in); got != want {
			t.Errorf("NormalizeGroupDir(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTaskRelDirAndLocalRelPathWithGroup(t *testing.T) {
	if got := TaskRelDir("电影/港台", "电影1"); got != "电影/港台/电影1" {
		t.Fatalf("TaskRelDir = %q", got)
	}
	if got := TaskRelDir("", "电影1"); got != "电影1" {
		t.Fatalf("TaskRelDir 空分组 = %q", got)
	}
	rel := LocalRelPath("电影/港台/电影1", []string{"Season 1"}, "1.mp4", false)
	if rel != filepath.Join("电影", "港台", "电影1", "Season 1", "1.strm") {
		t.Fatalf("LocalRelPath 多级 = %q", rel)
	}
}

func TestMetadataRelPathAndLocalTaskDirKeepGroupSegments(t *testing.T) {
	if got := metadataRelPath("电影/光鸭测试", []string{"Season 1"}, "poster.jpg"); got != filepath.Join("电影", "光鸭测试", "Season 1", "poster.jpg") {
		t.Fatalf("metadataRelPath 多级 = %q", got)
	}
	if got := localTaskDir("/tmp/root", "电影/光鸭测试", []string{"Season 1"}); got != filepath.Join("/tmp/root", "电影", "光鸭测试", "Season 1") {
		t.Fatalf("localTaskDir 多级 = %q", got)
	}
	if got := TaskOutputDir("/tmp/root", "电影/光鸭测试"); got != filepath.Join("/tmp/root", "电影", "光鸭测试") {
		t.Fatalf("TaskOutputDir 多级 = %q", got)
	}
}

func TestLocalRelPathUsesISOSuffixWhenCompatibilityEnabled(t *testing.T) {
	got := LocalRelPath("影音库", []string{"电影"}, "电影.iso", true)
	want := "影音库/电影/电影.iso.strm"
	if got != want {
		t.Fatalf("LocalRelPath() = %q, want %q", got, want)
	}
}

func TestAlignMetadataItemsForISO(t *testing.T) {
	items := []metadataItem{
		newMetadataItem("nfo", "电影.nfo", "影音库", []string{"电影"}),
		newMetadataItem("sub", "电影.zh-CN.srt", "影音库", []string{"电影"}),
		newMetadataItem("poster", "电影-poster.jpg", "影音库", []string{"电影"}),
		newMetadataItem("thumb", "电影-thumb.jpg", "影音库", []string{"电影"}),
		newMetadataItem("folder-poster", "poster.jpg", "影音库", []string{"电影"}),
		newMetadataItem("other", "电影2.nfo", "影音库", []string{"电影"}),
		newMetadataItem("direct", "电影.iso.nfo", "影音库", []string{"电影"}),
		newMetadataItem("direct-poster", "电影.iso-poster.jpg", "影音库", []string{"电影"}),
	}
	media := []mediaCandidate{{fileID: "iso", fileName: "电影.iso", relDirs: []string{"电影"}}}

	got := alignMetadataItems("影音库", media, items, true, nil)
	want := []string{
		"影音库/电影/电影.iso.nfo",
		"影音库/电影/电影.iso.zh-CN.srt",
		"影音库/电影/电影.iso-poster.jpg",
		"影音库/电影/电影.iso-thumb.jpg",
		"影音库/电影/poster.jpg",
		"影音库/电影/电影2.nfo",
		"影音库/电影/电影.iso.nfo",
		"影音库/电影/电影.iso-poster.jpg",
	}
	for i, item := range got {
		if item.relPath != want[i] {
			t.Fatalf("item %d relPath = %q, want %q", i, item.relPath, want[i])
		}
	}
	if got[0].legacyRelPath != "影音库/电影/电影.nfo" {
		t.Fatalf("legacyRelPath = %q, want original metadata path", got[0].legacyRelPath)
	}
	if got[6].legacyRelPath != "" || got[7].legacyRelPath != "" {
		t.Fatalf("direct ISO metadata should not be rewritten")
	}
}

func TestAlignMetadataItemsKeepsCompleteDottedISOStem(t *testing.T) {
	items := []metadataItem{
		newMetadataItem("nfo", "电影.2024.nfo", "影音库", []string{"电影"}),
		newMetadataItem("other", "电影.2025.nfo", "影音库", []string{"电影"}),
	}
	media := []mediaCandidate{{fileID: "iso", fileName: "电影.2024.iso", relDirs: []string{"电影"}}}

	got := alignMetadataItems("影音库", media, items, true, nil)
	if got[0].relPath != "影音库/电影/电影.2024.iso.nfo" {
		t.Fatalf("dotted ISO metadata = %q", got[0].relPath)
	}
	if got[1].relPath != "影音库/电影/电影.2025.nfo" {
		t.Fatalf("different metadata = %q", got[1].relPath)
	}
}

func TestAlignISOMetadataInSubdirectory(t *testing.T) {
	media := []mediaCandidate{{fileName: "剧集.S01E01.ISO", relDirs: []string{"Season 01"}}}
	items := []metadataItem{
		newMetadataItem("sub", "剧集.S01E01.ass", "任务", []string{"Season 01", "Subs"}),
		newMetadataItem("other", "剧集.S01E02.ass", "任务", []string{"Season 01", "Subs"}),
		newMetadataItem("deep", "剧集.S01E01.ass", "任务", []string{"Season 01", "Subs", "Subs"}),
	}
	for _, enabled := range []bool{false, true} {
		got := alignMetadataItems("任务", media, items, enabled, parseMetadataSubdirectories("Subs"))
		want := items[0].relPath
		if enabled {
			want = "任务/Season 01/Subs/剧集.S01E01.ISO.ass"
		}
		if got[0].relPath != want || got[1].relPath != items[1].relPath || got[2].relPath != items[2].relPath {
			t.Fatalf("ISO启用=%v，结果=%v", enabled, metadataPaths(got))
		}
		if enabled {
			root := t.TempDir()
			oldPath := filepath.Join(root, items[0].relPath)
			if err := os.MkdirAll(filepath.Dir(oldPath), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(oldPath, []byte("本地字幕"), 0o644); err != nil {
				t.Fatal(err)
			}
			migrated, err := migrateLegacyMetadata(root, got[0], nil)
			if err != nil || !migrated {
				t.Fatalf("本地旧名迁移失败：%v，%v", migrated, err)
			}
			if data, err := os.ReadFile(filepath.Join(root, want)); err != nil || string(data) != "本地字幕" {
				t.Fatalf("迁移后=%q，%v", data, err)
			}
		}
	}
}

func TestStrmFilePlanPreservesLegacyISOOfOtherMedia(t *testing.T) {
	root := t.TempDir()
	legacyRelPath := "影音库/电影.strm"
	legacyURL := BuildPlayURL("", 1, "other-file", "电影.mkv", "token", false, nil)
	if err := WriteStrmFile(root, legacyRelPath, legacyURL); err != nil {
		t.Fatal(err)
	}
	writer := strmFileWriter{root: root, outputDir: "影音库", isoFilename: true, migrateISO: true, owners: scanOwnership{accountID: 1, token: "token"}}
	plan, err := writer.plan(mediaCandidate{fileID: "iso-file", fileName: "电影.iso"})
	if err != nil || plan.action != strmFileCreate || plan.legacyPath != "" {
		t.Fatalf("只应新建 ISO 链接：%+v，错误=%v", plan, err)
	}
	if action, err := writer.apply(plan); err != nil || action != strmFileCreate {
		t.Fatalf("生成 ISO 链接失败：结果=%v，错误=%v", action, err)
	}
	if data, err := os.ReadFile(filepath.Join(root, legacyRelPath)); err != nil || string(data) != legacyURL+"\n" {
		t.Fatalf("其他媒体的旧链接应原样保留：%q，错误=%v", data, err)
	}
}

func TestMetadataSyncerMigratesAlignedISOFileWithoutDownload(t *testing.T) {
	root := t.TempDir()
	legacyRelPath := "影音库/电影/电影.nfo"
	legacyPath := filepath.Join(root, legacyRelPath)
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyPath, []byte("metadata"), 0o644); err != nil {
		t.Fatal(err)
	}

	item := metadataItem{relPath: "影音库/电影/电影.iso.nfo", legacyRelPath: legacyRelPath}
	migrated, err := migrateLegacyMetadata(root, item, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !migrated {
		t.Fatal("expected local metadata migration")
	}
	if _, err := os.Stat(legacyPath); !os.IsNotExist(err) {
		t.Fatalf("legacy metadata still exists: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(root, item.relPath)); err != nil || string(got) != "metadata" {
		t.Fatalf("migrated metadata = %q, err=%v", got, err)
	}
}
