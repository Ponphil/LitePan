package mediaorganize

import (
	"context"
	"net/http"
	"testing"

	"litepan/internal/settings"
)

type tmdbProxyConfigRepo struct {
	values map[string]string
}

func (r *tmdbProxyConfigRepo) Get(_ context.Context, key string) (string, bool, error) {
	value, ok := r.values[key]
	return value, ok, nil
}

func (r *tmdbProxyConfigRepo) Set(_ context.Context, key, value string) error {
	r.values[key] = value
	return nil
}

func (r *tmdbProxyConfigRepo) All(context.Context) (map[string]string, error) {
	out := make(map[string]string, len(r.values))
	for key, value := range r.values {
		out[key] = value
	}
	return out, nil
}

func TestTMDBProxyRequiresGlobalAndFeatureSwitch(t *testing.T) {
	svc, err := settings.New(context.Background(), &tmdbProxyConfigRepo{values: map[string]string{
		settings.KeyGlobalProxyEnabled:  "true",
		settings.KeyGlobalProxyURL:      "http://127.0.0.1:7890",
		settings.KeyGlobalProxyUsername: "user",
		settings.KeyGlobalProxyPassword: "secret",
		settings.KeyGlobalProxyBypass:   "example.org",
		settings.KeyMOUseGlobalProxy:    "true",
	}})
	if err != nil {
		t.Fatal(err)
	}
	proxyFunc := TMDBProxyFunc(svc)
	if proxyFunc == nil {
		t.Fatal("全局代理和 TMDB 开关都开启时应使用代理")
	}
	req, err := http.NewRequest(http.MethodGet, "https://api.themoviedb.org/3/search", nil)
	if err != nil {
		t.Fatal(err)
	}
	proxy, err := proxyFunc(req)
	if err != nil || proxy == nil || proxy.Host != "127.0.0.1:7890" {
		t.Fatalf("TMDB 请求应经全局代理，实际 %v，%v", proxy, err)
	}
	bypassReq, _ := http.NewRequest(http.MethodGet, "https://example.org/", nil)
	if bypass, err := proxyFunc(bypassReq); err != nil || bypass != nil {
		t.Fatalf("绕过列表内的地址不应走代理：%v，%v", bypass, err)
	}

	if err := svc.Update(context.Background(), map[string]string{settings.KeyMOUseGlobalProxy: "false"}); err != nil {
		t.Fatal(err)
	}
	if TMDBProxyFunc(svc) != nil {
		t.Fatal("关闭 TMDB 开关后不应继续走代理")
	}
	if err := svc.Update(context.Background(), map[string]string{
		settings.KeyMOUseGlobalProxy:   "true",
		settings.KeyGlobalProxyEnabled: "false",
	}); err != nil {
		t.Fatal(err)
	}
	if TMDBProxyFunc(svc) != nil {
		t.Fatal("关闭全局代理后不应走代理")
	}
}
