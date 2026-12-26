package offlinedownload

import (
	"context"
	"errors"
	"testing"
	"time"

	"litepan/internal/driver"
	"litepan/internal/eventbus"
)

func TestApplyUpdatesRetriesAfterPersistenceFailure(t *testing.T) {
	repo := newOfflineTaskRepo()
	bus := eventbus.New(nil)
	t.Cleanup(func() { _ = bus.Close(context.Background()) })
	events := make(chan eventbus.OfflineDownloadCompleted, 1)
	eventbus.Subscribe(bus, func(_ context.Context, event eventbus.OfflineDownloadCompleted) { events <- event })
	svc := New(Options{Repo: repo, Bus: bus})
	svc.putTask(&Task{TaskID: "task", AccountID: 7, InfoHash: "hash", Status: driver.OfflineStatusPending})

	repo.mu.Lock()
	repo.updateErr = errors.New("模拟数据库写失败")
	repo.mu.Unlock()
	svc.applyUpdates(7, []driver.OfflineTaskUpdate{{InfoHash: "hash", Status: driver.OfflineStatusSuccess, Progress: 100}})
	select {
	case event := <-events:
		t.Fatalf("持久化失败时不应发送完成通知：%+v", event)
	case <-time.After(100 * time.Millisecond):
	}
	rows, err := repo.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Status != driver.OfflineStatusPending {
		t.Fatalf("写库失败后不应留下成功记录：%+v", rows)
	}
	svc.mu.Lock()
	state := *svc.tasks["task"]
	svc.mu.Unlock()
	if state.Status != driver.OfflineStatusPending {
		t.Fatalf("写库失败后应恢复内存任务状态：%q", state.Status)
	}

	repo.mu.Lock()
	repo.updateErr = nil
	repo.mu.Unlock()
	svc.applyUpdates(7, []driver.OfflineTaskUpdate{{InfoHash: "hash", Status: driver.OfflineStatusSuccess, Progress: 100}})
	select {
	case event := <-events:
		if event.TaskID != "task" || event.AccountID != 7 {
			t.Fatalf("完成事件不匹配：%+v", event)
		}
	case <-time.After(time.Second):
		t.Fatal("写库恢复后应补发完成通知")
	}
	rows, err = repo.List(context.Background())
	if err != nil || len(rows) != 1 || rows[0].Status != driver.OfflineStatusSuccess {
		t.Fatalf("写库恢复后任务状态=%+v err=%v", rows, err)
	}
}

func TestApplyUpdatesRetriesInitialInsertFailure(t *testing.T) {
	repo := newOfflineTaskRepo()
	repo.upsertErr = errors.New("模拟首次写入失败")
	svc := New(Options{Repo: repo})
	svc.putTask(&Task{TaskID: "task", AccountID: 7, InfoHash: "hash", Status: driver.OfflineStatusPending})
	if rows, err := repo.List(context.Background()); err != nil || len(rows) != 0 {
		t.Fatalf("首次写入失败后不应有记录：%+v %v", rows, err)
	}
	repo.mu.Lock()
	repo.upsertErr = nil
	repo.mu.Unlock()
	svc.applyUpdates(7, []driver.OfflineTaskUpdate{{InfoHash: "hash", Status: driver.OfflineStatusRunning, Progress: 10}})
	rows, err := repo.List(context.Background())
	if err != nil || len(rows) != 1 || rows[0].Status != driver.OfflineStatusRunning || rows[0].Progress != 10 {
		t.Fatalf("首次写入恢复后，下一次更新应补插入任务：%+v err=%v", rows, err)
	}
}

func TestPatchBuiltinRetriesInitialInsertFailure(t *testing.T) {
	repo := newOfflineTaskRepo()
	repo.upsertErr = errors.New("模拟首次写入失败")
	svc := New(Options{Repo: repo})
	svc.putTask(&Task{TaskID: "builtin", AccountID: 7, ProviderKind: ProviderBuiltin, Status: driver.OfflineStatusPending})
	repo.mu.Lock()
	repo.upsertErr = nil
	repo.mu.Unlock()
	svc.patchBuiltinTask("builtin", func(task *Task) {
		task.Status = driver.OfflineStatusRunning
		task.Progress = 10
	})
	rows, err := repo.List(context.Background())
	if err != nil || len(rows) != 1 || rows[0].Status != driver.OfflineStatusRunning || rows[0].Progress != 10 {
		t.Fatalf("首次写入恢复后，内置任务更新应补插入记录：%+v err=%v", rows, err)
	}
}
