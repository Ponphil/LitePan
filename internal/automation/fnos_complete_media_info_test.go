package automation

import (
	"strings"
	"testing"

	"litepan/internal/domain"
	"litepan/internal/fnosproxy"
	"litepan/internal/settings"
)

func newFnosAutomationService(t *testing.T) *fnosproxy.Service {
	t.Helper()
	settingsSvc, err := settings.New(t.Context(), configRepoStub{})
	if err != nil {
		t.Fatal(err)
	}
	if err := settingsSvc.Update(t.Context(), map[string]string{
		settings.KeyFnosURL:           "http://127.0.0.1:8005",
		settings.KeyFnosAdminUsername: "admin",
		settings.KeyFnosAdminPassword: "secret",
	}); err != nil {
		t.Fatal(err)
	}
	return fnosproxy.New(fnosproxy.Options{Settings: settingsSvc})
}

func TestValidateFnosCompleteMediaInfoAction(t *testing.T) {
	service := New(Options{Fnos: newFnosAutomationService(t)})
	action := []RuleAction{{
		Type: domain.AutomationActionFnosCompleteMediaInfo, Params: map[string]any{"library_id": "lib-1"},
	}}
	result, err := service.ValidateRuleForTrigger(t.Context(), "", nil, action)
	if err != nil {
		t.Fatal(err)
	}
	if !result.OK {
		t.Fatalf("配置完整时应通过校验: %+v", result)
	}

	action[0].Params = map[string]any{}
	result, err = service.ValidateRuleForTrigger(t.Context(), "", nil, action)
	if err != nil {
		t.Fatal(err)
	}
	if !result.OK {
		t.Fatalf("补媒体信息默认应为全部媒体库: %+v", result)
	}

	for _, actionType := range []string{
		domain.AutomationActionFnosScan,
		domain.AutomationActionFnosRefreshMetadata,
		domain.AutomationActionFnosCompleteMediaInfo,
	} {
		result, err = service.ValidateRuleForTrigger(t.Context(), "", nil, []RuleAction{{
			Type: actionType, Params: map[string]any{},
		}})
		if err != nil {
			t.Fatal(err)
		}
		if !result.OK {
			t.Fatalf("飞牛动作 %s 默认全部媒体库应通过校验: %+v", actionType, result)
		}
	}

	unconfiguredSettings, err := settings.New(t.Context(), configRepoStub{})
	if err != nil {
		t.Fatal(err)
	}
	unconfigured := New(Options{Fnos: fnosproxy.New(fnosproxy.Options{Settings: unconfiguredSettings})})
	result, err = unconfigured.ValidateRuleForTrigger(t.Context(), "", nil, []RuleAction{{
		Type: domain.AutomationActionFnosCompleteMediaInfo, Params: map[string]any{"library_id": "lib-1"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if result.OK || len(result.Issues) != 1 || !strings.Contains(result.Issues[0].Message, "请先在飞牛影视反代中配置管理权限") {
		t.Fatalf("未配置管理权限应报错: %+v", result)
	}
}

func TestFnosRefreshMode(t *testing.T) {
	if got := parseFnosLibraryActionParams(nil); got.refreshMode != 1 {
		t.Fatalf("全库默认应只补缺失，得到 %+v", got)
	}
	for _, value := range []any{0, "0"} {
		if got := parseFnosLibraryActionParams(map[string]any{"refresh_mode": value}); got.refreshMode != 0 {
			t.Fatalf("显式模式 %v 应替换全部，得到 %+v", value, got)
		}
	}

	service := New(Options{Fnos: newFnosAutomationService(t)})
	for _, value := range []any{nil, "", "0abc", 0.5, 2} {
		result, err := service.ValidateRuleForTrigger(t.Context(), "", nil, []RuleAction{{
			Type: domain.AutomationActionFnosRefreshMetadata, Params: map[string]any{"refresh_mode": value},
		}})
		if err != nil || result.OK {
			t.Fatalf("非法刷新模式 %#v 应校验失败，得到 %+v，错误 %v", value, result, err)
		}
	}
}
