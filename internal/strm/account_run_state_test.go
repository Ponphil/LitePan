package strm

import (
	"os"
	"path/filepath"
	"testing"

	"litepan/internal/domain"
)

func TestClearTaskRunStateKeepsOtherAccountLock(t *testing.T) {
	svc := &Service{
		running:         map[int64]bool{1: true, 2: false},
		runningAccounts: map[int64]struct{}{7: {}},
	}
	svc.clearTaskRunState(2, 7)
	if _, ok := svc.runningAccounts[7]; !ok {
		t.Fatal("删除闲置任务不应释放同账号其他任务的运行限制")
	}
}

func TestStaleRunCleanupKeepsNewAccountLock(t *testing.T) {
	svc := &Service{
		running:         map[int64]bool{2: true},
		runningAccounts: map[int64]struct{}{7: {}},
	}
	svc.clearTaskRunState(1, 7)
	if _, ok := svc.runningAccounts[7]; !ok {
		t.Fatal("已停止旧任务退出时不应释放新任务的运行限制")
	}
}

func TestForceStopKeepsAccountLockUntilRunStateCleared(t *testing.T) {
	svc, st := testService(t)
	accountID, err := st.Accounts.Create(t.Context(), &domain.Account{Name: "取消账号", DriverType: "mock", Config: "{}"})
	if err != nil {
		t.Fatal(err)
	}
	id, err := st.StrmTasks.Create(t.Context(), &domain.StrmTask{
		Name: "取消中的任务", AccountID: accountID, ParentID: "root", Path: "/a", Status: domain.StrmStatusRunning,
	})
	if err != nil {
		t.Fatal(err)
	}
	canceled := false
	svc.mu.Lock()
	svc.running[id] = true
	svc.runningAccounts[accountID] = struct{}{}
	svc.taskCancels[id] = func() { canceled = true }
	svc.mu.Unlock()
	stopped, err := svc.ForceStopTask(t.Context(), id)
	if err != nil || !stopped || !canceled {
		t.Fatalf("取消任务失败 stopped=%v canceled=%v err=%v", stopped, canceled, err)
	}
	svc.mu.Lock()
	_, stillRunning := svc.running[id]
	_, stillLocked := svc.runningAccounts[accountID]
	svc.mu.Unlock()
	if !stillRunning || !stillLocked {
		t.Fatal("取消后、扫描协程退出前不应提前释放账号锁")
	}
	svc.mu.Lock()
	svc.clearTaskRunState(id, accountID)
	svc.mu.Unlock()
	svc.mu.Lock()
	_, stillRunning = svc.running[id]
	_, stillLocked = svc.runningAccounts[accountID]
	svc.mu.Unlock()
	if stillRunning || stillLocked {
		t.Fatal("扫描协程退出后应释放锁")
	}
}

func TestCleanupDeletedAccountTasksRemovesSnapshotIndexAndState(t *testing.T) {
	svc, _ := testService(t)
	svc.dataDir = t.TempDir()
	indexDir := filepath.Join(svc.dataDir, "strmscrape")
	if err := os.MkdirAll(indexDir, 0o755); err != nil {
		t.Fatal(err)
	}
	indexPath := filepath.Join(indexDir, "42.sqlite")
	if err := os.WriteFile(indexPath, []byte("index"), 0o600); err != nil {
		t.Fatal(err)
	}
	svc.mu.Lock()
	svc.running[42] = true
	svc.runningAccounts[7] = struct{}{}
	svc.mu.Unlock()
	if err := svc.CleanupDeletedAccountTasks(7, []int64{42}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(indexPath); !os.IsNotExist(err) {
		t.Fatalf("账号删除后刮削索引未清理：%v", err)
	}
	svc.mu.Lock()
	_, running := svc.running[42]
	_, locked := svc.runningAccounts[7]
	svc.mu.Unlock()
	if running || locked {
		t.Fatal("账号删除后任务运行态未清理")
	}
}

func TestCleanupDeletedAccountTasksReportsIndexCleanupError(t *testing.T) {
	svc, _ := testService(t)
	svc.dataDir = t.TempDir()
	indexPath := filepath.Join(svc.dataDir, "strmscrape", "42.sqlite")
	if err := os.MkdirAll(indexPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(indexPath, "busy"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := svc.CleanupDeletedAccountTasks(7, []int64{42}); err == nil {
		t.Fatal("刮削索引删不掉时账号删除清理必须返回错误，让上层生成警告")
	}
}
