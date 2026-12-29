package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"litepan/plugins/internal/pluginrpc"
)

func TestAria2Push(t *testing.T) {
	t.Setenv("LITEPAN_PLUGIN_DATA_DIR", t.TempDir())
	var addCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var call struct {
			Method string
			Params []any
		}
		if err := json.NewDecoder(r.Body).Decode(&call); err != nil {
			t.Error(err)
			return
		}
		if r.Header.Get("Authorization") != "" || len(call.Params) == 0 || call.Params[0] != "token:abc" {
			t.Error("RPC 认证错误")
		}
		switch call.Method {
		case "aria2.getVersion":
			_, _ = w.Write([]byte(`{"result":{"version":"1.37.0"}}`))
		case "aria2.addUri":
			if call.Params[1].([]any)[0] != "http://nas:5211/api/d/test.sig" {
				t.Error("下载链接错误")
			}
			opts := call.Params[2].(map[string]any)
			switch addCalls.Add(1) {
			case 1:
				if opts["out"] != "片名.mkv" || opts["dir"] != "/downloads/剧集/第一季" || len(opts) != 2 {
					t.Errorf("带目录参数错误 %v", opts)
				}
			case 2:
				if opts["out"] != "单独文件.mkv" || len(opts) != 1 {
					t.Errorf("单文件默认目录参数错误 %v", opts)
				}
			default:
				t.Errorf("多余的下载请求 %v", opts)
			}
			_, _ = w.Write([]byte(`{"result":"0123456789abcdef"}`))
		default:
			t.Errorf("不应调用 %s", call.Method)
		}
	}))
	defer server.Close()
	input := map[string]any{"op": "save", "rpc": server.URL, "secret": "abc", "base_url": "http://nas:5211/"}
	if _, err := handle(pluginrpc.Request{Tool: "manage", Input: input}); err != nil {
		t.Fatal(err)
	}
	data, err := handle(pluginrpc.Request{Tool: "manage", Input: map[string]any{
		"op": "test", "rpc": server.URL, "secret": "abc", "base_url": "http://nas:5211/", "dir": "",
	}})
	raw, _ := json.Marshal(data)
	if err != nil || strings.Contains(string(raw), "abc") || !strings.Contains(string(raw), "1.37.0") {
		t.Fatalf("测试连接 %s %v", raw, err)
	}
	req := pluginrpc.Request{Tool: "push", Input: map[string]any{"path": "/api/d/test.sig", "name": "片名.mkv", "folders": []any{"剧集", "第一季"}, "dir": "/downloads/"}}
	if _, err := handle(req); err != nil {
		t.Fatal(err)
	}
	single := pluginrpc.Request{Tool: "push", Input: map[string]any{"path": "/api/d/test.sig", "name": "单独文件.mkv", "folders": []any{}, "dir": ""}}
	if _, err := handle(single); err != nil {
		t.Fatalf("单文件使用下载器默认目录 %v", err)
	}
	for k, v := range map[string]any{"path": "https://elsewhere/", "name": "../../other", "folders": []any{".."}} {
		original := req.Input[k]
		req.Input[k] = v
		if _, err := handle(req); err == nil {
			t.Error("未拒绝非法参数", k)
		}
		req.Input[k] = original
	}
	calls := addCalls.Load()
	req.Input["dir"] = ""
	if _, err := handle(req); err == nil || !strings.Contains(err.Error(), "默认保存目录") {
		t.Fatalf("文件夹留空保存目录未被拒绝 %v", err)
	}
	if got := addCalls.Load(); got != calls {
		t.Fatalf("文件夹留空保存目录仍发出了 %d 个任务", got-calls)
	}
}

func TestAria2RejectsRPCError(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"error":{"code":1,"message":"Unauthorized: token:abc"}}`))
	}))
	defer s.Close()
	cfg := config{RPC: s.URL, Secret: "abc"}
	err := cfg.call("aria2.getVersion", new(map[string]string))
	if err == nil || strings.Contains(err.Error(), "abc") || !strings.Contains(err.Error(), "认证失败") {
		t.Fatalf("认证失败未脱敏 %v", err)
	}
}
