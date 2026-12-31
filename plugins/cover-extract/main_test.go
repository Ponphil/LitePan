package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"litepan/plugins/internal/pluginrpc"
)

func TestCoverPathIDs(t *testing.T) {
	const file = "/电影/影片.mkv "
	if _, id, err := pluginrpc.FileInput(map[string]any{"account_id": 1, "file_id": file}); err != nil || id != file {
		t.Fatalf("读取影片 ID = %q，错误 %v", id, err)
	}
	if _, _, err := pluginrpc.FileInput(map[string]any{"account_id": 1, "file_id": " "}); err == nil {
		t.Fatal("不应接受空白文件 ID")
	}
	const parent = "/海报 "
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.FormValue("parent_id"); got != parent {
			t.Errorf("保存目录 ID = %q，期望 %q", got, parent)
		}
		_, _ = w.Write([]byte(`{"success":true,"data":{}}`))
	}))
	defer server.Close()
	if _, err := savePosterAction(pluginEnv{baseURL: server.URL}, map[string]any{
		"account_id": 1, "parent_id": parent, "data_base64": "AQ==",
	}); err != nil {
		t.Fatal(err)
	}
}
