package dav

import (
	"os"

	"litepan/internal/upload"
)

func (fs *FileSystem) createWebDAVTempFile() (*os.File, func(), error) {
	dir := upload.TempDir(fs.dataDir)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, nil, err
	}
	f, err := os.CreateTemp(dir, "webdav_*")
	if err != nil {
		return nil, nil, err
	}
	path := f.Name()
	untrack := func() {}
	if fs.tempRegistry != nil {
		untrack = fs.tempRegistry.Track(path)
	}
	release := func() {
		untrack()
		_ = os.Remove(path)
	}
	return f, release, nil
}
