//go:build !windows

package plugin

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func installProcessTestPlugin(t *testing.T, script string, timeoutSeconds int) *Service {
	t.Helper()
	root := t.TempDir()
	svc, err := New(Options{RootDir: root, APIBaseURL: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	manifest := testPluginManifest()
	manifest.Tools[0].TimeoutSeconds = timeoutSeconds
	staged, err := svc.Stage(bytes.NewReader(testPluginZip(t, manifest, script, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.InstallStaged(staged.UploadID); err != nil {
		t.Fatal(err)
	}
	return svc
}

func TestPluginTimeoutKillsProcessGroup(t *testing.T) {
	svc := installProcessTestPlugin(t, "#!/bin/sh\ncat >/dev/null\nsleep 30 &\necho $! > child.pid\nwait\n", 1)
	start := time.Now()
	if _, err := svc.RunTool(t.Context(), "test-plugin", "echo", map[string]any{"value": "x"}); err == nil {
		t.Fatal("插件应超时")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("超时回收耗时异常：%v", elapsed)
	}
	raw, err := os.ReadFile(filepath.Join(svc.root, "test-plugin", "1.0.0", "child.pid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("插件超时后其子进程 %d 仍存活", pid)
}

func TestPluginTooLongStdoutFailsBeforeToolTimeout(t *testing.T) {
	script := "#!/bin/sh\ncat >/dev/null\nhead -c 17000000 /dev/zero | tr '\\0' a\nprintf '\\n'\nsleep 30\n"
	svc := installProcessTestPlugin(t, script, 5)
	start := time.Now()
	_, err := svc.RunTool(t.Context(), "test-plugin", "echo", map[string]any{"value": "x"})
	if err == nil || !strings.Contains(err.Error(), "读取插件输出失败") {
		t.Fatalf("超长 stdout 错误 = %v", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("超长 stdout 直到超时才回收：%v", elapsed)
	}
}
