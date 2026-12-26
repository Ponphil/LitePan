package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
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
