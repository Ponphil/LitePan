//go:build fuse

package fusemount

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"litepan/internal/core/driverexec"
	"litepan/internal/domain"
	"litepan/internal/driver"
	"litepan/internal/file"
)

type fuseFileTestDriver struct{}

func (*fuseFileTestDriver) Config() driver.Config      { return driver.Config{Name: "test"} }
func (*fuseFileTestDriver) GetAddition() any           { return &struct{}{} }
func (*fuseFileTestDriver) Init(context.Context) error { return nil }
func (*fuseFileTestDriver) Drop(context.Context) error { return nil }
func (*fuseFileTestDriver) Ping(context.Context) error { return nil }
func (*fuseFileTestDriver) ListFiles(context.Context, string) ([]domain.FileItem, error) {
	return nil, nil
}
func (*fuseFileTestDriver) GetFileInfo(_ context.Context, id string) (*domain.FileItem, error) {
	return &domain.FileItem{ID: id, Name: "源目录", IsDir: true}, nil
}

type fuseFileTestProvider struct{ drv driver.Driver }

func (p fuseFileTestProvider) Get(context.Context, int64) (driver.Driver, error) { return p.drv, nil }

func newFuseUpdateTestService(t *testing.T, repo domain.FuseMountRepository) (*Service, *fuseMountManagerStub) {
	t.Helper()
	oldRoot := MountRoot
	MountRoot = t.TempDir()
	t.Cleanup(func() { MountRoot = oldRoot })

	files := file.NewService(driverexec.New(fuseFileTestProvider{drv: &fuseFileTestDriver{}}, nil), nil, nil, nil, nil, nil)
	svc := New(Options{
		Repo:    repo,
		Configs: &fuseConfigRepoStub{values: map[string]string{KeyEnabled: "true"}},
		Files:   files,
	})
	mgr := &fuseMountManagerStub{}
	svc.mgr = mgr
	return svc, mgr
}

func TestUpdateSameMountPointRemounts(t *testing.T) {
	mount := fuseTestMount(1, "one", "", domain.FuseStateMounted)
	mount.RootPath = "电影"
	repo := &fuseMountRepoStub{mounts: map[int64]*domain.FuseMount{1: mount}}
	svc, mgr := newFuseUpdateTestService(t, repo)
	// 让挂载点落在测试用的 MountRoot 下。
	mount.MountPoint = filepath.Join(MountRoot, "one")
	repo.mounts[1] = mount

	input := *mount
	input.Name = "renamed"
	updated, err := svc.Update(t.Context(), &input)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Name != "renamed" || updated.State != domain.FuseStateMounted {
		t.Fatalf("更新后应重新挂载新配置：%+v", updated)
	}
	if len(mgr.mountCalls) != 1 || len(mgr.unmountCalls) == 0 {
		t.Fatalf("应先卸载再挂载：mount=%v unmount=%v", mgr.mountCalls, mgr.unmountCalls)
	}
}

func TestUpdateDoesNotRollbackAfterPostUnmountFailure(t *testing.T) {
	mount := fuseTestMount(1, "one", "", domain.FuseStateMounted)
	mount.RootPath = "电影"
	repo := &fuseMountRepoStub{mounts: map[int64]*domain.FuseMount{1: mount}}
	svc, mgr := newFuseUpdateTestService(t, repo)
	mount.MountPoint = filepath.Join(MountRoot, "one")
	repo.mounts[1] = mount
	repo.updateErrs = errors.New("save failed")

	input := *mount
	input.Name = "renamed"
	if _, err := svc.Update(t.Context(), &input); err == nil || !strings.Contains(err.Error(), "保存挂载配置失败") {
		t.Fatalf("保存失败时应返回错误，得到 %v", err)
	}
	stored := repo.mounts[1]
	if stored.Name != "one" || stored.State != domain.FuseStateUnmounted || len(mgr.mountCalls) != 0 || len(mgr.unmountCalls) == 0 {
		t.Fatalf("卸载后保存失败不再自动回滚旧挂载：mount=%+v mountCalls=%v unmountCalls=%v", stored, mgr.mountCalls, mgr.unmountCalls)
	}
}
