package upload

import (
	"os"
	"path/filepath"
	"strings"
)

func (m *Manager) removeLocalFile(path string) {
	if path == "" {
		return
	}
	_ = os.Remove(path)
}

func (m *Manager) cleanupLocalSource(localPath, cleanupPath, mode string) {
	switch mode {
	case CleanupLocalFileOnSuccess:
		m.removeLocalFile(localPath)
	case CleanupLocalPathOnSuccess:
		if cleanupPath == "" {
			cleanupPath = localPath
		}
		if strings.TrimSpace(cleanupPath) != "" {
			_ = os.RemoveAll(cleanupPath)
		}
	case CleanupLocalTreeOnSuccess:
		m.removeLocalFile(localPath)
		removeEmptyParentDirs(localPath, cleanupPath)
	}
}

// removeEmptyParentDirs 只在 root 内向上回收空目录，避免一个文件完成时误删
// 同批次仍在上传或失败保留的其它文件。
func removeEmptyParentDirs(localPath, root string) {
	root = filepath.Clean(root)
	if root == "." || strings.TrimSpace(localPath) == "" {
		return
	}
	rel, err := filepath.Rel(root, localPath)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return
	}
	for dir := filepath.Dir(rel); ; dir = filepath.Dir(dir) {
		if err := os.Remove(filepath.Join(root, dir)); err != nil || dir == "." {
			return
		}
	}
}
