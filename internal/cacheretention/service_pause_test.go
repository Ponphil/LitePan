package cacheretention

import (
	"context"
	"testing"

	"litepan/internal/domain"
	"litepan/internal/store"
)

func TestPauseRunningTaskPersistsBeforeCancel(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Memory: true})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	r := store.New(db)
	aid, err := r.Accounts.Create(ctx, &domain.Account{Name: "模拟账号", DriverType: "mock", Config: "{}", IsActive: true})
	if err != nil {
		t.Fatal(err)
	}
	id, err := r.CacheRetentionTasks.Create(ctx, &domain.CacheRetentionTask{AccountID: aid, Path: "/", Status: domain.RetentionStatusRunning})
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(Options{Repo: r.CacheRetentionTasks})
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	s.running[id] = true
	s.runningAccounts[aid] = struct{}{}
	s.taskCancels[id] = func() {
		st, err := r.CacheRetentionTasks.Get(ctx, id)
		if err != nil || st.Status != domain.RetentionStatusPaused {
			t.Errorf("取消执行前应已保存暂停状态：%+v，%v", st, err)
		}
		cancel()
	}
	if err := s.PauseTask(runCtx, id, domain.PauseReasonAuthFailure, "认证失效"); err != nil {
		t.Fatal(err)
	}
	st, err := r.CacheRetentionTasks.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if st.Status != domain.RetentionStatusPaused || st.PausedReason != string(domain.PauseReasonAuthFailure) || st.ErrorMessage != "认证失效" {
		t.Fatalf("暂停状态未保存：%+v", st)
	}
	if _, held := s.runningAccounts[aid]; runCtx.Err() == nil || !s.running[id] || !held {
		t.Fatal("应取消扫描并保留占用直到协程退出")
	}
	if err := s.ResumeTask(ctx, id); err != nil {
		t.Fatal(err)
	}
	stopped := false
	s.taskCancels[id] = func() { stopped = true }
	if _, err := s.ToggleTask(ctx, id); err != nil || !stopped || !s.running[id] {
		t.Fatal("手动暂停没有取消正在执行的扫描", err)
	}
}
