package main

import (
	"fmt"
	"os"

	"litepan/plugins/internal/pluginrpc"
)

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

func main() {
	err := pluginrpc.Serve(pluginrpc.Options{MaxLine: 16 << 20, RequireID: true}, func(req pluginrpc.Request) (any, error) {
		return safeHandle(req.Tool, req.Input), nil
	})
	if err != nil {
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
