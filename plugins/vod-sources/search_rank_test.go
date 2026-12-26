package main

import "testing"

func TestRelevanceAndSeason(t *testing.T) {
	if got := normalizeTitle("  庆余年！ 第二季"); got != "庆余年第二季" {
		t.Fatalf("normalizeTitle = %q", got)
	}
	cases := []struct {
		title string
		query string
		want  bool
	}{
		{"庆余年", "庆余年", true},
		{"庆余年 第二季", "庆余年", true},
		{"庆余年 第二季", "庆余年2", true},
		{"庆余年 第三季", "庆余年2", false},
		{"庆余年 第十一季", "庆余年11", true},
		{"庆余年 第十二季", "庆余年 第12季", true},
		{"庆余年 第二十一季", "庆余年21", true},
		{"庆余年 第两季", "庆余年2", true},
		{"太子跑路，我只好替他君临天下", "庆余年", false},
		{"庆余年之风起沧州", "庆余年", true},
	}
	for _, tc := range cases {
		if got := isRelevantPrepared(tc.title, prepareQuery(tc.query)); got != tc.want {
			t.Errorf("isRelevant(%q,%q)=%v want %v", tc.title, tc.query, got, tc.want)
		}
	}
}

func TestParseSeasonSuffix(t *testing.T) {
	cases := []struct {
		title            string
		allowAnnotations bool
		bareNeedsSpace   bool
		wantSeason       int
		wantBase         string
		wantExplicit     bool
	}{
		{"庆余年 第十一季", false, true, 11, "庆余年", true},
		{"庆余年 第十二季", true, true, 12, "庆余年", true},
		{"庆余年 第二十一季", false, true, 21, "庆余年", true},
		{"庆余年 第两季", false, true, 2, "庆余年", true},
		{"庆余年 第十季", false, true, 10, "庆余年", true},
		{"庆余年 第二季 粤语", true, true, 2, "庆余年", true},
		{"庆余年 第二季 粤语", false, true, 0, "", false},
		{"电影 2", true, true, 2, "电影", false},
		{"电影2", true, true, 0, "", false},
		{"电影 2024", false, false, 0, "", false},
		{"2012", false, false, 0, "", false},
		{"S01E01", false, false, 0, "", false},
		{"庆余年 第100季", true, true, 0, "", false},
		{"庆余年 第0季", true, true, 0, "", false},
		{"第4季", true, true, 0, "", false},
	}
	for _, tc := range cases {
		got := parseSeasonSuffix(tc.title, tc.allowAnnotations, tc.bareNeedsSpace)
		if tc.wantSeason == 0 {
			if got != nil {
				t.Errorf("parseSeasonSuffix(%q, %v, %v) = %+v, want nil", tc.title, tc.allowAnnotations, tc.bareNeedsSpace, got)
			}
			continue
		}
		if got == nil {
			t.Errorf("parseSeasonSuffix(%q, %v, %v) = nil, want season %d", tc.title, tc.allowAnnotations, tc.bareNeedsSpace, tc.wantSeason)
			continue
		}
		if got.season != tc.wantSeason || got.base != tc.wantBase || got.explicit != tc.wantExplicit {
			t.Errorf("parseSeasonSuffix(%q, %v, %v) = %+v, want season=%d base=%q explicit=%v", tc.title, tc.allowAnnotations, tc.bareNeedsSpace, got, tc.wantSeason, tc.wantBase, tc.wantExplicit)
		}
	}
}

func TestDedupeSearchHitsKeepsFirst(t *testing.T) {
	hits := []cmsSearchHit{
		{SourceID: "a", VodID: "1", Title: "第一条"},
		{SourceID: "a", VodID: "1", Title: "重复"},
		{SourceID: "a", VodID: "2", Title: "第二条"},
	}
	got := dedupeSearchHits(hits)
	if len(got) != 2 || got[0].Title != "第一条" || got[1].Title != "第二条" {
		t.Fatalf("dedupeSearchHits = %+v", got)
	}
}

func TestIncludesKeywordDigitBoundary(t *testing.T) {
	cases := []struct {
		title   string
		keyword string
		want    bool
	}{
		{"流浪地球20", "流浪地球2", false},
		{"流浪地球2", "流浪地球2", true},
		{"第20季", "2", false},
		{"第2季", "2", true},
		{"第2季", "第2", true},
		{"异形1", "异形", true},
		{"abc1a", "1a", true},
	}
	for _, tc := range cases {
		if got := includesKeyword(tc.title, tc.keyword); got != tc.want {
			t.Errorf("includesKeyword(%q, %q) = %v, want %v", tc.title, tc.keyword, got, tc.want)
		}
	}
}

func TestFilterAndSortSearchHits(t *testing.T) {
	hits := []cmsSearchHit{
		{SourceID: "s1", SourceName: "乙源", VodID: "2", Title: "庆余年 第二季"},
		{SourceID: "s2", SourceName: "甲源", VodID: "3", Title: "太子跑路，我只好替他君临天下"},
		{SourceID: "s3", SourceName: "丙源", VodID: "4", Title: "庆余年"},
		{SourceID: "s4", SourceName: "丁源", VodID: "5", Title: "庆余年"},
	}
	got := filterRelevantHits(hits, "庆余年")
	if len(got) != 3 {
		t.Fatalf("filtered = %d: %+v", len(got), got)
	}
	sortSearchHits(got, "庆余年")
	if got[0].Title != "庆余年" || got[1].Title != "庆余年" || got[2].Title != "庆余年 第二季" {
		t.Fatalf("sort order = %+v", got)
	}
	if got[0].SourceName != "丁源" && got[1].SourceName != "丁源" {
		t.Fatalf("exact hits should sort by source name: %+v", got)
	}
}
