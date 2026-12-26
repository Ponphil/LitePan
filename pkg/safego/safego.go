// Package safego 捕获后台任务的 panic，避免进程退出。
package safego

import (
	"log/slog"
	"runtime/debug"
)

// Guard 执行 fn，正常完成时返回 true。发生 panic 时记录组件名和堆栈，返回 false。
// log 为 nil 时使用 slog.Default()。
// 对循环任务，应在循环内逐轮调用 Guard，以便出错后继续下一轮。
func Guard(log *slog.Logger, component string, fn func()) (completed bool) {
	if log == nil {
		log = slog.Default()
	}
	defer func() {
		if r := recover(); r != nil {
			completed = false
			log.Error("后台任务异常崩溃，已拦截并跳过本次（服务未中断）",
				"component", component,
				"panic", r,
				"stack", string(debug.Stack()),
			)
		}
	}()
	fn()
	return true
}
