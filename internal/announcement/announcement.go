// Package announcement 拉取并缓存后台公告，远端不可用时静默降级。
package announcement

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"litepan/internal/httpx"
)

// DefaultURL 是公告文件地址。旧 announcement.json 继续供旧版客户端读取。
const DefaultURL = "https://www.litepan.top/announcement-v2.json"

// Entry 是看点或更新条目的标题与正文。
type Entry struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

// UpdateGroup 按分类组织更新条目。
type UpdateGroup struct {
	Category string  `json:"category"`
	Items    []Entry `json:"items"`
}

// Announcement 是解析后的公告内容。
type Announcement struct {
	// NoticeVersion 用于公告判重与已读，缺失时使用内容哈希。
	NoticeVersion string        `json:"notice_version"`
	Version       string        `json:"version"`
	Title         string        `json:"dialog_title"`
	Lead          string        `json:"lead"`
	Highlights    []Entry       `json:"highlights"`
	Updates       []UpdateGroup `json:"updates"`
	Notes         []string      `json:"notes"`
	FetchedAt     time.Time     `json:"fetched_at"`
}

const (
	fetchTimeout = 10 * time.Second
	cacheTTL     = 10 * time.Minute
	// failCooldown 避免失败后频繁请求远端。
	failCooldown = 5 * time.Minute
	// maxBodyBytes 远端文件大小上限，防止异常大文件拖垮请求。
	maxBodyBytes = 512 * 1024
)

// Service 拉取并缓存公告。
type Service struct {
	url    string
	client *http.Client

	mu       sync.Mutex
	cached   *Announcement
	cachedAt time.Time
	failedAt time.Time
}

// New 构造公告服务。
func New(url string) *Service {
	return &Service{
		url:    strings.TrimSpace(url),
		client: &http.Client{Timeout: fetchTimeout},
	}
}

// Enabled 返回公告服务是否配置了远端文件。
func (s *Service) Enabled() bool {
	return s.url != ""
}

// Fetch 返回当前公告；拉取失败时静默返回旧缓存。
func (s *Service) Fetch(ctx context.Context) (*Announcement, error) {
	if s.url == "" {
		return nil, nil
	}
	s.mu.Lock()
	now := time.Now()
	if s.cached != nil && now.Sub(s.cachedAt) < cacheTTL {
		item := cloneAnnouncement(s.cached)
		s.mu.Unlock()
		return item, nil
	}
	if !s.failedAt.IsZero() && now.Sub(s.failedAt) < failCooldown {
		item := cloneAnnouncement(s.cached)
		s.mu.Unlock()
		return item, nil
	}
	s.mu.Unlock()

	body, err := s.fetchBody(ctx)
	if err != nil {
		return s.fallbackAfterFailure(), nil
	}

	item := parse(body)
	if item == nil {
		return s.fallbackAfterFailure(), nil
	}
	item.FetchedAt = time.Now()
	s.mu.Lock()
	s.cached = item
	s.cachedAt = item.FetchedAt
	s.failedAt = time.Time{}
	s.mu.Unlock()
	return cloneAnnouncement(item), nil
}

func (s *Service) fallbackAfterFailure() *Announcement {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failedAt = time.Now()
	return cloneAnnouncement(s.cached)
}

func (s *Service) fetchBody(ctx context.Context) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", httpx.DefaultUserAgent)
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxBodyBytes {
		return nil, fmt.Errorf("announcement file exceeds %d bytes", maxBodyBytes)
	}
	return body, nil
}

// parse 只接受新版公告 JSON。格式异常、非 JSON 或缺少 version 时返回 nil，
// 调用方静默沿用旧缓存或返回暂无公告，避免把错误页和损坏内容展示给用户。
func parse(raw []byte) *Announcement {
	text := strings.TrimSpace(string(raw))
	if text == "" || text[0] != '{' {
		return nil
	}
	var ja jsonAnnouncement
	if err := json.Unmarshal(raw, &ja); err != nil {
		return nil
	}
	version := strings.TrimSpace(ja.Version)
	if version == "" {
		return nil
	}
	noticeVersion := strings.TrimSpace(ja.NoticeVersion)
	if noticeVersion == "" {
		noticeVersion = contentHash(text)
	}
	title := strings.TrimSpace(ja.Title)
	if title == "" {
		title = "公告"
	}
	return &Announcement{
		NoticeVersion: noticeVersion,
		Version:       version,
		Title:         title,
		Lead:          normalizeVisible(ja.Lead),
		Highlights:    parseEntries(ja.Highlights),
		Updates:       parseUpdateGroups(ja.Updates),
		Notes:         parseNotes(ja.Notes),
	}
}

type jsonAnnouncement struct {
	NoticeVersion string        `json:"notice_version"`
	Version       string        `json:"version"`
	Title         string        `json:"dialog_title"`
	Lead          string        `json:"lead"`
	Highlights    []Entry       `json:"highlights"`
	Updates       []UpdateGroup `json:"updates"`
	Notes         []string      `json:"notes"`
}

func parseEntries(items []Entry) []Entry {
	out := make([]Entry, 0, len(items))
	for _, item := range items {
		item.Title = strings.TrimSpace(item.Title)
		item.Body = strings.TrimSpace(item.Body)
		if item.Title == "" && item.Body == "" {
			continue
		}
		out = append(out, item)
	}
	return out
}

func parseUpdateGroups(groups []UpdateGroup) []UpdateGroup {
	out := make([]UpdateGroup, 0, len(groups))
	for _, group := range groups {
		group.Category = strings.TrimSpace(group.Category)
		group.Items = parseEntries(group.Items)
		if len(group.Items) == 0 {
			continue
		}
		out = append(out, group)
	}
	return out
}

func parseNotes(notes []string) []string {
	out := make([]string, 0, len(notes))
	for _, note := range notes {
		note = strings.TrimSpace(note)
		if note != "" {
			out = append(out, note)
		}
	}
	return out
}

// normalizeVisible 归一化可选概述：空值、none、false（不区分大小写）视为不显示。
func normalizeVisible(v string) string {
	v = strings.TrimSpace(v)
	switch strings.ToLower(v) {
	case "", "none", "false":
		return ""
	}
	return v
}

func cloneAnnouncement(item *Announcement) *Announcement {
	if item == nil {
		return nil
	}
	clone := *item
	clone.Highlights = make([]Entry, len(item.Highlights))
	copy(clone.Highlights, item.Highlights)
	clone.Notes = make([]string, len(item.Notes))
	copy(clone.Notes, item.Notes)
	clone.Updates = make([]UpdateGroup, len(item.Updates))
	for i, group := range item.Updates {
		items := make([]Entry, len(group.Items))
		copy(items, group.Items)
		clone.Updates[i] = UpdateGroup{Category: group.Category, Items: items}
	}
	return &clone
}

func contentHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}
