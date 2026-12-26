package account

import (
	"context"
	"fmt"
	"strings"
	"testing"

	virtualmedia "litepan/drivers/VirtualMedia"
)

func TestVirtualMediaSourceSingletonAccount(t *testing.T) {
	ctx := context.Background()
	_, repos, _ := openAccountTransactionTestDB(t)
	svc := NewService(Options{Accounts: repos.Accounts, AuthStates: repos.AuthStates})
	if _, err := svc.Create(ctx, Input{Name: "虚拟媒体源", DriverType: virtualmedia.DriverName, IsActive: true}); err != nil {
		t.Fatalf("first virtual account: %v", err)
	}
	_, err := svc.Create(ctx, Input{Name: "第二个虚拟媒体源", DriverType: virtualmedia.DriverName, IsActive: true})
	if err == nil || !strings.Contains(err.Error(), "账号只能添加一个") {
		t.Fatalf("second virtual account should be rejected, got %v", err)
	}
	accounts, err := repos.Accounts.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(accounts) != 1 {
		t.Fatalf("virtual account count = %d, want 1", len(accounts))
	}
}

func TestConcurrentSingletonCreation(t *testing.T) {
	ctx := t.Context()
	_, repos, _ := openAccountTransactionTestDB(t)
	start := make(chan struct{})
	results := make(chan error, 8)
	for i := range cap(results) {
		go func() {
			svc := NewService(Options{Accounts: repos.Accounts, AuthStates: repos.AuthStates})
			<-start
			_, err := svc.Create(ctx, Input{Name: fmt.Sprintf("来源%d", i), DriverType: virtualmedia.DriverName, IsActive: true})
			results <- err
		}()
	}
	close(start)
	success := 0
	for range cap(results) {
		if err := <-results; err == nil {
			success++
		} else if !strings.Contains(err.Error(), "账号只能添加一个") {
			t.Errorf("意外创建错误：%v", err)
		}
	}
	if success != 1 {
		t.Fatalf("成功创建了 %d 个单实例账号", success)
	}
}
