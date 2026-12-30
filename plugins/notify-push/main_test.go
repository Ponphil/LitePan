package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func setupPluginDataDir(t *testing.T) string {
	t.Helper()
	data := filepath.Join(t.TempDir(), "notify-push", "data")
	if err := os.MkdirAll(data, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LITEPAN_PLUGIN_DATA_DIR", data)
	return data
}

func TestSendAllFiveProviders(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]map[string]any{}
	var seenWebhookAuth string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		seen[r.URL.Path] = body
		if r.URL.Path == "/webhook" {
			seenWebhookAuth = r.Header.Get("Authorization")
		}
		mu.Unlock()
		switch {
		case r.URL.Path == "/bark/key1":
			_, _ = w.Write([]byte(`{"code":200,"message":"success"}`))
		case strings.HasPrefix(r.URL.Path, "/bot"):
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.URL.Path == "/wecom":
			_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
		case r.URL.Path == "/feishu":
			_, _ = w.Write([]byte(`{"code":0,"msg":"success"}`))
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()

	msg := NotifyMessage{Event: "notification", Level: "error", Category: "auth", Title: "账号失效", Message: "115 已过期"}
	channels := []Channel{
		{Type: "bark", Name: "Bark", Config: map[string]string{"url": srv.URL + "/bark/key1"}},
		{Type: "telegram", Name: "TG", Config: map[string]string{"bot_token": "tok", "chat_id": "12345", "api_host": srv.URL}},
		{Type: "wecom", Name: "企微", Config: map[string]string{"webhook": srv.URL + "/wecom"}},
		{Type: "feishu", Name: "飞书", Config: map[string]string{"webhook": srv.URL + "/feishu", "secret": "sec123"}},
		{Type: "webhook", Name: "Hook", Config: map[string]string{"url": srv.URL + "/webhook", "header": "Authorization: Bearer abc"}},
	}

	for _, ch := range channels {
		if err := validateChannel(ch); err != nil {
			t.Fatalf("%s 校验失败: %v", ch.Type, err)
		}
		if err := sendToChannel(t.Context(), srv.Client(), ch, msg); err != nil {
			t.Fatalf("%s 发送失败: %v", ch.Type, err)
		}
	}

	if seen["/bark/key1"]["level"] != "timeSensitive" {
		t.Fatalf("Bark error 级别应带 timeSensitive: %+v", seen["/bark/key1"])
	}
	if seen["/bottok/sendMessage"]["chat_id"] != "12345" {
		t.Fatalf("Telegram payload 异常: %+v", seen["/bottok/sendMessage"])
	}
	if seen["/feishu"]["sign"] == "" || seen["/feishu"]["timestamp"] == "" {
		t.Fatalf("飞书未生成签名: %+v", seen["/feishu"])
	}
	if seenWebhookAuth != "Bearer abc" {
		t.Fatalf("Webhook 自定义 Header 未传递: %q", seenWebhookAuth)
	}
}

func TestDeliverScopeFilteringAndDedup(t *testing.T) {
	setupPluginDataDir(t)
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"code":200,"message":"success"}`))
	}))
	defer srv.Close()

	// 保存 1 个启用渠道
	if _, err := handleManage(map[string]any{
		"action": "save_channel",
		"channel": map[string]any{
			"type":   "bark",
			"name":   "测试手机",
			"config": map[string]string{"url": srv.URL + "/push"},
		},
	}); err != nil {
		t.Fatalf("保存渠道失败: %v", err)
	}

	// 1. 常规 info 默认拦截
	res, err := handleDeliver(map[string]any{
		"event": "notification", "level": "info", "category": "system", "title": "普通日志", "message": "忽略",
	}, srv.Client())
	if err != nil || !res.OK || hits != 0 {
		t.Fatalf("常规 info 应被过滤: res=%+v err=%v hits=%d", res, err, hits)
	}

	// 2. 离线完成默认关闭
	res, err = handleDeliver(map[string]any{
		"event": "offline_completed", "level": "success", "category": "offline", "title": "离线完成", "message": "Dune",
	}, srv.Client())
	if err != nil || !res.OK || hits != 0 {
		t.Fatalf("完成事件默认应关闭: res=%+v err=%v hits=%d", res, err, hits)
	}

	// 3. 严重告警默认放行 + 60 秒内同内容防刷屏
	alert := map[string]any{
		"event": "notification", "level": "error", "category": "auth", "title": "账号失效", "message": "115 过期",
	}
	if _, err := handleDeliver(alert, srv.Client()); err != nil {
		t.Fatal(err)
	}
	if hits != 1 {
		t.Fatalf("首次告警应发送 1 次，实际 %d", hits)
	}
	if _, err := handleDeliver(alert, srv.Client()); err != nil {
		t.Fatal(err)
	}
	if hits != 1 {
		t.Fatalf("60 秒内重复告警应被防刷屏跳过，实际 %d", hits)
	}

	// 4. 自动化通知默认放行
	if _, err := handleDeliver(map[string]any{
		"event": "notification", "level": "success", "category": "automation", "title": "自动联动完成", "message": "✅ STRM",
	}, srv.Client()); err != nil {
		t.Fatal(err)
	}
	if hits != 2 {
		t.Fatalf("自动化通知应送达，实际 %d", hits)
	}

	// 5. 按渠道独立配置推送范围：Bark 仅收告警，Webhook 仅收完成事件
	st, err := loadState()
	if err != nil || len(st.Channels) != 1 {
		t.Fatalf("读取状态失败: st=%+v err=%v", st, err)
	}
	if _, err := handleManage(map[string]any{
		"action": "save_channel",
		"channel": map[string]any{
			"type":   "bark",
			"name":   "测试手机",
			"config": map[string]string{"url": srv.URL + "/bark-only"},
			"scopes": map[string]bool{"alerts": true, "automation": false, "completed": false},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := handleManage(map[string]any{
		"action": "save_channel",
		"channel": map[string]any{
			"type":   "webhook",
			"config": map[string]string{"url": srv.URL + "/completed-only"},
			"scopes": map[string]bool{"alerts": false, "automation": false, "completed": true},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// 完成事件只发给 Webhook，不发给 Bark
	if _, err := handleDeliver(map[string]any{
		"event": "offline_completed", "level": "success", "category": "offline", "title": "离线完成", "message": "Dune",
	}, srv.Client()); err != nil {
		t.Fatal(err)
	}
	if hits != 3 {
		t.Fatalf("仅 Webhook 应收到完成事件（累计 3 次），实际 %d", hits)
	}

	// 自动化事件两个渠道都关了，不应发送
	if _, err := handleDeliver(map[string]any{
		"event": "notification", "level": "success", "category": "automation", "title": "联动测试", "message": "无人订阅",
	}, srv.Client()); err != nil {
		t.Fatal(err)
	}
	if hits != 3 {
		t.Fatalf("无人订阅自动化通知不应发送，实际 %d", hits)
	}

	for _, id := range []string{"org1", "org2", "org1"} {
		if _, err := handleDeliver(map[string]any{
			"event": "organize_completed", "task_id": id, "level": "success", "category": "organize",
			"title": "媒体整理「电影」已完成", "message": "移动 1 项",
		}, srv.Client()); err != nil {
			t.Fatal(err)
		}
	}
	if hits != 5 {
		t.Fatalf("同名同结果的两个任务应各发一次，累计推送 %d 次", hits)
	}
}

func TestDedupSeparatesAccountsAndRules(t *testing.T) {
	alert := NotifyMessage{Event: "notification", Category: "auth", AccountID: 1, Title: "账号失效"}
	other := alert
	other.AccountID = 2
	if dedupKey(alert) == dedupKey(other) {
		t.Fatal("不同账号的同文告警不应合并")
	}
	rule := NotifyMessage{Event: "notification", Category: "automation", RefID: 1, Title: "联动完成"}
	other = rule
	other.RefID = 2
	if dedupKey(rule) == dedupKey(other) {
		t.Fatal("不同规则的同文通知不应合并")
	}
}

func TestSaveReplacesSamePlatformAndDoesNotDelete(t *testing.T) {
	setupPluginDataDir(t)
	first := map[string]any{
		"action": "save_channel",
		"channel": map[string]any{
			"type":   "webhook",
			"name":   "第一条",
			"config": map[string]string{"url": "https://example.com/first"},
		},
	}
	if _, err := handleManage(first); err != nil {
		t.Fatal(err)
	}
	second := map[string]any{
		"action": "save_channel",
		"channel": map[string]any{
			"type":    "webhook",
			"name":    "第二条",
			"enabled": false,
			"config":  map[string]string{"url": "https://example.com/second"},
		},
	}
	if _, err := handleManage(second); err != nil {
		t.Fatal(err)
	}
	st, err := loadState()
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Channels) != 1 || st.Channels[0].Name != "第二条" || st.Channels[0].Enabled || st.Channels[0].Config["url"] != "https://example.com/second" {
		t.Fatalf("同平台保存应覆盖原实例，实际=%+v", st.Channels)
	}

	if _, err := handleManage(map[string]any{"action": "toggle_channel", "type": "webhook"}); err != nil {
		t.Fatal(err)
	}
	st, err = loadState()
	if err != nil || len(st.Channels) != 1 || !st.Channels[0].Enabled {
		t.Fatalf("按平台切换启用状态失败: %+v err=%v", st.Channels, err)
	}

	if _, err := handleManage(map[string]any{"action": "delete_channel", "type": "webhook"}); err == nil {
		t.Fatal("删除操作应已移除")
	}
	st, err = loadState()
	if err != nil || len(st.Channels) != 1 {
		t.Fatalf("删除操作不应改变配置: %+v err=%v", st.Channels, err)
	}
}

func TestChannelScopesKeepExplicitOptOut(t *testing.T) {
	setupPluginDataDir(t)
	ch := map[string]any{"type": "webhook", "config": map[string]string{"url": "https://example.com/hook"}}
	save := func(want ScopeConfig) {
		t.Helper()
		res, err := handleManage(map[string]any{"action": "save_channel", "channel": ch})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := res.Data["scopes"]; ok {
			t.Fatal("不应再返回全局推送范围")
		}
		st, err := loadState()
		if err != nil || len(st.Channels) != 1 || st.Channels[0].Scopes != want {
			t.Fatalf("渠道推送范围应为 %+v，实际 %+v，错误 %v", want, st.Channels, err)
		}
	}
	save(ScopeConfig{Alerts: true, Automation: true})
	ch["scopes"] = ScopeConfig{}
	save(ScopeConfig{})
	delete(ch, "scopes")
	ch["name"] = "只改名称"
	save(ScopeConfig{})
}

func TestLogWriteFailureKeepsDeliveryResult(t *testing.T) {
	setupPluginDataDir(t)
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.URL.Path == "/fail" {
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer srv.Close()
	ch := Channel{Type: "webhook", Enabled: true, Scopes: ScopeConfig{Alerts: true}, Config: map[string]string{"url": srv.URL}}
	if err := saveState(PluginState{Channels: []Channel{ch}}); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(statePath()+".lock", 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"", "/fail"} {
		ch.Config["url"] = srv.URL + path
		res, err := handleTestChannel(map[string]any{"channel": ch}, srv.Client())
		if err != nil || res.OK != (path == "") || res.Data != nil || len(res.Notes) == 0 {
			t.Fatalf("测试发送结果或写入提示错误: %+v, err=%v", res, err)
		}
	}
	res, err := handleDeliver(map[string]any{"level": "error", "title": "告警"}, srv.Client())
	if err != nil || !res.OK || len(res.Notes) == 0 || hits != 3 {
		t.Fatalf("记录不可写时仍应正常发送且不重试: %+v, err=%v, hits=%d", res, err, hits)
	}
}

func TestDeliverPreservesChannelChangesDuringSend(t *testing.T) {
	setupPluginDataDir(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if _, err := handleManage(map[string]any{"action": "toggle_channel", "type": "webhook"}); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()
	ch := map[string]any{"type": "webhook", "config": map[string]string{"url": srv.URL}}
	if _, err := handleManage(map[string]any{"action": "save_channel", "channel": ch}); err != nil {
		t.Fatal(err)
	}
	res, err := handleDeliver(map[string]any{"level": "warning", "title": "告警"}, srv.Client())
	if err != nil || !res.OK || len(res.Notes) != 0 {
		t.Fatalf("投递失败: %+v, err=%v", res, err)
	}
	st, err := loadState()
	if err != nil || len(st.Channels) != 1 || st.Channels[0].Enabled || len(st.Logs) != 1 {
		t.Fatalf("写入记录时应保留发送期间的停用操作: %+v, err=%v", st, err)
	}
}

func TestTestChannelUsesDraftWithoutCreatingInstance(t *testing.T) {
	setupPluginDataDir(t)
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	res, err := handleManage(map[string]any{
		"action": "test_channel",
		"channel": map[string]any{
			"type":   "webhook",
			"name":   "临时测试",
			"config": map[string]string{"url": srv.URL},
		},
	})
	if err != nil || !res.OK || hits != 1 {
		t.Fatalf("草稿测试应直接发送一次: res=%+v err=%v hits=%d", res, err, hits)
	}
	st, err := loadState()
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Channels) != 0 {
		t.Fatalf("测试草稿不应创建配置实例: %+v", st.Channels)
	}
	if len(st.Logs) != 1 || st.Logs[0].Channel != "临时测试" || !st.Logs[0].OK {
		t.Fatalf("测试记录不正确: %+v", st.Logs)
	}
}

func TestSanitizeErrorNoSecretLeak(t *testing.T) {
	// 故意指向不可达端口，验证错误信息不包含 URL 路径/参数里的密钥
	msg := NotifyMessage{Event: "test", Level: "info", Title: "测试", Message: "内容"}
	secretToken := "999888:SUPER_SECRET_BOT_TOKEN"
	err := sendTelegram(t.Context(), &http.Client{}, map[string]string{
		"bot_token": secretToken,
		"chat_id":   "12345",
		"api_host":  "http://127.0.0.1:1",
	}, msg)
	if err == nil {
		t.Fatal("预期连接失败，实际成功")
	}
	if strings.Contains(err.Error(), secretToken) || strings.Contains(err.Error(), "/bot") {
		t.Fatalf("错误信息泄漏了敏感凭据: %v", err)
	}

	barkKey := "MY_PRIVATE_BARK_KEY"
	err = sendBark(t.Context(), &http.Client{}, map[string]string{
		"url": "http://127.0.0.1:1/" + barkKey,
	}, msg)
	if err == nil {
		t.Fatal("预期连接失败，实际成功")
	}
	if strings.Contains(err.Error(), barkKey) {
		t.Fatalf("Bark 错误信息泄漏了密钥: %v", err)
	}
}

func TestBarkFailureHidesKey(t *testing.T) {
	setupPluginDataDir(t)
	const key = "SAMPLE_BARK_DEVICE_KEY"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/bad/" + key:
			w.WriteHeader(http.StatusBadRequest)
		case "/down/" + key:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		_, _ = w.Write([]byte(`{"code":400,"message":"failed to get device token: failed to get [` + key + `]"}`))
	}))
	defer srv.Close()

	for path, want := range map[string]string{"bad": "HTTP 400", "down": "HTTP 503", "reject": "错误码 400"} {
		ch := Channel{Type: "bark", Config: map[string]string{"url": srv.URL + "/" + path + "/" + key}}
		res, err := handleTestChannel(map[string]any{"channel": ch}, srv.Client())
		if err != nil || res.OK || !strings.Contains(res.Summary, want) {
			t.Fatalf("%s 应返回 %s，实际结果 %+v，错误 %v", path, want, res, err)
		}
		logs, _ := res.Data["logs"].([]DeliveryLog)
		if strings.Contains(res.Summary, key) || len(logs) == 0 || logs[0].Detail != res.Summary {
			t.Fatal("Bark 失败应只展示脱敏后的错误摘要")
		}
	}
	raw, err := os.ReadFile(statePath())
	if err != nil || strings.Contains(string(raw), key) {
		t.Fatalf("Bark 失败记录写入了设备 Key 或读取失败: %v", err)
	}
	if strings.Contains(string(raw), `"error":`) {
		t.Fatal("失败原因只应保存到 detail")
	}
}

func TestStrictJSONResponseValidation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		switch r.URL.Path {
		case "/html":
			_, _ = w.Write([]byte("<html><body>Login Required</body></html>"))
		case "/empty-json":
			_, _ = w.Write([]byte("{}"))
		case "/rejected":
			_, _ = w.Write([]byte(`{"code":400,"message":"bad key"}`))
		default:
			// 空响应
		}
	}))
	defer srv.Close()

	msg := NotifyMessage{Event: "test", Level: "info", Title: "测试", Message: "内容"}
	for _, path := range []string{"/html", "/empty-json", "/empty", "/rejected"} {
		if err := sendBark(t.Context(), srv.Client(), map[string]string{
			"url": srv.URL + path,
		}, msg); err == nil {
			t.Fatalf("Bark 对 %s 应判失败，实际返回 nil", path)
		}
		if err := sendTelegram(t.Context(), srv.Client(), map[string]string{
			"bot_token": "tok", "chat_id": "123", "api_host": srv.URL + path,
		}, msg); err == nil {
			t.Fatalf("Telegram 对 %s 应判失败，实际返回 nil", path)
		}
		if err := sendWeCom(t.Context(), srv.Client(), map[string]string{
			"webhook": srv.URL + path,
		}, msg); err == nil {
			t.Fatalf("企业微信对 %s 应判失败，实际返回 nil", path)
		}
		if err := sendFeishu(t.Context(), srv.Client(), map[string]string{
			"webhook": srv.URL + path,
		}, msg); err == nil {
			t.Fatalf("飞书对 %s 应判失败，实际返回 nil", path)
		}
	}
}

func TestCompactBodyPreservesChinese(t *testing.T) {
	text := "!" + strings.Repeat("中", 119)
	if compactBody([]byte(text)) != text || compactBody([]byte(text+"文")) != text+"..." {
		t.Fatal("推送响应应按字符截断")
	}
}

func TestWebhookRedirectRequiresPost(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("跨源重定向不应转发通知及凭据")
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cross":
			http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
		case "/permanent":
			http.Redirect(w, r, other.URL, http.StatusPermanentRedirect)
		case "/login":
			http.Redirect(w, r, "/page", http.StatusFound)
		case "/page":
			t.Error("不应将通知跳转为 GET 请求")
		case "/redirect":
			http.Redirect(w, r, "/hook", http.StatusTemporaryRedirect)
		case "/hook":
			var msg NotifyMessage
			if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&msg) != nil || msg.Title != "样例" {
				t.Error("307 跳转未保留 POST 正文")
			}
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()
	msg := NotifyMessage{Title: "样例"}
	for _, path := range []string{"/cross", "/permanent"} {
		cfg := map[string]string{"url": srv.URL + path, "header": "X-API-Key: test"}
		if err := sendWebhook(t.Context(), srv.Client(), cfg, msg); err == nil {
			t.Fatal("跨源跳转不应算发送成功")
		}
	}
	if err := sendWebhook(t.Context(), srv.Client(), map[string]string{"url": srv.URL + "/login"}, msg); err == nil {
		t.Fatal("302 跳转到登录页不应算发送成功")
	}
	if err := sendWebhook(t.Context(), srv.Client(), map[string]string{"url": srv.URL + "/redirect"}, msg); err != nil {
		t.Fatalf("保留 POST 正文的 307 跳转应成功: %v", err)
	}
}

func TestFailedDeliveryDoesNotOccupyDedup(t *testing.T) {
	setupPluginDataDir(t)
	attempt := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempt++
		if attempt == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("temporary error"))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	if _, err := handleManage(map[string]any{
		"action": "save_channel",
		"channel": map[string]any{
			"type":   "webhook",
			"name":   "测试回调",
			"config": map[string]string{"url": srv.URL + "/hook"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	alert := map[string]any{
		"event": "notification", "level": "error", "category": "auth", "title": "账号失效", "message": "重试测试",
	}
	// 第 1 次失败，不应占用去重槽位
	res1, err := handleDeliver(alert, srv.Client())
	if err != nil || res1.OK {
		t.Fatalf("第 1 次应失败: res=%+v err=%v", res1, err)
	}
	// 第 2 次 60 秒内重发应正常投递并成功
	res2, err := handleDeliver(alert, srv.Client())
	if err != nil || !res2.OK || attempt != 2 {
		t.Fatalf("第 2 次应允许重试并成功: res=%+v err=%v attempt=%d", res2, err, attempt)
	}
	// 第 3 次因第 2 次已成功，应触发防刷屏跳过
	res3, err := handleDeliver(alert, srv.Client())
	if err != nil || !res3.OK || attempt != 2 {
		t.Fatalf("第 3 次应被去重跳过: res=%+v err=%v attempt=%d", res3, err, attempt)
	}
}

func TestStateSurvivesPluginUninstallAndUpgrade(t *testing.T) {
	data := setupPluginDataDir(t)
	root := filepath.Dir(data)
	if err := os.Mkdir(filepath.Join(root, "1.0"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := handleManage(map[string]any{
		"action": "save_channel",
		"channel": map[string]any{
			"type":   "telegram",
			"name":   "我的 TG",
			"config": map[string]string{"bot_token": "tok123", "chat_id": "456"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	wantPath := filepath.Join(data, "state.json")
	if _, err := os.Stat(wantPath); err != nil {
		t.Fatalf("状态文件应位于 %s: %v", wantPath, err)
	}

	if err := os.RemoveAll(filepath.Join(root, "1.0")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "1.1"), 0o700); err != nil {
		t.Fatal(err)
	}

	st, err := loadState()
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Channels) != 1 || st.Channels[0].Config["bot_token"] != "tok123" {
		t.Fatalf("卸载升级后配置应完整保留，实际=%+v", st.Channels)
	}
}
