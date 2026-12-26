package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
)

type invokeRequest struct {
	Type      string         `json:"type"`
	RequestID string         `json:"request_id"`
	Tool      string         `json:"tool"`
	Input     map[string]any `json:"input"`
}

type resultItem struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Tone  string `json:"tone,omitempty"`
}

type toolResult struct {
	OK      bool         `json:"ok"`
	Title   string       `json:"title,omitempty"`
	Summary string       `json:"summary,omitempty"`
	Items   []resultItem `json:"items,omitempty"`
	Data    any          `json:"data,omitempty"`
}

type wireResult struct {
	Type      string      `json:"type"`
	RequestID string      `json:"request_id"`
	Message   string      `json:"message,omitempty"`
	Result    *toolResult `json:"result,omitempty"`
}

func main() {
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 64<<10), 16<<20)
	writer := json.NewEncoder(os.Stdout)
	for scanner.Scan() {
		var request invokeRequest
		if err := json.Unmarshal(scanner.Bytes(), &request); err != nil {
			_ = writer.Encode(wireResult{Type: "error", Message: "请求格式不正确"})
			continue
		}
		if request.Type != "invoke" || request.RequestID == "" {
			_ = writer.Encode(wireResult{Type: "error", RequestID: request.RequestID, Message: "请求类型不正确"})
			continue
		}
		result := safeHandle(request.Tool, request.Input)
		_ = writer.Encode(wireResult{Type: "result", RequestID: request.RequestID, Result: &result})
	}
	if err := scanner.Err(); err != nil {
		fmt.Fprintln(os.Stderr, "stdin:", err)
	}
}

func safeHandle(tool string, input map[string]any) (result toolResult) {
	defer func() {
		if recovered := recover(); recovered != nil {
			result = failed("插件内部错误：%v", recovered)
		}
	}()
	return handleTool(tool, input)
}

func handleTool(tool string, input map[string]any) toolResult {
	switch tool {
	case "manage":
		return handleManage(input)
	case "virtual-list":
		parent := textInput(input, "parent")
		entries, err := listLibrary(parent)
		if err != nil {
			return failed("%v", err)
		}
		return toolResult{OK: true, Data: map[string]any{"entries": entries}}
	case "virtual-resolve":
		url, err := resolveLibrary(textInput(input, "path"))
		if err != nil {
			return failed("%v", err)
		}
		return toolResult{OK: true, Data: map[string]any{"url": url, "mode": "redirect"}}
	case "open":
		return toolResult{OK: true, Summary: "请通过插件界面管理点播源和片库。"}
	default:
		return failed("未知工具")
	}
}
