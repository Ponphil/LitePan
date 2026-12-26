package driver_test

import (
	"context"
	"testing"

	"litepan/internal/driver"
)

type requirementTestDriver struct {
	managerTestDriver
	enabled bool
}

func (d *requirementTestDriver) Available(context.Context) bool { return d.enabled }

func (d *requirementTestDriver) Config() driver.Config {
	return driver.Config{
		Name:        "requirements_test",
		DisplayName: "运行时条件测试驱动",
		AuthType:    driver.AuthNone,
	}
}

func init() {
	driver.Register(func() driver.Driver { return &requirementTestDriver{} })
}

func TestListAvailableAppliesRuntimeRequirements(t *testing.T) {
	ctx := context.Background()
	available := func(f driver.Factories) bool {
		for _, info := range f.ListAvailable(ctx) {
			if info.Name == "requirements_test" {
				return info.Available
			}
		}
		t.Fatal("测试驱动未注册")
		return false
	}
	if available(nil) {
		t.Fatal("未注册的条件检查器应按条件不满足处理")
	}

	enabled := true
	f := driver.Factories{"requirements_test": func() driver.Driver { return &requirementTestDriver{enabled: enabled} }}
	if !available(f) || available(nil) {
		t.Fatal("运行时条件满足时驱动应可用")
	}
	enabled = false
	if available(f) {
		t.Fatal("运行时条件不满足时驱动应不可用")
	}

	for _, info := range driver.List() {
		if info.Name == "requirements_test" && !info.Available {
			t.Fatal("普通 List 不应应用运行时条件，避免影响非选驱动调用方")
		}
	}
}
