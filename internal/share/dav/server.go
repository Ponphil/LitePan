package dav

import (
	"context"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/net/webdav"

	"litepan/internal/cache"
	"litepan/internal/domain"
	"litepan/internal/file"
	"litepan/internal/playback"
	"litepan/internal/settings"
	"litepan/internal/upload"
	"litepan/pkg/security"
)

const (
	configAdminUsername = "admin_username"
	configAdminPassword = "admin_password"
	configWebDAVEnabled = "webdav_enabled"
	mountPrefix         = "/dav"
)

type Deps struct {
	Logs         *slog.Logger
	Files        *file.Service
	Playback     *playback.Service
	Accounts     domain.AccountRepository
	Configs      domain.ConfigRepository
	Cache        *cache.Service
	Settings     *settings.Service
	DataDir      string
	TempRegistry *upload.TempRegistry
}

type Server struct {
	log      *slog.Logger
	resolver *Resolver
	playback *playback.Service
	fs       *FileSystem
	handler  *webdav.Handler
	configs  domain.ConfigRepository
	wc       *webdavCache
	auth     *authCache
	attempts security.LoginAttempts
	putLocks [64]sync.Mutex
}

type propfindState struct {
	err      error
	children map[string]*nodeInfo
}

type propfindStateKey struct{}

func currentPropfind(ctx context.Context) *propfindState {
	state, _ := ctx.Value(propfindStateKey{}).(*propfindState)
	return state
}

func New(d Deps) *Server {
	log := d.Logs
	if log == nil {
		log = slog.Default()
	}
	wc := newWebDAVCache(d.Cache, d.Settings, d.Files)
	resolver := NewResolver(d.Files, d.Accounts, wc)
	tmpDir := strings.TrimSpace(d.DataDir)
	if tmpDir == "" {
		tmpDir = os.TempDir()
	}
	fs := &FileSystem{
		resolver:     resolver,
		files:        d.Files,
		dataDir:      tmpDir,
		tempRegistry: d.TempRegistry,
		log:          log,
	}
	h := &webdav.Handler{
		Prefix:     mountPrefix,
		FileSystem: fs,
		LockSystem: webdav.NewMemLS(),
		Logger: func(r *http.Request, err error) {
			if captured := currentPropfind(r.Context()); captured != nil {
				captured.err = err
			}
			if err != nil && log.Enabled(r.Context(), slog.LevelDebug) {
				log.Debug("WebDAV 请求处理失败", "method", r.Method, "path", r.URL.Path, "err", err)
			}
		},
	}
	return &Server{
		log:      log,
		resolver: resolver,
		playback: d.Playback,
		fs:       fs,
		handler:  h,
		configs:  d.Configs,
		wc:       wc,
		auth:     newAuthCache(),
	}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodOptions && !s.webdavEnabled(r.Context()) {
		http.Error(w, "WebDAV 服务已关闭", http.StatusServiceUnavailable)
		return
	}
	if r.Method != http.MethodOptions && !s.credentialsConfigured(r.Context()) {
		http.Error(w, "WebDAV 未启用：请先在管理后台完成管理员密码设置", http.StatusServiceUnavailable)
		return
	}
	if !s.authenticate(w, r) {
		return
	}
	// 文件句柄只提供属性，交给 x/net 执行 COPY 会先删除目标再复制空内容。
	if r.Method == "COPY" {
		http.Error(w, "WebDAV COPY 未实现", http.StatusNotImplemented)
		return
	}
	r = r.WithContext(withAccountListCache(r.Context()))
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		if s.serveRead(w, r) {
			return
		}
	}
	if r.Method == http.MethodPut {
		s.servePut(w, r)
		return
	}
	if r.Method == "MOVE" {
		s.serveMove(w, r)
		return
	}

	webPath := resourcePath(r)
	if r.Method == "PROPFIND" && s.tryServeCachedPropfind(w, r, webPath) {
		return
	}

	var captured *propfindState
	if r.Method == "PROPFIND" {
		captured = &propfindState{}
		// Depth: 1 只需本层快照。复用 Readdir 的属性，避免逐项回查父目录和打开子目录。
		if r.Header.Get("Depth") == "1" {
			captured.children = make(map[string]*nodeInfo)
		}
		r = r.WithContext(context.WithValue(r.Context(), propfindStateKey{}, captured))
	}

	if s.useBufferedHandler(r.Method) {
		brw := newBufferedResponseWriter()
		s.handler.ServeHTTP(brw, r)
		if r.Method == http.MethodOptions {
			brw.Header().Set("Allow", strings.ReplaceAll(brw.Header().Get("Allow"), ", COPY", ""))
		}
		if r.Method == "PROPFIND" {
			normalizePropfindErrorResponse(brw, captured.err)
			s.storePropfindCache(r, webPath, brw.statusCode, brw.body)
		}
		_, _ = brw.writeTo(w)
		return
	}

	s.handler.ServeHTTP(w, r)
}

func normalizePropfindErrorResponse(w *bufferedResponseWriter, err error) {
	// x/net 可能先写 207 再报告遍历失败，不能把半截 XML 发给客户端或写入缓存。
	if w == nil {
		return
	}
	partial := w.statusCode == http.StatusMultiStatus && err != nil
	if w.statusCode != http.StatusMethodNotAllowed && !partial {
		return
	}
	status, message := webDAVErrorResponse(err)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Del("Content-Length")
	w.statusCode = status
	w.body = []byte(message)
}

func webDAVErrorResponse(err error) (int, string) {
	if ae, ok := domain.AsAppError(err); ok {
		status := ae.HTTPStatus()
		message := strings.TrimSpace(ae.Message)
		if message == "" {
			message = http.StatusText(status)
		}
		return status, message
	}
	if os.IsNotExist(err) {
		return http.StatusNotFound, http.StatusText(http.StatusNotFound)
	}
	if os.IsPermission(err) {
		return http.StatusForbidden, http.StatusText(http.StatusForbidden)
	}
	return http.StatusInternalServerError, http.StatusText(http.StatusInternalServerError)
}

func (s *Server) propfindAccountID(ctx context.Context, webPath string) int64 {
	parsed := ParseWebDAVPath(webPath)
	if parsed.AccountName == "" {
		return 0
	}
	acc, err := s.resolver.accountByName(ctx, parsed.AccountName)
	if err != nil || acc == nil {
		return 0
	}
	return acc.ID
}

func (s *Server) tryServeCachedPropfind(w http.ResponseWriter, r *http.Request, webPath string) bool {
	wc := s.wc
	if wc == nil || !propfindRequestCacheable(r) {
		return false
	}
	accountID := s.propfindAccountID(r.Context(), webPath)
	if accountID == 0 {
		return false
	}
	body, ok := wc.getPropfind(accountID, webPath, wc.propfindDepth(r.Header.Get("Depth")))
	if !ok {
		return false
	}
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	w.WriteHeader(http.StatusMultiStatus)
	_, _ = w.Write(body)
	return true
}

func propfindRequestCacheable(r *http.Request) bool {
	return r.ContentLength == 0 && len(r.TransferEncoding) == 0
}

func (s *Server) storePropfindCache(r *http.Request, webPath string, status int, body []byte) {
	wc := s.wc
	if wc == nil || !propfindRequestCacheable(r) || status != http.StatusMultiStatus || len(body) == 0 {
		return
	}
	accountID := s.propfindAccountID(r.Context(), webPath)
	if accountID == 0 {
		return
	}
	wc.setPropfind(r.Context(), accountID, webPath, wc.propfindDepth(r.Header.Get("Depth")), body)
}

func (s *Server) useBufferedHandler(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost:
		return false
	default:
		return true
	}
}

func (s *Server) credentialsConfigured(ctx context.Context) bool {
	if s.configs == nil {
		return false
	}
	v, ok, err := s.configs.Get(ctx, configAdminPassword)
	if err != nil || !ok {
		return false
	}
	pass := strings.TrimSpace(v)
	if pass == "" {
		return false
	}
	return strings.HasPrefix(pass, "pbkdf2:") || strings.HasPrefix(pass, "scrypt:")
}

func (s *Server) webdavEnabled(ctx context.Context) bool {
	if s.configs == nil {
		return true
	}
	v, ok, err := s.configs.Get(ctx, configWebDAVEnabled)
	if err != nil || !ok {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "0", "false", "no", "off":
		return false
	default:
		return true
	}
}

func (s *Server) authenticate(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodOptions {
		return true
	}
	user, pass, ok := r.BasicAuth()
	if !ok {
		w.Header().Set("WWW-Authenticate", `Basic realm="LitePan WebDAV"`)
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return false
	}
	ip := security.PeerIP(r)
	allowed := s.attempts.Allow(ip)
	if (user == "admin" && pass == "admin") || !s.checkCredentials(r.Context(), user, pass, allowed) {
		if !allowed {
			http.Error(w, "Too Many Requests", http.StatusTooManyRequests)
			return false
		}
		w.Header().Set("WWW-Authenticate", `Basic realm="LitePan WebDAV"`)
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return false
	}
	if allowed {
		s.attempts.Clear(ip)
	}
	return true
}

func (s *Server) checkCredentials(ctx context.Context, username, password string, allowed bool) bool {
	storedUser := "admin"
	storedPass := ""
	if s.configs != nil {
		if v, ok, _ := s.configs.Get(ctx, configAdminUsername); ok && strings.TrimSpace(v) != "" {
			storedUser = strings.TrimSpace(v)
		}
		if v, ok, _ := s.configs.Get(ctx, configAdminPassword); ok {
			storedPass = strings.TrimSpace(v)
		}
	}
	if strings.HasPrefix(storedPass, "pbkdf2:") || strings.HasPrefix(storedPass, "scrypt:") {
		// 限流时只放行已验证的凭据，避免中断正在播放的文件。
		return s.auth.verify(storedUser, storedPass, username, password, func(hash, pass string) bool { return allowed && security.CheckPasswordHash(hash, pass) })
	}
	return false
}

func (s *Server) serveRead(w http.ResponseWriter, r *http.Request) bool {
	reqPath := resourcePath(r)
	node, err := s.resolver.Resolve(r.Context(), reqPath)
	if err != nil {
		return false
	}
	if node.IsRoot || node.IsAccount || node.Item.IsDir {
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Type", "httpd/unix-directory")
			w.WriteHeader(http.StatusOK)
			return true
		}
		s.serveDirListing(w, r, node, reqPath)
		return true
	}
	if r.Method == http.MethodHead {
		writeFileHead(w, node)
		return true
	}
	req := playback.Request{AccountID: node.Account.ID, FileID: node.Item.ID}
	intent := playback.Intent{FileName: node.Item.Name, WebDAV: true, ETag: stableFileETag(node.Item)}
	if err := s.playback.ServeHTTP(w, r, req, intent); err != nil {
		writeDomainErr(w, err)
	}
	return true
}

func writeFileHead(w http.ResponseWriter, node *Node) {
	item := node.Item
	etag := stableFileETag(item)
	ctype := mime.TypeByExtension(path.Ext(item.Name))
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("ETag", etag)
	if item.Size > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(item.Size, 10))
	}
	if !item.ModTime.IsZero() {
		w.Header().Set("Last-Modified", item.ModTime.UTC().Format(http.TimeFormat))
	}
	w.WriteHeader(http.StatusOK)
}

func stableFileETag(item domain.FileItem) string {
	if item.ModTime.IsZero() {
		return fmt.Sprintf(`W/"%x-%d"`, item.ID, item.Size)
	}
	return fmt.Sprintf(`"%x-%d-%d"`, item.ID, item.Size, item.ModTime.UnixNano())
}

func resourcePath(r *http.Request) string {
	return stripMountPrefix(r.URL.Path)
}

func stripMountPrefix(urlPath string) string {
	return pathClean(strings.TrimPrefix(urlPath, mountPrefix))
}

func writeDomainErr(w http.ResponseWriter, err error) {
	if ae, ok := domain.AsAppError(err); ok {
		http.Error(w, ae.Message, ae.HTTPStatus())
		return
	}
	if os.IsNotExist(err) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	http.Error(w, err.Error(), http.StatusInternalServerError)
}

var _ http.Handler = (*Server)(nil)
