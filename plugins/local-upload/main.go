package main

import (
	"bufio"
	"encoding/json"
	"os"
)

type invokeRequest struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
}

type wireResult struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id,omitempty"`
	Result    any    `json:"result,omitempty"`
	Message   string `json:"message,omitempty"`
}

// 从服务器上传插件的主体是 manifest.ui 指向的自定义界面；这个子进程入口只满足工具调用协议。
func main() {
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	writer := json.NewEncoder(os.Stdout)
	for scanner.Scan() {
		var request invokeRequest
		if err := json.Unmarshal(scanner.Bytes(), &request); err != nil || request.Type != "invoke" {
			_ = writer.Encode(wireResult{Type: "error", Message: "请求格式不正确"})
			continue
		}
		_ = writer.Encode(wireResult{
			Type: "result", RequestID: request.RequestID,
			Result: map[string]any{
				"ok":      true,
				"title":   "从服务器上传",
				"summary": "请在插件界面中配置目录映射",
				"items":   []any{},
			},
		})
	}
}
