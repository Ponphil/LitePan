package main

import "testing"

func TestParseMediaOutput(t *testing.T) {
	output := `
Input #0, mov,mp4,m4a,3gp,3g2,mj2, from 'http://127.0.0.1/api/open/v1/files/content':
  Metadata:
    major_brand     : isom
  Duration: 02:46:04.04, start: 0.000000, bitrate: 10755 kb/s
  Stream #0:0[0x1](und): Video: hevc (Main 10) (hev1 / 0x31766568), yuv420p10le(tv), 3840x2160 [SAR 1:1 DAR 16:9], 23.98 fps, 23.98 tbr, 1k tbn
  Stream #0:1[0x2](und): Audio: aac (LC), 48000 Hz, stereo, fltp, 128 kb/s
`
	info, err := parseMediaOutput(output)
	if err != nil {
		t.Fatal(err)
	}
	if info.DurationMS != 9964040 {
		t.Fatalf("时长 = %d", info.DurationMS)
	}
	if info.Width != 3840 || info.Height != 2160 {
		t.Fatalf("分辨率 = %dx%d", info.Width, info.Height)
	}
	if info.BitrateKbps != 10755 || info.VideoCodec != "hevc" {
		t.Fatalf("码率/编码 = %d / %q", info.BitrateKbps, info.VideoCodec)
	}
}

func TestParseMediaOutputWithoutUsefulValues(t *testing.T) {
	if _, err := parseMediaOutput("Input #0, mov,mp4\n  Duration: N/A, bitrate: N/A\n"); err == nil {
		t.Fatal("解析不到时长/分辨率时应返回错误")
	}
}

func TestParseVideoCodec(t *testing.T) {
	if got := parseVideoCodec("  Stream #0:0: Video: h264 (High), yuv420p, 1920x1080"); got != "h264" {
		t.Fatalf("codec = %q", got)
	}
}
