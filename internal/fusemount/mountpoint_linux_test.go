//go:build linux

package fusemount

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRemoveEmptyDirOnlyRemovesDirectory(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := removeEmptyDir(file); err == nil {
		t.Fatal("普通文件不能被目录删除调用删掉")
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("普通文件应保留：%v", err)
	}
	dir := filepath.Join(root, "empty")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := removeEmptyDir(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("空目录应被删除：%v", err)
	}
}

func TestVerifyMountPointOwner(t *testing.T) {
	mountInfo := []byte("36 35 0:34 / /run/media/litepan rw,nosuid - fuse.litepan-1 litepan:影片 rw,user_id=0\n" +
		"37 36 8:1 / /mnt/other rw - ext4 /dev/sda1 rw\n")
	if err := verifyMountPointOwner(mountInfo, "/run/media/litepan", "影片", 1); err != nil {
		t.Fatalf("LitePan 自己的挂载应允许强卸：%v", err)
	}
	if err := verifyMountPointOwner(mountInfo, "/mnt/other", "影片", 1); err == nil {
		t.Fatal("其他程序的挂载点必须拒绝强卸")
	}
	if err := verifyMountPointOwner(mountInfo, "/run/media/not-mounted", "影片", 1); err != nil {
		t.Fatalf("没有挂载记录时不应阻止后续清理：%v", err)
	}
	if err := verifyMountPointOwner(mountInfo, "/run/media/litepan", "影片", 2); err == nil {
		t.Fatal("另一个 LitePan 实例的挂载点不能按路径强卸")
	}
}
