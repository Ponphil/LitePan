package strm

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"litepan/internal/settings"
)

func TestReplaceBaseURLReportsFailuresAndPreservesOriginal(t *testing.T) {
	svc, _ := testService(t)
	svc.strmDir = t.TempDir()
	const base = "https://new.example/pan"
	const original = "https://old.example/a\r\n第二行\n尾行"
	path := filepath.Join(svc.strmDir, "影片.STRM")
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	// 硬链接仍指向旧文件，可验证替换没有原地截断写入。
	link := filepath.Join(svc.strmDir, "原内容.txt")
	if err := os.Link(path, link); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(svc.strmDir, "空.strm"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"0-lpk_strm_hidden.strm", "a.strm", "b.strm", "c.strm", "d.strm"} {
		if err := os.Symlink("失效", filepath.Join(svc.strmDir, name)); err != nil {
			t.Fatal(err)
		}
	}
	result, err := svc.ReplaceBaseURL(t.Context(), base+"/")
	if err != nil || result.Total != 7 || result.Updated != 1 || result.Failed != 5 ||
		!slices.Equal(result.FailedPaths, []string{"a.strm", "b.strm", "c.strm"}) {
		t.Fatalf("应只改写有效链接并返回前三条失败路径，实际为 %+v，%v", result, err)
	}
	if result.BaseURL != base || svc.settings.String(settings.KeyStrmBaseURL) != base {
		t.Fatal("保存的基址与返回结果不同")
	}
	result, err = svc.ReplaceBaseURL(t.Context(), base)
	if err != nil || result.Updated != 0 || result.Failed != 5 {
		t.Fatalf("重复执行不应叠加基址子路径，实际为 %+v，%v", result, err)
	}
	for file, want := range map[string]string{path: base + "/a\r\n第二行\n尾行", link: original} {
		if data, err := os.ReadFile(file); err != nil || string(data) != want {
			t.Fatalf("%s 内容不符，%v", file, err)
		}
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("未保留原文件权限，%v", err)
	}
}

func TestRewriteReportsMissingRootAndCleansFailedTemp(t *testing.T) {
	dir := t.TempDir()
	result, err := ReplaceBaseURLInFiles(filepath.Join(dir, "缺失"), "https://new.example")
	if err != nil || result.Total != 0 || result.Failed != 1 || !slices.Equal(result.FailedPaths, []string{"."}) {
		t.Fatalf("根目录不可访问时应报告失败，实际为 %+v", result)
	}
	// 用同名目录模拟提交时目标冲突。
	target := filepath.Join(dir, "冲突.strm")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := replaceStrmFile(target, "新内容", 0o600); err == nil {
		t.Fatal("无法替换目录时应返回错误")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "冲突.strm" || !entries[0].IsDir() {
		t.Fatalf("替换失败后应只保留原目录，实际为 %v，%v", entries, err)
	}
}
