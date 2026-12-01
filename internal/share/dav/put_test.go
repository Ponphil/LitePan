package dav

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"litepan/internal/core/driverexec"
	"litepan/internal/domain"
	"litepan/internal/driver"
	"litepan/internal/file"
)

type putTestAccounts struct{ domain.AccountRepository }

func (putTestAccounts) List(context.Context) ([]*domain.Account, error) {
	return []*domain.Account{{ID: 1, Name: "盘", IsActive: true}}, nil
}

type putTestDriver struct {
	driver.Driver
	item    domain.FileItem
	listErr error
	writes  int
}

func (d *putTestDriver) ListFiles(context.Context, string) ([]domain.FileItem, error) {
	if d.listErr != nil || d.item.ID == "" {
		return nil, d.listErr
	}
	return []domain.FileItem{d.item}, nil
}

func (d *putTestDriver) GetFileInfo(context.Context, string) (*domain.FileItem, error) {
	return &d.item, nil
}

func (d *putTestDriver) UploadLocalFile(_ context.Context, req driver.LocalUploadRequest) (*driver.LocalUploadResult, error) {
	d.writes++
	d.item = domain.FileItem{ID: "file", Name: req.FileName, Size: 3, ModTime: d.item.ModTime.Add(time.Nanosecond)}
	return &driver.LocalUploadResult{FileID: d.item.ID, FileName: d.item.Name, Size: d.item.Size}, nil
}

type putTestProvider struct{ driver *putTestDriver }

func (p putTestProvider) Get(context.Context, int64) (driver.Driver, error) { return p.driver, nil }

func TestConditionalPutUsesCurrentResource(t *testing.T) {
	mod := time.Date(2026, 12, 1, 12, 0, 0, 100, time.UTC)
	current := domain.FileItem{ID: "file", Name: "a.txt", Size: 3, ModTime: mod}
	tag := stableFileETag(current)
	for _, tc := range []struct {
		name, header, value string
		existing            bool
		listErr             error
		status              int
	}{
		{"版本吻合", "If-Match", `"older", ` + tag, true, nil, 204},
		{"旧版本", "If-Match", `"older"`, true, nil, 412},
		{"弱标签不能强匹配", "If-Match", "W/" + tag, true, nil, 412},
		{"弱标签可以排除匹配", "If-None-Match", "W/" + tag, true, nil, 412},
		{"创建已存在", "If-None-Match", "*", true, nil, 412},
		{"创建不存在", "If-None-Match", "*", false, nil, 201},
		{"要求存在但缺失", "If-Match", "*", false, nil, 412},
		{"文件已修改", "If-Unmodified-Since", mod.Add(-time.Second).Format(http.TimeFormat), true, nil, 412},
		{"查询失败", "", "", false, domain.Errf(domain.CodeDriverError), 502},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &putTestDriver{listErr: tc.listErr}
			if tc.existing {
				d.item = current
			}
			accounts := putTestAccounts{}
			files := file.NewService(driverexec.New(putTestProvider{d}, nil), nil, accounts, nil, nil, nil)
			s := New(Deps{Accounts: accounts, Files: files, DataDir: t.TempDir()})
			req := httptest.NewRequest(http.MethodPut, "/dav/盘/a.txt", strings.NewReader("abc"))
			if tc.header != "" {
				req.Header.Set(tc.header, tc.value)
			}
			if tc.name == "版本吻合" {
				req.Header.Set("If-Unmodified-Since", mod.Add(-time.Second).Format(http.TimeFormat))
			}
			w := httptest.NewRecorder()
			s.servePut(w, req)
			if w.Code != tc.status {
				t.Fatalf("状态=%d want=%d body=%s", w.Code, tc.status, w.Body)
			}
			if tc.status >= 400 && d.writes != 0 {
				t.Fatalf("拒绝的请求不应写入：%d", d.writes)
			}
			if tc.status < 300 {
				etag := w.Header().Get("ETag")
				infoTag, err := itemInfo(d.item).ETag(t.Context())
				if d.writes != 1 || etag == "" || etag != infoTag || (tc.existing && etag == tag) || err != nil {
					t.Fatalf("写入=%d PUT ETag=%q PROPFIND ETag=%q err=%v", d.writes, etag, infoTag, err)
				}
			}
		})
	}
}
