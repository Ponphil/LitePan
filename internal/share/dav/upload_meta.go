package dav

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

func parseUploadTimes(h http.Header) (mod, create *time.Time) {
	if t, ok := parseHeaderUnixTime(h.Get("X-OC-Mtime")); ok {
		mod = &t
	} else if lm := h.Get("Last-Modified"); lm != "" {
		if t, err := http.ParseTime(lm); err == nil {
			mod = &t
		}
	}
	if t, ok := parseHeaderUnixTime(h.Get("X-OC-Ctime")); ok {
		create = &t
	} else if mod != nil {
		t := *mod
		create = &t
	}
	return mod, create
}

func parseHeaderUnixTime(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	sec, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	return time.Unix(sec, 0), true
}
