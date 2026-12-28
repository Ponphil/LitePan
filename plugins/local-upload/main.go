package main

import "litepan/plugins/internal/pluginrpc"

// 从服务器上传插件的主体是 manifest.ui 指向的自定义界面；这个子进程入口只满足工具调用协议。
func main() {
	_ = pluginrpc.Serve(pluginrpc.Options{MaxLine: 1 << 20}, func(pluginrpc.Request) (any, error) {
		return map[string]any{
			"ok":      true,
			"title":   "从服务器上传",
			"summary": "请在插件界面中配置目录映射",
			"items":   []any{},
		}, nil
	})
}
