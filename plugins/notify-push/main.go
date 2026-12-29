package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"litepan/plugins/internal/pluginrpc"
)

type toolResult struct {
	OK      bool           `json:"ok"`
	Summary string         `json:"summary,omitempty"`
	Data    map[string]any `json:"data,omitempty"`
}

func main() {
	_ = pluginrpc.Serve(pluginrpc.Options{MaxLine: 4 << 20, RequireID: true}, func(req pluginrpc.Request) (any, error) {
		switch req.Tool {
		case "manage":
			return handleManage(req.Input)
		case "deliver":
			return handleDeliver(req.Input, nil)
		default:
			return nil, fmt.Errorf("未知工具：%s", req.Tool)
		}
	})
}

type channelView struct {
	Type    string            `json:"type"`
	Name    string            `json:"name"`
	Enabled bool              `json:"enabled"`
	Summary string            `json:"summary"`
	Config  map[string]string `json:"config"`
	Scopes  ScopeConfig       `json:"scopes"`
}

func stateResponse(st PluginState) map[string]any {
	// 已保存的 Bark 失败记录只展示本地提示，不回传冒号后的服务端原文。
	for i := range st.Logs {
		entry := &st.Logs[i]
		if entry.Type == "bark" && !entry.OK {
			entry.Detail, _, _ = strings.Cut(entry.Detail, "：")
			entry.Error = entry.Detail
		}
	}
	channels := make([]channelView, 0, len(st.Channels))
	for _, ch := range st.Channels {
		channels = append(channels, channelView{
			Type:    ch.Type,
			Name:    ch.Name,
			Enabled: ch.Enabled,
			Summary: maskTarget(ch),
			Config:  ch.Config,
			Scopes:  ch.EffectiveScopes(st.Scopes),
		})
	}
	return map[string]any{
		"scopes":   st.Scopes,
		"channels": channels,
		"logs":     st.Logs,
	}
}

func handleManage(input map[string]any) (*toolResult, error) {
	action := strings.TrimSpace(strField(input, "action"))
	if action == "" {
		action = "get"
	}
	switch action {
	case "get":
		st, err := loadState()
		if err != nil {
			return nil, err
		}
		return &toolResult{OK: true, Data: stateResponse(st)}, nil

	case "save_channel":
		ch, hasEnabled, err := decodeChannel(input["channel"])
		if err != nil {
			return nil, err
		}
		if err := validateChannel(ch); err != nil {
			return nil, err
		}
		if ch.Name == "" {
			ch.Name = defaultProviderName(ch.Type)
		}
		var out PluginState
		err = withStateLock(func() error {
			st, err := loadState()
			if err != nil {
				return err
			}
			replaced := false
			for i := range st.Channels {
				if st.Channels[i].Type != ch.Type {
					continue
				}
				if !hasEnabled {
					ch.Enabled = st.Channels[i].Enabled
				}
				if ch.Scopes == nil {
					sc := st.Channels[i].EffectiveScopes(st.Scopes)
					ch.Scopes = &sc
				}
				st.Channels[i] = ch
				replaced = true
				break
			}
			if !replaced {
				if !hasEnabled {
					ch.Enabled = true
				}
				if ch.Scopes == nil {
					sc := defaultScopes()
					ch.Scopes = &sc
				}
				st.Channels = append([]Channel{ch}, st.Channels...)
			}
			if err := saveState(st); err != nil {
				return err
			}
			out = st
			return nil
		})
		if err != nil {
			return nil, err
		}
		return &toolResult{OK: true, Summary: "推送配置已保存", Data: stateResponse(out)}, nil

	case "toggle_channel":
		channelType := strings.ToLower(strings.TrimSpace(strField(input, "type")))
		var out PluginState
		err := withStateLock(func() error {
			st, err := loadState()
			if err != nil {
				return err
			}
			found := false
			for i := range st.Channels {
				if st.Channels[i].Type == channelType {
					st.Channels[i].Enabled = !st.Channels[i].Enabled
					found = true
					break
				}
			}
			if !found {
				return errors.New("渠道不存在")
			}
			if err := saveState(st); err != nil {
				return err
			}
			out = st
			return nil
		})
		if err != nil {
			return nil, err
		}
		return &toolResult{OK: true, Data: stateResponse(out)}, nil

	case "clear_logs":
		var out PluginState
		err := withStateLock(func() error {
			st, err := loadState()
			if err != nil {
				return err
			}
			st.Logs = []DeliveryLog{}
			if err := saveState(st); err != nil {
				return err
			}
			out = st
			return nil
		})
		if err != nil {
			return nil, err
		}
		return &toolResult{OK: true, Summary: "发送记录已清空", Data: stateResponse(out)}, nil

	case "test_channel":
		return handleTestChannel(input, nil)

	default:
		return nil, fmt.Errorf("未知操作：%s", action)
	}
}

func handleTestChannel(input map[string]any, client *http.Client) (*toolResult, error) {
	ch, _, err := decodeChannel(input["channel"])
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(ch.Name) == "" {
		ch.Name = defaultProviderName(ch.Type)
	}
	if err := validateChannel(ch); err != nil {
		return nil, err
	}

	msg := NotifyMessage{
		Event:     "test",
		Level:     "info",
		Category:  "system",
		Title:     "LitePan 消息推送测试",
		Message:   fmt.Sprintf("来自渠道「%s」的连通性测试，当前配置正常。", ch.Name),
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	started := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), sendTimeout)
	defer cancel()
	sendErr := sendToChannel(ctx, client, ch, msg)
	elapsed := time.Since(started).Milliseconds()

	entry := DeliveryLog{
		ID:      randomID("log_"),
		Time:    time.Now().Format("15:04:05"),
		Channel: ch.Name,
		Type:    ch.Type,
		Title:   msg.Title,
		Detail:  msg.Message,
		OK:      sendErr == nil,
		MS:      elapsed,
	}
	if sendErr != nil {
		entry.Error = sendErr.Error()
		entry.Detail = sendErr.Error()
	}

	var out PluginState
	_ = withStateLock(func() error {
		st, err := loadState()
		if err != nil {
			return err
		}
		st.Logs = append([]DeliveryLog{entry}, st.Logs...)
		if err := saveState(st); err != nil {
			return err
		}
		out = st
		return nil
	})
	if sendErr != nil {
		return &toolResult{OK: false, Summary: sendErr.Error(), Data: stateResponse(out)}, nil
	}
	return &toolResult{
		OK:      true,
		Summary: fmt.Sprintf("测试消息已发送到「%s」（%dms）", ch.Name, elapsed),
		Data:    stateResponse(out),
	}, nil
}

func shouldDeliver(scopes ScopeConfig, msg NotifyMessage) bool {
	switch msg.Event {
	case "offline_completed", "organize_completed":
		return scopes.Completed
	default:
		if msg.Category == "automation" {
			return scopes.Automation
		}
		if !scopes.Alerts {
			return false
		}
		// 严控噪音：非自动化、非完成事件时，常规 info 默认不外推。
		return msg.Level != "info"
	}
}

func dedupKey(msg NotifyMessage) string {
	source := fmt.Sprintf("%s:%s:%d:%d:%s", msg.Event, msg.Category, msg.AccountID, msg.RefID, msg.TaskID)
	sum := sha256.Sum256([]byte(source + "\x00" + msg.Level + "\x00" + msg.Title + "\x00" + msg.Message))
	return hex.EncodeToString(sum[:8])
}

func handleDeliver(input map[string]any, client *http.Client) (*toolResult, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	var msg NotifyMessage
	if err := json.Unmarshal(raw, &msg); err != nil {
		return nil, err
	}
	if strings.TrimSpace(msg.Title) == "" && strings.TrimSpace(msg.Message) == "" {
		return &toolResult{OK: true, Summary: "空消息已跳过"}, nil
	}

	key := dedupKey(msg)
	var targets []Channel
	var skipped string
	err = withStateLock(func() error {
		st, err := loadState()
		if err != nil {
			return err
		}
		for _, ch := range st.Channels {
			if ch.Enabled && shouldDeliver(ch.EffectiveScopes(st.Scopes), msg) {
				targets = append(targets, ch)
			}
		}
		if len(targets) == 0 {
			skipped = "无匹配推送渠道"
			return nil
		}
		now := time.Now().Unix()
		if last, ok := st.Dedup[key]; ok && now-last < dedupWindowSecs {
			skipped = "同内容防刷屏已跳过"
			return nil
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if skipped != "" {
		return &toolResult{OK: true, Summary: skipped}, nil
	}

	logs := make([]DeliveryLog, len(targets))
	var wg sync.WaitGroup
	for i, ch := range targets {
		wg.Add(1)
		go func(idx int, channel Channel) {
			defer wg.Done()
			started := time.Now()
			ctx, cancel := context.WithTimeout(context.Background(), sendTimeout)
			defer cancel()
			sendErr := sendToChannel(ctx, client, channel, msg)
			elapsed := time.Since(started).Milliseconds()
			entry := DeliveryLog{
				ID:      randomID("log_"),
				Time:    time.Now().Format("15:04:05"),
				Channel: channel.Name,
				Type:    channel.Type,
				Title:   msg.Title,
				Detail:  msg.Message,
				OK:      sendErr == nil,
				MS:      elapsed,
			}
			if sendErr != nil {
				entry.Error = sendErr.Error()
				entry.Detail = sendErr.Error()
			}
			logs[idx] = entry
		}(i, ch)
	}
	wg.Wait()

	okCount := 0
	for _, entry := range logs {
		if entry.OK {
			okCount++
		}
	}
	_ = withStateLock(func() error {
		st, err := loadState()
		if err != nil {
			return err
		}
		if okCount > 0 {
			st.Dedup[key] = time.Now().Unix()
		}
		st.Logs = append(logs, st.Logs...)
		return saveState(st)
	})
	return &toolResult{
		OK:      okCount > 0,
		Summary: fmt.Sprintf("已投递 %d/%d 个渠道", okCount, len(targets)),
	}, nil
}

func decodeChannel(raw any) (Channel, bool, error) {
	b, err := json.Marshal(raw)
	if err != nil {
		return Channel{}, false, errors.New("渠道参数不合法")
	}
	var rawMap map[string]any
	_ = json.Unmarshal(b, &rawMap)
	_, hasEnabled := rawMap["enabled"]

	var ch Channel
	if err := json.Unmarshal(b, &ch); err != nil {
		return Channel{}, false, errors.New("渠道参数不合法")
	}
	ch.Type = strings.ToLower(strings.TrimSpace(ch.Type))
	ch.Name = strings.TrimSpace(ch.Name)
	if ch.Config == nil {
		ch.Config = map[string]string{}
	}
	return ch, hasEnabled, nil
}

func strField(m map[string]any, key string) string {
	v, _ := m[key].(string)
	return v
}
