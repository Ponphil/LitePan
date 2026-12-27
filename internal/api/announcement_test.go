package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"litepan/internal/announcement"
	"litepan/internal/settings"
)

type announcementConfigRepo struct {
	values map[string]string
}

func (r *announcementConfigRepo) Get(_ context.Context, key string) (string, bool, error) {
	value, ok := r.values[key]
	return value, ok, nil
}

func (r *announcementConfigRepo) Set(_ context.Context, key, value string) error {
	r.values[key] = value
	return nil
}

func (r *announcementConfigRepo) All(context.Context) (map[string]string, error) {
	out := make(map[string]string, len(r.values))
	for key, value := range r.values {
		out[key] = value
	}
	return out, nil
}

type announcementAPIResponse struct {
	Success bool `json:"success"`
	Data    struct {
		Enabled bool                       `json:"enabled"`
		Item    *announcement.Announcement `json:"item"`
		Read    bool                       `json:"read"`
	} `json:"data"`
}

func announcementHandler(t *testing.T, remoteURL string, repo *announcementConfigRepo) *Handler {
	t.Helper()
	svc, err := settings.New(context.Background(), repo)
	if err != nil {
		t.Fatalf("settings.New: %v", err)
	}
	return &Handler{announcement: announcement.New(remoteURL), settings: svc}
}

func getAnnouncementData(t *testing.T, h *Handler) announcementAPIResponse {
	t.Helper()
	rec := httptest.NewRecorder()
	h.getAnnouncement(rec, httptest.NewRequest(http.MethodGet, "/api/admin/announcement", nil))
	var out announcementAPIResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response: %v (%s)", err, rec.Body.String())
	}
	return out
}

func newAnnouncementRemote(t *testing.T, noticeVersion string) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"notice_version":"` + noticeVersion + `",
			"version":"v1.2.0",
			"dialog_title":"标题",
			"highlights":[{"title":"看点","body":"内容"}],
			"updates":[{"category":"分类","items":[{"title":"条目","body":"说明"}]}],
			"notes":["注意"]
		}`))
	}))
	t.Cleanup(ts.Close)
	return ts
}

func TestAnnouncementReadStateUsesNoticeVersion(t *testing.T) {
	repo := &announcementConfigRepo{values: map[string]string{}}
	h := announcementHandler(t, newAnnouncementRemote(t, "tag-1").URL, repo)

	first := getAnnouncementData(t, h)
	if !first.Success || !first.Data.Enabled || first.Data.Item == nil {
		t.Fatalf("first response: %+v", first)
	}
	if first.Data.Item.NoticeVersion != "tag-1" || first.Data.Item.Version != "v1.2.0" || first.Data.Read {
		t.Fatalf("first item/read mismatch: %+v", first.Data)
	}

	rec := httptest.NewRecorder()
	h.markAnnouncementRead(rec, httptest.NewRequest(http.MethodPost, "/api/admin/announcement/read", strings.NewReader(`{"notice_version":"tag-1"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("mark read status=%d body=%s", rec.Code, rec.Body.String())
	}
	if repo.values[settings.KeyAnnouncementReadVersion] != "tag-1" {
		t.Fatalf("read version=%q", repo.values[settings.KeyAnnouncementReadVersion])
	}

	second := getAnnouncementData(t, h)
	if !second.Data.Read || second.Data.Item == nil || second.Data.Item.NoticeVersion != "tag-1" {
		t.Fatalf("same tag should be marked read: %+v", second.Data)
	}

	h.announcement = announcement.New(newAnnouncementRemote(t, "tag-2").URL)
	third := getAnnouncementData(t, h)
	if third.Data.Read || third.Data.Item == nil || third.Data.Item.NoticeVersion != "tag-2" {
		t.Fatalf("new tag should be unread: %+v", third.Data)
	}
}

func TestAnnouncementMissingFileReturnsNoItem(t *testing.T) {
	remote := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(remote.Close)
	repo := &announcementConfigRepo{values: map[string]string{}}
	h := announcementHandler(t, remote.URL, repo)

	resp := getAnnouncementData(t, h)
	if !resp.Success || !resp.Data.Enabled || resp.Data.Item != nil || resp.Data.Read {
		t.Fatalf("missing announcement file should return no item: %+v", resp.Data)
	}
}
