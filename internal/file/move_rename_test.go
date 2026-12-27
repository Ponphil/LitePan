package file

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/webdav"

	wd "litepan/drivers/WebDAV"
	"litepan/internal/cache"
	"litepan/internal/core/driverexec"
	"litepan/internal/domain"
	"litepan/internal/driver"
)

type pathIDMoveDriver struct {
	driver.Driver
	target      []domain.FileItem
	afterMove   []domain.FileItem
	afterRename []domain.FileItem
	moveIDs     []string
	moveTarget  []string
	renameIDs   []string
	renameName  []string
	renameErr   error
}

func (*pathIDMoveDriver) Config() driver.Config      { return driver.Config{Name: "test"} }
func (*pathIDMoveDriver) GetAddition() any           { return &struct{}{} }
func (*pathIDMoveDriver) Init(context.Context) error { return nil }
func (*pathIDMoveDriver) Drop(context.Context) error { return nil }
func (*pathIDMoveDriver) Ping(context.Context) error { return nil }
func (d *pathIDMoveDriver) ListFiles(_ context.Context, parentID string) ([]domain.FileItem, error) {
	if parentID != "dest" {
		return nil, nil
	}
	if len(d.renameIDs) > 0 && d.renameErr == nil {
		return d.afterRename, nil
	}
	if len(d.moveIDs) > 0 {
		return d.afterMove, nil
	}
	return d.target, nil
}
func (d *pathIDMoveDriver) MoveFiles(_ context.Context, ids []string, target, _ string) error {
	d.moveIDs = append(d.moveIDs, ids...)
	d.moveTarget = append(d.moveTarget, target)
	return nil
}
func (d *pathIDMoveDriver) RenameFile(_ context.Context, id, name string) error {
	d.renameIDs = append(d.renameIDs, id)
	d.renameName = append(d.renameName, name)
	return d.renameErr
}

type pathIDMoveProvider struct{ drv driver.Driver }

func (p pathIDMoveProvider) Get(context.Context, int64) (driver.Driver, error) { return p.drv, nil }

func newPathIDMoveService(drv driver.Driver) *Service {
	return NewService(driverexec.New(pathIDMoveProvider{drv: drv}, nil), nil, nil, nil, nil, nil)
}

type pathIDNamedMoveDriver struct {
	*pathIDMoveDriver
	namedName string
	overwrite bool
	named     bool
}

func (d *pathIDNamedMoveDriver) MoveFileTo(_ context.Context, _, _, name string, overwrite bool) error {
	d.overwrite = overwrite
	d.namedName = name
	d.named = true
	return nil
}

func (d *pathIDNamedMoveDriver) ListFiles(ctx context.Context, parentID string) ([]domain.FileItem, error) {
	if d.named {
		return d.afterRename, nil
	}
	return d.pathIDMoveDriver.ListFiles(ctx, parentID)
}

func TestNamedMoverSkipsLegacyOldNameCollisionGuard(t *testing.T) {
	drv := &pathIDNamedMoveDriver{pathIDMoveDriver: &pathIDMoveDriver{
		target:      []domain.FileItem{{ID: "/dest/old", Name: "old", IDKind: domain.IDPath}},
		afterRename: []domain.FileItem{{ID: "/dest/new", Name: "new", IDKind: domain.IDPath}},
	}}
	got, err := newPathIDMoveService(drv).MoveAndRenameFile(t.Context(), 1,
		domain.FileItem{ID: "/src/old", Name: "old", IDKind: domain.IDPath}, "src", "dest", "new", true)
	if err != nil || !drv.named || drv.namedName != "new" || got.ID != "/dest/new" {
		t.Fatalf("NamedMover 应直接移动到新名字，不被旧名冲突预检拦住：got=%+v named=%v name=%q err=%v", got, drv.named, drv.namedName, err)
	}
}

func TestMoveAndRenameUsesMovedPathID(t *testing.T) {
	drv := &pathIDMoveDriver{
		afterMove:   []domain.FileItem{{ID: "/dest/old", Name: "old", IDKind: domain.IDPath}},
		afterRename: []domain.FileItem{{ID: "/dest/new", Name: "new", IDKind: domain.IDPath}},
	}
	svc := newPathIDMoveService(drv)
	got, err := svc.MoveAndRenameFile(t.Context(), 1, domain.FileItem{ID: "/src/old", Name: "old", IDKind: domain.IDPath}, "src", "dest", "new", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(drv.renameIDs) != 1 || drv.renameIDs[0] != "/dest/old" || drv.renameName[0] != "new" {
		t.Fatalf("改名应使用移动后的路径 ID：ids=%v names=%v", drv.renameIDs, drv.renameName)
	}
	if got.ID != "/dest/new" || got.Name != "new" {
		t.Fatalf("应返回移动并改名后的文件信息：%+v", got)
	}
}

func TestMoveAndRenameSameDirReturnsRenamedPathID(t *testing.T) {
	drv := &pathIDMoveDriver{
		afterRename: []domain.FileItem{{ID: "/root/dest/new", Name: "new", IDKind: domain.IDPath, IsDir: true}},
	}
	item := domain.FileItem{ID: "/root/dest/old", Name: "old", IDKind: domain.IDPath, IsDir: true}
	got, err := newPathIDMoveService(drv).MoveAndRenameFile(t.Context(), 1, item, "dest", "dest", "new", false)
	if err != nil || got.ID != "/root/dest/new" || got.Name != "new" || !got.IsDir || len(drv.moveIDs) != 0 {
		t.Fatalf("原地改名后应返回新目录信息：got=%+v moves=%v err=%v", got, drv.moveIDs, err)
	}
}

func TestMoveAndRenameRejectsPathCollisionBeforeMove(t *testing.T) {
	drv := &pathIDMoveDriver{
		target: []domain.FileItem{{ID: "/dest/old", Name: "old", IDKind: domain.IDPath}},
	}
	item := domain.FileItem{ID: "/src/old", Name: "old", IDKind: domain.IDPath}
	_, err := newPathIDMoveService(drv).MoveAndRenameFile(t.Context(), 1, item, "src", "dest", "new", false)
	if appErr, ok := domain.AsAppError(err); !ok || appErr.Code != domain.CodeValidation {
		t.Fatalf("目标目录已有原名文件时应报冲突：%v", err)
	}
	if len(drv.moveIDs) != 0 || len(drv.renameIDs) != 0 {
		t.Fatalf("重名时不应移动或改名：moves=%v renames=%v", drv.moveIDs, drv.renameIDs)
	}
}

func TestMoveAndRenameAllowsExistingNewNameToBeOverwritten(t *testing.T) {
	drv := &pathIDNamedMoveDriver{pathIDMoveDriver: &pathIDMoveDriver{
		target:      []domain.FileItem{{ID: "/dest/new", Name: "new", IDKind: domain.IDPath}},
		afterRename: []domain.FileItem{{ID: "/dest/new", Name: "new", IDKind: domain.IDPath}},
	}}
	item := domain.FileItem{ID: "/src/old", Name: "old", IDKind: domain.IDPath}
	got, err := newPathIDMoveService(drv).MoveAndRenameFile(t.Context(), 1, item, "src", "dest", "new", true)
	if err != nil || got.ID != "/dest/new" || got.Name != "new" {
		t.Fatalf("新名字冲突应交给驱动覆盖语义处理：got=%+v err=%v", got, err)
	}
}

func TestSameDirOverwriteUsesNamedMover(t *testing.T) {
	dest := domain.FileItem{ID: "/dest/new", Name: "new", IDKind: domain.IDPath}
	drv := &pathIDNamedMoveDriver{pathIDMoveDriver: &pathIDMoveDriver{
		target: []domain.FileItem{dest}, afterRename: []domain.FileItem{dest},
		renameErr: errors.New("普通改名不允许覆盖"),
	}}
	src := domain.FileItem{ID: "/dest/tmp", Name: "tmp", IDKind: domain.IDPath}
	got, err := newPathIDMoveService(drv).MoveAndRenameFile(t.Context(), 1, src, "dest", "dest", dest.Name, true)
	if err != nil || !drv.overwrite || drv.namedName != dest.Name || got.ID != dest.ID || len(drv.renameIDs) != 0 {
		t.Fatalf("同目录覆盖应直接移动到目标名称：got=%+v overwrite=%v name=%q err=%v", got, drv.overwrite, drv.namedName, err)
	}
}

func TestMoveAndRenameInvalidatesOverwrittenTargetCaches(t *testing.T) {
	drv := &pathIDNamedMoveDriver{pathIDMoveDriver: &pathIDMoveDriver{
		target:      []domain.FileItem{{ID: "/dest/new", Name: "new", IDKind: domain.IDPath}},
		afterRename: []domain.FileItem{{ID: "/dest/new", Name: "new", IDKind: domain.IDPath}},
	}}
	c := cache.NewService(cache.Options{})
	defer c.Close()
	svc := NewService(driverexec.New(pathIDMoveProvider{drv: drv}, nil), c, nil, nil, nil, nil)
	infoKey := cache.FileInfoKey(1, "/dest/new")
	urlKey := cache.DownloadURLKey(1, "/dest/new", "ua")
	c.Set(infoKey, cache.FileInfo{ID: "/dest/new", Size: 1}, time.Hour)
	c.Set(urlKey, ResolvedTestValue{URL: "old"}, time.Hour)
	if _, err := svc.MoveAndRenameFile(t.Context(), 1,
		domain.FileItem{ID: "/src/old", Name: "old", IDKind: domain.IDPath}, "src", "dest", "new", true); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Get(infoKey); ok {
		t.Fatal("覆盖移动后目标文件详情缓存未失效")
	}
	if _, ok := c.Get(urlKey); ok {
		t.Fatal("覆盖移动后目标下载直链缓存未失效")
	}
}

type ResolvedTestValue struct{ URL string }

func TestMoveAndRenameDoesNotRollbackAfterSuccessfulRename(t *testing.T) {
	drv := &pathIDMoveDriver{
		afterMove: []domain.FileItem{{ID: "/dest/old", Name: "old", IDKind: domain.IDPath}},
	}
	item := domain.FileItem{ID: "/src/old", Name: "old", IDKind: domain.IDPath}
	_, err := newPathIDMoveService(drv).MoveAndRenameFile(t.Context(), 1, item, "src", "dest", "new", false)
	if err == nil || len(drv.moveIDs) != 1 || len(drv.renameIDs) != 1 {
		t.Fatalf("改名成功后无法确认新 ID 时应报错且不回滚：moves=%v renames=%v err=%v", drv.moveIDs, drv.renameIDs, err)
	}
}

func TestMoveAndRenameRollsBackUsingMovedPathID(t *testing.T) {
	drv := &pathIDMoveDriver{
		afterMove: []domain.FileItem{{ID: "/dest/old", Name: "old", IDKind: domain.IDPath}},
		renameErr: errors.New("rename failed"),
	}
	svc := newPathIDMoveService(drv)
	_, err := svc.MoveAndRenameFile(t.Context(), 1, domain.FileItem{ID: "/src/old", Name: "old", IDKind: domain.IDPath}, "src", "dest", "new", false)
	if err == nil {
		t.Fatal("改名失败应返回错误")
	}
	if len(drv.moveIDs) != 2 || drv.moveIDs[0] != "/src/old" || drv.moveIDs[1] != "/dest/old" {
		t.Fatalf("回滚应使用移动后的路径 ID：%v", drv.moveIDs)
	}
	if len(drv.moveTarget) != 2 || drv.moveTarget[1] != "src" {
		t.Fatalf("改名失败后应移回原目录：targets=%v", drv.moveTarget)
	}
}

func TestOverwriteStopsWhenBackupNotVisible(t *testing.T) {
	for _, kind := range []domain.IDKind{domain.IDStable, domain.IDPath} {
		drv := &pathIDMoveDriver{target: []domain.FileItem{{Name: "片.mkv", ID: "/dest/片.mkv", IDKind: kind}}}
		src := domain.FileItem{ID: "/src/片.mkv", Name: "片.mkv", IDKind: kind}
		_, err := newPathIDMoveService(drv).MoveAndRenameFile(t.Context(), 1, src, "src", "dest", src.Name, true)
		if errors.Unwrap(err) == nil || len(drv.moveIDs) > 0 || len(drv.renameIDs) == 0 {
			t.Fatalf("未确认备份时不应移动源文件：%v %+v", err, drv)
		}
		if kind == domain.IDStable {
			if len(drv.renameIDs) != 2 || drv.renameIDs[1] != drv.target[0].ID || drv.renameName[1] != src.Name {
				t.Fatalf("应按稳定 ID 还原：%+v", drv)
			}
		} else if len(drv.renameIDs) != 1 || !strings.Contains(err.Error(), drv.renameName[0]) {
			t.Fatalf("不能按旧路径恢复，应返回备份名：%v", err)
		}
	}
}

func TestWebDAVMutationConflicts(t *testing.T) {
	ctx := t.Context()
	for _, op := range []string{"move", "rename", "copy", "fallback", "overwrite", "fallbackNew", "fallbackNested"} {
		t.Run(op, func(t *testing.T) {
			root := t.TempDir()
			if err := os.Mkdir(filepath.Join(root, "dst"), 0700); err != nil {
				t.Fatal(err)
			}
			target := "dst/a"
			if op == "rename" {
				target = "b"
			}
			for name, body := range map[string]string{"a": "new", target: "old"} {
				if name == target && op == "fallbackNew" {
					continue
				}
				if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			handler := &webdav.Handler{FileSystem: webdav.Dir(root), LockSystem: webdav.NewMemLS()}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if op == "fallbackNested" && r.Method == "MKCOL" {
					t.Error("不应在源目录内创建副本")
					w.WriteHeader(http.StatusForbidden)
					return
				}
				if strings.HasPrefix(op, "fallback") && r.Method == "COPY" {
					w.WriteHeader(405)
					return
				}
				if r.Method == "PUT" && r.Header.Get("If-None-Match") != "*" {
					t.Error("流式复制缺少防覆盖条件")
				}
				handler.ServeHTTP(w, r)
			}))
			defer srv.Close()
			drv := wd.New()
			*drv.GetAddition().(*wd.Addition) = wd.Addition{Address: srv.URL, Username: "mock", Password: "mock"}
			if err := drv.Init(ctx); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = drv.Drop(ctx) }()
			svc := newPathIDMoveService(drv)
			var err error
			switch op {
			case "fallbackNested":
				for _, dst := range []string{"/dst", "/dst/child"} {
					err = svc.CopyFiles(ctx, 1, []string{"/dst"}, dst)
					if ae, ok := domain.AsAppError(err); !ok || ae.Code != domain.CodeValidation {
						t.Errorf("复制到 %s 应被拒绝，实际 %v", dst, err)
					}
				}
				return
			case "rename":
				err = svc.RenameFile(ctx, 1, "/a", "b", "/")
			case "move":
				err = svc.MoveFiles(ctx, 1, []string{"/a"}, "/dst", "/")
			case "overwrite":
				_, err = svc.MoveAndRenameFile(ctx, 1, domain.FileItem{ID: "/a", Name: "a", IDKind: domain.IDPath}, "/", "/dst", "a", true)
			default:
				err = svc.CopyFiles(ctx, 1, []string{"/a"}, "/dst")
			}
			want := "old"
			if op == "overwrite" || op == "fallbackNew" {
				want = "new"
				if err != nil {
					t.Fatal(err)
				}
			} else if ae, ok := domain.AsAppError(err); !ok || ae.Code != domain.CodeValidation {
				t.Errorf("应报告同名冲突，实际 %v", err)
			}
			if got, err := os.ReadFile(filepath.Join(root, target)); err != nil || string(got) != want {
				t.Fatalf("目标内容 %q，期望 %q，错误 %v", got, want, err)
			}
		})
	}
}
