package fusemount

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"litepan/internal/domain"
)

type fuseMountRepoStub struct {
	domain.FuseMountRepository
	mounts     map[int64]*domain.FuseMount
	listCalls  int
	updateErrs error
}

func (r *fuseMountRepoStub) Get(_ context.Context, id int64) (*domain.FuseMount, error) {
	m := r.mounts[id]
	if m == nil {
		return nil, domain.Errorf(domain.CodeNotFound, "FUSE 挂载点不存在")
	}
	copy := *m
	return &copy, nil
}

func (r *fuseMountRepoStub) List(context.Context) ([]*domain.FuseMount, error) {
	r.listCalls++
	out := make([]*domain.FuseMount, 0, len(r.mounts))
	for _, m := range r.mounts {
		copy := *m
		out = append(out, &copy)
	}
	return out, nil
}

func (r *fuseMountRepoStub) Update(_ context.Context, m *domain.FuseMount) error {
	if r.updateErrs != nil {
		return r.updateErrs
	}
	copy := *m
	r.mounts[m.ID] = &copy
	return nil
}

func (r *fuseMountRepoStub) UpdateRuntime(_ context.Context, id int64, state, lastError string) error {
	if m := r.mounts[id]; m != nil {
		m.State = state
		m.LastError = lastError
	}
	return nil
}

func (r *fuseMountRepoStub) MountPointTaken(_ context.Context, mountPoint string, excludeID int64) (bool, error) {
	for id, m := range r.mounts {
		if id != excludeID && m.MountPoint == mountPoint {
			return true, nil
		}
	}
	return false, nil
}

type fuseMountManagerStub struct {
	mountCalls   []int64
	unmountCalls []int64
}

func (m *fuseMountManagerStub) Mount(_ context.Context, mount *domain.FuseMount) error {
	m.mountCalls = append(m.mountCalls, mount.ID)
	return nil
}

func (m *fuseMountManagerStub) Unmount(_ context.Context, id int64) error {
	m.unmountCalls = append(m.unmountCalls, id)
	return nil
}

type fuseConfigRepoStub struct {
	values   map[string]string
	setCalls []string
}

func (r *fuseConfigRepoStub) Get(_ context.Context, key string) (string, bool, error) {
	v, ok := r.values[key]
	return v, ok, nil
}

func (r *fuseConfigRepoStub) Set(_ context.Context, key, value string) error {
	r.setCalls = append(r.setCalls, key)
	if r.values == nil {
		r.values = map[string]string{}
	}
	r.values[key] = value
	return nil
}

func (r *fuseConfigRepoStub) All(context.Context) (map[string]string, error) {
	out := make(map[string]string, len(r.values))
	for k, v := range r.values {
		out[k] = v
	}
	return out, nil
}

func fuseTestMount(id int64, name, mountPoint, state string) *domain.FuseMount {
	return &domain.FuseMount{
		ID: id, Name: name, AccountID: 1, RootItemID: "root",
		MountPoint: mountPoint, Enabled: true, AutoMount: true, State: state,
	}
}

func TestUpdateRejectsDuplicateMountPointBeforeUnmount(t *testing.T) {
	root := t.TempDir()
	one := fuseTestMount(1, "one", filepath.Join(root, "one"), domain.FuseStateMounted)
	two := fuseTestMount(2, "two", filepath.Join(root, "two"), domain.FuseStateMounted)
	repo := &fuseMountRepoStub{mounts: map[int64]*domain.FuseMount{1: one, 2: two}}
	svc := New(Options{Repo: repo})
	mgr := &fuseMountManagerStub{}
	svc.mgr = mgr

	input := *one
	input.MountPoint = two.MountPoint
	if _, err := svc.Update(t.Context(), &input); err == nil || !strings.Contains(err.Error(), "挂载点") {
		t.Fatalf("重复挂载点应在卸载前被拒绝，得到 %v", err)
	}
	if len(mgr.unmountCalls) != 0 {
		t.Fatalf("校验失败前不应卸载旧挂载：%v", mgr.unmountCalls)
	}
	if repo.mounts[1].State != domain.FuseStateMounted {
		t.Fatalf("旧挂载状态应保持不变：%q", repo.mounts[1].State)
	}
}

func TestUpdateValidatesSourceBeforeUnmount(t *testing.T) {
	root := t.TempDir()
	mount := fuseTestMount(1, "one", filepath.Join(root, "one"), domain.FuseStateMounted)
	repo := &fuseMountRepoStub{mounts: map[int64]*domain.FuseMount{1: mount}}
	svc := New(Options{Repo: repo})
	mgr := &fuseMountManagerStub{}
	svc.mgr = mgr

	input := *mount
	input.RootItemID = "missing-root"
	if _, err := svc.Update(t.Context(), &input); err == nil {
		t.Fatal("文件服务未就绪时更新应失败")
	}
	if len(mgr.unmountCalls) != 0 {
		t.Fatalf("源目录校验失败前不应卸载旧挂载：%v", mgr.unmountCalls)
	}
}

func TestSetConfigValidatesMountRootBeforeChangingState(t *testing.T) {
	repo := &fuseMountRepoStub{mounts: map[int64]*domain.FuseMount{}}
	cfg := &fuseConfigRepoStub{values: map[string]string{KeyEnabled: "true"}}
	svc := New(Options{Repo: repo, Configs: cfg})
	mgr := &fuseMountManagerStub{}
	svc.mgr = mgr

	bad := "relative/path"
	if err := svc.SetConfig(t.Context(), false, &bad); err == nil {
		t.Fatal("相对挂载根目录应被拒绝")
	}
	if len(cfg.setCalls) != 0 || repo.listCalls != 0 || len(mgr.unmountCalls) != 0 {
		t.Fatalf("校验失败不应先关闭服务或卸载挂载：set=%v list=%d unmount=%v", cfg.setCalls, repo.listCalls, mgr.unmountCalls)
	}
}

func TestReclaimMountPointRejectsFileAndNonEmptyDir(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := reclaimMountPoint(file); err == nil {
		t.Fatal("普通文件不应被当作可清理挂载点")
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("普通文件不应被删除：%v", err)
	}

	nonEmpty := filepath.Join(root, "non-empty")
	if err := os.Mkdir(nonEmpty, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nonEmpty, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := reclaimMountPoint(nonEmpty); err == nil {
		t.Fatal("非空目录不应被当作可清理挂载点")
	}
	if _, err := os.Stat(filepath.Join(nonEmpty, "keep.txt")); err != nil {
		t.Fatalf("非空目录的内容不应被删除：%v", err)
	}

	target := filepath.Join(root, "target")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := reclaimMountPoint(link); err == nil {
		t.Fatal("符号链接不应被当作可清理挂载点")
	}
}

func TestUnmountAllSkipsInactiveMountRecord(t *testing.T) {
	root := t.TempDir()
	mount := fuseTestMount(1, "old", filepath.Join(root, "old"), domain.FuseStateUnmounted)
	repo := &fuseMountRepoStub{mounts: map[int64]*domain.FuseMount{1: mount}}
	svc := New(Options{Repo: repo})
	mgr := &fuseMountManagerStub{}
	svc.mgr = mgr
	if err := svc.UnmountAll(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(mgr.unmountCalls) != 0 {
		t.Fatalf("已停用的历史记录不应按路径强制卸载：%v", mgr.unmountCalls)
	}
}
