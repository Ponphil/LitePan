package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
)

func TestSearchAssrtParsesCandidates(t *testing.T) {
	old := assrtAPIBase
	defer func() { assrtAPIBase = old }()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/v1/sub/search" {
			http.NotFound(writer, request)
			return
		}
		if request.Header.Get("Authorization") != "Bearer test-token" {
			http.Error(writer, "bad auth", http.StatusUnauthorized)
			return
		}
		if request.URL.Query().Get("q") != "三体 S01E01 2023" || request.URL.Query().Get("cnt") != "15" {
			http.Error(writer, "bad query", http.StatusBadRequest)
			return
		}
		_, _ = writer.Write([]byte(`{"status":0,"sub":{"result":"succeed","subs":[
			{"id":700001,"native_name":"三体 / Three Body","videoname":"Three.Body.S01E01.2023.1080p","subtype":"Subrip(srt)","lang":{"desc":"简体","langlist":{"langchs":true}}},
			{"id":700002,"native_name":"三体 第一季","subtype":"Advanced Sub Station Alpha","lang":{"desc":"双语","langlist":{"langdou":true}}},
			{"id":700003,"native_name":"三体 VobSub","subtype":"VobSub"}
		]}}`))
	}))
	defer server.Close()
	assrtAPIBase = server.URL + "/v1"
	env := pluginEnv{httpClient: server.Client()}
	items, err := searchAssrt(context.Background(), env, "三体 S01E01 2023", "test-token")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("ASSRT 可读格式应返回 2 条，实际 %d", len(items))
	}
	first := items[0]
	if first.Source != "assrt" || first.SourceName != "ASSRT" || first.Format != "SRT" || first.LangKey != "simp" || first.Language != "简体中文" {
		t.Fatalf("ASSRT 首条解析异常：%+v", first)
	}
	if first.Match != "名称搜索" {
		t.Fatalf("ASSRT 匹配方式异常：%+v", first)
	}
	linkID, linkFormat, linkHint, err := parseAssrtCandidateLink(first.URL)
	if err != nil || linkID != 700001 || linkFormat != "SRT" || linkHint != "三体 / Three Body" {
		t.Fatalf("ASSRT 候选链接异常：%q (%v)", first.URL, err)
	}
	if items[1].Format != "ASS" || items[1].LangKey != "bilingual" {
		t.Fatalf("ASSRT 双语 ASS 解析异常：%+v", items[1])
	}
}

func TestSearchAssrtEmptyAndInvalidToken(t *testing.T) {
	old := assrtAPIBase
	defer func() { assrtAPIBase = old }()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Query().Get("q") {
		case "empty":
			_, _ = writer.Write([]byte(`{"status":0,"sub":{"subs":{},"result":"succeed"}}`))
		default:
			writer.WriteHeader(http.StatusBadRequest)
			_, _ = writer.Write([]byte(`{"status":20001,"errmsg":"invalid token"}`))
		}
	}))
	defer server.Close()
	assrtAPIBase = server.URL + "/v1"
	env := pluginEnv{httpClient: server.Client()}
	items, err := searchAssrt(context.Background(), env, "empty", "token")
	if err != nil || len(items) != 0 {
		t.Fatalf("ASSRT 空结果 = %v, %v", items, err)
	}
	_, err = searchAssrt(context.Background(), env, "三体 2023", "bad-token")
	if err == nil || !strings.Contains(err.Error(), "Token 无效") {
		t.Fatalf("ASSRT 无效 Token 应返回明确错误，实际 %v", err)
	}
}

func TestDownloadAssrtUsesMatchingFilelistItem(t *testing.T) {
	old := assrtAPIBase
	defer func() { assrtAPIBase = old }()
	var requests []string
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/v1/sub/detail":
			if request.URL.Query().Get("id") != "700001" || request.Header.Get("Authorization") != "Bearer token" {
				http.Error(writer, "bad detail request", http.StatusBadRequest)
				return
			}
			_, _ = fmt.Fprintf(writer, `{"status":0,"sub":{"subs":[{"id":700001,"filename":"pack.rar","url":"%s/files/pack.rar","filelist":[
				{"f":"三体.ass","url":"%s/files/skip.ass"},
				{"f":"三体.chs.srt","url":"%s/files/chosen.srt"}
			]}]}}`, server.URL, server.URL, server.URL)
		case "/files/skip.ass":
			requests = append(requests, "skip.ass")
			http.Error(writer, "unexpected file", http.StatusBadRequest)
		case "/files/chosen.srt":
			requests = append(requests, "chosen.srt")
			_, _ = writer.Write([]byte("1\n00:00:01,000 --> 00:00:02,000\n中文字幕\n"))
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()
	assrtAPIBase = server.URL + "/v1"
	env := pluginEnv{httpClient: server.Client()}
	data, err := downloadAssrt(context.Background(), env, "assrt://700001/SRT", "token")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "中文字幕") {
		t.Fatalf("ASSRT 下载内容异常：%q", data)
	}
	if len(requests) != 1 || requests[0] != "chosen.srt" {
		t.Fatalf("应优先下载候选格式为 SRT 的 filelist 文件，实际请求：%v", requests)
	}
}

func TestSourceListAcceptsAssrt(t *testing.T) {
	sources, err := sourceList([]any{"thunder", "assrt", "assrt"})
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) != 2 || sources[1] != "assrt" {
		t.Fatalf("sourceList 未接受/去重 ASSRT：%v", sources)
	}
	if sourceLabel("assrt") != "ASSRT" {
		t.Fatalf("ASSRT 来源标签异常：%q", sourceLabel("assrt"))
	}
}

func TestSourceListRejectsWithdrawnShooter(t *testing.T) {
	if _, err := sourceList([]any{"shooter"}); err == nil {
		t.Fatal("已撤下的射手来源不应再被接受")
	}
}

func TestAssrtPickFileMatchesTitleHint(t *testing.T) {
	sub := assrtDetailSub{FileList: []assrtFileItem{
		{Name: "碟中谍 2.Mission- Impossible II (2000).ass", URL: "https://example.test/2.ass"},
		{Name: "碟中谍8：最终清算.Mission- Impossible - The Final Reckoning (2025) 2160p.ass", URL: "https://example.test/8.ass"},
		{Name: "碟中谍 6：全面瓦解.Mission- Impossible - Fallout (2018).srt", URL: "https://example.test/6.srt"},
	}}
	chosen, ok := assrtPickFile(sub, "SRT", "碟中谍8：最终清算 Mission: Impossible - The Final Reckoning (2025)")
	if !ok || chosen.URL != "https://example.test/8.ass" {
		t.Fatalf("应匹配第 8 部标题，实际 %+v / %v", chosen, ok)
	}
}

func TestAssrtArchiveFallbackAfterPerFileFailure(t *testing.T) {
	old := assrtAPIBase
	defer func() { assrtAPIBase = old }()
	archive := newZipArchive(t, map[string]string{
		"碟中谍 2.Mission- Impossible II (2000).ass":                        "wrong film",
		"碟中谍8：最终清算.Mission- Impossible - The Final Reckoning (2025).srt": "1\n00:00:01,000 --> 00:00:02,000\n正确的字幕\n",
	})
	var server *httptest.Server
	hits := 0
	server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/v1/sub/detail":
			_, _ = fmt.Fprintf(writer, `{"status":0,"sub":{"subs":[{"id":700001,"filename":"pack.zip","url":"%s/files/pack.zip","filelist":[
				{"f":"碟中谍 2.Mission- Impossible II (2000).ass","url":"%s/files/per-file.srt"},
				{"f":"碟中谍8：最终清算.Mission- Impossible - The Final Reckoning (2025).srt","url":"%s/files/per-file.srt"}
			]}]}}`, server.URL, server.URL, server.URL)
		case "/files/per-file.srt":
			hits++
			http.Error(writer, "per-file download unavailable", 493)
		case "/files/pack.zip":
			_, _ = writer.Write(archive)
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()
	assrtAPIBase = server.URL + "/v1"
	env := pluginEnv{httpClient: server.Client()}
	link := assrtCandidateLink(700001, "SRT", "碟中谍8：最终清算 Mission: Impossible - The Final Reckoning (2025)")
	data, err := downloadAssrt(context.Background(), env, link, "token")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "正确的字幕") || hits != 1 {
		t.Fatalf("应从 zip 内选出第 8 部字幕：hits=%d data=%q", hits, data)
	}
}

func newZipArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for name, content := range files {
		file, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestBuildAssrtSearchQuery(t *testing.T) {
	if got := buildAssrtSearchQuery("碟中谍8：最终清算 Mission Impossible - The Final Reckoning", "2025", "", ""); got != "碟中谍8 2025" {
		t.Fatalf("ASSRT 长电影标题应缩到中文冒号前并保留年份，实际 %q", got)
	}
	if got := buildAssrtSearchQuery("三体", "2023", "1", "1"); got != "三体 S01E01 2023" {
		t.Fatalf("ASSRT 剧集查询不得被缩短错，实际 %q", got)
	}
	if got := buildAssrtSearchQuery("Mission: Impossible", "1996", "", ""); got != "Mission: Impossible 1996" {
		t.Fatalf("英文冒号标题不应被截断，实际 %q", got)
	}
}

func TestSearchAssrtNewSchema(t *testing.T) {
	old := assrtAPIBase
	defer func() { assrtAPIBase = old }()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = writer.Write([]byte(`{"status":0,"sub":{"subs":[
			{"fileid":"664275","m_title":"敢死队 1 - 4 The Expendables 1 - 4","sub_name":"pack.rar","subtype":"2","m_subtype":"Subrip(srt)","m_lang":"英&nbsp;简&nbsp;双语","m_langn":["langeng","langchs","langdou"],"m_is_pack":1},
			{"fileid":"646626","m_title":"敢死队2 The.Expendables.2.2012.1080p","sub_name":"sub.srt","subtype":"2","m_subtype":"Subrip(srt)","m_lang":"英&nbsp;简&nbsp;双语","m_langn":["langeng","langchs","langdou"]}
		]}}`))
	}))
	defer server.Close()
	assrtAPIBase = server.URL + "/v1"
	env := pluginEnv{httpClient: server.Client()}
	items, err := searchAssrt(context.Background(), env, "敢死队2 2012", "token")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("新版 ASSRT 字段应解析出 1 条（合集过滤），实际 %d", len(items))
	}
	id, format, hint, err := parseAssrtCandidateLink(items[0].URL)
	if err != nil || id != 646626 || format != "SRT" || hint != "敢死队2 The.Expendables.2.2012.1080p" {
		t.Fatalf("新版 ASSRT 候选链接异常：%+v %q (%v)", items[0], items[0].URL, err)
	}
	if items[0].LangKey != "bilingual" || items[0].Language != "中英双语" {
		t.Fatalf("新版 ASSRT 语言解析异常：%+v", items[0])
	}
}

func TestBuildAssrtSearchQueryBilingual(t *testing.T) {
	if got := buildAssrtSearchQuery("敢死队2 The Expendables 2", "2012", "", ""); got != "敢死队2 2012" {
		t.Fatalf("中英混排应缩到中文主标题，实际 %q", got)
	}
	if got := buildAssrtSearchQuery("The Matrix 黑客帝国", "1999", "", ""); got != "黑客帝国 1999" {
		t.Fatalf("英文在前的双语标题应取中文段，实际 %q", got)
	}
}

func TestAssrtLanguageNamesFlexible(t *testing.T) {
	for _, tt := range []struct {
		raw  string
		want string
	}{
		{`["langchs","langeng"]`, "langchs,langeng"},
		{`{}`, ""},
		{`{"langchs":"1","langeng":true,"langcht":false}`, "langchs,langeng"},
		{`"langchs,langeng"`, "langchs,langeng"},
		{`null`, ""},
	} {
		var item assrtSearchSub
		if err := json.Unmarshal([]byte(`{"m_langn":`+tt.raw+`}`), &item); err != nil {
			t.Fatalf("m_langn %s 不应导致整个结果解码失败：%v", tt.raw, err)
		}
		got := assrtLanguageNames(item.MLangN)
		sort.Strings(got)
		want := []string{}
		if tt.want != "" {
			want = strings.Split(tt.want, ",")
		}
		sort.Strings(want)
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("m_langn %s => %v，期望 %v", tt.raw, got, want)
		}
	}
}
