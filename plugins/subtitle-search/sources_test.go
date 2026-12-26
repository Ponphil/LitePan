package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClassifySubtitleLanguage(t *testing.T) {
	cases := []struct {
		languages []string
		text      string
		wantKey   string
		wantLabel string
	}{
		{[]string{"简体"}, "简体[SRT]沙丘2", "simp", "简体中文"},
		{[]string{"繁體"}, "繁體字幕", "trad", "繁体中文"},
		{[]string{"简体", "英文"}, "中英字幕", "bilingual", "中英双语"},
		{[]string{}, "简体[SRT]沙丘2", "simp", "简体中文"},
		{[]string{}, "普通字幕", "unknown", "未知语言"},
	}
	for _, item := range cases {
		label, key := classifySubtitleLanguage(item.languages, item.text)
		if label != item.wantLabel || key != item.wantKey {
			t.Errorf("classify(%v, %q) = %q/%q, want %q/%q", item.languages, item.text, label, key, item.wantLabel, item.wantKey)
		}
	}
}

func TestNormalizeSubtitleExt(t *testing.T) {
	for input, want := range map[string]string{".SRT": "srt", "ass": "ass", " mkv ": "", "": "srt"} {
		if got := normalizeSubtitleExt(input, "https://example.com/a.srt?token=x"); got != want {
			t.Errorf("normalizeSubtitleExt(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestCandidateScoreAndWarning(t *testing.T) {
	item := candidate{Source: "thunder", HashMatch: true, DurationMS: 1000}
	if got := candidateScore(item, 1000); got != 99 {
		t.Fatalf("hash+duration score = %d", got)
	}
	item = candidate{Source: "thunder", DurationMS: 1000}
	if got := candidateScore(item, 1200); got != 92 {
		t.Fatalf("duration close score = %d", got)
	}
	item = candidate{Source: "thunder", DurationMS: 1000}
	if got := candidateScore(item, 1000); got != 92 {
		t.Fatalf("duration exact score = %d", got)
	}
	if candidateMatch(candidate{Source: "thunder", HashMatch: true}) != "CID 匹配" {
		t.Fatal("迅雷哈希匹配文案异常")
	}
	list := []candidate{{Score: 50}, {Score: 90}, {Score: 90, HashMatch: true}}
	sortCandidates(list)
	if !list[0].HashMatch {
		t.Fatalf("同分时应优先哈希命中：%+v", list[0])
	}
}

func TestSearchThunderParsesCIDAndLanguages(t *testing.T) {
	old := thunderSearchAPI
	defer func() { thunderSearchAPI = old }()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Query().Get("name") != "三体 S01E01" {
			http.Error(writer, "bad query", http.StatusBadRequest)
			return
		}
		_, _ = writer.Write([]byte(`{"code":0,"data":[
			{"url":"https://example.test/a.srt","ext":"srt","name":"三体.S01E01.srt","simple_name":"简体[SRT]三体","duration":30000,"languages":["简体"],"cid":"ABCD"},
			{"url":"https://example.test/b.ass","ext":"ass","name":"三体.S01E01.ass","simple_name":"双语[ASS]三体","duration":30000,"languages":["简体","英文"],"cid":"OTHER"},
			{"url":"https://example.test/a.srt","ext":"srt","name":"重复项"}]}`))
	}))
	defer server.Close()
	thunderSearchAPI = server.URL
	env := pluginEnv{httpClient: server.Client()}
	items, err := searchThunder(context.Background(), env, "三体 S01E01", "abcd")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("结果应去重为 2 条，实际 %d", len(items))
	}
	if !items[0].HashMatch || items[0].LangKey != "simp" || items[0].Language != "简体中文" {
		t.Fatalf("迅雷首条解析异常：%+v", items[0])
	}
	if items[1].LangKey != "bilingual" || items[1].Language != "中英双语" {
		t.Fatalf("迅雷双语解析异常：%+v", items[1])
	}
}
