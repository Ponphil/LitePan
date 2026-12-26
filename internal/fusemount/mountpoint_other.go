//go:build !linux

package fusemount

import (
	"os"
	"path/filepath"
)

func reclaimMountPoint(mountPoint string) error {
	mountPoint = filepath.Clean(mountPoint)
	if mountPoint == "" || mountPoint == "/" {
		return nil
	}
	return removeEmptyMountPointDir(mountPoint)
}

func forceReleaseMountPoint(mountPoint, _ string, _ int64) error {
	_ = mountPoint
	return nil
}

func checkMountPointOwner(string, string, int64) error {
	return nil
}

func removeMountPointDir(mountPoint string) error {
	return reclaimMountPoint(mountPoint)
}

func removeEmptyDir(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
