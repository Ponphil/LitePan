package strm

import "strings"

// ReplaceTokenInFiles 用已停用 Key 的摘要识别旧链接，覆盖前几轮遗漏的文件。
func ReplaceTokenInFiles(strmDir, newToken string, secret []byte, isRetired func(string) bool) RewriteResult {
	return rewriteStrmFiles(strmDir, func(line string) (string, bool) {
		start, end, ok := playPathRange(line)
		if !ok {
			return line, false
		}
		// 签名只覆盖转义后的播放路径，不包含反代前缀、查询参数和片段。
		path := line[start:end]
		before, rest, _ := strings.Cut(path, "/t/")
		token, after, _ := strings.Cut(rest, "/n/")
		if !isRetired(token) {
			return line, false
		}
		path = before + "/t/" + newToken + "/n/" + after
		if unsigned, _, signed := strings.Cut(path, "/s/"); signed {
			path = unsigned + "/s/" + SignPath(unsigned, secret)
		}
		return line[:start] + path + line[end:], true
	})
}
