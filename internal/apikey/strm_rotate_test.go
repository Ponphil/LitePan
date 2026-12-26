package apikey

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"litepan/internal/settings"
	"litepan/internal/store"
	"litepan/internal/strm"
)

func TestRotateStrmKeyReportsFailuresAndRepairsRetiredLinks(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, store.Options{Memory: true})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	cfg, err := settings.New(ctx, store.New(db).Configs)
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	cfg.SetLogger(slog.New(slog.NewTextHandler(&logs, nil)))
	dir := t.TempDir()
	secret := []byte("test-secret")
	svc := New(Options{Settings: cfg, StrmDir: dir, Secret: secret})
	first, err := svc.RotateStrmKey(ctx, false)
	if err != nil || !first.KeyRotated || first.ReplaceResult != nil {
		t.Fatalf("只换密钥时不应改写文件，%v", err)
	}
	playURL := func(key string) string {
		return strm.BuildPlayURL("https://site.example/sub", 1, "x", "电影 1.mkv", key, true, secret) + "?v=1#f\n"
	}
	old := first.StrmKey.Key
	broken := filepath.Join(dir, "未改写.strm")
	if err := os.Symlink("失效", broken); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "影片.strm")
	if err := os.WriteFile(path, []byte(playURL(old)), 0o600); err != nil {
		t.Fatal(err)
	}
	next, err := svc.RotateStrmKey(ctx, true)
	rep := next.ReplaceResult
	if err != nil || !next.KeyRotated || next.StrmKey.Key == old || cfg.String(settings.KeyStrmToken) != next.StrmKey.Key {
		t.Fatalf("部分改写失败时应明确新密钥已经生效，%v", err)
	}
	if rep == nil || rep.Total != 2 || rep.Updated != 1 || rep.Failed != 1 || !slices.Equal(rep.FailedPaths, []string{"未改写.strm"}) {
		t.Fatalf("改写统计不符，实际为 %+v", rep)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != playURL(next.StrmKey.Key) {
		t.Fatalf("签名、文件名编码或查询参数不符，%v", err)
	}
	if err := os.Remove(broken); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(dir, "其他实例.strm")
	for file, token := range map[string]string{broken: old, foreign: "foreign"} {
		if err := os.WriteFile(file, []byte(playURL(token)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	last, err := svc.RotateStrmKey(ctx, true)
	rep = last.ReplaceResult
	if err != nil || rep == nil || rep.Total != 3 || rep.Matched != 2 || rep.Updated != 2 || rep.Failed != 0 {
		t.Fatalf("应补改本实例的历史链接，实际为 %+v，%v", rep, err)
	}
	for file, token := range map[string]string{broken: last.StrmKey.Key, path: last.StrmKey.Key, foreign: "foreign"} {
		if data, err := os.ReadFile(file); err != nil || string(data) != playURL(token) {
			t.Fatalf("%s 内容不符，%v", file, err)
		}
	}
	for _, token := range []string{old, next.StrmKey.Key, last.StrmKey.Key} {
		if strings.Contains(logs.String(), token) {
			t.Fatal("日志中包含明文密钥")
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	failed, err := svc.RotateStrmKey(cancelled, true)
	if err == nil || failed.KeyRotated || failed.ReplaceResult != nil || cfg.String(settings.KeyStrmToken) != last.StrmKey.Key {
		t.Fatal("保存设置失败时应保留原密钥，不写文件")
	}
}
