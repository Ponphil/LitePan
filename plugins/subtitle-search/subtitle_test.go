package main

import (
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func TestParseSubtitlePreviewSRT(t *testing.T) {
	text := "1\r\n00:00:01,000 --> 00:00:03,000\r\n<i>你好，世界。</i>\r\n\r\n2\r\n00:00:04,000 --> 00:00:07,000\r\n第二句 &amp; 继续\r\n\r\n3\r\n00:00:08,000 --> 00:00:09,000\r\n第三句\r\n"
	lines, count := parseSubtitlePreview(text)
	if count != 3 || len(lines) != 3 {
		t.Fatalf("count=%d lines=%d", count, len(lines))
	}
	if lines[0].Text != "你好，世界。" || lines[1].Text != "第二句 & 继续" {
		t.Fatalf("解析文本异常：%+v", lines)
	}
	if !strings.Contains(lines[0].Time, "00:00:01,000") {
		t.Fatalf("时间异常：%q", lines[0].Time)
	}
}

func TestParseSubtitlePreviewASS(t *testing.T) {
	text := `[Script Info]
ScriptType: v4.00+
[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: 0,0:00:01.00,0:00:03.00,Default,,0,0,0,,{\i1}你好\N世界
Dialogue: 0,0:00:04.00,0:00:06.00,Default,,0,0,0,,第二句
`
	lines, count := parseSubtitlePreview(text)
	if count != 2 || len(lines) != 2 {
		t.Fatalf("count=%d lines=%d", count, len(lines))
	}
	if lines[0].Text != "你好 世界" || lines[0].Time != "0:00:01.00 → 0:00:03.00" {
		t.Fatalf("ASS 解析异常：%+v", lines[0])
	}
}

func TestSubtitleDecodeAndHTMLDetection(t *testing.T) {
	raw, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte("你好"))
	if err != nil {
		t.Fatal(err)
	}
	if got, encoding := decodeSubtitleText(raw); got != "你好" || encoding != "GB18030" {
		t.Fatalf("GB18030 解码 = %q / %q", got, encoding)
	}
	if !looksLikeHTML([]byte("<!DOCTYPE html><html><body>challenge</body></html>")) {
		t.Fatal("HTML 响应应被识别")
	}
	if looksLikeHTML([]byte("1\n00:00:01,000 --> 00:00:02,000\n你好\n")) {
		t.Fatal("正常字幕不应被识别为 HTML")
	}
}

func TestPreviewWarningForUnknownContent(t *testing.T) {
	if preview := buildSubtitlePreview([]byte("not a subtitle")); preview.Warning == "" {
		t.Fatal("无法解析的字幕应带提示")
	}
}

func TestPreviewWarningForReplacementCharacters(t *testing.T) {
	preview := buildSubtitlePreview([]byte("1\n00:00:01,000 --> 00:00:02,000\nM1080\ufffd\ufffd\ufffd subtitle\n"))
	if !strings.Contains(preview.Warning, "乱码") || !strings.Contains(preview.Warning, "已损坏") || !strings.Contains(preview.Warning, "换一条候选") {
		t.Fatalf("含替换字符的字幕应解析出已损坏警告：%q", preview.Warning)
	}
	if len(preview.Lines) != 0 {
		t.Fatalf("乱码字幕不应继续展示预览文本：%+v", preview.Lines)
	}
}
