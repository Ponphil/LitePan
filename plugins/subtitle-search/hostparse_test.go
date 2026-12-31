package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"litepan/plugins/internal/pluginrpc"
)

func TestParseFilenameFromHost(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/api/open/v1/media/parse-name" || request.URL.Query().Get("name") != "三体.S01E01.2023.1080p.WEB-DL.H265.mkv" {
			http.Error(writer, "bad request", http.StatusBadRequest)
			return
		}
		_, _ = writer.Write([]byte(`{"success":true,"data":{"title":"三体","year":2023,"season":1,"episode":1,"type":"episode"}}`))
	}))
	defer server.Close()
	env := pluginEnv{baseURL: server.URL, token: "test", httpClient: server.Client()}
	got, err := env.parseFilenameFromHost(context.Background(), "三体.S01E01.2023.1080p.WEB-DL.H265.mkv")
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "三体" || got.Year != "2023" || got.Season != "1" || got.Episode != "1" {
		t.Fatalf("host 文件名解析结果异常：%+v", got)
	}
}

func TestSubtitlePathIDs(t *testing.T) {
	const file = "/电影/影片.mkv "
	if _, id, err := pluginrpc.FileInput(map[string]any{"account_id": 1, "file_id": file}); err != nil || id != file {
		t.Fatalf("读取影片 ID = %q，错误 %v", id, err)
	}
	if _, _, err := pluginrpc.FileInput(map[string]any{"account_id": 1, "file_id": " "}); err == nil {
		t.Fatal("不应接受空白文件 ID")
	}
	const parent = "/字幕 "
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte("测试字幕"))
			return
		}
		if got := r.FormValue("parent_id"); got != parent {
			t.Errorf("保存目录 ID = %q，期望 %q", got, parent)
		}
		_, _ = w.Write([]byte(`{"success":true,"data":{}}`))
	}))
	defer server.Close()
	env := pluginEnv{baseURL: server.URL, httpClient: server.Client()}
	if _, err := saveAction(t.Context(), env, map[string]any{
		"account_id": 1, "parent_id": parent, "filename": "影片.srt", "source": "thunder", "url": server.URL,
	}); err != nil {
		t.Fatal(err)
	}
}
