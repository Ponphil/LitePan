//go:build fuse

package fuse

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"

	localfs "litepan/drivers/LocalFs"
	"litepan/internal/core/driverexec"
	"litepan/internal/domain"
	"litepan/internal/file"
	"litepan/internal/upload"
)

type recordingUploadManager struct {
	tempDir   string
	params    []upload.CreateParams
	renamed   []string
	deleted   []string
	tasks     map[string]*upload.Task
	deleteErr error
}

func (m *recordingUploadManager) Create(_ context.Context, params upload.CreateParams) (*upload.Task, error) {
	m.params = append(m.params, params)
	return &upload.Task{TaskID: "empty-upload"}, nil
}

func (m *recordingUploadManager) TempDir() string { return m.tempDir }

func (m *recordingUploadManager) TempRegistry() *upload.TempRegistry { return nil }

func (m *recordingUploadManager) RenameTask(_ context.Context, taskID, newName, _ string, _ string) (bool, error) {
	if task := m.tasks[taskID]; task == nil || (task.Status != upload.StatusPending && task.Status != upload.StatusPaused) {
		return false, nil
	}
	m.renamed = append(m.renamed, taskID+":"+newName)
	return true, nil
}

func (m *recordingUploadManager) Delete(_ context.Context, taskID string, _ bool) (bool, error) {
	m.deleted = append(m.deleted, taskID)
	if m.deleteErr != nil {
		return false, m.deleteErr
	}
	return true, nil
}

func (m *recordingUploadManager) Get(_ context.Context, taskID string) (*upload.Task, bool) {
	task, ok := m.tasks[taskID]
	return task, ok
}

func TestStagingUploadFlushQueuesEmptyFile(t *testing.T) {
	tmp, err := os.CreateTemp(t.TempDir(), "empty-*")
	if err != nil {
		t.Fatalf("创建空文件失败: %v", err)
	}
	manager := &recordingUploadManager{tempDir: t.TempDir()}
	handle := &stagingUploadHandle{
		node:      &stagingFile{},
		uploads:   manager,
		accountID: 1,
		parentID:  "root",
		fileName:  "empty.txt",
		tempPath:  tmp.Name(),
		file:      tmp,
		flags:     syscall.O_WRONLY,
	}
	t.Cleanup(func() { _ = handle.Release(context.Background()) })

	if errno := handle.Flush(context.Background()); errno != 0 {
		t.Fatalf("空文件 Flush 不应失败，errno=%v", errno)
	}
	if len(manager.params) != 1 {
		t.Fatalf("期望创建一个上传任务，实际 %d", len(manager.params))
	}
	if manager.params[0].TotalBytes != 0 {
		t.Fatalf("空文件任务大小应为 0，实际 %d", manager.params[0].TotalBytes)
	}
}

func TestStagingRenameUpdatesNodeAndTask(t *testing.T) {
	manager := &recordingUploadManager{tasks: map[string]*upload.Task{"task-1": {Status: upload.StatusPending}}}
	mount := &domain.FuseMount{ID: 1, AccountID: 1}
	dir := &cloudDir{
		b: &backend{deps: Deps{}, mount: mount},
		item: domain.FileItem{
			ID:    "parent-id",
			Name:  "dir",
			IsDir: true,
		},
	}
	st := &stagingFile{
		b:           dir.b,
		name:        "movie.tmp",
		tempPath:    t.TempDir() + "/movie.tmp",
		uploads:     manager,
		taskID:      "task-1",
		parentID:    "parent-id",
		displayPath: "dir",
	}

	if errno := dir.renameStaging(context.Background(), st, dir, "movie.mp4"); errno != 0 {
		t.Fatalf("renameStaging 不应失败，errno=%v", errno)
	}
	if st.name != "movie.mp4" {
		t.Fatalf("节点名应更新为 movie.mp4，实际 %q", st.name)
	}
	if len(manager.renamed) != 1 || manager.renamed[0] != "task-1:movie.mp4" {
		t.Fatalf("应联动更新上传任务名，实际 %v", manager.renamed)
	}
}

func TestStagingUnlinkFailureKeepsTempFile(t *testing.T) {
	manager := &recordingUploadManager{tempDir: t.TempDir(), deleteErr: errors.New("worker busy")}
	dir := &cloudDir{b: &backend{deps: Deps{}, mount: &domain.FuseMount{ID: 1, AccountID: 1}}}
	tempPath := filepath.Join(t.TempDir(), "movie.tmp")
	if err := os.WriteFile(tempPath, []byte("pending upload"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := &stagingFile{b: dir.b, name: "movie.tmp", tempPath: tempPath, uploads: manager, taskID: "task-1"}
	if errno := dir.unlinkStaging(st); errno == 0 {
		t.Fatal("取消上传任务失败时 unlinkStaging 不应报告成功")
	}
	if _, err := os.Stat(tempPath); err != nil {
		t.Fatalf("取消上传任务失败时应保留临时文件：%v", err)
	}
}

func TestStagingUnlinkCancelsTask(t *testing.T) {
	manager := &recordingUploadManager{tempDir: t.TempDir()}
	mount := &domain.FuseMount{ID: 1, AccountID: 1}
	dir := &cloudDir{b: &backend{deps: Deps{}, mount: mount}}
	st := &stagingFile{
		b:        dir.b,
		name:     "movie.tmp",
		tempPath: t.TempDir() + "/movie.tmp",
		uploads:  manager,
		taskID:   "task-1",
	}

	if errno := dir.unlinkStaging(st); errno != 0 {
		t.Fatalf("unlinkStaging 不应失败，errno=%v", errno)
	}
	if len(manager.deleted) != 1 || manager.deleted[0] != "task-1" {
		t.Fatalf("应取消上传任务，实际 %v", manager.deleted)
	}
}

func newStagingRetireTestDir(t *testing.T, manager *recordingUploadManager) (*cloudDir, string) {
	t.Helper()
	ctx := t.Context()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "movie.mkv"), []byte("uploaded"), 0o644); err != nil {
		t.Fatal(err)
	}
	drv := localfs.New()
	drv.GetAddition().(*localfs.Addition).RootPath = root
	if err := drv.Init(ctx); err != nil {
		t.Fatal(err)
	}
	files := file.NewService(driverexec.New(renameProvider{drv}, nil), nil, nil, nil, nil, nil)
	dir := &cloudDir{
		b: &backend{
			mount: &domain.FuseMount{ID: 1, AccountID: 1},
			deps:  Deps{Files: files, Uploads: manager},
		},
		item: domain.FileItem{ID: root, IsDir: true, IDKind: domain.IDPath},
	}
	fs.NewNodeFS(dir, &fs.Options{})
	st := &stagingFile{
		b:           dir.b,
		name:        "movie.mkv",
		tempPath:    filepath.Join(root, ".fuse-staging-movie.mkv"),
		uploads:     manager,
		taskID:      "task-1",
		parentID:    root,
		displayPath: "",
	}
	child := dir.NewPersistentInode(ctx, st, fs.StableAttr{Mode: fuse.S_IFREG})
	if !dir.AddChild("movie.mkv", child, false) {
		t.Fatal("加入 staging 节点失败")
	}
	return dir, root
}

func TestCompletedStagingRetiresForLookupAndRemoteUnlink(t *testing.T) {
	ctx := t.Context()
	manager := &recordingUploadManager{tasks: map[string]*upload.Task{
		"task-1": {TaskID: "task-1", Status: upload.StatusSuccess},
	}}
	dir, root := newStagingRetireTestDir(t, manager)
	got, errno := dir.Lookup(ctx, "movie.mkv", &fuse.EntryOut{})
	if errno != 0 {
		t.Fatalf("上传完成后 Lookup 失败：%v", errno)
	}
	if _, ok := got.Operations().(*cloudFile); !ok {
		t.Fatalf("上传完成后应返回远端 cloudFile，实际 %T", got.Operations())
	}
	dir.AddChild("movie.mkv", got, false)
	if errno := dir.Unlink(ctx, "movie.mkv"); errno != 0 {
		t.Fatalf("上传完成后 Unlink 应删除远端文件：%v", errno)
	}
	if _, err := os.Stat(filepath.Join(root, "movie.mkv")); !os.IsNotExist(err) {
		t.Fatalf("远端文件未被删除：%v", err)
	}
	if len(manager.deleted) != 0 {
		t.Fatalf("成功后 Unlink 不应再取消已完成上传任务：%v", manager.deleted)
	}
}

func TestStagingAfterTaskHistoryCleared(t *testing.T) {
	ctx := t.Context()
	manager := &recordingUploadManager{}
	t.Run("有远端文件", func(t *testing.T) {
		dir, root := newStagingRetireTestDir(t, manager)
		if errno := dir.Unlink(ctx, "movie.mkv"); errno != 0 {
			t.Fatal(errno)
		}
		if _, err := os.Stat(filepath.Join(root, "movie.mkv")); !os.IsNotExist(err) || len(manager.deleted) != 0 {
			t.Fatalf("应删除远端文件：%v %v", err, manager.deleted)
		}
	})
	t.Run("远端已有文件且临时文件仍在", func(t *testing.T) {
		dir, root := newStagingRetireTestDir(t, manager)
		st := dir.GetChild("movie.mkv").Operations().(*stagingFile)
		if err := os.WriteFile(st.tempPath, []byte("pending"), 0600); err != nil {
			t.Fatal(err)
		}
		got, errno := dir.Lookup(ctx, "movie.mkv", &fuse.EntryOut{})
		if errno != 0 {
			t.Fatal(errno)
		}
		if _, ok := got.Operations().(*cloudFile); !ok {
			t.Fatalf("远端已有文件时应退役 staging，实际 %T", got.Operations())
		}
		if _, err := os.Stat(st.tempPath); !os.IsNotExist(err) {
			t.Fatalf("退役 staging 后应清理本地临时文件：%v", err)
		}
		if errno := dir.Unlink(ctx, "movie.mkv"); errno != 0 {
			t.Fatal(errno)
		}
		if _, err := os.Stat(filepath.Join(root, "movie.mkv")); !os.IsNotExist(err) || len(manager.deleted) != 0 {
			t.Fatalf("应删除远端文件且不再取消已失效任务：%v %v", err, manager.deleted)
		}
	})
	t.Run("临时文件仍在", func(t *testing.T) {
		dir, root := newStagingRetireTestDir(t, manager)
		if err := os.Remove(filepath.Join(root, "movie.mkv")); err != nil {
			t.Fatal(err)
		}
		st := dir.GetChild("movie.mkv")
		if err := os.WriteFile(st.Operations().(*stagingFile).tempPath, []byte("pending"), 0600); err != nil {
			t.Fatal(err)
		}
		if got, errno := dir.Lookup(ctx, "movie.mkv", &fuse.EntryOut{}); errno != 0 || got != st {
			t.Fatalf("应保留临时节点：%v", errno)
		}
		if errno := dir.Rename(ctx, "movie.mkv", dir, "new.mkv", 0); errno != syscall.EBUSY || st.Operations().(*stagingFile).name != "movie.mkv" {
			t.Fatalf("上传记录已清理，临时节点不能虚报改名成功：%v", errno)
		}
	})
	t.Run("两端均不存在", func(t *testing.T) {
		dir, root := newStagingRetireTestDir(t, manager)
		if err := os.Remove(filepath.Join(root, "movie.mkv")); err != nil {
			t.Fatal(err)
		}
		if _, errno := dir.Lookup(ctx, "movie.mkv", &fuse.EntryOut{}); errno != syscall.ENOENT {
			t.Fatalf("不能返回失效节点：%v", errno)
		}
	})
}

func TestPendingStagingStillWinsLookup(t *testing.T) {
	manager := &recordingUploadManager{tasks: map[string]*upload.Task{
		"task-1": {TaskID: "task-1", Status: upload.StatusRunning},
	}}
	dir, _ := newStagingRetireTestDir(t, manager)
	got, errno := dir.Lookup(t.Context(), "movie.mkv", &fuse.EntryOut{})
	if errno != 0 {
		t.Fatalf("上传中 Lookup 失败：%v", errno)
	}
	if _, ok := got.Operations().(*stagingFile); !ok {
		t.Fatalf("上传未完成时应继续返回 staging，实际 %T", got.Operations())
	}
}
