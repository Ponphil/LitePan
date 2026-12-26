//go:build fuse

package fuse

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"

	localfs "litepan/drivers/LocalFs"
	"litepan/internal/core/driverexec"
	"litepan/internal/domain"
	"litepan/internal/driver"
	"litepan/internal/file"
	"litepan/internal/playback"
)

type renameProvider struct{ driver.Driver }

func (p renameProvider) Get(context.Context, int64) (driver.Driver, error) { return p.Driver, nil }

func TestRenameWhileReadingCachedNodes(t *testing.T) {
	ctx, base := t.Context(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "old", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "old", "sub", "a"), []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	drv := localfs.New()
	drv.GetAddition().(*localfs.Addition).RootPath = base
	if err := drv.Init(ctx); err != nil {
		t.Fatal(err)
	}
	exec := driverexec.New(renameProvider{drv}, nil)
	root := &cloudDir{
		b: &backend{
			mount: &domain.FuseMount{ID: 1, AccountID: 1},
			deps: Deps{
				Files:    file.NewService(exec, nil, nil, nil, nil, nil),
				Playback: playback.NewService(exec, nil),
			},
		},
		item: domain.FileItem{ID: base, IsDir: true, IDKind: domain.IDPath},
	}
	fs.NewNodeFS(root, &fs.Options{})
	lookup := func(parent *cloudDir, name string) fs.InodeEmbedder {
		t.Helper()
		child, errno := parent.Lookup(ctx, name, &fuse.EntryOut{})
		if errno != 0 || !parent.AddChild(name, child, false) {
			t.Fatalf("查找 %q 失败，errno=%v", name, errno)
		}
		return child.Operations()
	}
	dir := lookup(root, "old").(*cloudDir)
	sub := lookup(dir, "sub").(*cloudDir)
	f := lookup(sub, "a").(*cloudFile)
	st := &stagingFile{b: root.b, parentID: sub.id(), displayPath: "old/sub"}
	sub.AddChild("tmp", sub.NewPersistentInode(ctx, st, fs.StableAttr{Mode: fuse.S_IFREG}), false)

	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				dir.Getattr(ctx, nil, &fuse.AttrOut{})
				dir.Lookup(ctx, "sub", &fuse.EntryOut{})
				f.Getattr(ctx, nil, &fuse.AttrOut{})
			}
		}
	}()
	defer func() { close(stop); <-done }()

	// 模拟 go-fuse 在 Rename 成功后执行的内存节点迁移。
	rename := func(parent *cloudDir, from, to string) {
		t.Helper()
		if errno := parent.Rename(ctx, from, parent, to, 0); errno != 0 || !parent.MvChild(from, &parent.Inode, to, true) {
			t.Fatalf("改名 %q 到 %q 失败，errno=%v", from, to, errno)
		}
	}
	rename(root, "old", "new")
	if sub.id() != filepath.Join(base, "new", "sub") || st.parentID != sub.id() || st.displayPath != "new/sub" {
		t.Fatalf("子目录和暂存文件目标未同步：%q、%q、%q", sub.id(), st.parentID, st.displayPath)
	}
	rename(sub, "a", "b")
	h, _, errno := f.Open(ctx, 0)
	if errno != 0 {
		t.Fatalf("改名后打开文件失败，errno=%v", errno)
	}
	defer h.(*remoteHandle).Release(ctx)
	if result, errno := f.Read(ctx, h, make([]byte, 4), 0); errno != 0 || result.Size() != 4 {
		t.Fatalf("改名后读取失败，errno=%v", errno)
	}
}
