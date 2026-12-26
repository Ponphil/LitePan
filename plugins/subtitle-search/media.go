package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"litepan/plugins/internal/ffmpegrt"
)

type mediaInfo struct {
	Available   bool   `json:"available"`
	DurationMS  int64  `json:"duration_ms,omitempty"`
	Width       int    `json:"width,omitempty"`
	Height      int    `json:"height,omitempty"`
	BitrateKbps int    `json:"bitrate_kbps,omitempty"`
	VideoCodec  string `json:"video_codec,omitempty"`
	Error       string `json:"error,omitempty"`
}

var (
	mediaDurationPattern = regexp.MustCompile(`Duration:\s*(\d+):(\d+):(\d+(?:\.\d+)?)`)
	mediaBitratePattern  = regexp.MustCompile(`bitrate:\s*(\d+)\s*kb/s`)
	mediaSizePattern     = regexp.MustCompile(`(\d{2,5})x(\d{2,5})`)
)

func probeFileMedia(parent context.Context, env pluginEnv, accountID int64, fileID string) mediaInfo {
	binary, err := ffmpegrt.Resolve()
	if err != nil {
		fmt.Fprintf(os.Stderr, "subtitle-search: ffmpeg unavailable: %v\n", err)
		return mediaInfo{Error: "未获取到媒体信息，将使用文件名匹配"}
	}
	ctx, cancel := context.WithTimeout(parent, 25*time.Second)
	defer cancel()
	info, err := probeMedia(ctx, binary, env.sourceURL(accountID, fileID), env.token)
	if err != nil {
		fmt.Fprintf(os.Stderr, "subtitle-search: media probe failed: %v\n", err)
		return mediaInfo{Error: "未获取到媒体信息，将使用文件名匹配"}
	}
	info.Available = true
	return info
}

func probeMedia(ctx context.Context, binary, sourceURL, token string) (mediaInfo, error) {
	args := []string{
		"-nostdin", "-hide_banner", "-loglevel", "info",
		"-headers", "Authorization: Bearer " + token + "\r\n",
		"-i", sourceURL,
	}
	command := exec.CommandContext(ctx, binary, args...)
	output, _ := command.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return mediaInfo{}, errors.New("FFmpeg 读取媒体信息超时")
	}
	info, err := parseMediaOutput(string(output))
	if err != nil {
		return mediaInfo{}, err
	}
	return info, nil
}

func parseMediaOutput(output string) (mediaInfo, error) {
	info := mediaInfo{}
	durationLine := ""
	for _, line := range strings.Split(output, "\n") {
		if strings.Contains(line, "Duration:") {
			durationLine = line
			break
		}
	}
	if match := mediaDurationPattern.FindStringSubmatch(durationLine); len(match) == 4 {
		hours, _ := strconv.ParseInt(match[1], 10, 64)
		minutes, _ := strconv.ParseInt(match[2], 10, 64)
		seconds, _ := strconv.ParseFloat(match[3], 64)
		info.DurationMS = int64((float64(hours*3600+minutes*60) + seconds) * 1000)
	}
	if match := mediaBitratePattern.FindStringSubmatch(durationLine); len(match) == 2 {
		info.BitrateKbps, _ = strconv.Atoi(match[1])
	}
	for _, line := range strings.Split(output, "\n") {
		if !strings.Contains(line, "Video:") || strings.Contains(line, "attached pic") {
			continue
		}
		if match := mediaSizePattern.FindStringSubmatch(line); len(match) == 3 {
			info.Width, _ = strconv.Atoi(match[1])
			info.Height, _ = strconv.Atoi(match[2])
		}
		info.VideoCodec = parseVideoCodec(line)
		break
	}
	if info.DurationMS == 0 && info.Width == 0 {
		return mediaInfo{}, errors.New("FFmpeg 未返回可用的时长或分辨率")
	}
	return info, nil
}

func parseVideoCodec(line string) string {
	index := strings.Index(line, "Video:")
	if index < 0 {
		return ""
	}
	tail := strings.TrimSpace(line[index+len("Video:"):])
	for index, char := range tail {
		if char == ' ' || char == ',' || char == '(' || char == ':' {
			tail = tail[:index]
			break
		}
	}
	tail = strings.TrimSpace(tail)
	if len(tail) > 24 {
		tail = tail[:24]
	}
	return tail
}
