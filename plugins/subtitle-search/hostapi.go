package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type hostFile struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	IsDir bool   `json:"is_dir"`
}

type hostUploadData struct {
	Conflict bool   `json:"conflict"`
	FileID   string `json:"file_id"`
	ParentID string `json:"parent_id"`
	Filename string `json:"filename"`
	Size     int64  `json:"size"`
}

type hostEnvelope struct {
	Success bool            `json:"success"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func (e pluginEnv) sourceURL(accountID int64, fileID string) string {
	query := url.Values{
		"account_id": {strconv.FormatInt(accountID, 10)},
		"file_id":    {fileID},
	}
	return e.baseURL + "/api/open/v1/files/content?" + query.Encode()
}

func (e pluginEnv) fileInfo(ctx context.Context, accountID int64, fileID string) (hostFile, error) {
	query := url.Values{
		"account_id": {strconv.FormatInt(accountID, 10)},
		"file_id":    {fileID},
	}
	raw, err := e.hostGet(ctx, "/api/open/v1/files/info?"+query.Encode())
	if err != nil {
		return hostFile{}, err
	}
	var file hostFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return hostFile{}, errors.New("文件信息格式不正确")
	}
	return file, nil
}

func (e pluginEnv) parseFilenameFromHost(ctx context.Context, name string) (filenameHints, error) {
	query := url.Values{"name": {name}, "kind": {"file"}}
	raw, err := e.hostGet(ctx, "/api/open/v1/media/parse-name?"+query.Encode())
	if err != nil {
		return filenameHints{}, err
	}
	var parsed struct {
		Title   string `json:"title"`
		Year    *int   `json:"year"`
		Season  *int   `json:"season"`
		Episode *int   `json:"episode"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return filenameHints{}, errors.New("LitePan 文件解析结果格式不正确")
	}
	if strings.TrimSpace(parsed.Title) == "" {
		return filenameHints{}, errors.New("LitePan 文件解析结果没有片名")
	}
	return filenameHints{
		Title:   strings.TrimSpace(parsed.Title),
		Year:    optionalIntText(parsed.Year),
		Season:  optionalIntText(parsed.Season),
		Episode: optionalIntText(parsed.Episode),
	}, nil
}

func optionalIntText(value *int) string {
	if value == nil {
		return ""
	}
	return strconv.Itoa(*value)
}

func (e pluginEnv) hostGet(ctx context.Context, path string) (json.RawMessage, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, e.baseURL+path, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+e.token)
	response, err := e.httpClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("请求 LitePan 失败：%w", err)
	}
	defer response.Body.Close()
	body, err := readBody(response.Body, 8<<20)
	if err != nil {
		return nil, errors.New("读取 LitePan 响应失败")
	}
	var envelope hostEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, fmt.Errorf("LitePan 返回了无法解析的响应（HTTP %d）", response.StatusCode)
	}
	if !envelope.Success {
		return nil, errors.New(hostMessage(envelope, "LitePan 请求失败"))
	}
	return envelope.Data, nil
}

func (e pluginEnv) readRange(ctx context.Context, accountID int64, fileID string, start, length int64) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		data, err := e.readRangeOnce(ctx, accountID, fileID, start, length)
		if err == nil {
			return data, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			break
		}
		if attempt == 0 {
			time.Sleep(80 * time.Millisecond)
		}
	}
	return nil, lastErr
}

func (e pluginEnv) readRangeOnce(ctx context.Context, accountID int64, fileID string, start, length int64) ([]byte, error) {
	if start < 0 || length <= 0 || start+length-1 < start {
		return nil, errors.New("读取范围无效")
	}
	query := url.Values{
		"account_id": {strconv.FormatInt(accountID, 10)},
		"file_id":    {fileID},
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, e.baseURL+"/api/open/v1/files/content?"+query.Encode(), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+e.token)
	request.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, start+length-1))
	response, err := e.httpClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("range 读取失败：%w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusPartialContent {
		return nil, fmt.Errorf("网盘没有返回 Range 内容（HTTP %d）", response.StatusCode)
	}
	data, err := readBody(response.Body, length+1)
	if err != nil {
		return nil, errors.New("range 内容读取失败")
	}
	if int64(len(data)) != length {
		return nil, errors.New("range 内容长度不完整")
	}
	return data, nil
}

func (e pluginEnv) uploadSubtitle(ctx context.Context, accountID int64, parentID, filename string, data []byte, overwrite bool) (hostUploadData, error) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("account_id", strconv.FormatInt(accountID, 10))
	_ = writer.WriteField("parent_id", parentID)
	_ = writer.WriteField("filename", filename)
	policy := "fail"
	if overwrite {
		policy = "overwrite"
	}
	_ = writer.WriteField("conflict_policy", policy)
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		return hostUploadData{}, err
	}
	if _, err := part.Write(data); err != nil {
		return hostUploadData{}, err
	}
	if err := writer.Close(); err != nil {
		return hostUploadData{}, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, e.baseURL+"/api/open/v1/files/upload", &body)
	if err != nil {
		return hostUploadData{}, err
	}
	request.Header.Set("Authorization", "Bearer "+e.token)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	response, err := e.httpClient.Do(request)
	if err != nil {
		return hostUploadData{}, fmt.Errorf("上传字幕失败：%w", err)
	}
	defer response.Body.Close()
	raw, err := readBody(response.Body, 4<<20)
	if err != nil {
		return hostUploadData{}, errors.New("读取上传结果失败")
	}
	var envelope hostEnvelope
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return hostUploadData{}, fmt.Errorf("上传响应格式不正确（HTTP %d）", response.StatusCode)
	}
	if !envelope.Success {
		return hostUploadData{}, errors.New(hostMessage(envelope, "上传字幕失败"))
	}
	var result hostUploadData
	if err := json.Unmarshal(envelope.Data, &result); err != nil {
		return hostUploadData{}, errors.New("上传结果格式不正确")
	}
	return result, nil
}

func readBody(reader io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("响应超过大小限制")
	}
	return data, nil
}

func hostMessage(envelope hostEnvelope, fallback string) string {
	if strings.TrimSpace(envelope.Message) != "" {
		return strings.TrimSpace(envelope.Message)
	}
	return fallback
}
