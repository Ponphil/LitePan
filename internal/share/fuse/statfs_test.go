//go:build fuse

package fuse

import (
	"errors"
	"syscall"
	"testing"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"

	"litepan/internal/domain"
)

func TestMountRootInode(t *testing.T) {
	mount := &domain.FuseMount{ID: 7, AccountID: 3}
	root := &cloudDir{b: &backend{mount: mount}}
	raw := fs.NewNodeFS(root, mountOptions(mount))
	in := fuse.GetAttrIn{InHeader: fuse.InHeader{NodeId: fuse.FUSE_ROOT_ID}}
	var out fuse.AttrOut
	if status := raw.GetAttr(nil, &in, &out); status != fuse.OK {
		t.Fatalf("读取挂载根目录属性失败，返回 %v", status)
	}
	if out.Ino != fuse.FUSE_ROOT_ID {
		t.Fatalf("根目录 inode 为 %d，期望 %d", out.Ino, fuse.FUSE_ROOT_ID)
	}
}

func TestVirtualStatfsReportsWritableCapacity(t *testing.T) {
	var out fuse.StatfsOut
	fillVirtualStatfs(&out)

	wantBlocks := virtualCapacityBytes / uint64(virtualBlockSize)
	if out.Blocks != wantBlocks || out.Bfree != wantBlocks || out.Bavail != wantBlocks {
		t.Fatalf("虚拟容量不正确: %+v", out)
	}
	if out.Bsize != virtualBlockSize || out.Frsize != virtualBlockSize {
		t.Fatalf("虚拟块大小不正确: %+v", out)
	}
	if out.Files == 0 || out.Ffree == 0 || out.NameLen != 255 {
		t.Fatalf("虚拟文件系统信息不完整: %+v", out)
	}
}

func TestErrnoForPreservesDiskFull(t *testing.T) {
	if got := errnoFor(errors.Join(errors.New("write failed"), syscall.ENOSPC)); got != syscall.ENOSPC {
		t.Fatalf("磁盘写满应保留 ENOSPC，实际 %v", got)
	}
	if got := errnoFor(errors.Join(errors.New("quota exceeded"), syscall.EDQUOT)); got != syscall.EDQUOT {
		t.Fatalf("配额不足应保留 EDQUOT，实际 %v", got)
	}
}
