package store

import (
	"testing"

	"litepan/internal/domain"
)

func TestOfflineDownloadUpdateDoesNotInsertMissing(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, Options{Memory: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	repo := New(db).OfflineDownloads
	rec := &domain.OfflineDownloadTaskRecord{TaskID: "task", AccountID: 1, Status: "pending"}
	if err := repo.Upsert(ctx, rec); err != nil {
		t.Fatal(err)
	}
	rec.Status = "success"
	rec.HTTPValidator = `"v1"`
	if updated, err := repo.Update(ctx, rec); err != nil || !updated {
		t.Fatalf("已存在任务应更新成功：updated=%v err=%v", updated, err)
	}
	rows, err := repo.List(ctx)
	if err != nil || len(rows) != 1 || rows[0].Status != "success" || rows[0].HTTPValidator != rec.HTTPValidator {
		t.Fatalf("更新后的记录不正确：%+v err=%v", rows, err)
	}
	if err := repo.Delete(ctx, rec.TaskID); err != nil {
		t.Fatal(err)
	}
	if updated, err := repo.Update(ctx, rec); err != nil || updated {
		t.Fatalf("已删除任务不应被 UPDATE 重新插入：updated=%v err=%v", updated, err)
	}
	rows, err = repo.List(ctx)
	if err != nil || len(rows) != 0 {
		t.Fatalf("已删除任务不应重现：%+v err=%v", rows, err)
	}
}
