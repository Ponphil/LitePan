package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestScanLocalSnapshotLogsAndUploadTemps(t *testing.T) {
	dataDir := t.TempDir()
	logDir := filepath.Join(dataDir, "log")
	uploadDir := filepath.Join(dataDir, "upload_tasks")
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(uploadDir, 0o700); err != nil {
		t.Fatal(err)
	}
	today := time.Now().Format("2006-01-02")
	yesterday := time.Now().AddDate(0, 0, -1).Format("2006-01-02")
	if err := os.WriteFile(filepath.Join(logDir, today+".log"), []byte("today"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldLog := filepath.Join(logDir, yesterday+".log")
	if err := os.WriteFile(oldLog, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	active := filepath.Join(uploadDir, "active.tmp")
	orphan := filepath.Join(uploadDir, "orphan.tmp")
	if err := os.WriteFile(active, []byte("active"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(orphan, []byte("orphan"), 0o600); err != nil {
		t.Fatal(err)
	}

	report, err := scanLocalSnapshot(localSnapshot{DataDir: dataDir, UploadActivePaths: []string{active}})
	if err != nil {
		t.Fatal(err)
	}
	var logs, temps []cleanupItem
	for _, group := range report.Groups {
		switch group.Key {
		case "logs":
			logs = group.Items
		case "temp":
			temps = group.Items
		}
	}
	if len(logs) != 1 || logs[0].Path != oldLog || !logs[0].DefaultSelected || logs[0].Risk != "safe" {
		t.Fatalf("日志扫描异常：%+v", logs)
	}
	if len(temps) != 1 || temps[0].Path != orphan {
		t.Fatalf("上传临时扫描异常：%+v", temps)
	}
	locator, err := decodeLocator(temps[0].ID)
	if err != nil || locator.Root != "data" || locator.Path != "upload_tasks/orphan.tmp" {
		t.Fatalf("locator = %+v, %v", locator, err)
	}
	if report.TotalCount != 2 {
		t.Fatalf("total_count = %d", report.TotalCount)
	}
}

func TestScanScrapeIndexesOnlyForMissingTasks(t *testing.T) {
	dataDir := t.TempDir()
	root := filepath.Join(dataDir, "strmscrape")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"11.sqlite", "11.sqlite-wal", "22.sqlite"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("db"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	report, err := scanLocalSnapshot(localSnapshot{DataDir: dataDir, StrmTasks: []strmTaskInfo{{ID: 22}}})
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, group := range report.Groups {
		for _, item := range group.Items {
			if item.Name == "失效刮削索引" {
				found = append(found, filepath.Base(item.Path))
			}
		}
	}
	if len(found) != 2 || found[0] == "" {
		t.Fatalf("应只清理任务 11 的 sqlite 和 wal：%v", found)
	}
}

func TestScanStrmOrphanFileUsesFileLocator(t *testing.T) {
	strmDir := t.TempDir()
	path := filepath.Join(strmDir, "orphan.mkv")
	if err := os.WriteFile(path, []byte("orphan"), 0o600); err != nil {
		t.Fatal(err)
	}
	items := scanStrm(localSnapshot{StrmDir: strmDir})
	if len(items) != 1 || items[0].Name != "未关联 STRM 文件" {
		t.Fatalf("STRM 孤儿文件扫描异常：%+v", items)
	}
	locator, err := decodeLocator(items[0].ID)
	if err != nil || locator.Shape != "file" {
		t.Fatalf("孤儿文件必须是 file locator：%+v, %v", locator, err)
	}
}

func TestScanStrmSkipsManagedDirectories(t *testing.T) {
	root := t.TempDir()
	active := filepath.Join(root, "电影", "已关联")
	orphan := filepath.Join(root, "电影", "未关联")
	for _, dir := range []string{active, orphan} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(active, ".DS_Store"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	items := scanStrm(localSnapshot{StrmDir: root, StrmActivePaths: []string{active}})
	if len(items) != 1 || items[0].Path != orphan {
		t.Fatalf("只应列出未关联目录：%+v", items)
	}
}
