package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

type probeOutcome struct {
	Playable   bool   `json:"playable"`
	Message    string `json:"message"`
	HTTPStatus int    `json:"http_status,omitempty"`
	HLS        bool   `json:"hls,omitempty"`
	CORS       bool   `json:"cors,omitempty"`
	LatencyMS  int64  `json:"latency_ms"`
}

var (
	probeClient = &http.Client{Timeout: 25 * time.Second}
	uriAttrRE   = regexp.MustCompile(`URI="([^"]+)"`)
)

func manageCheckVod(input map[string]any) toolResult {
	state, err := loadState()
	if err != nil {
		return failed("%v", err)
	}
	source := findSource(state, textInput(input, "source_id"))
	if source == nil {
		return failed("源不存在")
	}
	vodID := textInput(input, "vod_id")
	if vodID == "" {
		return failed("缺少作品 ID")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	detail, err := fetchDetail(ctx, source.URL, vodID)
	if err != nil {
		return failed("读取详情失败：%v", err)
	}
	if len(detail.Episodes) == 0 {
		return failed("未解析到播放地址")
	}
	origin := strings.TrimSpace(textInput(input, "origin"))
	if origin == "" {
		origin = apiOrigin()
	}
	out := probeStreamURL(ctx, detail.Episodes[0].URL, origin)
	if out.Playable {
		out.Message = withEpisodeCount(out.Message, len(detail.Episodes))
	}
	data := map[string]any{"check": out, "detail": detail}
	if !out.Playable {
		return toolResult{OK: false, Summary: out.Message, Data: data}
	}
	return toolResult{OK: true, Summary: out.Message, Data: data}
}

func withEpisodeCount(message string, count int) string {
	if count <= 0 {
		return message
	}
	if marker := "HLS，"; strings.Contains(message, marker) {
		return strings.Replace(message, marker, fmt.Sprintf("%s%d 集，", marker, count), 1)
	}
	if strings.HasSuffix(message, "）") {
		return fmt.Sprintf("%s，%d 集）", strings.TrimSuffix(message, "）"), count)
	}
	return fmt.Sprintf("%s，%d 集", message, count)
}

func manageCheckSource(input map[string]any) toolResult {
	state, err := loadState()
	if err != nil {
		return failed("%v", err)
	}
	source := findSource(state, textInput(input, "id"))
	if source == nil {
		return failed("源不存在")
	}
	start := time.Now()
	hits, err := searchSource(context.Background(), *source, "庆余年")
	elapsed := time.Since(start).Milliseconds()
	if err != nil {
		return toolResult{OK: false, Summary: fmt.Sprintf("源不可用：%v", err), Data: map[string]any{"latency_ms": elapsed}}
	}
	summary := fmt.Sprintf("源可访问：返回 %d 条，%d ms", len(hits), elapsed)
	if len(hits) == 0 {
		summary = fmt.Sprintf("源可访问但测试词无结果，%d ms", elapsed)
	}
	return toolResult{OK: true, Summary: summary, Data: map[string]any{"latency_ms": elapsed, "count": len(hits)}}
}

func apiOrigin() string {
	raw := strings.TrimSpace(os.Getenv("LITEPAN_API_BASE_URL"))
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func probeStreamURL(ctx context.Context, rawURL, origin string) probeOutcome {
	start := time.Now()
	fail := func(format string, args ...any) probeOutcome {
		return probeOutcome{Message: fmt.Sprintf(format, args...), LatencyMS: time.Since(start).Milliseconds()}
	}
	body, status, ctype, finalURL, corsOK, err := probeFetch(ctx, rawURL, origin, 1<<20)
	if err != nil {
		return fail("请求失败：%v", err)
	}
	out := probeOutcome{HTTPStatus: status, CORS: corsOK, LatencyMS: time.Since(start).Milliseconds()}
	if status < 200 || status >= 300 {
		return probeOutcome{Message: fmt.Sprintf("播放地址返回 HTTP %d", status), HTTPStatus: status, LatencyMS: time.Since(start).Milliseconds()}
	}
	if !corsOK {
		return probeOutcome{Message: "播放地址缺少 CORS，浏览器无法读取", HTTPStatus: status, CORS: false, LatencyMS: time.Since(start).Milliseconds()}
	}
	if !isHLSPlaylist(ctype, body) {
		out.Playable = true
		out.Message = fmt.Sprintf("直链可访问（HTTP %d）", status)
		return out
	}
	out.HLS = true

	// 主清单只取第一个档位继续验证；媒体清单再检查密钥、init 段和首个分片。
	variants, segments, extraURIs, isMaster := parseHLSPlaylist(body)
	if isMaster {
		if len(variants) == 0 {
			out.Message = "主清单没有可用档位"
			return out
		}
		next, err := resolveProbeURL(finalURL, variants[0])
		if err != nil {
			out.Message = "主清单档位地址无效"
			return out
		}
		variant, status2, ctype2, final2, cors2, err := probeFetch(ctx, next, origin, 1<<20)
		if err != nil {
			out.Message = fmt.Sprintf("子清单请求失败：%v", err)
			return out
		}
		out.HTTPStatus, out.CORS = status2, cors2
		if status2 < 200 || status2 >= 300 {
			out.Message = fmt.Sprintf("子清单返回 HTTP %d", status2)
			return out
		}
		if !cors2 {
			out.Message = "子清单缺少 CORS，浏览器无法读取"
			out.CORS = false
			return out
		}
		if !isHLSPlaylist(ctype2, variant) {
			out.Message = "子清单不是有效的 HLS 清单"
			return out
		}
		finalURL = final2
		_, segments, extraURIs, _ = parseHLSPlaylist(variant)
	}
	for _, extra := range extraURIs {
		u, err := resolveProbeURL(finalURL, extra)
		if err != nil {
			continue
		}
		_, status2, _, _, cors2, err := probeFetch(ctx, u, origin, 65536)
		if err != nil || status2 < 200 || status2 >= 300 || !cors2 {
			out.CORS = false
			out.Message = fmt.Sprintf("HLS 密钥/初始化段不可用（HTTP %d 或缺少 CORS）", status2)
			out.Playable = false
			return out
		}
	}
	if len(segments) > 0 {
		u, err := resolveProbeURL(finalURL, segments[0])
		if err != nil {
			out.Message = "分片地址无效"
			return out
		}
		_, status2, _, _, cors2, err := probeFetchWithRange(ctx, u, origin)
		if err != nil {
			out.Message = fmt.Sprintf("首个分片请求失败：%v", err)
			return out
		}
		if status2 < 200 || status2 >= 300 {
			out.Message = fmt.Sprintf("首个分片返回 HTTP %d", status2)
			return out
		}
		if !cors2 {
			out.Message = "首个分片缺少 CORS，浏览器无法读取"
			out.CORS = false
			return out
		}
	}
	if len(segments) == 0 && len(extraURIs) == 0 {
		out.Message = "清单没有分片或密钥，无法确认可播放"
		return out
	}
	out.Playable = true
	out.CORS = true
	out.Message = fmt.Sprintf("可播放（HLS，HTTP %d，%d ms）", out.HTTPStatus, time.Since(start).Milliseconds())
	return out
}

func isHLSPlaylist(ctype string, body []byte) bool {
	if strings.Contains(strings.ToLower(ctype), "mpegurl") {
		return true
	}
	trimmed := bytes.TrimSpace(body)
	return bytes.HasPrefix(trimmed, []byte("#EXTM3U"))
}

func parseHLSPlaylist(body []byte) (variants, segments, extraURIs []string, isMaster bool) {
	lines := strings.Split(strings.ReplaceAll(string(body), "\r\n", "\n"), "\n")
	for i := range lines {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		if line == "#EXT-X-STREAM-INF" || strings.HasPrefix(line, "#EXT-X-STREAM-INF:") {
			isMaster = true
			for j := i + 1; j < len(lines); j++ {
				next := strings.TrimSpace(lines[j])
				if next == "" {
					continue
				}
				if strings.HasPrefix(next, "#") {
					break
				}
				variants = append(variants, next)
				break
			}
			continue
		}
		if strings.HasPrefix(line, "#") {
			if strings.HasPrefix(line, "#EXT-X-KEY:") && strings.Contains(strings.ToUpper(line), "METHOD=NONE") {
				continue
			}
			if strings.HasPrefix(line, "#EXT-X-KEY:") || strings.HasPrefix(line, "#EXT-X-MAP:") {
				for _, match := range uriAttrRE.FindAllStringSubmatch(line, -1) {
					if len(match) == 2 {
						extraURIs = append(extraURIs, match[1])
					}
				}
			}
			continue
		}
		segments = append(segments, line)
	}
	if isMaster {
		segments = nil
		extraURIs = nil
	}
	return
}

func resolveProbeURL(base, ref string) (string, error) {
	b, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	r, err := url.Parse(strings.TrimSpace(ref))
	if err != nil {
		return "", err
	}
	u := b.ResolveReference(r)
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("unsupported scheme")
	}
	return u.String(), nil
}

func probeFetch(ctx context.Context, rawURL, origin string, limit int64) (body []byte, status int, ctype, finalURL string, corsOK bool, err error) {
	return probeFetchInner(ctx, rawURL, origin, limit, "")
}

func probeFetchWithRange(ctx context.Context, rawURL, origin string) (body []byte, status int, ctype, finalURL string, corsOK bool, err error) {
	return probeFetchInner(ctx, rawURL, origin, 1, "bytes=0-0")
}

func probeFetchInner(ctx context.Context, rawURL, origin string, limit int64, rangeHeader string) (body []byte, status int, ctype, finalURL string, corsOK bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, 0, "", "", false, err
	}
	req.Header.Set("User-Agent", cmsUserAgent)
	req.Header.Set("Accept", "*/*")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}
	resp, err := probeClient.Do(req)
	if err != nil {
		return nil, 0, "", "", false, err
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, limit))
	if readErr != nil {
		return nil, resp.StatusCode, resp.Header.Get("Content-Type"), resp.Request.URL.String(), false, readErr
	}
	return body, resp.StatusCode, resp.Header.Get("Content-Type"), resp.Request.URL.String(), corsAllows(resp.Request.URL.String(), origin, resp.Header.Get("Access-Control-Allow-Origin")), nil
}

func corsAllows(finalURL, origin, acao string) bool {
	if origin == "" {
		return acao != ""
	}
	if acao == "*" {
		return true
	}
	if acao == origin {
		return true
	}
	if finalURL == "" {
		return false
	}
	u, err := url.Parse(finalURL)
	o, err2 := url.Parse(origin)
	if err == nil && err2 == nil && u.Scheme == o.Scheme && u.Host == o.Host {
		return true
	}
	return false
}
