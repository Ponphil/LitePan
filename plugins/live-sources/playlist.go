package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const listLimit = 2000

type channel struct {
	Group string `json:"group"`
	Name  string `json:"name"`
	URL   string `json:"url"`
}

var attrs = regexp.MustCompile(`(?i)([\w-]+)\s*=\s*"([^"]*)"`)

func entryName(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '/' || r == '\\' {
			return ' '
		}
		return r
	}, s)
	return strings.Trim(strings.Join(strings.Fields(s), " "), ". ")
}

func httpURL(u *url.URL) bool {
	return u != nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil
}

func download(ctx context.Context, raw string) ([]channel, int, error) {
	u, err := url.Parse(raw)
	if err != nil || !httpURL(u) {
		return nil, 0, errors.New("订阅需为不含用户名密码的 HTTP(S) 地址")
	}
	client := &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if !httpURL(req.URL) || !strings.EqualFold(req.URL.Host, u.Host) || len(via) >= 5 || (via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme != "https") {
			return errors.New("不支持此跳转")
		}
		return nil
	}}
	req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if err != nil {
		return nil, 0, errors.New("订阅地址无效")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, errors.New("订阅读取失败，请检查地址、网络或重定向")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, 0, fmt.Errorf("订阅返回 HTTP %d", resp.StatusCode)
	}
	const limit = 4 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(body) > limit {
		return nil, 0, errors.New("订阅读取不完整或超过 4 MiB")
	}
	return parseSubscription(body, resp.Request.URL)
}

func parsePlaylist(body []byte, base *url.URL) ([]channel, int, error) {
	body = bytes.TrimSpace(bytes.TrimPrefix(body, []byte("\xef\xbb\xbf")))
	if !utf8.Valid(body) {
		return nil, 0, errors.New("订阅必须为 UTF-8")
	}
	sc := bufio.NewScanner(bytes.NewReader(body))
	sc.Buffer(make([]byte, 4096), 256<<10)
	if !sc.Scan() || strings.TrimSpace(sc.Text()) != "#EXTM3U" && !strings.HasPrefix(strings.TrimSpace(sc.Text()), "#EXTM3U ") {
		return nil, 0, errors.New("不是扩展 M3U 频道表")
	}
	collector := newChannelCollector()
	var name, group string
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "#EXT-X-") {
			return nil, 0, errors.New("这是单频道 HLS 播放地址，请填写多频道 M3U 订阅")
		}
		if strings.HasPrefix(line, "#EXTINF:") {
			name, group = "", "未分组"
			quoted := false
			for i, r := range line {
				if r == '"' {
					quoted = !quoted
				}
				if r != ',' || quoted {
					continue
				}
				name = entryName(line[i+1:])
				for _, m := range attrs.FindAllStringSubmatch(line[:i], -1) {
					if strings.EqualFold(m[1], "group-title") && entryName(m[2]) != "" {
						group = entryName(m[2])
					}
					if strings.EqualFold(m[1], "tvg-name") && name == "" {
						name = entryName(m[2])
					}
				}
				break
			}
			continue
		}
		if strings.HasPrefix(line, "#EXTGRP:") && entryName(line[8:]) != "" {
			group = entryName(line[8:])
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		title := name
		name = ""
		collector.add(title, group, line, base)
	}
	if sc.Err() != nil {
		return nil, 0, errors.New("频道表行过长或损坏")
	}
	return collector.finish()
}

type channelCollector struct {
	rows    []channel
	seen    map[string]int
	skipped int
}

func newChannelCollector() *channelCollector {
	return &channelCollector{seen: map[string]int{}}
}

func (c *channelCollector) add(title, group, rawURL string, base *url.URL) {
	title = entryName(title)
	group = entryName(group)
	if group == "" {
		group = "未分组"
	}
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		c.skipped++
		return
	}
	u, err := base.Parse(rawURL)
	if title == "" || utf8.RuneCountInString(title) > 195 || utf8.RuneCountInString(group) > 200 || err != nil || !httpURL(u) || strings.Contains(rawURL, "|") {
		c.skipped++
		return
	}
	file := title + ".m3u8"
	key := group + "/" + file
	if idx, ok := c.seen[key]; ok {
		// 同名不同线路没有可靠的身份，不让订阅顺序决定旧链接播哪一台。
		if c.rows[idx].URL != "" && c.rows[idx].URL != u.String() {
			c.rows[idx].URL = ""
			c.skipped++
		}
		c.skipped++
		return
	}
	c.seen[key] = len(c.rows)
	c.rows = append(c.rows, channel{group, file, u.String()})
}

func (c *channelCollector) finish() ([]channel, int, error) {
	counts := map[string]int{}
	valid := c.rows[:0]
	for _, ch := range c.rows {
		if ch.URL == "" {
			continue
		}
		counts[ch.Group]++
		if counts[ch.Group] > listLimit || len(counts) > listLimit {
			return nil, 0, errors.New("每级目录最多支持 2000 个条目，请拆分订阅")
		}
		valid = append(valid, ch)
	}
	if len(valid) == 0 {
		return nil, 0, errors.New("没有可用频道，请检查频道名称、HTTP(S) 地址和同名冲突")
	}
	return valid, c.skipped, nil
}

func parseChannelListJSON(body []byte, base *url.URL) ([]channel, int, error) {
	trimmed := bytes.TrimSpace(bytes.TrimPrefix(body, []byte("\xef\xbb\xbf")))
	if len(trimmed) == 0 {
		return nil, 0, errors.New("频道列表 JSON 为空")
	}
	type item struct {
		Name  string `json:"name"`
		Group string `json:"group"`
		URL   string `json:"url"`
	}
	var rows []item
	switch trimmed[0] {
	case '[':
		if err := json.Unmarshal(trimmed, &rows); err != nil {
			return nil, 0, errors.New("频道列表 JSON 格式错误")
		}
	case '{':
		var envelope struct {
			Channels []item          `json:"channels"`
			Plugins  json.RawMessage `json:"plugins"`
		}
		if err := json.Unmarshal(trimmed, &envelope); err != nil {
			return nil, 0, errors.New("频道列表 JSON 格式错误")
		}
		if len(bytes.TrimSpace(envelope.Plugins)) > 0 {
			return nil, 0, errors.New("这是插件索引 JSON，不是频道列表；请填写 M3U 或 channels 列表")
		}
		if envelope.Channels == nil {
			return nil, 0, errors.New("频道列表 JSON 缺少 channels 数组")
		}
		rows = envelope.Channels
	default:
		return nil, 0, errors.New("频道列表 JSON 格式错误")
	}
	collector := newChannelCollector()
	for _, row := range rows {
		collector.add(row.Name, row.Group, row.URL, base)
	}
	return collector.finish()
}

func parseSubscription(body []byte, base *url.URL) ([]channel, int, error) {
	trimmed := bytes.TrimSpace(bytes.TrimPrefix(body, []byte("\xef\xbb\xbf")))
	if len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') {
		return parseChannelListJSON(body, base)
	}
	return parsePlaylist(body, base)
}
