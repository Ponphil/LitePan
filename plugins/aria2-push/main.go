package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"litepan/plugins/internal/pluginrpc"
)

type config struct {
	RPC     string `json:"rpc"`
	Secret  string `json:"secret"`
	BaseURL string `json:"base_url"`
	Dir     string `json:"dir"`
}

type result struct {
	OK   bool `json:"ok"`
	Data any  `json:"data,omitempty"`
}

func main() {
	_ = pluginrpc.Serve(pluginrpc.Options{RequireID: true}, handle)
}

func handle(req pluginrpc.Request) (any, error) {
	path := filepath.Join(os.Getenv("LITEPAN_PLUGIN_DATA_DIR"), "state.json")
	var cfg config
	raw, err := os.ReadFile(path)
	if err == nil {
		if err = json.Unmarshal(raw, &cfg); err != nil {
			return nil, errors.New("无法解析 Aria2 配置")
		}
	} else if !os.IsNotExist(err) {
		return nil, errors.New("无法读取 Aria2 配置")
	}
	input := func(key string) string {
		value, _ := req.Input[key].(string)
		return value
	}
	switch req.Tool {
	case "manage":
		op := input("op")
		if op == "get" {
			return result{true, cfg}, nil
		}
		if op == "save" || op == "test" {
			cfg = config{
				RPC:     strings.TrimSpace(input("rpc")),
				Secret:  input("secret"),
				BaseURL: strings.TrimRight(strings.TrimSpace(input("base_url")), "/"),
				Dir:     strings.TrimSpace(input("dir")),
			}
			if !validURL(cfg.RPC) {
				return nil, errors.New("请输入完整的 Aria2 RPC 地址，通常以 /jsonrpc 结尾")
			}
			if !validURL(cfg.BaseURL) {
				return nil, errors.New("请输入 Aria2 可访问的 LitePan 地址")
			}
		}
		switch op {
		case "save":
			if err := cfg.save(path); err != nil {
				return nil, errors.New("保存 Aria2 配置失败")
			}
			return result{true, cfg}, nil
		case "test":
			var version struct {
				Version string `json:"version"`
			}
			if err := cfg.call("aria2.getVersion", &version); err != nil {
				return nil, err
			}
			return result{true, version}, nil
		}
	case "push":
		if cfg.RPC == "" {
			return nil, errors.New("请先配置 Aria2")
		}
		link, name := input("path"), input("name")
		token, ok := strings.CutPrefix(link, "/api/d/")
		if !ok || token == "" || strings.ContainsAny(token, "/?#\\") || !validName(name) {
			return nil, errors.New("下载链接或文件名无效")
		}
		dir := strings.TrimSpace(input("dir"))
		folders, _ := req.Input["folders"].([]any)
		if len(folders) > 0 && dir == "" {
			return nil, errors.New("推送文件夹需要先填写固定的默认保存目录")
		}
		for _, part := range folders {
			folder, ok := part.(string)
			if !ok || !validName(folder) {
				return nil, errors.New("子目录名无效")
			}
			dir = strings.TrimRight(dir, "/\\") + "/" + folder
		}
		opts := map[string]string{"out": name}
		if dir != "" {
			opts["dir"] = dir
		}
		var gid string
		if err := cfg.call("aria2.addUri", &gid, []string{cfg.BaseURL + link}, opts); err != nil {
			return nil, err
		}
		if gid == "" {
			return nil, errors.New("Aria2 未返回任务 ID")
		}
		return result{true, map[string]string{"gid": gid}}, nil
	}
	return nil, errors.New("未知的 Aria2 操作")
}

func validURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == ""
}

func validName(name string) bool {
	return strings.TrimSpace(name) != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\\\x00\r\n")
}

func (cfg config) save(path string) error {
	file, err := os.CreateTemp(filepath.Dir(path), "state-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(cfg)
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), path)
}

func (cfg config) call(method string, result any, params ...any) error {
	if cfg.Secret != "" {
		params = append([]any{"token:" + cfg.Secret}, params...)
	}
	if params == nil {
		params = []any{}
	}
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": "litepan", "method": method, "params": params})
	if err != nil {
		return err
	}
	client := http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Post(cfg.RPC, "application/json", bytes.NewReader(body))
	if err != nil {
		return errors.New("无法连接 Aria2，请检查 RPC 地址和网络")
	}
	defer resp.Body.Close()
	var reply struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&reply)
	if resp.StatusCode == http.StatusUnauthorized || (reply.Error != nil && strings.Contains(strings.ToLower(reply.Error.Message), "unauthorized")) {
		return errors.New("Aria2 认证失败，请检查 RPC 密钥")
	}
	if resp.StatusCode != http.StatusOK || reply.Error != nil {
		return fmt.Errorf("Aria2 拒绝请求（HTTP %d），请检查 RPC 地址和参数", resp.StatusCode)
	}
	if err != nil || json.Unmarshal(reply.Result, result) != nil {
		return errors.New("Aria2 响应无效，请检查 RPC 地址")
	}
	return nil
}
