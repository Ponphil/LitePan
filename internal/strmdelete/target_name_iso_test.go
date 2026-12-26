package strmdelete

import (
	"testing"

	"litepan/internal/domain"
)

func TestTargetNameMatchesISOAndLegacyNames(t *testing.T) {
	tests := []struct {
		name      string
		remote    string
		localName string
		want      bool
	}{
		{name: "ISO 保留扩展名", remote: "影片.iso", localName: "影片.iso.strm", want: true},
		{name: "ISO 旧命名仍兼容", remote: "影片.iso", localName: "影片.strm", want: true},
		{name: "ISO 与同名 MKV 都可成为候选", remote: "影片.iso.mkv", localName: "影片.iso.strm", want: true},
		{name: "不相关的 MKV 不应命中", remote: "影片.mkv", localName: "影片.iso.strm", want: false},
		{name: "安全文件名可命中", remote: "a/b.iso", localName: "a_b.iso.strm", want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := targetNameMatches(domain.FileItem{Name: tt.remote}, tt.localName, true, false)
			if got != tt.want {
				t.Fatalf("targetNameMatches(%q, %q) = %v，期望 %v", tt.remote, tt.localName, got, tt.want)
			}
		})
	}
}

func TestResolveISOChecksOtherMediaBeforeFiltering(t *testing.T) {
	s, files, task := newDeleteTestService(t, 5, StrategyBlock)
	files.tree["root"] = []domain.FileItem{
		{ID: "iso", Name: "影片.iso"}, {ID: "mkv", Name: "影片.iso.mkv"}, {ID: "nfo", Name: "影片.iso.nfo"},
	}
	for _, ext := range []string{"mkv", "iso", "mkv;iso"} {
		task.Extensions = ext
		if item, _, err := s.resolveTarget(t.Context(), task, "影片.iso.strm", false, map[string][]domain.FileItem{}); err == nil {
			t.Fatalf("扩展名 %q 不应选中歧义目标 %+v", ext, item)
		}
	}
	task.Extensions = "iso"
	files.tree["root"][1].Name = "影片.iso.m4v"
	if _, _, err := s.resolveTarget(t.Context(), task, "影片.iso.strm", false, map[string][]domain.FileItem{}); err == nil {
		t.Fatal("已排除的默认媒体类型仍需参与歧义判断")
	}
	task.Extensions = "mkv"
	files.tree["root"][1].Name = "影片.iso.mkv"
	files.tree["root"] = files.tree["root"][1:]
	item, _, err := s.resolveTarget(t.Context(), task, "影片.iso.strm", false, map[string][]domain.FileItem{})
	if err != nil || item.ID != "mkv" {
		t.Fatalf("同名 NFO 不应影响唯一的媒体文件，结果 %v, %v", item, err)
	}
}

func TestResolveSkipsGifMetadataSidecar(t *testing.T) {
	s, files, task := newDeleteTestService(t, 5, StrategyBlock)
	task.Extensions = "iso"
	files.tree["root"] = []domain.FileItem{
		{ID: "iso", Name: "影片.iso"},
		{ID: "gif", Name: "影片.iso.gif"},
	}
	item, _, err := s.resolveTarget(t.Context(), task, "影片.iso.strm", false, map[string][]domain.FileItem{})
	if err != nil || item.ID != "iso" {
		t.Fatalf("默认元数据扩展名 gif 不应阻断唯一媒体删除：%+v, %v", item, err)
	}
}

func TestResolveRejectsExcludedCustomExtensionCandidate(t *testing.T) {
	s, files, task := newDeleteTestService(t, 5, StrategyBlock)
	task.Extensions = "mkv"
	files.tree["root"] = []domain.FileItem{
		{ID: "vob", Name: "影片.iso.vob"},
		{ID: "mkv", Name: "影片.iso.mkv"},
	}
	if item, _, err := s.resolveTarget(t.Context(), task, "影片.iso.strm", false, map[string][]domain.FileItem{}); err == nil {
		t.Fatalf("已排除的自定义媒体不应被跳过：%+v", item)
	}
}
