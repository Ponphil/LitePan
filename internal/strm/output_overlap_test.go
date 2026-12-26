package strm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"litepan/internal/domain"
)

func TestTaskOutputPathsOverlap(t *testing.T) {
	for _, tt := range []struct {
		a, b string
		want bool
	}{
		{"电影", "电影", true},
		{"电影", "电影/子目录", true},
		{"电影/子目录", "电影", true},
		{"电影", "电影2", false},
		{"电影/A", "电影/B", false},
		{"Movies", "movies", true},
		{"Movies/子目录", "movies", true},
		{"Café", "Cafe\u0301", true},
		{"Café/子目录", "Cafe\u0301", true},
	} {
		if got := taskOutputPathsOverlap(tt.a, tt.b); got != tt.want {
			t.Errorf("overlap(%q, %q) = %v, want %v", tt.a, tt.b, got, tt.want)
		}
	}
}

func TestCreateTaskRejectsOverlappingOutputPaths(t *testing.T) {
	svc, st := testService(t)
	svc.strmDir = t.TempDir()
	parent := createOutputMoveTask(t, svc, st, "")
	_, err := svc.CreateTask(t.Context(), &domain.StrmTask{
		Name:         "子任务",
		AccountID:    parent.AccountID,
		ParentID:     "0",
		Path:         "/电影",
		Recursive:    true,
		GroupDir:     "夸克电影",
		OutputFolder: "子目录",
	})
	if err == nil || !strings.Contains(err.Error(), "重叠") {
		t.Fatalf("父目录下创建子任务应被拒绝，得到 %v", err)
	}
	if sibling, err := svc.CreateTask(t.Context(), &domain.StrmTask{
		Name:         "并列任务",
		AccountID:    parent.AccountID,
		ParentID:     "0",
		Path:         "/电影",
		Recursive:    true,
		OutputFolder: "并列输出",
	}); err != nil || sibling == nil {
		t.Fatalf("并列输出目录应允许创建，得到 task=%v err=%v", sibling, err)
	}
}

func TestExistingOverlappingTaskBlocksMoveAndFileDelete(t *testing.T) {
	svc, st := testService(t)
	svc.strmDir = t.TempDir()
	parent := createOutputMoveTask(t, svc, st, "")
	child := svc.normalizeTask(domain.StrmTask{
		Name:         "子任务",
		AccountID:    parent.AccountID,
		ParentID:     "0",
		Path:         "/电影",
		Recursive:    true,
		GroupDir:     "夸克电影",
		OutputFolder: "子目录",
	})
	childID, err := st.StrmTasks.Create(t.Context(), &child)
	if err != nil {
		t.Fatal(err)
	}
	_ = childID
	oldDir := TaskOutputDir(svc.strmDir, "夸克电影")
	if err := os.MkdirAll(oldDir, 0o755); err != nil {
		t.Fatal(err)
	}
	oldFile := filepath.Join(oldDir, "keep.strm")
	if err := os.WriteFile(oldFile, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}

	input := *parent
	input.GroupDir = "新目录"
	input.OutputFolder = "新输出"
	if _, err := svc.UpdateTask(t.Context(), parent.ID, &input); err == nil || !strings.Contains(err.Error(), "重叠") {
		t.Fatalf("已有重叠任务时不应整目录搬移，得到 %v", err)
	}
	if _, err := os.Stat(oldFile); err != nil {
		t.Fatalf("拒绝更新后旧目录应保留：%v", err)
	}

	if err := svc.DeleteTask(t.Context(), parent.ID, true); err == nil || !strings.Contains(err.Error(), "重叠") {
		t.Fatalf("已有重叠任务时不应删除共享目录，得到 %v", err)
	}
	if _, err := os.Stat(oldFile); err != nil {
		t.Fatalf("拒绝删除后旧目录应保留：%v", err)
	}
	if err := svc.DeleteTask(t.Context(), parent.ID, false); err != nil {
		t.Fatalf("仍应允许只删除任务记录：%v", err)
	}
}
