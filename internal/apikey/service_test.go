package apikey

import (
	"testing"
	"time"
)

func TestShouldTouchLastUsed(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 34, 10, 0, time.UTC)
	utcPlus8 := time.FixedZone("UTC+8", 8*60*60)

	tests := []struct {
		name     string
		lastUsed time.Time
		want     bool
	}{
		{name: "从未使用", lastUsed: time.Time{}, want: true},
		{name: "同一分钟内", lastUsed: time.Date(2026, 12, 21, 12, 34, 59, 0, time.UTC), want: false},
		{name: "跨分钟", lastUsed: time.Date(2026, 12, 21, 12, 33, 59, 0, time.UTC), want: true},
		{name: "同一分钟但时区不同", lastUsed: time.Date(2026, 12, 21, 20, 34, 50, 0, utcPlus8), want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := shouldTouchLastUsed(tt.lastUsed, now); got != tt.want {
				t.Fatalf("shouldTouchLastUsed() = %v，期望 %v", got, tt.want)
			}
		})
	}
}
