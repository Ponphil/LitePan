package api

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
)

func openCallerOwner(r *http.Request) string {
	access := openAccessFromContext(r.Context())
	if access.Kind == "plugin" {
		return "plugin:" + access.PluginID
	}
	sum := sha256.Sum256([]byte(apiKeyAuthHeader(r)))
	return "key:" + hex.EncodeToString(sum[:])
}
