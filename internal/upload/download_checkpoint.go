package upload

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"litepan/internal/domain"
)

const transferCheckpointInterval = 10 * time.Second

type crossTransferSourceVersion struct {
	Size    int64  `json:"size,omitempty"`
	ModTime int64  `json:"mod_time_ns,omitempty"`
	Hash    string `json:"hash,omitempty"`
}

type crossTransferCheckpointData struct {
	Offset  int64                      `json:"offset"`
	Version crossTransferSourceVersion `json:"version,omitempty"`
}

func crossTransferSourceVersionFor(file domain.FileItem, size int64) crossTransferSourceVersion {
	version := crossTransferSourceVersion{Size: size}
	if !file.ModTime.IsZero() {
		version.ModTime = file.ModTime.UnixNano()
	}
	for _, kind := range []domain.HashType{domain.HashSHA1, domain.HashMD5} {
		if hash := strings.TrimSpace(file.Hash[kind]); hash != "" {
			version.Hash = string(kind) + ":" + hash
			break
		}
	}
	return version
}

func (v crossTransferSourceVersion) matches(current crossTransferSourceVersion) bool {
	if v.Size != 0 && current.Size != 0 && v.Size != current.Size {
		return false
	}
	hasVersion := v.ModTime != 0 || v.Hash != ""
	currentHasVersion := current.ModTime != 0 || current.Hash != ""
	if !hasVersion && !currentHasVersion {
		// 无版本元数据的驱动沿用按大小恢复；有元数据时缺失或变化都不再信任断点。
		return true
	}
	if !hasVersion || !currentHasVersion {
		return false
	}
	if v.ModTime != 0 || current.ModTime != 0 {
		if v.ModTime == 0 || v.ModTime != current.ModTime {
			return false
		}
	}
	if v.Hash != "" || current.Hash != "" {
		return v.Hash != "" && v.Hash == current.Hash
	}
	return true
}

// 并发 WriteAt 会产生空洞，恢复时只信任已落盘的连续断点。
func loadCrossTransferCheckpoint(path string) (crossTransferCheckpointData, error) {
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return crossTransferCheckpointData{}, nil
	}
	if err != nil {
		return crossTransferCheckpointData{}, err
	}
	data, err := os.ReadFile(path + ".download")
	if os.IsNotExist(err) {
		return crossTransferCheckpointData{Offset: info.Size()}, nil
	}
	if err != nil {
		return crossTransferCheckpointData{}, err
	}
	checkpoint, ok := parseCrossTransferCheckpoint(data)
	if !ok || checkpoint.Offset < 0 || checkpoint.Offset > info.Size() {
		// 损坏的检查点只能从头重下，不能信任可能带空洞的文件长度。
		return crossTransferCheckpointData{}, nil
	}
	return checkpoint, nil
}

func parseCrossTransferCheckpoint(data []byte) (crossTransferCheckpointData, bool) {
	trimmed := strings.TrimSpace(string(data))
	if strings.HasPrefix(trimmed, "{") {
		var checkpoint crossTransferCheckpointData
		if err := json.Unmarshal(data, &checkpoint); err != nil {
			return crossTransferCheckpointData{}, false
		}
		return checkpoint, true
	}
	offset, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil {
		return crossTransferCheckpointData{}, false
	}
	return crossTransferCheckpointData{Offset: offset}, true
}

func saveCrossTransferCheckpointVersion(file *os.File, offset int64, version crossTransferSourceVersion) error {
	if err := file.Sync(); err != nil {
		return err
	}
	data, err := json.Marshal(crossTransferCheckpointData{Offset: offset, Version: version})
	if err != nil {
		return err
	}
	data = append(data, '\n')
	path := file.Name() + ".download"
	tmp, err := os.OpenFile(path+".tmp", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), path)
}

// transferCheckpoint 异步落盘连续断点，避免 fsync 阻塞下载；失败时沿用旧断点。
type transferCheckpoint struct {
	file    *os.File
	stopCh  chan struct{}
	done    chan struct{}
	mu      sync.Mutex
	offset  int64
	savedAt int64
	version crossTransferSourceVersion
}

func newTransferCheckpoint(file *os.File, offset int64) *transferCheckpoint {
	return newTransferCheckpointEvery(file, offset, transferCheckpointInterval)
}

func newTransferCheckpointEvery(file *os.File, offset int64, interval time.Duration) *transferCheckpoint {
	c := &transferCheckpoint{
		file:    file,
		offset:  offset,
		savedAt: offset,
		stopCh:  make(chan struct{}),
		done:    make(chan struct{}),
	}
	go c.run(interval)
	return c
}

func (c *transferCheckpoint) update(offset int64) {
	c.mu.Lock()
	if offset > c.offset {
		c.offset = offset
	}
	c.mu.Unlock()
}

func (c *transferCheckpoint) run(interval time.Duration) {
	defer close(c.done)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-c.stopCh:
			return
		case <-ticker.C:
			c.flush()
		}
	}
}

// stop 停止后台落盘并等待退出；调用方必须在此之后再截断或关闭文件。
func (c *transferCheckpoint) stop() {
	close(c.stopCh)
	<-c.done
}

func (c *transferCheckpoint) flush() {
	c.mu.Lock()
	offset, savedAt := c.offset, c.savedAt
	c.mu.Unlock()
	if offset <= savedAt {
		return
	}
	if err := saveCrossTransferCheckpointVersion(c.file, offset, c.version); err != nil {
		return
	}
	c.mu.Lock()
	if offset > c.savedAt {
		c.savedAt = offset
	}
	c.mu.Unlock()
}
