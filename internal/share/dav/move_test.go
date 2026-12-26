package dav

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"litepan/internal/core/driverexec"
	"litepan/internal/domain"
	"litepan/internal/driver"
	"litepan/internal/file"
)

type moveTestDriver struct {
	driver.Driver
	children     map[string][]domain.FileItem
	deleted      []string
	renamed      []string
	renameCalls  int
	failAtRename int
	hideBackup   bool
}

func (d *moveTestDriver) ListFiles(_ context.Context, parentID string) ([]domain.FileItem, error) {
	if d.hideBackup && d.renameCalls == 1 {
		return nil, nil
	}
	return append([]domain.FileItem(nil), d.children[parentID]...), nil
}

func (d *moveTestDriver) DeleteFiles(_ context.Context, fileIDs []string) error {
	d.deleted = append(d.deleted, fileIDs...)
	for _, fileID := range fileIDs {
		for parent, items := range d.children {
			kept := items[:0]
			for _, item := range items {
				if item.ID != fileID {
					kept = append(kept, item)
				}
			}
			d.children[parent] = kept
		}
	}
	return nil
}

func (d *moveTestDriver) RenameFile(_ context.Context, fileID, newName string) error {
	d.renamed = append(d.renamed, fileID+" -> "+newName)
	d.renameCalls++
	if d.failAtRename == d.renameCalls {
		return errors.New("rename failed")
	}
	for parent, items := range d.children {
		for i := range items {
			if items[i].ID == fileID {
				items[i].Name = newName
				d.children[parent] = items
				return nil
			}
		}
	}
	return nil
}

type moveTestProvider struct{ drv driver.Driver }

func (p moveTestProvider) Get(context.Context, int64) (driver.Driver, error) { return p.drv, nil }

func newMoveTestServer(t *testing.T, drv driver.Driver) *Server {
	t.Helper()
	accounts := putTestAccounts{}
	files := file.NewService(driverexec.New(moveTestProvider{drv: drv}, nil), nil, accounts, nil, nil, nil)
	return New(Deps{Accounts: accounts, Files: files, DataDir: t.TempDir()})
}

func moveRequest(src, dst string) *http.Request {
	req := httptest.NewRequest("MOVE", "/dav/盘/"+src, nil)
	req.Header.Set("Destination", "http://"+req.Host+"/dav/盘/"+dst)
	req.Header.Set("Overwrite", "T")
	return req
}

func TestMoveBackupConfirmationResponse(t *testing.T) {
	for _, tc := range []struct {
		kind domain.IDKind
		want string
	}{{domain.IDStable, "已恢复原文件"}, {domain.IDPath, ".litepan-overwrite-"}} {
		drv := &moveTestDriver{hideBackup: true, children: map[string][]domain.FileItem{"": {{ID: "src-id", Name: "src"}, {ID: "dst-id", Name: "dst", IDKind: tc.kind}}}}
		w := httptest.NewRecorder()
		newMoveTestServer(t, drv).serveMove(w, moveRequest("src", "dst"))
		if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), tc.want) || !strings.Contains(w.Body.String(), "无法确认备份") {
			t.Errorf("ID 类型 %d，响应 %d %s", tc.kind, w.Code, w.Body)
		}
		if !strings.Contains(w.Body.String(), "无法确认目标目录") {
			t.Errorf("ID 类型 %d 应保留原始错误，响应 %s", tc.kind, w.Body)
		}
	}
}

func TestMoveMissingSourceDoesNotDeleteTarget(t *testing.T) {
	drv := &moveTestDriver{children: map[string][]domain.FileItem{
		"": {{ID: "dst-id", Name: "dst"}},
	}}
	server := newMoveTestServer(t, drv)
	w := httptest.NewRecorder()
	server.serveMove(w, moveRequest("src", "dst"))

	if w.Code != http.StatusNotFound {
		t.Fatalf("源文件不存在时应返回 404，实际 %d %s", w.Code, w.Body)
	}
	if len(drv.deleted) != 0 {
		t.Fatalf("源文件不存在时不应先删除目标：%v", drv.deleted)
	}
}

func TestMoveOverwriteBacksUpAndRemovesConflictingTarget(t *testing.T) {
	drv := &moveTestDriver{children: map[string][]domain.FileItem{
		"": {{ID: "src-id", Name: "src"}, {ID: "dst-id", Name: "dst"}},
	}}
	server := newMoveTestServer(t, drv)
	w := httptest.NewRecorder()
	server.serveMove(w, moveRequest("src", "dst"))

	if w.Code != http.StatusNoContent {
		t.Fatalf("移动覆盖应成功，实际 %d %s", w.Code, w.Body)
	}
	if len(drv.renamed) != 2 || len(drv.deleted) != 1 || drv.deleted[0] != "dst-id" {
		t.Fatalf("应先备份目标、移动源、再清理备份，实际 renamed=%v deleted=%v", drv.renamed, drv.deleted)
	}
	if got := drv.children[""]; len(got) != 1 || got[0].Name != "dst" || got[0].ID != "src-id" {
		t.Fatalf("覆盖后目录内容不符：%#v", got)
	}
}

type lostMoveResponseDriver struct{ *moveTestDriver }

func (d *lostMoveResponseDriver) RenameFile(ctx context.Context, id, name string) error {
	if err := d.moveTestDriver.RenameFile(ctx, id, name); err != nil {
		return err
	}
	if id == "src-id" {
		return errors.New("上游响应中断")
	}
	return nil
}

func TestMoveOverwriteKeepsBothFilesOnLostResponse(t *testing.T) {
	drv := &lostMoveResponseDriver{&moveTestDriver{children: map[string][]domain.FileItem{
		"": {{ID: "src-id", Name: "src"}, {ID: "dst-id", Name: "dst"}},
	}}}
	w := httptest.NewRecorder()
	newMoveTestServer(t, drv).serveMove(w, moveRequest("src", "dst"))
	items := drv.children[""]
	if w.Code < 400 || len(drv.renamed) != 2 || len(drv.deleted) != 0 || len(items) != 2 || items[0].Name != "dst" || !strings.Contains(w.Body.String(), items[1].Name) {
		t.Fatalf("应同时保留新文件和备份，并返回备份名：%v %v %s", items, drv.renamed, w.Body)
	}
}

func TestMoveOverwriteRestoresTargetWhenMoveFails(t *testing.T) {
	drv := &moveTestDriver{
		children: map[string][]domain.FileItem{
			"": {{ID: "src-id", Name: "src"}, {ID: "dst-id", Name: "dst"}},
		},
		failAtRename: 2,
	}
	server := newMoveTestServer(t, drv)
	w := httptest.NewRecorder()
	server.serveMove(w, moveRequest("src", "dst"))

	if w.Code == http.StatusNoContent {
		t.Fatal("源文件改名失败时覆盖移动不应返回成功")
	}
	got := drv.children[""]
	if len(got) != 2 || got[0].Name != "src" || got[1].Name != "dst" || got[1].ID != "dst-id" {
		t.Fatalf("移动失败后应恢复原目标：%#v", got)
	}
	if len(drv.deleted) != 0 {
		t.Fatalf("回滚时不能删除任何文件：%v", drv.deleted)
	}
}

type exactMoveDriver struct {
	*moveTestDriver
	moves     int
	overwrite bool
}

func (d *exactMoveDriver) MoveFileTo(_ context.Context, id, parent, name string, overwrite bool) error {
	d.moves++
	d.overwrite = overwrite
	d.children["/A"] = nil
	d.children[parent] = []domain.FileItem{{ID: parent + "/" + name, Name: name, IDKind: domain.IDPath, Size: 222}}
	return nil
}

func TestCrossDirectoryMoveOverwrite(t *testing.T) {
	for _, tc := range []struct {
		header            string
		existing, replace bool
		status            int
	}{
		{"T", true, true, http.StatusNoContent},
		{"F", true, false, http.StatusPreconditionFailed},
		{"", true, true, http.StatusNoContent},
		{"T", false, false, http.StatusCreated},
	} {
		d := &exactMoveDriver{moveTestDriver: &moveTestDriver{children: map[string][]domain.FileItem{
			"":   {{ID: "/A", Name: "A", IsDir: true}, {ID: "/B", Name: "B", IsDir: true}},
			"/A": {{ID: "/A/a", Name: "a", IDKind: domain.IDPath, Size: 222}},
		}}}
		if tc.existing {
			d.children["/B"] = []domain.FileItem{{ID: "/B/a", Name: "a", IDKind: domain.IDPath, Size: 111}}
		}
		s := newMoveTestServer(t, d)
		r := moveRequest("A/a", "B/a")
		if tc.header == "" {
			r.Header.Del("Overwrite")
		} else {
			r.Header.Set("Overwrite", tc.header)
		}
		w := httptest.NewRecorder()
		s.serveMove(w, r)
		if w.Code != tc.status || d.overwrite != tc.replace || len(d.deleted) > 0 || len(d.renamed) > 0 {
			t.Fatalf("MOVE %+v：响应 %d，驱动覆盖标记 %v", tc, w.Code, d.overwrite)
		}
		if tc.status == http.StatusPreconditionFailed && d.moves != 0 {
			t.Fatal("禁止覆盖时仍执行移动")
		}
	}
}
