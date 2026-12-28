package pluginrpc

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestServeV1(t *testing.T) {
	const lines = `{
{"type":"invoke","request_id":"a","tool":"list","input":{"path":"电影"}}
{"type":"invoke","request_id":"b","tool":"fail"}
{"type":"invoke","request_id":"c","tool":"list","input":{"path":"剧集"}}
`
	var out bytes.Buffer
	err := serve(strings.NewReader(lines), &out, Options{MaxLine: 1 << 20}, func(req Request) (any, error) {
		if req.Tool == "fail" {
			return nil, errors.New("失败")
		}
		return req.Input["path"], nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"type":"error","message":"请求格式不正确"}
{"type":"result","request_id":"a","result":"电影"}
{"type":"error","request_id":"b","message":"失败"}
{"type":"result","request_id":"c","result":"剧集"}
`
	if out.String() != want {
		t.Fatalf("逐行响应不符\n%s", out.String())
	}
}

func TestServeRequestID(t *testing.T) {
	for _, tc := range []struct {
		requireID  bool
		line, want string
	}{
		{true, `{"type":"invoke"}`, `{"type":"error","request_id":"","message":"请求类型不正确"}`},
		{true, `{"type":"other","request_id":"x"}`, `{"type":"error","request_id":"x","message":"请求类型不正确"}`},
		{false, `{"type":"other","request_id":"x"}`, `{"type":"error","message":"请求格式不正确"}`},
		{false, `{"type":"invoke"}`, `{"type":"result","result":{"ok":true}}`},
	} {
		var out bytes.Buffer
		opts := Options{MaxLine: 1 << 20, RequireID: tc.requireID}
		err := serve(strings.NewReader(tc.line), &out, opts, func(Request) (any, error) {
			return json.RawMessage(`{"ok":true}`), nil
		})
		if err != nil || strings.TrimSpace(out.String()) != tc.want {
			t.Errorf("输入 %s，响应 %s，错误 %v", tc.line, out.String(), err)
		}
	}
}
