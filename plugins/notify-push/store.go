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

const (
	maxLogs         = 30
	dedupWindowSecs = 60
)

type ScopeConfig struct {
	Alerts     bool `json:"alerts"`
	Automation bool `json:"automation"`
	Completed  bool `json:"completed"`
}

type Channel struct {
	Type    string            `json:"type"`
	Name    string            `json:"name"`
	Enabled bool              `json:"enabled"`
	Config  map[string]string `json:"config"`
	Scopes  *ScopeConfig      `json:"scopes,omitempty"`
}

func defaultScopes() ScopeConfig {
	return ScopeConfig{
		Alerts:     true,
		Automation: true,
		Completed:  false,
	}
}

func (c Channel) EffectiveScopes(fallback ScopeConfig) ScopeConfig {
	if c.Scopes != nil {
		return *c.Scopes
	}
	return fallback
}

type DeliveryLog struct {
	ID      string `json:"id"`
	Time    string `json:"time"`
	Channel string `json:"channel"`
	Type    string `json:"type"`
	Title   string `json:"title"`
	Detail  string `json:"detail"`
	OK      bool   `json:"ok"`
	MS      int64  `json:"ms"`
	Error   string `json:"error,omitempty"`
}

type PluginState struct {
	Scopes   ScopeConfig      `json:"scopes"`
	Channels []Channel        `json:"channels"`
	Logs     []DeliveryLog    `json:"logs"`
	Dedup    map[string]int64 `json:"dedup,omitempty"`
}

func defaultState() PluginState {
	return PluginState{
		Scopes: ScopeConfig{
			Alerts:     true,
			Automation: true,
			Completed:  false,
		},
		Channels: []Channel{},
		Logs:     []DeliveryLog{},
		Dedup:    map[string]int64{},
	}
}

// statePath 把状态放到插件根目录旁（与 vod-sources / live-sources 保持一致）：
// 宿主卸载或升级插件会删除 <plugins>/<ID>/<version>，状态放在 <plugins>/<ID>.state.json 即可跨卸载/重装保留配置。
func statePath() string {
	dir := strings.TrimSpace(os.Getenv("LITEPAN_PLUGIN_DATA_DIR"))
	if dir == "" {
		return "notify-push.state.json"
	}
	id := strings.TrimSpace(os.Getenv("LITEPAN_PLUGIN_ID"))
	if id == "" {
		id = "notify-push"
	}
	pluginRoot := filepath.Dir(filepath.Clean(dir))
	return filepath.Join(filepath.Dir(pluginRoot), id+".state.json")
}

func legacyStatePath() string {
	dir := strings.TrimSpace(os.Getenv("LITEPAN_PLUGIN_DATA_DIR"))
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "notify-push-state.json")
}

func withStateLock(fn func() error) error {
	path := statePath()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	lockPath := path + ".lock"
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()

	deadline := time.Now().Add(5 * time.Second)
	for {
		if err := tryLock(f); err == nil {
			break
		}
		if time.Now().After(deadline) {
			return errors.New("等待配置锁超时，请稍后重试")
		}
		time.Sleep(25 * time.Millisecond)
	}
	return fn()
}

func loadState() (PluginState, error) {
	raw, err := os.ReadFile(statePath())
	if errors.Is(err, os.ErrNotExist) {
		if legacy := legacyStatePath(); legacy != "" {
			if legacyRaw, legacyErr := os.ReadFile(legacy); legacyErr == nil {
				raw, err = legacyRaw, nil
			}
		}
	}
	if errors.Is(err, os.ErrNotExist) {
		return defaultState(), nil
	}
	if err != nil {
		return defaultState(), fmt.Errorf("读取配置失败：%w", err)
	}
	st := defaultState()
	if err := json.Unmarshal(raw, &st); err != nil {
		return defaultState(), fmt.Errorf("解析配置失败：%w", err)
	}
	if st.Channels == nil {
		st.Channels = []Channel{}
	}
	if st.Logs == nil {
		st.Logs = []DeliveryLog{}
	}
	if st.Dedup == nil {
		st.Dedup = map[string]int64{}
	}
	return st, nil
}

func saveState(st PluginState) error {
	if len(st.Logs) > maxLogs {
		st.Logs = st.Logs[:maxLogs]
	}
	now := time.Now().Unix()
	for k, ts := range st.Dedup {
		if now-ts > dedupWindowSecs*5 {
			delete(st.Dedup, k)
		}
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	path := statePath()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".notify-state-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func randomID(prefix string) string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return prefix + hex.EncodeToString(b[:])
}

func maskTarget(ch Channel) string {
	cfg := ch.Config
	switch ch.Type {
	case "bark":
		return "Bark"
	case "telegram":
		if chatID := strings.TrimSpace(cfg["chat_id"]); chatID != "" {
			return "Chat " + chatID
		}
		return "Telegram Bot"
	default:
		raw := strings.TrimSpace(cfg["url"])
		if raw == "" {
			raw = strings.TrimSpace(cfg["webhook"])
		}
		raw = strings.TrimPrefix(strings.TrimPrefix(raw, "https://"), "http://")
		if len(raw) > 36 {
			return raw[:24] + "***" + raw[len(raw)-6:]
		}
		if raw == "" {
			return ch.Type
		}
		return raw
	}
}
