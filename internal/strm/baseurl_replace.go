package strm

import (
	"fmt"
	"regexp"
	"strings"
)

type ReplaceBaseURLResult struct {
	RewriteResult
	BaseURL string `json:"base_url"`
}

var strmBaseURLPrefix = regexp.MustCompile(`^https?://[^/?#]+`)

func ReplaceBaseURLInFiles(strmDir, newBaseURL string) (ReplaceBaseURLResult, error) {
	base := NormalizeBaseURL(newBaseURL)
	if err := ValidateBaseURL(base); err != nil {
		return ReplaceBaseURLResult{}, err
	}
	result := rewriteStrmFiles(strmDir, func(line string) (string, bool) {
		return replaceBaseInLine(line, base)
	})
	return ReplaceBaseURLResult{RewriteResult: result, BaseURL: base}, nil
}

func playPathRange(line string) (start, end int, ok bool) {
	end = strings.IndexAny(line, "?#")
	if end < 0 {
		end = len(line)
	}
	start = strings.LastIndex(line[:end], "/api/strm/")
	return start, end, start >= 0 && (PlayPathRE.MatchString(line[start:end]) || PathPlayPathRE.MatchString(line[start:end]))
}

func replaceBaseInLine(line, base string) (string, bool) {
	line = strings.TrimSpace(line)
	prefix := strmBaseURLPrefix.FindString(line)
	if prefix == "" {
		return line, false
	}
	rest := line[len(prefix):]
	if start, _, ok := playPathRange(line); ok {
		rest = line[start:]
	} else if tail, ok := strings.CutPrefix(line, base); ok && (tail == "" || strings.ContainsAny(tail[:1], "/?#")) {
		return line, false
	}
	replaced := base + rest
	return replaced, replaced != line
}

func ValidateBaseURL(raw string) error {
	base := NormalizeBaseURL(raw)
	if base == "" {
		return fmt.Errorf("新基址不能为空")
	}
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		return fmt.Errorf("新基址格式不正确，示例：https://litepan.top")
	}
	rest := strings.TrimPrefix(strings.TrimPrefix(base, "https://"), "http://")
	if rest == "" || strings.ContainsAny(rest, " \t\r\n?#") {
		return fmt.Errorf("新基址格式不正确，示例：https://litepan.top")
	}
	return nil
}
