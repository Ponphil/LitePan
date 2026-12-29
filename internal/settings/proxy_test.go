package settings

import (
	"context"
	"testing"
)

func TestGlobalProxySettingsAndSensitivePassword(t *testing.T) {
	repo := &memoryConfigRepo{values: map[string]string{}}
	svc, err := New(context.Background(), repo)
	if err != nil {
		t.Fatal(err)
	}
	err = svc.Update(context.Background(), map[string]string{
		KeyGlobalProxyEnabled:  "true",
		KeyGlobalProxyURL:      "socks5://127.0.0.1:1080",
		KeyGlobalProxyUsername: "user",
		KeyGlobalProxyPassword: "secret",
		KeyGlobalProxyBypass:   "Example.com\nfoo.test,example.com",
		KeyMOUseGlobalProxy:    "true",
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := svc.OutboundProxy()
	if !cfg.Enabled || cfg.URL != "socks5://127.0.0.1:1080" || cfg.Username != "user" || cfg.Password != "secret" {
		t.Fatalf("OutboundProxy() = %+v", cfg)
	}
	if cfg.Bypass != "example.com,foo.test" {
		t.Fatalf("绕过列表未规范化：%q", cfg.Bypass)
	}
	var passwordItem *Item
	snapshot := svc.Snapshot()
	for i := range snapshot.Items {
		item := &snapshot.Items[i]
		if item.Key == KeyGlobalProxyPassword {
			passwordItem = item
			break
		}
	}
	if passwordItem == nil || passwordItem.Value != sensitiveMask || !passwordItem.Sensitive {
		t.Fatalf("敏感密码在快照中必须打码：%+v", passwordItem)
	}
	if err := svc.Update(context.Background(), map[string]string{KeyGlobalProxyPassword: sensitiveMask}); err != nil {
		t.Fatal(err)
	}
	if got := svc.OutboundProxy().Password; got != "secret" {
		t.Fatalf("保存打码值不应覆盖已有密码：%q", got)
	}
	if err := svc.Update(context.Background(), map[string]string{KeyGlobalProxyPassword: ""}); err != nil {
		t.Fatal(err)
	}
	if got := svc.OutboundProxy().Password; got != "" {
		t.Fatalf("显式清空后密码 = %q", got)
	}
}

func TestGlobalProxyURLValidation(t *testing.T) {
	repo := &memoryConfigRepo{values: map[string]string{}}
	svc, err := New(context.Background(), repo)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Update(context.Background(), map[string]string{KeyGlobalProxyURL: "ftp://127.0.0.1:21"}); err == nil {
		t.Fatal("不支持的代理协议不应写入")
	}
	if got := svc.String(KeyGlobalProxyURL); got != "" {
		t.Fatalf("校验失败后不应落库：%q", got)
	}
	if err := svc.Update(context.Background(), map[string]string{KeyGlobalProxyURL: "socks5h://127.0.0.1:1080"}); err != nil {
		t.Fatalf("socks5h 应被接受：%v", err)
	}
}

func TestSnapshotUsesGlobalProxyKeysOnly(t *testing.T) {
	repo := &memoryConfigRepo{values: map[string]string{
		"mo_proxy_enabled": "true",
		"mo_proxy_url":     "http://127.0.0.1:7890",
	}}
	svc, err := New(context.Background(), repo)
	if err != nil {
		t.Fatal(err)
	}
	items := svc.Snapshot().Items
	foundGlobal := false
	for _, item := range items {
		switch item.Key {
		case "mo_proxy_enabled", "mo_proxy_url", "mo_proxy_username", "mo_proxy_password":
			t.Fatalf("旧代理键不应出现在设置快照：%s", item.Key)
		case KeyGlobalProxyURL:
			foundGlobal = true
		}
	}
	if !foundGlobal {
		t.Fatal("设置快照缺少新的全局代理地址项")
	}
}
