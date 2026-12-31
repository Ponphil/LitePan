package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	_ "litepan/drivers/115_Open"
	"litepan/internal/domain"
	"litepan/internal/driver"
	"litepan/internal/eventbus"
	"litepan/internal/store"
)

func Test115OpenRefreshErrors(t *testing.T) {
	tests := []struct {
		code, status int
		wantOutcome  driver.RefreshOutcome
		wantState    domain.AuthStatus
	}{
		{40140116, 200, driver.RefreshTokenRejected, domain.AuthTokenExpired},
		{40140119, 400, driver.RefreshTokenRejected, domain.AuthTokenExpired},
		{40140120, 403, driver.RefreshTokenRejected, domain.AuthTokenExpired},
		{40140137, 401, driver.RefreshTokenRejected, domain.AuthTokenExpired},
		{40140117, 400, driver.RefreshRetryable, domain.AuthCooldown},
		{40140121, 200, driver.RefreshRetryable, domain.AuthCooldown},
		{40110000, 200, driver.RefreshRetryable, domain.AuthCooldown},
		{40140137, 429, driver.RefreshRetryable, domain.AuthCooldown},
		{40140137, 503, driver.RefreshRetryable, domain.AuthCooldown},
		{0, 200, driver.RefreshRetryable, domain.AuthCooldown},
		{987654, 200, driver.RefreshRetryable, domain.AuthCooldown},
	}
	for _, tc := range tests {
		t.Run(fmt.Sprintf("%d/HTTP%d", tc.code, tc.status), func(t *testing.T) {
			var refreshes atomic.Int32
			mock115Open(t, func(w http.ResponseWriter, r *http.Request) {
				refreshes.Add(1)
				if r.URL.Path != "/open/refreshToken" || r.FormValue("refresh_token") != "old-refresh" {
					t.Error("刷新请求路径或凭据不正确")
				}
				w.WriteHeader(tc.status)
				if tc.code == 0 {
					_, _ = io.WriteString(w, "非 JSON 响应 mock-secret-echo")
					return
				}
				fmt.Fprintf(w, `{"state":0,"code":%d,"message":"mock-secret-echo"}`, tc.code)
			})
			ctx := context.Background()
			db, err := store.Open(ctx, store.Options{Memory: true})
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if err := db.Migrate(ctx); err != nil {
				t.Fatal(err)
			}
			repos := store.New(db)
			id, err := repos.Accounts.Create(ctx, &domain.Account{Name: "模拟115", DriverType: "115_open", Config: "{}", IsActive: true})
			if err != nil {
				t.Fatal(err)
			}
			if err := repos.AuthStates.Upsert(ctx, &domain.AuthState{
				AccountID: id, Status: domain.AuthActive, AccessToken: "old-access", RefreshToken: "old-refresh",
			}); err != nil {
				t.Fatal(err)
			}
			log := slog.New(slog.NewTextHandler(io.Discard, nil))
			bus := eventbus.New(log)
			defer bus.Close(ctx)
			notice := make(chan eventbus.AccountAuthFailed, 2)
			eventbus.Subscribe(bus, func(_ context.Context, e eventbus.AccountAuthFailed) { notice <- e })
			now := time.Now()
			newService := func() (*Service, *driver.Manager) {
				mgr := driver.NewManager(repos.Accounts, repos.AuthStates, nil, log)
				return NewService(Options{
					Accounts: repos.Accounts, AuthStates: repos.AuthStates, Drivers: mgr, Bus: bus, Log: log, Now: func() time.Time { return now },
				}), mgr
			}
			svc, mgr := newService()
			defer mgr.Close(ctx)
			outcome, err := svc.Refresh(ctx, id, driver.CallerActive)
			if err == nil || outcome != tc.wantOutcome || refreshes.Load() != 1 {
				t.Fatalf("首次刷新结果 = %v, %v，调用 %d 次", outcome, err, refreshes.Load())
			}
			refreshErr := err.Error()
			st, err := repos.AuthStates.Get(ctx, id)
			terminal := tc.wantOutcome == driver.RefreshTokenRejected
			if err != nil || st.Status != tc.wantState || st.RequiresNewRefreshToken() != terminal || st.NextRetryAt.IsZero() != terminal {
				t.Fatalf("刷新后状态 = %+v, %v", st, err)
			}
			if strings.Contains(refreshErr, "mock-secret-echo") || strings.Contains(st.LastError, "mock-secret-echo") {
				t.Fatal("刷新错误或账号状态回显上游响应")
			}
			if tc.code == 987654 {
				if st.ActiveAttempts != 1 || !strings.Contains(st.LastError, strconv.Itoa(tc.code)) {
					t.Fatal("未知业务错误应保留业务码和原有认证失败计数")
				}
				return
			}
			if !terminal {
				if st.ActiveAttempts != 0 || st.PassiveAttempts != 0 {
					t.Fatal("限流或上游异常被计为凭据失效")
				}
				return
			}
			select {
			case e := <-notice:
				if !e.Fatal || e.AccountID != id || !strings.Contains(e.Reason, strconv.Itoa(tc.code)) {
					t.Fatalf("认证失败事件 = %+v", e)
				}
			case <-time.After(time.Second):
				t.Fatal("未发出需要重新授权的事件")
			}

			now = now.Add(48 * time.Hour)
			restarted, mgrAfterRestart := newService()
			defer mgrAfterRestart.Close(ctx)
			if err := restarted.LoadManagedAccounts(ctx); err != nil {
				t.Fatal(err)
			}
			if plans := restarted.refreshSchedules(ctx, now, true); len(plans) != 0 {
				t.Fatalf("拒绝的凭据仍在调度列表：%+v", plans)
			}
			if err := restarted.Gate().Check(ctx, id); !domain.IsAuthExpiredError(err) {
				t.Fatalf("访问闸门结果 = %v", err)
			}
			if _, err := restarted.Refresh(ctx, id, driver.CallerPassive); !domain.IsAuthExpiredError(err) {
				t.Fatalf("手动刷新结果 = %v", err)
			}
			if _, err := mgrAfterRestart.Get(ctx, id); !domain.IsAuthExpiredError(err) {
				t.Fatalf("驱动初始化结果 = %v", err)
			}
			if refreshes.Load() != 1 {
				t.Fatalf("重启后再次提交了旧凭据，共发出 %d 次刷新请求", refreshes.Load())
			}
		})
	}
}

func new115OpenSession(t *testing.T, st *domain.AuthState) (driver.Driver, *Gate, *fakeAuthRepo) {
	t.Helper()
	accounts := &fakeAccountRepo{accounts: map[int64]*domain.Account{1: {ID: 1, DriverType: "115_open", IsActive: true}}}
	repo := &fakeAuthRepo{states: map[int64]*domain.AuthState{1: st}}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	mgr := driver.NewManager(accounts, repo, nil, log)
	t.Cleanup(func() { mgr.Close(t.Context()) })
	svc := NewService(Options{Accounts: accounts, AuthStates: repo, Drivers: mgr, Log: log})
	drv, err := mgr.Get(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	return drv, svc.Gate(), repo
}

func Test115OpenTemporaryAPIErrors(t *testing.T) {
	for _, tc := range []struct {
		code int
		want domain.ErrorCode
	}{
		{40140117, domain.CodeRateLimited},
		{40140121, domain.CodeDriverError},
		{40110000, domain.CodeDriverError},
	} {
		for _, status := range []int{200, 400, 401, 403} {
			t.Run(fmt.Sprintf("%d/HTTP%d", tc.code, status), func(t *testing.T) {
				var requests atomic.Int32
				mock115Open(t, func(w http.ResponseWriter, r *http.Request) {
					requests.Add(1)
					if r.URL.Path != "/open/ufile/files" {
						t.Errorf("意外请求 %s", r.URL.Path)
						w.WriteHeader(http.StatusServiceUnavailable)
						return
					}
					w.WriteHeader(status)
					fmt.Fprintf(w, `{"state":false,"code":%d}`, tc.code)
				})
				ctx := t.Context()
				st := &domain.AuthState{AccountID: 1, Status: domain.AuthActive, AccessToken: "old-access", RefreshToken: "old-refresh"}
				drv, gate, repo := new115OpenSession(t, st)
				err := WithRetry(ctx, gate, 1, func() error { return drv.Ping(ctx) })
				if ae, ok := domain.AsAppError(err); !ok || ae.Code != tc.want || requests.Load() != 1 {
					t.Errorf("错误=%v，期望=%s，请求 %d 次", err, tc.want, requests.Load())
				}
				if saved, err := repo.Get(ctx, 1); err != nil || *saved != *st {
					t.Fatalf("临时错误不应改变认证状态：%+v, %v", saved, err)
				}
			})
		}
	}
}

func Test115OpenRejectedAccessToken(t *testing.T) {
	for _, tc := range []struct {
		name, newToken   string
		saved, rejectNew bool
		code, status     int
	}{
		{"过期访问令牌触发续期", "new-access", false, false, 40140125, 200},
		{"已有新令牌时直接复用", "new-access", true, false, 40140126, 401},
		{"刷新返回原值时停止", "old-access", false, false, 40140126, 401},
		{"新令牌再次被拒绝时停止", "new-access", false, true, 40140126, 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var refreshes, oldRequests, newRequests atomic.Int32
			mock115Open(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/open/refreshToken":
					refreshes.Add(1)
					if r.FormValue("refresh_token") != "old-refresh" {
						t.Error("刷新请求未使用当前的刷新令牌")
					}
					fmt.Fprintf(w, `{"state":1,"code":0,"data":{"access_token":%q,"refresh_token":"new-refresh"}}`, tc.newToken)
				case "/open/ufile/files":
					switch r.Header.Get("Authorization") {
					case "Bearer old-access":
						oldRequests.Add(1)
						w.WriteHeader(tc.status)
						fmt.Fprintf(w, `{"state":0,"code":%d}`, tc.code)
					case "Bearer new-access":
						newRequests.Add(1)
						if tc.rejectNew {
							w.WriteHeader(http.StatusUnauthorized)
							_, _ = io.WriteString(w, `{"state":0,"code":40140126}`)
							return
						}
						_, _ = io.WriteString(w, `{"state":true,"code":0,"data":[]}`)
					default:
						t.Error("文件请求未使用预期的访问令牌")
						w.WriteHeader(http.StatusBadRequest)
					}
				default:
					t.Errorf("意外的请求路径 %s", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			})
			ctx := t.Context()
			st := &domain.AuthState{AccountID: 1, Status: domain.AuthActive, AccessToken: "old-access", RefreshToken: "old-refresh", LastRefreshAt: time.Now()}
			drv, gate, repo := new115OpenSession(t, st)
			wantRefreshes := int32(1)
			if tc.saved {
				updated := *st
				updated.AccessToken, updated.RefreshToken = tc.newToken, "new-refresh"
				if err := repo.Upsert(ctx, &updated); err != nil {
					t.Fatal(err)
				}
				wantRefreshes = 0
			}
			err := WithRetry(ctx, gate, 1, func() error { return drv.Ping(ctx) })
			wantNewRequests := int32(1)
			if tc.newToken == "old-access" {
				wantNewRequests = 0
			}
			if (err == nil) != (wantNewRequests == 1 && !tc.rejectNew) || oldRequests.Load() != 1 ||
				newRequests.Load() != wantNewRequests || refreshes.Load() != wantRefreshes {
				t.Fatalf("结果 = %v，旧令牌请求 %d，新令牌请求 %d，刷新请求 %d", err, oldRequests.Load(), newRequests.Load(), refreshes.Load())
			}
			saved, err := repo.Get(ctx, 1)
			if err != nil || saved.AccessToken != tc.newToken || saved.RefreshToken != "new-refresh" {
				t.Fatalf("刷新未保存预期的凭据：%+v, %v", saved, err)
			}
		})
	}
}

func Test115DeleteBusyScope(t *testing.T) {
	for _, tc := range []struct {
		name, mode, response string
		want                 domain.ErrorCode
	}{
		{"回收站", "trash", `{"state":0,"code":990019,"message":"mock"}`, domain.CodeTrashBusy},
		{"永久删除", "delete", `{"state":0,"code":990019,"message":"mock"}`, domain.CodeDriverError},
		{"其他错误", "trash", `{"state":0,"code":500,"message":"990019"}`, domain.CodeDriverError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock115Open(t, func(w http.ResponseWriter, r *http.Request) {
				if tc.mode == "delete" && r.URL.Path == "/open/folder/get_info" {
					id := r.URL.Query().Get("file_id")
					fmt.Fprintf(w, "{\"state\":true,\"data\":{\"file_id\":%q,\"pick_code\":%q}}", id, "code"+id)
					return
				}
				if r.Method != http.MethodPost || r.URL.Path != "/open/ufile/delete" {
					t.Errorf("非预期的请求：%s %s", r.Method, r.URL.Path)
				}
				fmt.Fprint(w, tc.response)
			})
			d, ok := driver.New("115_open")
			if !ok {
				t.Fatal("驱动未注册")
			}
			if err := json.Unmarshal([]byte(fmt.Sprintf(`{"access_token":"mock","delete_mode":%q}`, tc.mode)), d.GetAddition()); err != nil {
				t.Fatal(err)
			}
			if err := d.Init(t.Context()); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = d.Drop(t.Context()) }()
			trash := d.(driver.TrashDeleter)
			if trash.DeletesToTrash() != (tc.mode == "trash") {
				t.Fatal("删除模式声明错误")
			}
			err := trash.DeleteFiles(t.Context(), []string{"1", "2"})
			if ae, ok := domain.AsAppError(err); !ok || ae.Code != tc.want {
				t.Fatalf("错误=%v，期望=%s", err, tc.want)
			}
		})
	}
}

func mock115Open(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	original := http.DefaultTransport
	transport := original.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.TLSClientConfig = server.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	transport.TLSClientConfig.ServerName = "example.com"
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != "passportapi.115.com:443" && addr != "proapi.115.com:443" {
			return nil, fmt.Errorf("禁止模拟测试访问地址 %s", addr)
		}
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
	http.DefaultTransport = transport
	t.Cleanup(func() {
		http.DefaultTransport = original
		transport.CloseIdleConnections()
		server.Close()
	})
}

func Test115PermanentDeleteMatchesPickCode(t *testing.T) {
	var deleted atomic.Int32
	mock115Open(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/open/folder/get_info":
			fmt.Fprint(w, "{\"state\":true,\"data\":{\"file_id\":\"1\",\"pick_code\":\"mine\"}}")
		case "/open/ufile/delete":
			fmt.Fprint(w, "{\"state\":true}")
		case "/open/rb/list":
			fmt.Fprint(w, "{\"state\":true,\"data\":{\"count\":\"2\",\"12\":{\"id\":\"12\",\"pick_code\":\"other\",\"status\":\"0\",\"dtime\":\"9999\"},\"11\":{\"id\":\"11\",\"pick_code\":\"mine\",\"status\":\"0\",\"dtime\":\"1\"}}}")
		case "/open/rb/del":
			if r.FormValue("tid") != "11" {
				t.Error("错误选择了回收站项目")
			}
			deleted.Add(1)
			fmt.Fprint(w, "{\"state\":true}")
		default:
			t.Errorf("意外请求 %s", r.URL.Path)
		}
	})
	d, _ := driver.New("115_open")
	if err := json.Unmarshal([]byte("{\"access_token\":\"mock\",\"delete_mode\":\"delete\"}"), d.GetAddition()); err != nil {
		t.Fatal(err)
	}
	if err := d.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Drop(t.Context()) }()
	if err := d.(driver.TrashDeleter).DeleteFiles(t.Context(), []string{"1"}); err != nil || deleted.Load() != 1 {
		t.Fatalf("永久删除结果 %v %d", err, deleted.Load())
	}
}
