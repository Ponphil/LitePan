package strm

import (
	"testing"

	"litepan/internal/settings"
)

func TestValidateBaseURLRejectsQueryAndFragment(t *testing.T) {
	for _, raw := range []string{
		"https://pan.example.com/litepan/?x=1",
		"https://pan.example.com/pan/#/",
		"https://pan.example.com/#section",
	} {
		if err := ValidateBaseURL(raw); err == nil {
			t.Errorf("带查询或片段的基址应被拒绝：%q", raw)
		}
	}
	for _, raw := range []string{"https://pan.example.com", "https://pan.example.com/litepan"} {
		if err := ValidateBaseURL(raw); err != nil {
			t.Errorf("普通基址或子路径基址应允许：%q %v", raw, err)
		}
	}
}

func TestUpdateRuntimeSettingsRejectsQueryAndFragmentBaseURL(t *testing.T) {
	svc, _ := testService(t)
	for _, raw := range []string{
		"https://pan.example.com/litepan/?x=1",
		"https://pan.example.com/pan/#/",
	} {
		if err := svc.UpdateRuntimeSettings(t.Context(), map[string]string{settings.KeyStrmBaseURL: raw}); err == nil {
			t.Fatalf("普通保存设置也不能写入带查询或片段的基址：%q", raw)
		}
	}
	if err := svc.UpdateRuntimeSettings(t.Context(), map[string]string{settings.KeyStrmBaseURL: " https://pan.example.com/litepan/ "}); err != nil {
		t.Fatal(err)
	}
	if got := svc.settings.String(settings.KeyStrmBaseURL); got != "https://pan.example.com/litepan" {
		t.Fatalf("合法基址应规范化保存，得到 %q", got)
	}
}

func TestReplaceBaseInLineKeepsLitePanSuffix(t *testing.T) {
	const newBase = "https://pan.example.com/litepan"
	const suffix = "/api/strm/play/12/abc/t/token/n/demo.mkv"

	tests := []struct {
		name    string
		line    string
		newBase string
		want    string
		changed bool
	}{
		{
			name:    "替换旧基址",
			line:    "https://old.example.com" + suffix,
			newBase: newBase,
			want:    newBase + suffix,
			changed: true,
		},
		{
			name:    "旧基址带子路径时保留原始后缀",
			line:    "https://old.example.com/old-prefix" + suffix,
			newBase: newBase,
			want:    newBase + suffix,
			changed: true,
		},
		{
			name:    "重复替换保持结果不变",
			line:    newBase + suffix,
			newBase: newBase,
			want:    newBase + suffix,
			changed: false,
		},
		{
			name:    "非 LitePan 链接仍只替换域名部分",
			line:    "https://cdn.example.com/videos/demo.m3u8",
			newBase: newBase,
			want:    newBase + "/videos/demo.m3u8",
			changed: true,
		},
		{
			name:    "查询参数中的播放地址不改变实际路径",
			line:    "https://cdn.example.com/file?src=" + suffix,
			newBase: newBase,
			want:    newBase + "/file?src=" + suffix,
			changed: true,
		},
		{
			name:    "普通路径中恰好含有同名目录",
			line:    "https://cdn.example.com/media/api/strm/trailer.mkv",
			newBase: newBase,
			want:    newBase + "/media/api/strm/trailer.mkv",
			changed: true,
		},
		{
			name:    "路径型播放地址保留编码和参数",
			line:    "https://old.example.com/base/api/strm/path/1/root/dir/t/abc/n/a%20b.mkv?s=1#x",
			newBase: newBase,
			want:    newBase + "/api/strm/path/1/root/dir/t/abc/n/a%20b.mkv?s=1#x",
			changed: true,
		},
		{
			name:    "新基址不带子路径",
			line:    "https://old.example.com" + suffix,
			newBase: "https://pan.example.com",
			want:    "https://pan.example.com" + suffix,
			changed: true,
		},
		{
			name:    "非 URL 行不改写",
			line:    "not a url",
			newBase: newBase,
			want:    "not a url",
			changed: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, changed := replaceBaseInLine(tt.line, tt.newBase)
			if got != tt.want || changed != tt.changed {
				t.Fatalf("replaceBaseInLine() = %q, %v，期望 %q，%v", got, changed, tt.want, tt.changed)
			}
		})
	}
}

func TestReplaceBaseInLineIsIdempotent(t *testing.T) {
	const base = "https://pan.example.com/litepan"
	const line = "https://old.example.com/api/strm/play/12/abc/t/token/n/demo.mkv"

	first, changed := replaceBaseInLine(line, base)
	if !changed {
		t.Fatal("第一次替换应返回 changed=true")
	}
	second, changedAgain := replaceBaseInLine(first, base)
	if changedAgain {
		t.Fatalf("再次替换不应继续变化：%q -> %q", first, second)
	}
	if second != first {
		t.Fatalf("重复替换结果应保持不变：%q -> %q", first, second)
	}
}
