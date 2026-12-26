package main

import (
	"net/http"
	"testing"
)

func TestShouldTryRangeAfterHead(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusMethodNotAllowed, http.StatusNotImplemented} {
		if !shouldTryRangeAfterHead(status) {
			t.Fatalf("status %d should fall back to Range GET", status)
		}
	}
	for _, status := range []int{http.StatusOK, http.StatusNotFound, http.StatusUnauthorized, http.StatusInternalServerError} {
		if shouldTryRangeAfterHead(status) {
			t.Fatalf("status %d should not fall back to Range GET", status)
		}
	}
}
