package adminauth

import (
	"context"
	"errors"
	"testing"

	"litepan/internal/domain"
)

func TestMenuConfigDefaultsAndRoundTrip(t *testing.T) {
	svc, _, ctx := newTestAuth(t)

	initial, err := svc.GetMenuConfig(ctx)
	if err != nil {
		t.Fatalf("get default menu config: %v", err)
	}
	if initial.Version != 1 || len(initial.Pages) != 0 || initial.Appearance != nil || initial.HideStrmScrape {
		t.Fatalf("initial menu config = %+v, want version 1 with no overrides", initial)
	}

	appearance := MenuAppearance{Selection: "rounded", Size: "large"}
	label := "  账号管理  "
	order := 2
	hidden := true
	got, err := svc.UpdateMenuConfig(ctx, MenuConfig{
		HideStrmScrape: true,
		Version:        1,
		Appearance:     &appearance,
		Pages: map[string]MenuPageOverride{
			"accounts": {Label: &label, Order: &order},
			"tasks":    {Hidden: &hidden},
		},
	})
	if err != nil {
		t.Fatalf("update menu config: %v", err)
	}
	if got.Pages["accounts"].Label == nil || *got.Pages["accounts"].Label != "账号管理" {
		t.Fatalf("label was not trimmed: %+v", got.Pages["accounts"].Label)
	}
	if got.Pages["tasks"].Hidden == nil || !*got.Pages["tasks"].Hidden {
		t.Fatalf("hidden override lost: %+v", got.Pages["tasks"])
	}

	reloaded, err := svc.GetMenuConfig(ctx)
	if err != nil {
		t.Fatalf("reload menu config: %v", err)
	}
	if reloaded.Pages["accounts"].Label == nil || *reloaded.Pages["accounts"].Label != "账号管理" {
		t.Fatalf("persisted label = %+v", reloaded.Pages["accounts"].Label)
	}
	if reloaded.Pages["tasks"].Hidden == nil || !*reloaded.Pages["tasks"].Hidden {
		t.Fatalf("persisted hidden = %+v", reloaded.Pages["tasks"])
	}
	if reloaded.Appearance == nil || *reloaded.Appearance != appearance {
		t.Fatalf("persisted appearance = %+v", reloaded.Appearance)
	}
	if !reloaded.HideStrmScrape {
		t.Fatal("未保留隐藏 STRM 刮削页面的设置")
	}

	reset, err := svc.UpdateMenuConfig(ctx, MenuConfig{
		Version:    1,
		Appearance: &MenuAppearance{Selection: "cut-owl", Size: "standard"},
	})
	if err != nil || reset.Appearance != nil || len(reset.Pages) != 0 || reset.HideStrmScrape {
		t.Fatalf("reset menu config = %+v, err = %v", reset, err)
	}
}

func TestMenuConfigReadFailurePreservesSavedOverrides(t *testing.T) {
	saver, configs, ctx := newTestAuth(t)
	label := "我的任务"
	if _, err := saver.UpdateMenuConfig(ctx, MenuConfig{
		Version: 1,
		Pages:   map[string]MenuPageOverride{"tasks": {Label: &label}},
	}); err != nil {
		t.Fatal(err)
	}

	reader := New(configs, []byte("test-secret-key-min-16b"), nil)
	readCtx, cancel := context.WithCancel(ctx)
	cancel()
	_, err := reader.GetMenuConfig(readCtx)
	appErr, ok := domain.AsAppError(err)
	if !ok || appErr.Code != domain.CodeInternal || !errors.Is(err, context.Canceled) {
		t.Fatalf("读取失败应返回原始错误，得到 %v", err)
	}

	loaded, err := reader.GetMenuConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := loaded.Pages["tasks"].Label; got == nil || *got != label {
		t.Fatalf("恢复读取后应保留原菜单，得到 %+v", loaded.Pages)
	}
}

func TestMenuConfigRejectsLockedAndInvalidOverrides(t *testing.T) {
	svc, _, ctx := newTestAuth(t)
	hidden := true

	for _, appearance := range []MenuAppearance{{Selection: "unknown"}, {Size: "unknown"}} {
		_, err := svc.UpdateMenuConfig(ctx, MenuConfig{Version: 1, Appearance: &appearance})
		appErr, ok := domain.AsAppError(err)
		if !ok || appErr.Code != domain.CodeValidation {
			t.Fatalf("invalid appearance %+v: %v", appearance, err)
		}
	}

	for _, key := range []string{"accounts", "settings"} {
		_, err := svc.UpdateMenuConfig(ctx, MenuConfig{
			Version: 1,
			Pages:   map[string]MenuPageOverride{key: {Hidden: &hidden}},
		})
		if err == nil {
			t.Fatalf("%s should not be hideable", key)
		}
	}

	emptyLabel := "   "
	if _, err := svc.UpdateMenuConfig(ctx, MenuConfig{
		Version: 1,
		Pages:   map[string]MenuPageOverride{"accounts": {Label: &emptyLabel}},
	}); err == nil {
		t.Fatal("blank label should be rejected")
	}

	unknown := 1
	if _, err := svc.UpdateMenuConfig(ctx, MenuConfig{
		Version: 1,
		Pages:   map[string]MenuPageOverride{"unknown": {Order: &unknown}},
	}); err == nil {
		t.Fatal("unknown page key should be rejected")
	}

	label := "This label is definitely longer than twenty characters"
	if _, err := svc.UpdateMenuConfig(ctx, MenuConfig{
		Version: 1,
		Pages:   map[string]MenuPageOverride{"accounts": {Label: &label}},
	}); err == nil {
		t.Fatal("too long label should be rejected")
	}

	order := 10001
	if _, err := svc.UpdateMenuConfig(ctx, MenuConfig{
		Version: 1,
		Pages:   map[string]MenuPageOverride{"accounts": {Order: &order}},
	}); err == nil {
		t.Fatal("out-of-range order should be rejected")
	}
}
