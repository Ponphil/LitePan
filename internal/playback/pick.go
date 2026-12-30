package playback

import (
	"litepan/internal/domain"
)

type Action uint8

const (
	ActionRedirect Action = iota
	ActionStream
)

type Intent struct {
	ForceProxy   bool
	FileName     string
	Inline       bool
	WebDAV       bool
	ETag         string // 协议出口已解析的资源版本标识。
	OriginalFile bool
	FullDownload bool // 只影响代理读取方式，原文件取帧等请求不属于完整下载。
	// OmitRedirectBody：302 不附带 HTML 跳转页，供把响应体长度当作资源长度的下载器使用。
	OmitRedirectBody bool
	// SkipRangeLimit：绕过同账号 Range 并发限流（视频海报取帧用）。
	// 提取本身串行（内部已限并发 1），ffmpeg 会并发发起多个请求，
	// 若全部计入限流名额会互相饿死（一个流的并行分片即可占满）。
	SkipRangeLimit bool
}

// allowsPlaybackResolve 只有真实播放请求才允许增强工具替换原始下载地址。
// WebDAV 和视频海报取帧都需要原始文件字节。
func (intent Intent) allowsPlaybackResolve() bool {
	return !intent.WebDAV && !intent.OriginalFile
}

func PickAction(mode domain.DownloadMode, link domain.DownloadInfo, intent Intent) Action {
	if intent.ForceProxy || link.ForceProxy {
		return ActionStream
	}
	// 外部下载器无法携带驱动要求的凭据或来源头。
	if intent.OriginalFile && (link.Headers.Get("Cookie") != "" || link.Headers.Get("Authorization") != "" || link.Headers.Get("Referer") != "") {
		return ActionStream
	}
	switch mode {
	case domain.DownloadRedirect:
		return ActionRedirect
	default:
		return ActionStream
	}
}
