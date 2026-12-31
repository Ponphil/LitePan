package httpx

import (
	"net/http"
	"net/url"
	"strings"
)

// 请求错误会写入任务记录，不能把签名参数随错误返回。
func requestError(err error) error {
	if e, ok := err.(*url.Error); ok {
		clean := *e
		clean.URL, _, _ = strings.Cut(e.URL, "?")
		return &clean
	}
	return err
}

func Execute(client *http.Client, req *http.Request, readLimit int64) (*http.Response, []byte, error) {
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, requestError(err)
	}
	data, err := ReadLimited(resp.Body, readLimit)
	resp.Body.Close()
	if err != nil {
		return resp, nil, err
	}
	return resp, data, nil
}
