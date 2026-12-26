package main

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func testSubtitleRangeServer(t *testing.T, file []byte) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/api/open/v1/files/content" {
			http.NotFound(writer, request)
			return
		}
		if request.Header.Get("Authorization") != "Bearer test-token" {
			http.Error(writer, "unauthorized", http.StatusUnauthorized)
			return
		}
		rangeHeader := strings.TrimPrefix(request.Header.Get("Range"), "bytes=")
		parts := strings.SplitN(rangeHeader, "-", 2)
		if len(parts) != 2 {
			http.Error(writer, "bad range", http.StatusBadRequest)
			return
		}
		start, _ := strconv.Atoi(parts[0])
		end, _ := strconv.Atoi(parts[1])
		if start < 0 || end < start || end >= len(file) {
			http.Error(writer, "bad range", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		writer.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(file)))
		writer.WriteHeader(http.StatusPartialContent)
		_, _ = writer.Write(file[start : end+1])
	}))
}

func TestComputeThunderCID(t *testing.T) {
	file := make([]byte, 100000)
	for index := range file {
		file[index] = byte(index * 31)
	}
	server := testSubtitleRangeServer(t, file)
	defer server.Close()
	env := pluginEnv{baseURL: server.URL, token: "test-token", httpClient: server.Client()}
	ctx := context.Background()

	got, err := computeThunderCID(ctx, env, 7, "video-1", int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	digest := sha1.New()
	_, _ = digest.Write(file[:0x5000])
	_, _ = digest.Write(file[len(file)/3 : len(file)/3+0x5000])
	_, _ = digest.Write(file[len(file)-0x5000:])
	if want := strings.ToUpper(hex.EncodeToString(digest.Sum(nil))); got != want {
		t.Fatalf("迅雷 CID 不一致\n got=%s\nwant=%s", got, want)
	}
}

func TestHashRejectsMissingRangeSupport(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write(make([]byte, 100000))
	}))
	defer server.Close()
	env := pluginEnv{baseURL: server.URL, token: "test-token", httpClient: server.Client()}
	if _, err := computeThunderCID(context.Background(), env, 1, "x", 100000); err == nil {
		t.Fatal("Range 被忽略时应失败")
	}
}

func TestHashSamplingRejectsSmallFiles(t *testing.T) {
	if _, err := thunderRanges(0xf000 - 1); err == nil {
		t.Fatal("过小文件不应采样迅雷 CID")
	}
}
