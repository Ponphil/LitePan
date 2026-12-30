package quarktv

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"litepan/internal/accountprofile"
	"litepan/internal/domain"
	"litepan/internal/driver"
	"litepan/internal/settings"
	"litepan/internal/store"
)

type profileDriver struct {
	driver.Driver
	nickname string
}

func (d *profileDriver) GetAccountProfile(context.Context) (*domain.AccountProfile, error) {
	return &domain.AccountProfile{Nickname: d.nickname}, nil
}

func (d *profileDriver) Run(_ context.Context, _ int64, f func(driver.Driver) error) error {
	return f(d)
}

func TestReauthorizeAndRefreshWithoutPlayableStream(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth/authorize":
			if r.URL.Query().Get("device_id") != "existing-device" {
				t.Error("重新授权应复用设备")
			}
			_, _ = io.WriteString(w, `{"qr_data":"qr","query_token":"query"}`)
		case "/oauth/code":
			_, _ = io.WriteString(w, `{"code":"auth-code"}`)
		case "/quarkdrive/token":
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			switch {
			case body["code"] == "auth-code":
				_, _ = io.WriteString(w, `{"code":200,"data":{"access_token":"bound","refresh_token":"bound-refresh"}}`)
			case body["refresh_token"] == "bound-refresh":
				_, _ = io.WriteString(w, `{"code":200,"data":{"access_token":"rotated","refresh_token":"rotated-refresh"}}`)
			default:
				t.Error("非预期换票")
				w.WriteHeader(http.StatusBadRequest)
			}
		case "/user":
			_, _ = io.WriteString(w, `{"data":{"uid":"private-uid","nickname":"private-name","phone":"private-phone"}}`)
		case "/file":
			if r.URL.Query().Get("access_token") == "bound" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"status":-1,"errno":11001}`)
				return
			}
			_, _ = io.WriteString(w, `{"data":{"video_info":[]}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	orig := http.DefaultTransport
	tr := server.Client().Transport.(*http.Transport).Clone()
	tr.TLSClientConfig.ServerName = "example.com"
	tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
	http.DefaultTransport = tr
	defer func() { http.DefaultTransport = orig }()

	ctx := t.Context()
	db, err := store.Open(ctx, store.Options{Memory: true})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	repos := store.New(db)
	id, err := repos.Accounts.Create(ctx, &domain.Account{Name: "测试", DriverType: driverQuark, Config: "{}", IsActive: true})
	if err != nil {
		t.Fatal(err)
	}
	st, err := settings.New(ctx, repos.Configs)
	if err != nil {
		t.Fatal(err)
	}
	profile := &profileDriver{nickname: "另一个账号"}
	var logs bytes.Buffer
	s := New(Options{Settings: st, Accounts: repos.Accounts, Bindings: repos.QuarkTVBindings, AccountProfile: accountprofile.New(profile), Log: slog.New(slog.NewTextHandler(&logs, nil))})
	if err := s.SetEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}
	old := &domain.QuarkTVBinding{AccountID: id, DeviceID: "existing-device", RefreshToken: "old", PreferredResolution: "high", AllowDolby: true, BoundAt: time.Now()}
	if err := s.bindings.Upsert(ctx, old); err != nil {
		t.Fatal(err)
	}
	check := func(want string) {
		t.Helper()
		b, err := s.bindings.Get(ctx, id)
		if err != nil || b == nil || b.RefreshToken != want || b.DeviceID != old.DeviceID || b.PreferredResolution != "high" || !b.AllowDolby {
			t.Fatalf("凭证或偏好不符：%v", err)
		}
	}
	bind := func() PollResult {
		t.Helper()
		token, _, _, err := s.StartBind(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		res, err := s.PollBind(ctx, token)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	s.sessions["expired"] = &qrSession{client: NewClient("device", "", "", time.Time{})}
	if res := bind(); res.Status != driver.QRFailed || res.AccountID != 0 || len(s.sessions) != 0 {
		t.Fatal("错绑应失败，过期和失败的会话应已清理")
	}
	check("old")
	profile.nickname = "private-name"
	if res := bind(); res.Status != driver.QRSuccess || res.AccountID != id {
		t.Fatalf("重新授权失败：%s", res.Message)
	}
	check("bound-refresh")
	if _, handled, err := s.ResolveHook(ctx, id, driverQuark, "file", "player", true); err != nil || handled {
		t.Fatal("无可播档位应回退")
	}
	check("rotated-refresh")
	if err := s.bindings.UpdateTokens(ctx, old, "bound-refresh"); err != nil {
		t.Fatal(err)
	}
	check("rotated-refresh")
	if strings.Contains(logs.String(), "private-") {
		t.Error("日志包含账号资料")
	}
}
