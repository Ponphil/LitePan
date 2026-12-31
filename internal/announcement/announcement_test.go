package announcement

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"litepan/internal/httpx"
)

func TestDefaultURLUsesNewAnnouncementFile(t *testing.T) {
	if !strings.HasSuffix(DefaultURL, "/announcement-v2.json") {
		t.Fatalf("DefaultURL=%q want announcement-v2.json", DefaultURL)
	}
}

func TestParseJSON(t *testing.T) {
	raw := []byte(`{
  "notice_version": "2026-12-27-1",
  "version": "v1.2.0",
  "dialog_title": "LitePan v1.2.0",
  "lead": "本期重点",
  "highlights": [
    { "title": "公告中心重做", "body": "空模块自动隐藏" },
    { "title": "版本提示", "body": "只有存在新版本才显示" }
  ],
  "updates": [
    {
      "category": "公告与版本",
      "items": [
        { "title": "新版公告弹窗", "body": "左右分栏展示" },
        { "title": "只读取新公告", "body": "不解析旧结构" }
      ]
    },
    {
      "category": "播放与媒体库",
      "items": [{ "title": "STRM 刮削增强", "body": "海报墙轮播" }]
    }
  ],
  "notes": ["升级前请先备份", "逆向驱动请自行评估"]
}`)
	a := parse(raw)
	if a == nil {
		t.Fatal("parse returned nil")
	}
	if a.NoticeVersion != "2026-12-27-1" || a.Version != "v1.2.0" {
		t.Fatalf("versions mismatch: %+v", a)
	}
	if a.Title != "LitePan v1.2.0" || a.Lead != "本期重点" {
		t.Fatalf("title/lead mismatch: %+v", a)
	}
	if len(a.Highlights) != 2 || a.Highlights[0].Title != "公告中心重做" || a.Highlights[1].Body != "只有存在新版本才显示" {
		t.Fatalf("highlights mismatch: %+v", a.Highlights)
	}
	if len(a.Updates) != 2 || a.Updates[0].Category != "公告与版本" || len(a.Updates[0].Items) != 2 {
		t.Fatalf("updates mismatch: %+v", a.Updates)
	}
	if a.Updates[1].Items[0].Title != "STRM 刮削增强" {
		t.Fatalf("update item mismatch: %+v", a.Updates[1])
	}
	if len(a.Notes) != 2 || a.Notes[1] != "逆向驱动请自行评估" {
		t.Fatalf("notes mismatch: %+v", a.Notes)
	}
}

func TestParseJSONRequiresVersion(t *testing.T) {
	cases := []string{
		`{"dialog_title":"旧公告","issues":[{"title":"旧版条目","body":"正文"}]}`,
		`{"version":"   ","dialog_title":"缺少版本"}`,
		`{"version":null,"dialog_title":"版本为空"}`,
	}
	for _, raw := range cases {
		if a := parse([]byte(raw)); a != nil {
			t.Fatalf("missing version should be rejected: %+v", a)
		}
	}
}

func TestParseJSONNoticeVersionFallsBackToHash(t *testing.T) {
	a := parse([]byte(`{"version":"v1.2.0","dialog_title":"公告","lead":"正文"}`))
	if a == nil || a.NoticeVersion == "" {
		t.Fatalf("notice_version should fall back to content hash: %+v", a)
	}
	if a.Version != "v1.2.0" || a.Title != "公告" {
		t.Fatalf("unexpected announcement: %+v", a)
	}
}

func TestParseJSONDefaultsAndEmptyArrays(t *testing.T) {
	a := parse([]byte(`{"version":"v1.2.0"}`))
	if a == nil {
		t.Fatal("version-only notice should parse")
	}
	if a.Title != "公告" {
		t.Fatalf("title=%q want 公告", a.Title)
	}
	if a.Highlights == nil || a.Updates == nil || a.Notes == nil {
		t.Fatalf("empty sections should be non-nil slices: %+v", a)
	}
	data, err := json.Marshal(a)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{`"highlights":[]`, `"updates":[]`, `"notes":[]`} {
		if !strings.Contains(string(data), key) {
			t.Fatalf("json should contain %s: %s", key, data)
		}
	}
}

func TestParseJSONFiltersBlankEntries(t *testing.T) {
	raw := []byte(`{
  "version": "v1.2.0",
  "dialog_title": "   ",
  "highlights": [{"title":"","body":""},{"title":"有效","body":"内容"}],
  "updates": [
    {"category":"空分类","items":[{"title":"","body":""}]},
    {"category":"有效分类","items":[{"title":"","body":""},{"title":"","body":"仅正文"}]}
  ],
  "notes": [" 第一条 ", "", "   "]
}`)
	a := parse(raw)
	if a == nil {
		t.Fatal("parse returned nil")
	}
	if a.Title != "公告" {
		t.Fatalf("title should fall back to 公告, got %q", a.Title)
	}
	if len(a.Highlights) != 1 || a.Highlights[0].Title != "有效" {
		t.Fatalf("blank highlights should be filtered: %+v", a.Highlights)
	}
	if len(a.Updates) != 1 || a.Updates[0].Category != "有效分类" || len(a.Updates[0].Items) != 1 || a.Updates[0].Items[0].Body != "仅正文" {
		t.Fatalf("blank update groups/items should be filtered: %+v", a.Updates)
	}
	if len(a.Notes) != 1 || a.Notes[0] != "第一条" {
		t.Fatalf("blank notes should be filtered: %+v", a.Notes)
	}
}

func TestNormalizeVisibleHiddenValues(t *testing.T) {
	for _, v := range []string{"", "none", "false", "None", "FALSE", "  none  "} {
		if got := normalizeVisible(v); got != "" {
			t.Fatalf("normalizeVisible(%q)=%q want empty", v, got)
		}
	}
	for _, v := range []string{"本期重点", "列表", "NEW"} {
		if got := normalizeVisible(v); got == "" {
			t.Fatalf("normalizeVisible(%q) should keep value", v)
		}
	}
}

func TestParsePlainText(t *testing.T) {
	a := parse([]byte("第一行\n第二行\n第三行"))
	if a != nil {
		t.Fatalf("纯文本不应被当作公告展示: %+v", a)
	}
}

func TestParseMarkdownHeadingTitle(t *testing.T) {
	a := parse([]byte("# 维护公告\n正文一\n正文二"))
	if a != nil {
		t.Fatalf("Markdown 不应被当作公告展示: %+v", a)
	}
}

func TestParseInvalidJSONIgnored(t *testing.T) {
	a := parse([]byte("{这不是 JSON\n但确实是文本"))
	if a != nil {
		t.Fatalf("非法 JSON 不应被展示: %+v", a)
	}
}

func TestDisabledWhenURLBlank(t *testing.T) {
	s := New("   ")
	if s.Enabled() {
		t.Fatal("blank url should be disabled")
	}
	item, err := s.Fetch(context.Background())
	if err != nil || item != nil {
		t.Fatalf("disabled service should return nil,nil got item=%v err=%v", item, err)
	}
}

func TestFetchFromRemoteAndCache(t *testing.T) {
	var hits atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if got := r.UserAgent(); got != httpx.DefaultUserAgent {
			t.Errorf("公告请求 User-Agent = %q，期望 %q", got, httpx.DefaultUserAgent)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"notice_version":"2026-12-27-1",
			"version":"v1.2.0",
			"dialog_title":"标题",
			"lead":"正文",
			"highlights":[{"title":"看点","body":"内容"}],
			"updates":[{"category":"分类","items":[{"title":"条目","body":"说明"}]}],
			"notes":["注意"]
		}`))
	}))
	defer ts.Close()

	s := New(ts.URL)
	ctx := context.Background()

	first, err := s.Fetch(ctx)
	if err != nil || first == nil {
		t.Fatalf("first fetch: item=%v err=%v", first, err)
	}
	if first.NoticeVersion != "2026-12-27-1" || first.Version != "v1.2.0" {
		t.Fatalf("versions mismatch: %+v", first)
	}
	if len(first.Highlights) != 1 || len(first.Updates) != 1 || len(first.Notes) != 1 {
		t.Fatalf("new sections mismatch: %+v", first)
	}
	if hits.Load() != 1 {
		t.Fatalf("hits=%d want 1", hits.Load())
	}

	second, err := s.Fetch(ctx)
	if err != nil || second == nil {
		t.Fatalf("second fetch: item=%v err=%v", second, err)
	}
	if second.NoticeVersion != first.NoticeVersion || second.Version != first.Version {
		t.Fatalf("version mismatch: %+v vs %+v", second, first)
	}
	if hits.Load() != 1 {
		t.Fatalf("cache should avoid re-fetch, hits=%d", hits.Load())
	}
}

func TestFetchInvalidContentSilentlyIgnored(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"dialog_title":"旧结构"}`))
	}))
	defer ts.Close()

	s := New(ts.URL)
	item, err := s.Fetch(context.Background())
	if err != nil || item != nil {
		t.Fatalf("缺少 version 的公告应静默返回暂无公告: item=%v err=%v", item, err)
	}
}

func TestFetchFailureKeepsPrevious(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(`{"notice_version":"2026-12-27-1","version":"v1.2.0","dialog_title":"标题","lead":"正文"}`))
	}))
	defer ts.Close()

	s := New(ts.URL)
	ctx := context.Background()

	// 首次失败：无缓存可保留，返回 nil 且不报错
	if item, err := s.Fetch(ctx); err != nil || item != nil {
		t.Fatalf("first failed fetch should degrade to nil: item=%v err=%v", item, err)
	}

	// 冷却期结束后远端恢复 → 成功拿到内容
	s.failedAt = time.Time{}
	fail.Store(false)
	item, err := s.Fetch(ctx)
	if err != nil || item == nil {
		t.Fatalf("second fetch: item=%v err=%v", item, err)
	}

	// 远端再次失败 → 返回上次成功内容而不是错误
	s.cachedAt = time.Time{} // 强制绕过 TTL 缓存
	s.failedAt = time.Time{}
	fail.Store(true)
	item2, err := s.Fetch(ctx)
	if err != nil || item2 == nil || item2.NoticeVersion != item.NoticeVersion {
		t.Fatalf("failed fetch should keep previous, item=%v err=%v", item2, err)
	}
}

func TestFetchOversizeRejected(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(make([]byte, maxBodyBytes+1))
	}))
	defer ts.Close()

	s := New(ts.URL)
	item, err := s.Fetch(context.Background())
	if err != nil || item != nil {
		t.Fatalf("oversize should degrade to nil: item=%v err=%v", item, err)
	}
}
