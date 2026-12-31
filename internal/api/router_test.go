package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	_ "litepan/drivers/WebDAV"
	"litepan/internal/account"
	"litepan/internal/automation"
	"litepan/internal/domain"
	"litepan/internal/notification"
	"litepan/internal/store"
	"litepan/internal/strm"
)

func TestSPAHandlerCompressedAsset(t *testing.T) {
	source := []byte("console.log('litepan')")
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	if _, err := writer.Write(source); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	fsys := fstest.MapFS{
		"index.html":             {Data: []byte("<main>LitePan</main>")},
		"assets/app.js.gz":       {Data: compressed.Bytes()},
		"static/img/logo.svg.gz": {Data: compressed.Bytes()},
	}
	handler := spaHandler(fsys)

	t.Run("浏览器直接接收gzip", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodGet, "/assets/app.js", nil)
		request.Header.Set("Accept-Encoding", "br, gzip")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)

		if response.Code != http.StatusOK {
			t.Fatalf("status = %d", response.Code)
		}
		if got := response.Header().Get("Content-Encoding"); got != "gzip" {
			t.Fatalf("Content-Encoding = %q", got)
		}
		if got := response.Header().Get("Content-Type"); got != "text/javascript; charset=utf-8" {
			t.Fatalf("Content-Type = %q", got)
		}
		if got := response.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
			t.Fatalf("Cache-Control = %q", got)
		}
		reader, err := gzip.NewReader(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(decoded, source) {
			t.Fatalf("decoded = %q", decoded)
		}
	})

	t.Run("不支持gzip时兼容解压", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodGet, "/assets/app.js", nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)

		if response.Code != http.StatusOK {
			t.Fatalf("status = %d", response.Code)
		}
		if got := response.Header().Get("Content-Encoding"); got != "" {
			t.Fatalf("Content-Encoding = %q", got)
		}
		if !bytes.Equal(response.Body.Bytes(), source) {
			t.Fatalf("body = %q", response.Body.Bytes())
		}
	})

	t.Run("非assets压缩资源不设immutable强缓存", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodGet, "/static/img/logo.svg", nil)
		request.Header.Set("Accept-Encoding", "gzip")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)

		if response.Code != http.StatusOK {
			t.Fatalf("status = %d", response.Code)
		}
		if got := response.Header().Get("Cache-Control"); got != "no-cache" {
			t.Fatalf("Cache-Control = %q, want no-cache", got)
		}
	})

	t.Run("前端深链回退首页", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodGet, "/admin/settings", nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)

		if response.Code != http.StatusOK {
			t.Fatalf("status = %d", response.Code)
		}
		if got := response.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
			t.Fatalf("Content-Type = %q", got)
		}
		if got := response.Body.String(); got != "<main>LitePan</main>" {
			t.Fatalf("body = %q", got)
		}
	})
}

func TestSPAIconCache(t *testing.T) {
	for _, path := range []string{"/logos/local.png", "/favicon.ico"} {
		serve := func(content, previous string) *httptest.ResponseRecorder {
			handler := spaHandler(fstest.MapFS{path[1:]: {Data: []byte(content)}})
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set("If-None-Match", previous)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			return w
		}
		first := serve("old", "")
		tag := first.Header().Get("ETag")
		if tag == "" || first.Header().Get("Cache-Control") != "no-cache" {
			t.Fatalf("%s 缺少缓存校验头 %v", path, first.Header())
		}
		if same := serve("old", tag); same.Code != http.StatusNotModified || same.Body.Len() != 0 {
			t.Fatalf("%s 未复用缓存，状态码 %d", path, same.Code)
		}
		if next := serve("new", tag); next.Code != http.StatusOK || next.Body.String() != "new" || next.Header().Get("ETag") == tag {
			t.Fatalf("%s 同大小图标替换后未更新", path)
		}
	}
}

func TestAcceptsGzip(t *testing.T) {
	tests := map[string]bool{
		"gzip":            true,
		"br, gzip":        true,
		"gzip;q=0":        false,
		"*;q=1":           true,
		"*;q=1, gzip;q=0": false,
		"br, deflate":     false,
		"gzip;q=invalid":  false,
	}
	for header, want := range tests {
		if got := acceptsGzip(header); got != want {
			t.Errorf("acceptsGzip(%q) = %v, want %v", header, got, want)
		}
	}
}

func TestShouldSuppressAPIErrorLog(t *testing.T) {
	tests := []struct {
		name       string
		path       string
		remoteAddr string
		err        *domain.AppError
		want       bool
	}{
		{
			name:       "本机上传任务列表401静默",
			path:       "/api/files/upload/tasks",
			remoteAddr: "127.0.0.1:5211",
			err:        domain.Errorf(domain.CodeAdminAuthRequired, "需要管理员权限"),
			want:       true,
		},
		{
			name:       "本机上传任务流401静默",
			path:       "/api/files/upload/tasks/stream",
			remoteAddr: "[::1]:5211",
			err:        domain.Errorf(domain.CodeAdminAuthRequired, "需要管理员权限"),
			want:       true,
		},
		{
			name:       "远端来源不静默",
			path:       "/api/files/upload/tasks",
			remoteAddr: "10.0.0.8:5211",
			err:        domain.Errorf(domain.CodeAdminAuthRequired, "需要管理员权限"),
			want:       false,
		},
		{
			name:       "其他管理员接口不静默",
			path:       "/api/admin/accounts",
			remoteAddr: "127.0.0.1:5211",
			err:        domain.Errorf(domain.CodeAdminAuthRequired, "需要管理员权限"),
			want:       false,
		},
		{
			name:       "其他错误码不静默",
			path:       "/api/files/upload/tasks",
			remoteAddr: "127.0.0.1:5211",
			err:        domain.Errorf(domain.CodeValidation, "参数错误"),
			want:       false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", tt.path, nil)
			req.RemoteAddr = tt.remoteAddr
			if got := shouldSuppressAPIErrorLog(req, tt.err); got != tt.want {
				t.Fatalf("shouldSuppressAPIErrorLog() = %v, want %v", got, tt.want)
			}
		})
	}
}

// fromFuseMountDTO 必须透传 Enabled —— 曾经是 `|| true` 恒真。
func TestFromFuseMountDTOPreservesEnabledFlag(t *testing.T) {
	m, err := fromFuseMountDTO(fuseMountDTO{
		Name:      "test",
		AccountID: 7,
		Enabled:   false,
	})
	if err != nil {
		t.Fatal(err)
	}
	if m.Enabled {
		t.Fatal("Enabled=false 被改写为 true")
	}
	if m.Name != "test" || m.AccountID != 7 {
		t.Fatalf("字段透传异常: %+v", m)
	}

	// 真值也应保持
	m2, err := fromFuseMountDTO(fuseMountDTO{Name: "test2", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if !m2.Enabled {
		t.Fatalf("true 值被改写: %+v", m2)
	}
}

// sseRecorder 给 recorder 的写入加锁：handler 在自己的 goroutine 里持续写，
// 测试线程需要随时读取已落盘的事件内容。
type sseRecorder struct {
	*httptest.ResponseRecorder
	mu sync.Mutex
}

func (r *sseRecorder) Write(b []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ResponseRecorder.Write(b)
}

func (r *sseRecorder) Flush() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ResponseRecorder.Flush()
}

func (r *sseRecorder) body() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.Body.String()
}

func TestDashboardOverview(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, store.Options{Memory: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	repos := store.New(db)
	id, err := repos.Accounts.Create(ctx, &domain.Account{
		Name: "测试存储", DriverType: "webdav", IsActive: true, IsDefault: true, Config: `{"password":"private-value"}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repos.StrmTasks.Create(ctx, &domain.StrmTask{
		AccountID: id, Name: "电影库", LastScanStatus: "partial", Status: domain.StrmStatusRunning,
		Path: "/private-value", ErrorMessage: "private-value",
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	taskID, err := repos.StrmTasks.Create(ctx, &domain.StrmTask{
		AccountID: id, Name: "剧集库", Status: domain.StrmStatusActive,
		ScanMode: domain.StrmScanModeIncrementalUpdate, ScheduleMode: domain.StrmScheduleWindow,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := repos.StrmTasks.UpdateScan(ctx, taskID, domain.StrmScanPatch{
		Status: domain.StrmStatusActive, LastScan: now, LastScanStatus: "ok",
		GeneratedCount: 12, UpdatedCount: 3, RemovedCount: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := repos.StrmTasks.Create(ctx, &domain.StrmTask{
		AccountID: id, Name: "手动扫描", Status: domain.StrmStatusActive, ScheduleMode: domain.StrmScheduleManual,
	}); err != nil {
		t.Fatal(err)
	}
	for _, rule := range []domain.AutomationRule{
		{Name: "定时", Status: "running", TriggerType: "daily", NextRunAt: now.Add(time.Hour),
			Actions:       []byte(`[{"type":"strm","name":"电影库","params":{"url":"private-value"}},{"type":"notify","condition":"always"}]`),
			TriggerConfig: []byte(`{"key":"private-value"}`)},
		{Name: "稍后", Status: "running", TriggerType: "interval", NextRunAt: now.Add(2 * time.Hour), LastRunAt: now.Add(-time.Hour)},
		{Name: "暂停", Status: "paused", TriggerType: "daily", NextRunAt: now.Add(time.Minute)},
		{Name: "事件", Status: "running", TriggerType: "webhook", NextRunAt: now.Add(time.Minute),
			Actions:   []byte(`[{"type":"notify","name":"事件通知","params":{"url":"private-value"}}]`),
			LastRunAt: now.Add(-time.Minute), LastRunStatus: "success", LastRunMessage: "private-value"},
		{Name: "过期", Status: "running", TriggerType: "advanced", NextRunAt: now.Add(-time.Minute)},
	} {
		if _, err := repos.AutomationRules.Create(ctx, &rule); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 5 {
		if _, err := repos.Notifications.Create(ctx, &domain.Notification{Title: "通知", IsRead: i == 4}); err != nil {
			t.Fatal(err)
		}
	}
	h := &Handler{
		accountSvc:    account.NewService(account.Options{Accounts: repos.Accounts}),
		strm:          strm.NewService(strm.ServiceOptions{Repo: repos.StrmTasks}),
		automation:    automation.New(automation.Options{Rules: repos.AutomationRules}),
		notifications: notification.NewService(notification.Options{Repo: repos.Notifications}),
	}
	rec := httptest.NewRecorder()
	h.dashboardOverview(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/admin/overview", nil))
	var got dashboardOverviewDTO
	decodeOpenData(t, rec, &got)
	if strings.Contains(rec.Body.String(), "private-value") {
		t.Fatal("概况不应返回存储凭据、扫描路径、原始错误、联动参数或执行消息")
	}
	if len(got.Accounts) != 1 || got.Accounts[0].Config != `{"download_mode":"proxy"}` ||
		dashboardAccountConfig("webdav", `{"downloadMode":"redirect"}`) != `{"download_mode":"redirect"}` ||
		dashboardAccountConfig("localfs", "{}") != "{}" {
		t.Fatal("下载模式应优先使用用户配置，否则取驱动配置默认值")
	}
	if !got.Accounts[0].IsDefault {
		t.Fatal("概况应保留默认账号标记")
	}
	if len(got.StrmTasks) != 3 || got.StrmTasks[0].Name != "电影库" || got.StrmTasks[0].LastScanStatus != "partial" ||
		got.StrmTasks[0].Status != domain.StrmStatusActive || got.StrmTasks[0].IsScanning {
		t.Fatalf("STRM 任务状态不符：%+v", got.StrmTasks)
	}
	if task := got.StrmTasks[1]; task.AccountID != id || task.ScanMode != domain.StrmScanModeIncrementalUpdate ||
		task.GeneratedCount != 12 || task.UpdatedCount != 3 || task.RemovedCount != 1 ||
		task.NextRunAt <= FormatAPITime(now) || got.StrmTasks[2].NextRunAt != "" {
		t.Fatalf("STRM 扫描结果或自动计划不符：%+v", got.StrmTasks)
	}
	if got.AutomationCount != 5 || got.AutomationEnabled != 4 {
		t.Fatalf("自动联动启用数应包含事件规则及未排期的启用规则，实际为 %d/%d", got.AutomationEnabled, got.AutomationCount)
	}
	if last := got.LastAutomation; last == nil || last.Name != "事件" || last.LastRunStatus != "success" {
		t.Fatalf("最近执行不符：%+v", last)
	}
	if next := got.NextAutomation; next == nil || next.Name != "定时" || next.NextRunAt != FormatAPITime(now.Add(time.Hour)) {
		t.Fatalf("下次联动不符：%+v", next)
	}
	last, next, enabled := dashboardAutomations([]automation.RuleView{{
		Name: "事件", Status: "running", TriggerType: "webhook",
	}}, now)
	if next != nil || last == nil || last.Name != "事件" || enabled != 1 {
		t.Fatal("仅有事件规则时应保留规则信息，不展示下次定时联动")
	}
	if got.UnreadCount != 4 || len(got.Notifications) != 3 || got.Notifications[0].ID != 4 || got.Notifications[2].ID != 2 {
		t.Fatalf("应只显示最新三条未读通知并保留总数：%d，%+v", got.UnreadCount, got.Notifications)
	}
}

func TestStreamNotificationUnreadPushesCount(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Memory: true})
	if err != nil {
		t.Fatalf("打开内存库: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	svc := notification.NewService(notification.Options{Repo: store.New(db).Notifications})
	handler := &Handler{notifications: svc}

	reqCtx, cancel := context.WithCancel(ctx)
	req := httptest.NewRequest(http.MethodGet, "/api/admin/notifications/stream", nil).WithContext(reqCtx)
	rec := &sseRecorder{ResponseRecorder: httptest.NewRecorder()}

	done := make(chan struct{})
	go func() {
		defer close(done)
		handler.streamNotificationUnread(rec, req)
	}()

	waitBody := func(want string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if strings.Contains(rec.body(), want) {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("未等到 %q，当前响应：%q", want, rec.body())
	}

	// 首个事件是当前未读数，前端一连上就能拿到权威值。
	waitBody("event: unread")
	waitBody(`{"count":0}`)

	// 新通知落库后应主动推送，不需要前端轮询。
	svc.Notify(ctx, "info", "system", "标题", "内容", 0, 0)
	waitBody(`{"count":1}`)

	if got := rec.Header().Get("Content-Type"); got != "text/event-stream" {
		t.Fatalf("Content-Type = %q", got)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("请求上下文取消后 SSE handler 未退出")
	}
}
