package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"litepan/internal/domain"
	"litepan/internal/localresources"
	"litepan/internal/settings"
)

func (h *Handler) openLocalResources(w http.ResponseWriter, r *http.Request) {
	if h.localResources == nil {
		writeErr(w, domain.Errorf(domain.CodeNotImplement, "本地资源服务不可用"))
		return
	}
	snapshot, err := h.localResources.Snapshot(r.Context())
	if err != nil {
		writeOpenReadError(w, err)
		return
	}
	writeOK(w, snapshot)
}

func (h *Handler) openLocalResourceGrant(w http.ResponseWriter, r *http.Request) {
	if h.localResources == nil {
		writeErr(w, domain.Errorf(domain.CodeNotImplement, "本地资源服务不可用"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var req localresources.GrantRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	grant, err := h.localResources.Grant(r.Context(), openCallerOwner(r), req)
	if err != nil {
		writeOpenReadError(w, err)
		return
	}
	writeOK(w, grant)
}

func (h *Handler) openLocalResourceCommit(w http.ResponseWriter, r *http.Request) {
	if h.localResources == nil {
		writeErr(w, domain.Errorf(domain.CodeNotImplement, "本地资源服务不可用"))
		return
	}
	grantID := strings.TrimSpace(chi.URLParam(r, "grant_id"))
	result, err := h.localResources.Commit(r.Context(), openCallerOwner(r), grantID)
	if err != nil {
		writeOpenReadError(w, err)
		return
	}
	writeOK(w, result)
}

type openCacheInvalidateRequest struct {
	Target string `json:"target"`
}

type openCacheInvalidateResult struct {
	Target      string `json:"target"`
	Cleaned     bool   `json:"cleaned"`
	FreedBytes  int64  `json:"freed_bytes,omitempty"`
	MemoryBytes int64  `json:"memory_bytes,omitempty"`
	Files       int64  `json:"files,omitempty"`
	Message     string `json:"message,omitempty"`
}

func cacheSnapshotSize(dataDir string) int64 {
	info, err := os.Stat(filepath.Join(dataDir, "cache", "cache_data.json"))
	if err != nil {
		return 0
	}
	return info.Size()
}

func (h *Handler) afterMetadataClear() {
	if h.listHits != nil {
		h.listHits.Reset()
	}
	if h.playback != nil {
		h.playback.InvalidateAll()
	}
	if h.cache == nil || h.dataDir == "" || h.settings == nil {
		return
	}
	if h.settings.Bool(settings.KeyCachePersistenceEnabled) {
		_ = h.cache.SaveSnapshot(filepath.Join(h.dataDir, "cache"))
	} else {
		_ = h.cache.RemoveSnapshot(filepath.Join(h.dataDir, "cache"))
	}
}

func (h *Handler) openCacheInvalidate(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var req openCacheInvalidateRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	target := strings.ToLower(strings.TrimSpace(req.Target))
	switch target {
	case "metadata_expired":
		if h.cache == nil {
			writeErr(w, domain.Errorf(domain.CodeNotImplement, "元数据缓存未启用"))
			return
		}
		count, bytes := h.cache.SweepExpired()
		result := openCacheInvalidateResult{Target: target, Cleaned: count > 0, Files: int64(count), MemoryBytes: bytes}
		if count == 0 {
			result.Message = "过期缓存已被后台自动清扫"
		}
		writeOK(w, result)
	case "metadata_all":
		if h.cache == nil {
			writeErr(w, domain.Errorf(domain.CodeNotImplement, "元数据缓存未启用"))
			return
		}
		stats := h.cache.Stats()
		before := cacheSnapshotSize(h.dataDir)
		count := h.cache.ClearAll()
		h.afterMetadataClear()
		after := cacheSnapshotSize(h.dataDir)
		result := openCacheInvalidateResult{Target: target, Cleaned: count > 0, Files: int64(count), MemoryBytes: stats.Bytes}
		if before > after {
			result.FreedBytes = before - after
		}
		if count == 0 {
			result.Message = "元数据缓存已经为空"
		}
		writeOK(w, result)
	case "fuse_read":
		service := h.fuseReadCache()
		if service == nil {
			writeErr(w, domain.Errorf(domain.CodeNotImplement, "FUSE 读缓存未启用"))
			return
		}
		stats, err := service.Stats(r.Context())
		if err != nil {
			writeErr(w, err)
			return
		}
		if stats.UsedBytes <= 0 {
			writeOK(w, openCacheInvalidateResult{Target: target, Cleaned: false, Message: "FUSE 读缓存已经为空"})
			return
		}
		if err := service.ClearAll(r.Context()); err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, openCacheInvalidateResult{Target: target, Cleaned: true, FreedBytes: stats.UsedBytes, Files: stats.BlockCount})
	default:
		writeErr(w, domain.Errorf(domain.CodeValidation, "target 只能是 metadata_expired、metadata_all 或 fuse_read"))
	}
}

type openDatabaseMaintenanceRequest struct {
	Action string `json:"action"`
	Key    string `json:"key,omitempty"`
}

func (h *Handler) openDatabaseMaintenance(w http.ResponseWriter, r *http.Request) {
	if h.localResources == nil {
		writeErr(w, domain.Errorf(domain.CodeNotImplement, "数据库未就绪"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var req openDatabaseMaintenanceRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	result, err := h.localResources.MaintainDatabase(r.Context(), req.Action, req.Key)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, result)
}

type openBackupTempCleanupRequest struct {
	Path string `json:"path"`
}

func (h *Handler) openBackupTempCleanup(w http.ResponseWriter, r *http.Request) {
	if h.backupRestore == nil {
		writeErr(w, domain.Errorf(domain.CodeNotImplement, "备份服务未就绪"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var req openBackupTempCleanupRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if strings.TrimSpace(req.Path) == "" {
		writeErr(w, domain.Errorf(domain.CodeValidation, "缺少备份临时目录"))
		return
	}
	candidates, err := h.backupRestore.OrphanTempCandidates(r.Context(), time.Hour)
	if err != nil {
		writeErr(w, err)
		return
	}
	requested, _ := filepath.Abs(req.Path)
	matched := ""
	for _, candidate := range candidates {
		candidateAbs, absErr := filepath.Abs(candidate.Path)
		if absErr == nil && filepath.Clean(candidateAbs) == filepath.Clean(requested) {
			matched = candidate.Path
			break
		}
	}
	if matched == "" {
		writeOK(w, map[string]any{"cleaned": false, "freed_bytes": int64(0), "message": "目录已被使用、已变化或已经不存在"})
		return
	}
	removed, freed, err := h.backupRestore.CleanupOrphanTempCandidates(r.Context(), []string{matched}, time.Hour)
	if err != nil {
		writeErr(w, err)
		return
	}
	result := map[string]any{"cleaned": removed > 0, "freed_bytes": freed}
	if removed == 0 {
		result["message"] = "目录已被使用、已变化或已经不存在"
	}
	writeOK(w, result)
}
