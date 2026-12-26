// Package ffmpegrt 统一管理插件使用的 FFmpeg 可执行文件。
//
// 插件目录位于 data/plugins/<id>/<version>，因此 ../ 三层即 data；
// 多个插件共用 data/tools/ffmpeg：已有就复用，没有时才从当前插件包解压。
package ffmpegrt

import (
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const maxUnpackedSize = 256 << 20

// Resolve 返回可执行的 FFmpeg 路径：先找 data/tools，再看系统 PATH。
func Resolve() (string, error) {
	exeName := "ffmpeg"
	if runtime.GOOS == "windows" {
		exeName += ".exe"
	}
	shared := sharedPath(exeName)
	if shared != "" {
		if info, err := os.Stat(shared); err == nil && info.Mode().IsRegular() {
			return shared, nil
		}
	}
	archive, archiveErr := bundledArchive()
	if archiveErr == nil && shared != "" {
		if err := unpackShared(archive, shared); err == nil {
			return shared, nil
		} else if path, lookErr := exec.LookPath(exeName); lookErr == nil {
			return path, nil
		} else {
			return "", err
		}
	}
	if path, err := exec.LookPath(exeName); err == nil {
		return path, nil
	}
	if archiveErr != nil {
		return "", archiveErr
	}
	return "", errors.New("无法确定共享 tools 目录：缺少插件目录信息")
}

func sharedPath(exeName string) string {
	if base := strings.TrimSpace(os.Getenv("LITEPAN_PLUGIN_DATA_DIR")); base != "" {
		return filepath.Join(base, "..", "..", "..", "tools", exeName)
	}
	if wd, err := os.Getwd(); err == nil {
		return filepath.Join(wd, "..", "..", "..", "tools", exeName)
	}
	return ""
}

func bundledArchive() (string, error) {
	path := filepath.Join("ffmpeg", runtime.GOOS+"-"+runtime.GOARCH+".gz")
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
		return path, nil
	}
	return "", errors.New("插件包缺少当前平台的 FFmpeg 压缩包，系统 PATH 中也没有 ffmpeg")
}

func unpackShared(archive, target string) error {
	toolsDir := filepath.Dir(target)
	if err := os.MkdirAll(toolsDir, 0o700); err != nil {
		return fmt.Errorf("创建共享 FFmpeg 目录失败：%w", err)
	}
	source, err := os.Open(archive)
	if err != nil {
		return fmt.Errorf("读取插件内 FFmpeg 失败：%w", err)
	}
	defer source.Close()
	gz, err := gzip.NewReader(source)
	if err != nil {
		return fmt.Errorf("插件内 FFmpeg 压缩包无效：%w", err)
	}
	defer gz.Close()

	tmp, err := os.CreateTemp(toolsDir, ".ffmpeg-*.tmp")
	if err != nil {
		return fmt.Errorf("创建共享 FFmpeg 临时文件失败：%w", err)
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	n, copyErr := io.Copy(tmp, io.LimitReader(gz, maxUnpackedSize+1))
	closeErr := tmp.Close()
	if copyErr != nil || closeErr != nil {
		return errors.New("解压共享 FFmpeg 失败")
	}
	if n > maxUnpackedSize {
		return errors.New("解压后的 FFmpeg 超出大小限制")
	}
	if err := os.Chmod(tmpPath, 0o755); err != nil {
		return fmt.Errorf("设置共享 FFmpeg 可执行权限失败：%w", err)
	}
	if err := os.Rename(tmpPath, target); err != nil {
		// 另一个插件可能刚完成解压；复用它的文件。
		if info, statErr := os.Stat(target); statErr == nil && info.Mode().IsRegular() {
			return nil
		}
		return fmt.Errorf("写入共享 FFmpeg 失败：%w", err)
	}
	return nil
}
