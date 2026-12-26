package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Source struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	URL     string `json:"url"`
	Enabled bool   `json:"enabled"`
	AddedAt string `json:"added_at,omitempty"`
}

type LibraryEpisode struct {
	Index int    `json:"index"`
	Label string `json:"label,omitempty"`
	File  string `json:"file"`
}

type LibraryItem struct {
	ID         string           `json:"id"`
	Kind       string           `json:"kind"` // vod | manual
	SourceID   string           `json:"source_id,omitempty"`
	SourceName string           `json:"source_name,omitempty"`
	VodID      string           `json:"vod_id,omitempty"`
	Title      string           `json:"title"`
	Year       string           `json:"year,omitempty"`
	TypeName   string           `json:"type_name,omitempty"`
	Dir        string           `json:"dir,omitempty"`
	Folder     string           `json:"folder"`
	Episodes   []LibraryEpisode `json:"episodes"`
	ManualURL  string           `json:"manual_url,omitempty"`
	AddedAt    string           `json:"added_at,omitempty"`
}

type State struct {
	Sources []Source      `json:"sources"`
	Library []LibraryItem `json:"library"`
}

func newState() *State {
	return &State{Sources: []Source{}, Library: []LibraryItem{}}
}

func newID(prefix string) string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%s%d", prefix, time.Now().UnixNano())
	}
	return prefix + hex.EncodeToString(b)
}

// stateFilePath 把状态放到插件根目录旁：卸载/升级会删掉 <plugins>/<ID>/<version>，
// 当前宿主还没有通用插件私有状态 API，所以不能把用户源列表放版本目录里。
func stateFilePath() (string, error) {
	dataDir := strings.TrimSpace(os.Getenv("LITEPAN_PLUGIN_DATA_DIR"))
	if dataDir == "" {
		return "", errors.New("未设置插件数据目录")
	}
	id := strings.TrimSpace(os.Getenv("LITEPAN_PLUGIN_ID"))
	if id == "" {
		id = "vod-sources"
	}
	pluginRoot := filepath.Dir(filepath.Clean(dataDir))
	return filepath.Join(filepath.Dir(pluginRoot), id+".state.json"), nil
}

func loadState() (*State, error) {
	path, err := stateFilePath()
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return newState(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取状态失败：%w", err)
	}
	var state State
	if err := json.Unmarshal(raw, &state); err != nil {
		return nil, fmt.Errorf("状态文件损坏：%w", err)
	}
	if state.Sources == nil {
		state.Sources = []Source{}
	}
	if state.Library == nil {
		state.Library = []LibraryItem{}
	}
	return &state, nil
}

// 宿主每次调用都会启动独立进程；锁住固定的旁路文件，而非会被 Rename 替换的状态文件。
func lockState() (*os.File, error) {
	path, err := stateFilePath()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockStateFile(f); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func saveState(state *State) error {
	path, err := stateFilePath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("创建状态目录失败：%w", err)
	}
	raw, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".vod-sources-*.tmp")
	if err != nil {
		return fmt.Errorf("保存状态失败：%w", err)
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("保存状态失败：%w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("保存状态失败：%w", err)
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("保存状态失败：%w", err)
	}
	return nil
}

func findSource(state *State, id string) *Source {
	for i := range state.Sources {
		if state.Sources[i].ID == id {
			return &state.Sources[i]
		}
	}
	return nil
}

func nowText() string { return time.Now().UTC().Format(time.RFC3339) }
