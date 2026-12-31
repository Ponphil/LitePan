package dav

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"litepan/internal/cache"
	"litepan/internal/core/driverexec"
	"litepan/internal/domain"
	"litepan/internal/driver"
	"litepan/internal/file"
	"litepan/internal/settings"
	"litepan/pkg/security"
)

type propfindConfig struct {
	domain.ConfigRepository
	password string
}

func (c propfindConfig) Get(_ context.Context, key string) (string, bool, error) {
	return c.password, key == configAdminPassword, nil
}

func (propfindConfig) All(context.Context) (map[string]string, error) { return nil, nil }

type propfindDriver struct {
	driver.Driver
	calls int
	err   error
}

func (d *propfindDriver) Get(context.Context, int64) (driver.Driver, error) { return d, nil }

func (d *propfindDriver) ListFiles(_ context.Context, parent string) ([]domain.FileItem, error) {
	d.calls++
	if d.err != nil {
		return nil, d.err
	}
	if parent != "" {
		return []domain.FileItem{{ID: parent, Name: parent + ".mkv"}}, nil
	}
	items := make([]domain.FileItem, 500)
	for i := range items {
		name := fmt.Sprintf("item%03d", i+1)
		items[i] = domain.FileItem{ID: name, Name: name, IsDir: true}
	}
	for i, name := range []string{"C 陈", "C 陈 ", "C 陈%20"} {
		items[45+i] = domain.FileItem{ID: fmt.Sprintf("n%d", i), Name: name, IsDir: true}
	}
	return items, nil
}

func newPropfindRequest(t *testing.T, drv *propfindDriver) func(string, string, io.Reader) *httptest.ResponseRecorder {
	t.Helper()
	conf := propfindConfig{password: security.HashPassword("mock")}
	set, err := settings.New(t.Context(), conf)
	if err != nil {
		t.Fatal(err)
	}
	c := cache.NewService(cache.Options{})
	t.Cleanup(c.Close)
	// 只开 WebDAV 缓存，避免文件层缓存掩盖重复列目录。
	files := file.NewService(driverexec.New(drv, nil), nil, nil, nil, nil, nil)
	s := New(Deps{Accounts: putTestAccounts{}, Files: files, Configs: conf, Cache: c, Settings: set})
	return func(name, depth string, body io.Reader) *httptest.ResponseRecorder {
		req := httptest.NewRequest("PROPFIND", "/dav/盘/"+url.PathEscape(name), body)
		req.Header.Set("Depth", depth)
		req.SetBasicAuth("admin", "mock")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		return w
	}
}

func TestResolveRetriesOnlyAfterUsingCachedParent(t *testing.T) {
	ctx := t.Context()
	set, err := settings.New(ctx, propfindConfig{})
	if err != nil {
		t.Fatal(err)
	}
	c := cache.NewService(cache.Options{})
	t.Cleanup(c.Close)
	drv := &propfindDriver{}
	files := file.NewService(driverexec.New(drv, nil), nil, nil, nil, nil, nil)
	r := NewResolver(files, putTestAccounts{}, newWebDAVCache(c, set, files))
	r.rememberFile(ctx, 1, []string{"已有.mkv"}, "0", domain.FileItem{ID: "existing", Name: "已有.mkv"})
	if _, _, err := r.resolveUnderAccount(ctx, 1, []string{"缺失.nfo"}); !errors.Is(err, os.ErrNotExist) || drv.calls != 1 {
		t.Errorf("未命中缓存时应只查一次目录，读取 %d 次，错误 %v", drv.calls, err)
	}
	if item, _, err := r.resolveUnderAccount(ctx, 1, []string{"已有.mkv"}); err != nil || item.ID != "existing" {
		t.Errorf("查找缺失文件不应清空其他路径，得到 %v，错误 %v", item, err)
	}

	r.rememberFile(ctx, 1, []string{"item001"}, "0", domain.FileItem{ID: "old", Name: "item001", IsDir: true})
	item, parent, err := r.resolveUnderAccount(ctx, 1, []string{"item001", "item001.mkv"})
	if err != nil || parent != "item001" || item.Name != "item001.mkv" {
		t.Fatalf("缓存目录失效后未从根目录重新解析，得到 %v，父目录 %q，错误 %v", item, parent, err)
	}
}

func TestPropfindDepthOnePreservesNamesAndRejectsPartialCache(t *testing.T) {
	drv := &propfindDriver{}
	request := newPropfindRequest(t, drv)
	if w := request("", "0", nil); w.Code != http.StatusMultiStatus || drv.calls != 0 {
		t.Fatalf("仅查询目录属性不应读取内容：状态 %d，读取 %d 次", w.Code, drv.calls)
	}
	drv.err = domain.Errorf(domain.CodeDriverError, "上游异常")
	if w := request("", "1", nil); w.Code != http.StatusBadGateway || w.Body.String() != "上游异常" {
		t.Fatalf("列目录出错应丢弃已写出的 XML：%d %s", w.Code, w.Body)
	}
	drv.err = nil
	drv.calls = 0
	for range 2 {
		w := request("", "1", nil)
		var listing struct {
			Hrefs []string `xml:"response>href"`
		}
		if err := xml.Unmarshal(w.Body.Bytes(), &listing); err != nil || w.Code != http.StatusMultiStatus || len(listing.Hrefs) != 501 ||
			!strings.HasSuffix(listing.Hrefs[47], url.PathEscape("C 陈 ")+"/") || !strings.HasSuffix(listing.Hrefs[500], "/item500/") {
			t.Fatalf("列表不完整：状态 %d，条数 %d，错误 %v", w.Code, len(listing.Hrefs), err)
		}
	}
	if drv.calls != 1 {
		t.Fatalf("读取上游 %d 次，期望只列一次父目录", drv.calls)
	}
	for i, name := range []string{"C 陈", "C 陈 ", "C 陈%20"} {
		w := request(name, "1", nil)
		if w.Code != http.StatusMultiStatus || !strings.Contains(w.Body.String(), fmt.Sprintf("/n%d.mkv", i)) {
			t.Fatalf("目录 %q 返回错误内容：%d %s", name, w.Code, w.Body)
		}
	}
}

func TestPropfindWithRequestBodyDoesNotReuseOrStoreDefaultCache(t *testing.T) {
	drv := &propfindDriver{}
	request := newPropfindRequest(t, drv)
	const customBody = `<?xml version="1.0"?><d:propfind xmlns:d="DAV:"><d:prop><d:displayname/></d:prop></d:propfind>`
	for _, tt := range []struct {
		body  io.Reader
		calls int
	}{
		{nil, 1},
		{strings.NewReader(customBody), 2},
		{strings.NewReader(customBody), 3},
		{nil, 3},
	} {
		w := request("", "1", tt.body)
		if w.Code != http.StatusMultiStatus || drv.calls != tt.calls {
			t.Fatalf("PROPFIND 状态 %d，列目录 %d 次，期望 %d 次", w.Code, drv.calls, tt.calls)
		}
	}
}

func TestNormalizePropfindErrorResponseUsesDomainStatus(t *testing.T) {
	tests := []struct {
		name   string
		code   domain.ErrorCode
		status int
	}{
		{"认证过期", domain.CodeAuthExpired, http.StatusUnauthorized},
		{"权限不足", domain.CodePermissionDenied, http.StatusForbidden},
		{"请求限流", domain.CodeRateLimited, http.StatusTooManyRequests},
		{"网盘异常", domain.CodeDriverError, http.StatusBadGateway},
		{"内部错误", domain.CodeInternal, http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newBufferedResponseWriter()
			w.statusCode = http.StatusMethodNotAllowed
			w.body = []byte(http.StatusText(http.StatusMethodNotAllowed))

			normalizePropfindErrorResponse(w, domain.Errorf(tt.code, "明确错误"))

			if w.statusCode != tt.status {
				t.Fatalf("状态码 = %d，期望 %d", w.statusCode, tt.status)
			}
			if got := string(w.body); got != "明确错误" {
				t.Fatalf("响应正文 = %q", got)
			}
		})
	}
}

func TestNormalizePropfindErrorResponseUsesInternalServerErrorForUnknownError(t *testing.T) {
	w := newBufferedResponseWriter()
	w.statusCode = http.StatusMethodNotAllowed

	normalizePropfindErrorResponse(w, errors.New("temporary failure"))

	if w.statusCode != http.StatusInternalServerError {
		t.Fatalf("状态码 = %d，期望 %d", w.statusCode, http.StatusInternalServerError)
	}
	if got := string(w.body); got != http.StatusText(http.StatusInternalServerError) {
		t.Fatalf("响应正文 = %q", got)
	}
}

func TestNormalizePropfindErrorResponseKeepsRealNon405Status(t *testing.T) {
	w := newBufferedResponseWriter()
	w.statusCode = http.StatusBadRequest
	w.body = []byte("Bad Request")

	normalizePropfindErrorResponse(w, domain.Errorf(domain.CodeDriverError, "网盘暂时不可用"))

	if w.statusCode != http.StatusBadRequest || string(w.body) != "Bad Request" {
		t.Fatalf("非 405 响应不应被修改: status=%d body=%q", w.statusCode, w.body)
	}
}

func TestDefaultAdminCannotReadWebDAV(t *testing.T) {
	conf := propfindConfig{password: security.HashPassword("admin")}
	srv := New(Deps{Configs: conf})
	req := httptest.NewRequest("PROPFIND", "/dav/", nil)
	req.SetBasicAuth("admin", "admin")
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("默认密码应拒绝访问，实际 %d", w.Code)
	}
}
