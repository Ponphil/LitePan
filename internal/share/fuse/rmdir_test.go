//go:build fuse

package fuse

import (
	"context"
	"syscall"
	"testing"

	"litepan/internal/core/driverexec"
	"litepan/internal/domain"
	"litepan/internal/driver"
	"litepan/internal/file"
)

type rmdirTestDriver struct {
	driver.Driver
	children map[string][]domain.FileItem
	deleted  []string
}

func (d *rmdirTestDriver) Get(context.Context, int64) (driver.Driver, error) { return d, nil }

func (d *rmdirTestDriver) ListFiles(_ context.Context, parentID string) ([]domain.FileItem, error) {
	return d.children[parentID], nil
}

func (d *rmdirTestDriver) DeleteFiles(_ context.Context, fileIDs []string) error {
	d.deleted = append(d.deleted, fileIDs...)
	return nil
}

func newRmdirTestDir(t *testing.T, drv *rmdirTestDriver) *cloudDir {
	t.Helper()
	files := file.NewService(driverexec.New(drv, nil), nil, nil, nil, nil, nil)
	return &cloudDir{
		b: &backend{
			deps:  Deps{Files: files},
			mount: &domain.FuseMount{ID: 1, AccountID: 1},
		},
		item: domain.FileItem{ID: "parent", IsDir: true},
	}
}

func TestRmdirOnlyDeletesEmptyDirectory(t *testing.T) {
	tests := []struct {
		name    string
		childID string
		remote  []domain.FileItem
		want    syscall.Errno
	}{
		{name: "空目录允许删除", childID: "empty-id", remote: nil, want: 0},
		{name: "非空目录返回 ENOTEMPTY", childID: "full-id", remote: []domain.FileItem{{ID: "file", Name: "file.mkv"}}, want: syscall.ENOTEMPTY},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			drv := &rmdirTestDriver{children: map[string][]domain.FileItem{
				"parent":   {{ID: tt.childID, Name: "dir", IsDir: true}},
				tt.childID: tt.remote,
			}}
			dir := newRmdirTestDir(t, drv)
			if errno := dir.Rmdir(context.Background(), "dir"); errno != tt.want {
				t.Fatalf("Rmdir errno = %v，期望 %v", errno, tt.want)
			}
			if tt.want == 0 && len(drv.deleted) != 1 {
				t.Fatalf("空目录删除请求数 = %d，期望 1", len(drv.deleted))
			}
			if tt.want != 0 && len(drv.deleted) != 0 {
				t.Fatalf("非空目录不应发送删除请求，实际 %v", drv.deleted)
			}
		})
	}
}

func TestNormalizeChildNameKeepsTrailingSpace(t *testing.T) {
	got, errno := normalizeChildName("电影 ")
	if errno != 0 || got != "电影 " {
		t.Fatalf("文件名应保留尾空格：%q errno=%v", got, errno)
	}
	if _, errno := normalizeChildName(" \t"); errno != syscall.EINVAL {
		t.Fatalf("空白文件名仍应拒绝，得到 errno=%v", errno)
	}
}

func TestRmdirSelectsExactTrailingSpaceDirectory(t *testing.T) {
	drv := &rmdirTestDriver{children: map[string][]domain.FileItem{
		"parent": {
			{ID: "plain", Name: "电影", IsDir: true},
			{ID: "space", Name: "电影 ", IsDir: true},
		},
	}}
	dir := newRmdirTestDir(t, drv)
	if errno := dir.Rmdir(context.Background(), "电影 "); errno != 0 {
		t.Fatalf("Rmdir errno = %v", errno)
	}
	if len(drv.deleted) != 1 || drv.deleted[0] != "space" {
		t.Fatalf("应只删除名称完全匹配「电影 」的目录，实际 %#v", drv.deleted)
	}
}
