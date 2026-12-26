package upload

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"litepan/internal/core/driverexec"
	"litepan/internal/domain"
	"litepan/internal/driver"
	"litepan/internal/file"
	"litepan/internal/playback"
)

type localPathDownloadDriver struct {
	rangeDownloadDriver
	path string
}

func (d *localPathDownloadDriver) ResolveDownload(context.Context, driver.DownloadRequest) (*domain.DownloadInfo, error) {
	return &domain.DownloadInfo{LocalPath: d.path, Size: d.size, ForceProxy: true}, nil
}

func TestCrossTransferDownloadFromLocalPath(t *testing.T) {
	const content = "local file source"
	for _, resume := range []bool{false, true} {
		t.Run(map[bool]string{false: "从头读取", true: "断点续读"}[resume], func(t *testing.T) {
			source := filepath.Join(t.TempDir(), "source.mkv")
			if err := os.WriteFile(source, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			localPath := filepath.Join(t.TempDir(), "task.bin")
			if resume {
				offset := len(content) / 2
				if err := os.WriteFile(localPath, []byte(content[:offset]), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(localPath+".download", []byte(strconv.Itoa(offset)), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			drv := &localPathDownloadDriver{rangeDownloadDriver: rangeDownloadDriver{size: int64(len(content))}, path: source}
			exec := driverexec.New(fakeProvider{drv: drv}, nil)
			m := NewManager(Options{
				Exec: exec, Files: file.NewService(exec, nil, nil, nil, nil, nil),
				Playback: playback.NewService(exec, nil), DataDir: t.TempDir(),
			})
			const taskID = "local-source"
			m.tasks[taskID] = &taskState{Task: Task{
				TaskID: taskID, AccountID: 1, SourceType: SourceTypeCrossTransfer,
				SourceAccountID: 2, SourceFileID: source, TargetPath: "target",
				Status: StatusPending, Phase: PhaseDownloading, TotalBytes: int64(len(content)),
			}, localPath: localPath}
			if !m.executeCrossTransferDownload(t.Context(), taskID) {
				t.Fatalf("本地源跨盘下载失败：%s", m.tasks[taskID].Error)
			}
			if got, err := os.ReadFile(localPath); err != nil || string(got) != content {
				t.Fatalf("下载内容=%q err=%v", got, err)
			}
			if got, err := os.ReadFile(source); err != nil || string(got) != content {
				t.Fatalf("源文件被改动或清理：%q err=%v", got, err)
			}
			if _, err := os.Stat(localPath + ".download"); !os.IsNotExist(err) {
				t.Fatalf("下载成功后未清理任务检查点：%v", err)
			}
			m.cleanupLocalSourceAfterDelete(m.tasks[taskID])
			if _, err := os.Stat(source); err != nil {
				t.Fatalf("删除任务不应清理本地源文件：%v", err)
			}
		})
	}
}
