package mediaorganize

import (
	"context"
	"testing"

	"litepan/internal/domain"
	"litepan/internal/settings"
)

func TestParseTMDBQueryID(t *testing.T) {
	cases := map[string]string{
		"980477":        "980477",
		"tmdb-980477":   "980477",
		"tmdb:980477":   "980477",
		"tmdbid=980477": "980477",
		"{tmdb-980477}": "980477",
		"TMDB-123":      "123",
		"tmdb-2012":     "2012",
		"哪吒之魔童闹海":       "",
		"暗战 1999":       "",
		"2012":          "",
		"2046":          "",
		"":              "",
	}
	for in, want := range cases {
		if got := parseTMDBQueryID(in); got != want {
			t.Fatalf("parseTMDBQueryID(%q)=%q want %q", in, got, want)
		}
	}
}

func TestNormalizeTMDBDetailIDAcceptsFourDigitSeriesID(t *testing.T) {
	for in, want := range map[string]string{
		"1396":     "1396",
		" 281495 ": "281495",
		"000123":   "123",
	} {
		got, err := normalizeTMDBDetailID(in)
		if err != nil || got != want {
			t.Fatalf("normalizeTMDBDetailID(%q)=%q, %v want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "0", "-1", "tmdb-123", "12345678901"} {
		if _, err := normalizeTMDBDetailID(in); err == nil {
			t.Fatalf("normalizeTMDBDetailID(%q) 应失败", in)
		}
	}
}

type organizeConfigRepo struct {
	domain.ConfigRepository
	values map[string]string
}

func (r organizeConfigRepo) All(context.Context) (map[string]string, error) { return r.values, nil }

func TestPlannerAndAPISettings(t *testing.T) {
	if got := PlannerSettings(nil); len(got) != 0 || PlannerTMDBLanguage(got) != "zh-CN" {
		t.Fatal("未配置时应使用默认语言")
	}
	svc, err := settings.New(t.Context(), organizeConfigRepo{values: map[string]string{
		settings.KeyMOTmdbAPIKey: "sample", settings.KeyMOTmdbLanguage: "en-US", settings.KeyMOAPIRequestIntervalMS: "310",
		settings.KeyMOMediaTagOrder: "[]", settings.KeyMOOverwriteExisting: "true",
	}})
	if err != nil {
		t.Fatal(err)
	}
	got := PlannerSettings(svc)
	if PlannerTMDBAPIKey(got) != "sample" || PlannerTMDBLanguage(got) != "en-US" || got["mo_media_tag_order"] != "[]" || got["mo_api_request_interval_ms"] != 310 || got["mo_overwrite_existing"] != true {
		t.Fatalf("规划器配置或类型异常: %+v", got)
	}
	dict := SettingsDict(svc)
	if dict["media_tag_order"] != "[]" || dict["overwrite_existing"] != true || dict["api_request_interval_ms"] != 310 {
		t.Fatalf("接口或执行器配置被改变: %+v", dict)
	}
}
