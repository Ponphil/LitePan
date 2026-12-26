package strm

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

type RewriteResult struct {
	Total       int      `json:"total"`
	Matched     int      `json:"matched"`
	Updated     int      `json:"updated"`
	Failed      int      `json:"failed"`
	FailedPaths []string `json:"failed_paths,omitempty"`
}

// 目录无法读取也算一次失败。仅返回少量相对路径，不附带播放地址或文件内容。
func (r *RewriteResult) fail(root, path string) {
	r.Failed++
	if len(r.FailedPaths) < 3 {
		rel, err := filepath.Rel(root, path)
		if err == nil && !strings.Contains(rel, strmTokenPrefix) {
			r.FailedPaths = append(r.FailedPaths, filepath.ToSlash(rel))
		}
	}
}

// rewriteStrmFiles 只改写首行，某一项失败不影响其余文件。
func rewriteStrmFiles(root string, transform func(string) (line string, matched bool)) RewriteResult {
	var result RewriteResult
	root = strings.TrimSpace(root)
	if root == "" {
		root = "strm"
	}
	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || path == root && !entry.IsDir() {
			result.fail(root, path)
			return nil
		}
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".strm") {
			return nil
		}
		result.Total++
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			result.fail(root, path)
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			result.fail(root, path)
			return nil
		}
		line, tail, _ := strings.Cut(string(content), "\n")
		first := strings.TrimSpace(line)
		if first == "" {
			return nil
		}
		replaced, ok := transform(first)
		if !ok {
			return nil
		}
		result.Matched++
		if replaced == first {
			return nil
		}
		if strings.HasSuffix(line, "\r") {
			replaced += "\r"
		}
		if err := replaceStrmFile(path, replaced+"\n"+tail, info.Mode().Perm()); err != nil {
			result.fail(root, path)
			return nil
		}
		result.Updated++
		return nil
	})
	return result
}

// 临时文件与原文件同目录，写入、同步和关闭均成功后才替换原文件。
func replaceStrmFile(path, content string, mode fs.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".strm-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.WriteString(content); err == nil {
		err = tmp.Chmod(mode)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
