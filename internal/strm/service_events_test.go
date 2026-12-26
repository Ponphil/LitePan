package strm

import (
	"context"
	"testing"
	"time"

	"litepan/internal/core/driverexec"
	"litepan/internal/domain"
	"litepan/internal/eventbus"
	"litepan/internal/file"
)

func TestPublishStrmUpdated(t *testing.T) {
	bus := eventbus.New(nil)
	t.Cleanup(func() { _ = bus.Close(context.Background()) })
	events := make(chan eventbus.StrmUpdated, 4)
	eventbus.Subscribe(bus, func(_ context.Context, event eventbus.StrmUpdated) { events <- event })

	service := &Service{bus: bus}
	task := &domain.StrmTask{ID: 7, Name: "电影", AccountID: 2}
	service.publishStrmUpdated(task, ScanResult{
		StrmGeneratedCount: 2, StrmUpdatedCount: 3, RemovedCount: 4,
	}, domain.StrmRunScheduled)
	select {
	case event := <-events:
		if event.TaskID != task.ID || event.AccountID != 2 || event.GeneratedCount != 2 ||
			event.UpdatedCount != 3 || event.RemovedCount != 4 || event.Source != string(domain.StrmRunScheduled) {
			t.Fatalf("事件内容不正确: %+v", event)
		}
	case <-time.After(time.Second):
		t.Fatal("等待 STRM 更新事件超时")
	}

	service.publishStrmUpdated(task, ScanResult{}, domain.StrmRunScheduled)
	service.publishStrmUpdated(task, ScanResult{GeneratedCount: 1}, domain.StrmRunScheduled)
	select {
	case event := <-events:
		t.Fatalf("元数据下载统计不应触发 STRM 更新事件: %+v", event)
	case <-time.After(50 * time.Millisecond):
	}
	service.publishStrmUpdated(task, ScanResult{StrmGeneratedCount: 1}, domain.StrmRunAutomation)
	select {
	case event := <-events:
		if event.GeneratedCount != 1 || event.Source != string(domain.StrmRunAutomation) {
			t.Fatalf("无变更不应发布，自动联动扫描应发布: %+v", event)
		}
	case <-time.After(time.Second):
		t.Fatal("自动联动执行的 STRM 更新也应发布事件")
	}
}

func TestStrmUpdatedNotPublishedForFullSyncNoopRewrite(t *testing.T) {
	ctx := t.Context()
	svc, db := testService(t)
	svc.runs = db.StrmRuns
	svc.strmDir, svc.dataDir = t.TempDir(), t.TempDir()
	drive := &metadataTestDriver{items: map[string][]domain.FileItem{
		"lib": {{ID: "movie-1", Name: "电影.mkv", Size: 100 << 20}},
	}}
	svc.files = file.NewService(driverexec.New(metadataTestProvider{drv: drive}, nil), nil, nil, nil, nil, nil)
	bus := eventbus.New(nil)
	t.Cleanup(func() { _ = bus.Close(context.Background()) })
	svc.bus = bus
	events := make(chan eventbus.StrmUpdated, 2)
	eventbus.Subscribe(bus, func(_ context.Context, event eventbus.StrmUpdated) { events <- event })

	accountID, err := db.Accounts.Create(ctx, &domain.Account{Name: "测试账号", DriverType: "mock", Config: "{}", IsActive: true})
	if err != nil {
		t.Fatal(err)
	}
	taskID, err := db.StrmTasks.Create(ctx, &domain.StrmTask{
		Name: "任务", AccountID: accountID, ParentID: "lib", Status: domain.StrmStatusActive,
		Extensions: "mkv", ScanMode: domain.StrmScanModeFullSync, OutputFolder: "任务",
	})
	if err != nil {
		t.Fatal(err)
	}
	runHistoryTestScan(t, svc, taskID, domain.StrmRunModeFull, domain.StrmRunManual)
	select {
	case <-events:
	case <-time.After(time.Second):
		t.Fatal("首次生成 STRM 应发布事件")
	}

	task, _ := runHistoryTestScan(t, svc, taskID, domain.StrmRunModeFull, domain.StrmRunManual)
	if task.UpdatedCount == 0 {
		t.Fatal("full_sync 应重写已有 STRM，测试场景未覆盖")
	}
	select {
	case event := <-events:
		t.Fatalf("full_sync 无内容变化的重写不应发布事件: %+v", event)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestStrmUpdatedPublishedAfterTaskFileLockRelease(t *testing.T) {
	ctx := t.Context()
	svc, db := testService(t)
	svc.runs = db.StrmRuns
	svc.strmDir, svc.dataDir = t.TempDir(), t.TempDir()
	drive := &metadataTestDriver{items: map[string][]domain.FileItem{
		"lib": {{ID: "movie-1", Name: "电影.mkv", Size: 100 << 20}},
	}}
	svc.files = file.NewService(driverexec.New(metadataTestProvider{drv: drive}, nil), nil, nil, nil, nil, nil)
	bus := eventbus.New(nil)
	t.Cleanup(func() { _ = bus.Close(context.Background()) })
	svc.bus = bus

	accountID, err := db.Accounts.Create(ctx, &domain.Account{Name: "测试账号", DriverType: "mock", Config: "{}", IsActive: true})
	if err != nil {
		t.Fatal(err)
	}
	taskID, err := db.StrmTasks.Create(ctx, &domain.StrmTask{
		Name: "任务", AccountID: accountID, ParentID: "lib", Status: domain.StrmStatusActive,
		Extensions: "mkv", ScanMode: domain.StrmScanModeIncrementalUpdate, OutputFolder: "任务",
	})
	if err != nil {
		t.Fatal(err)
	}
	lockFree := make(chan bool, 1)
	eventbus.Subscribe(bus, func(_ context.Context, event eventbus.StrmUpdated) {
		lockFree <- !svc.IsTaskFileOperationBusy(event.TaskID)
	})

	runHistoryTestScan(t, svc, taskID, domain.StrmRunModeFull, domain.StrmRunManual)
	select {
	case free := <-lockFree:
		if !free {
			t.Fatal("收到 STRM 更新事件时任务文件锁仍被占用")
		}
	case <-time.After(time.Second):
		t.Fatal("等待 STRM 更新事件超时")
	}
}
