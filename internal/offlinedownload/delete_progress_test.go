package offlinedownload

import (
	"context"
	"testing"

	"litepan/internal/driver"
	"litepan/internal/eventbus"
)

func TestApplyUpdatesDoesNotResurrectDeletedTask(t *testing.T) {
	repo := newOfflineTaskRepo()
	bus := eventbus.New(nil)
	t.Cleanup(func() { _ = bus.Close(context.Background()) })
	events := make(chan eventbus.OfflineDownloadCompleted, 1)
	eventbus.Subscribe(bus, func(_ context.Context, event eventbus.OfflineDownloadCompleted) { events <- event })
	svc := New(Options{Repo: repo, Bus: bus})
	svc.putTask(&Task{TaskID: "task", AccountID: 7, InfoHash: "hash", Status: driver.OfflineStatusPending})
	if err := repo.Delete(context.Background(), "task"); err != nil {
		t.Fatal(err)
	}
	svc.applyUpdates(7, []driver.OfflineTaskUpdate{{InfoHash: "hash", Status: driver.OfflineStatusSuccess, Progress: 100}})
	rows, err := repo.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("已删除任务的进度更新不应重新插入记录：%+v", rows)
	}
	select {
	case event := <-events:
		t.Fatalf("已删除任务不应发送完成通知：%+v", event)
	default:
	}
}
