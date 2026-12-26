package api

import (
	"context"
	"net/http"
	"sort"

	"litepan/internal/apikey"
	"litepan/internal/buildinfo"
	"litepan/internal/domain"
	"litepan/internal/plugin"
)

type openAccess struct {
	Kind          string
	Scopes        []string
	PluginID      string
	PluginName    string
	PluginVersion string
}

func (a openAccess) hasScope(scope string) bool {
	for _, granted := range a.Scopes {
		if granted == scope {
			return true
		}
	}
	return false
}

type openAccessKey struct{}

func openAccessFromContext(ctx context.Context) openAccess {
	access, _ := ctx.Value(openAccessKey{}).(openAccess)
	return access
}

func (h *Handler) authenticateOpenRequest(r *http.Request) (openAccess, error) {
	raw, err := apikey.ParseBearerHeader(apiKeyAuthHeader(r))
	if err != nil {
		return openAccess{}, domain.Errorf(domain.CodeAdminAuthRequired, "缺少或无效的 API Key")
	}
	if h.plugins != nil {
		principal, authErr := h.plugins.Authenticate(raw)
		if authErr == nil {
			return openAccess{
				Kind:          "plugin",
				Scopes:        principal.Scopes,
				PluginID:      principal.PluginID,
				PluginName:    principal.Name,
				PluginVersion: principal.Version,
			}, nil
		}
		if appErr, ok := domain.AsAppError(authErr); ok && appErr.Code == domain.CodePermissionDenied {
			return openAccess{}, authErr
		}
	}
	if h.apiKeys != nil {
		legacyErr := h.apiKeys.ValidateReadonly(r.Context(), raw)
		if legacyErr == nil {
			return openAccess{
				Kind:   "api_key",
				Scopes: []string{"accounts.read", "files.read"},
			}, nil
		}
		return openAccess{}, legacyErr
	}
	return openAccess{}, domain.Errorf(domain.CodeAdminAuthRequired, "缺少或无效的 API Key")
}

func (h *Handler) requireOpenScope(scope string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			access, err := h.authenticateOpenRequest(r)
			if err != nil {
				if appErr, ok := domain.AsAppError(err); ok && appErr.Code == domain.CodeAdminAuthRequired {
					w.Header().Set("WWW-Authenticate", "Bearer")
				}
				writeErr(w, err)
				return
			}
			if scope != "" && !access.hasScope(scope) {
				writeErr(w, domain.Errorf(domain.CodePermissionDenied, "缺少权限：%s", scope))
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), openAccessKey{}, access)))
		})
	}
}

type openV1Meta struct {
	HostVersion   string           `json:"host_version"`
	APIVersion    int              `json:"api_version"`
	GrantedScopes []string         `json:"granted_scopes"`
	Client        openV1MetaClient `json:"client"`
}

type openV1MetaClient struct {
	Kind    string `json:"kind"`
	ID      string `json:"id,omitempty"`
	Name    string `json:"name,omitempty"`
	Version string `json:"version,omitempty"`
}

func (h *Handler) openV1Meta(w http.ResponseWriter, r *http.Request) {
	access := openAccessFromContext(r.Context())
	scopes := append([]string(nil), access.Scopes...)
	sort.Strings(scopes)
	writeOK(w, openV1Meta{
		HostVersion:   buildinfo.Version,
		APIVersion:    plugin.APIVersion,
		GrantedScopes: scopes,
		Client: openV1MetaClient{
			Kind: access.Kind, ID: access.PluginID, Name: access.PluginName, Version: access.PluginVersion,
		},
	})
}
