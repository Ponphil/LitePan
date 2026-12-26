package dav

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"litepan/internal/core/driverexec"
	"litepan/internal/domain"
	"litepan/internal/driver"
	"litepan/internal/file"
	"litepan/internal/upload"
	"litepan/pkg/security"
)

type putTestAccounts struct{ domain.AccountRepository }

func (putTestAccounts) List(context.Context) ([]*domain.Account, error) {
	return []*domain.Account{{ID: 1, Name: "盘", IsActive: true}}, nil
}

type putTestDriver struct {
	driver.Driver
	item       domain.FileItem
	listErr    error
	writes     int
	lastUpload driver.LocalUploadRequest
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
	data, err := os.ReadFile(req.LocalPath)
	if err != nil {
		return nil, err
	}
	d.lastUpload = req
	d.writes++
	d.item = domain.FileItem{ID: "file", Name: req.FileName, Size: int64(len(data)), ModTime: d.item.ModTime.Add(time.Nanosecond)}
	return &driver.LocalUploadResult{FileID: d.item.ID, FileName: d.item.Name, Size: d.item.Size}, nil
}

func (d *putTestDriver) RenameFile(_ context.Context, fileID, newName string) error {
	if d.item.ID != fileID {
		return os.ErrNotExist
	}
	d.item.Name = newName
	return nil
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

func TestPutPreconditionsMatchWeakZeroModTimeETag(t *testing.T) {
	current := &domain.FileItem{ID: "file", Name: "a.txt", Size: 3}
	tag := stableFileETag(*current)
	if !strings.HasPrefix(tag, "W/") {
		t.Fatalf("零 ModTime 应使用弱 ETag，得到 %q", tag)
	}
	h := http.Header{}
	h.Set("If-None-Match", tag)
	if putPreconditionsMet(h, current) {
		t.Fatal("If-None-Match 与当前弱 ETag 相同应被拒绝")
	}
}

func TestZeroByteStagingPutUploadsAndMoves(t *testing.T) {
	d := &putTestDriver{}
	accounts := putTestAccounts{}
	files := file.NewService(driverexec.New(putTestProvider{d}, nil), nil, accounts, nil, nil, nil)
	s := New(Deps{Accounts: accounts, Files: files, DataDir: t.TempDir()})
	put := httptest.NewRequest(http.MethodPut, "/dav/盘/1.jpg.~#0", strings.NewReader(""))
	w := httptest.NewRecorder()
	s.servePut(w, put)
	if w.Code != http.StatusCreated || d.writes != 1 || d.item.Name != "1.jpg.~#0" || d.item.Size != 0 {
		t.Fatalf("零字节暂存 PUT 应真实上传：状态=%d 写入=%d 项=%+v", w.Code, d.writes, d.item)
	}
	move := moveRequest("1.jpg.~#0", "1.jpg")
	w = httptest.NewRecorder()
	s.serveMove(w, move)
	if w.Code >= 300 || d.item.Name != "1.jpg" || d.item.Size != 0 {
		t.Fatalf("暂存文件 MOVE 后应为 0 字节目标：状态=%d 项=%+v", w.Code, d.item)
	}
}

func TestWebDAVRejectsCopyBeforeMutation(t *testing.T) {
	d := &putTestDriver{item: domain.FileItem{ID: "file", Name: "a.txt", Size: 3}}
	accounts := putTestAccounts{}
	files := file.NewService(driverexec.New(putTestProvider{d}, nil), nil, accounts, nil, nil, nil)
	s := New(Deps{Accounts: accounts, Files: files, Configs: propfindConfig{password: security.HashPassword("mock")}})
	for _, path := range []string{"/dav/盘/a.txt", "/dav/盘"} {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodOptions, path, nil))
		if allow := w.Header().Get("Allow"); strings.Contains(allow, "COPY") || !strings.Contains(allow, "MOVE") || !strings.Contains(allow, "LOCK") {
			t.Fatalf("%s 声明错误 %q", path, allow)
		}
		req := httptest.NewRequest("COPY", path, nil)
		req.SetBasicAuth("admin", "mock")
		req.Header.Set("Destination", "/dav/盘/a.txt")
		req.Header.Set("Overwrite", "T")
		w = httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != http.StatusNotImplemented || d.writes != 0 {
			t.Fatalf("COPY 状态 %d，写入 %d 次", w.Code, d.writes)
		}
	}
}

func TestWebDAVLongNameEmptyPut(t *testing.T) {
	d := &putTestDriver{}
	accounts := putTestAccounts{}
	files := file.NewService(driverexec.New(putTestProvider{d}, nil), nil, accounts, nil, nil, nil)
	dir := t.TempDir()
	registry := upload.NewTempRegistry()
	s := New(Deps{Accounts: accounts, Files: files, DataDir: dir, TempRegistry: registry})
	name := strings.Repeat("a", 240) + ".txt"
	req := httptest.NewRequest(http.MethodPut, "/dav/盘/"+name, nil)
	req.Header.Set("X-OC-Mtime", "100")
	req.Header.Set("X-OC-Ctime", "80")
	req.Header.Set("Last-Modified", time.Unix(10, 0).UTC().Format(http.TimeFormat))
	w := httptest.NewRecorder()
	s.servePut(w, req)
	if w.Code != http.StatusCreated || d.writes != 1 || d.item.Size != 0 || d.item.Name != name {
		t.Fatalf("长文件名空上传失败：%d %+v", w.Code, d.item)
	}
	if got := d.lastUpload; got.ModTime == nil || got.ModTime.Unix() != 100 || got.CreateTime == nil || got.CreateTime.Unix() != 80 {
		t.Fatalf("上传时间不符：%+v", got)
	}
	req.Header.Del("X-OC-Ctime")
	req.Header.Del("X-OC-Mtime")
	if mod, created := parseUploadTimes(req.Header); mod == nil || created == nil || mod.Unix() != 10 || !created.Equal(*mod) {
		t.Fatal("Last-Modified 回退异常")
	}
	if entries, err := os.ReadDir(upload.TempDir(dir)); err != nil || len(entries) != 0 || len(registry.Snapshot()) != 0 {
		t.Fatalf("临时文件未清理：%v %v", entries, err)
	}
}
