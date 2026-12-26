package api

import (
	"context"
	"net/http"

	"litepan/internal/driver"
)

type driverLister func(context.Context) []driver.DriverInfo

func (h *Handler) listDrivers(w http.ResponseWriter, r *http.Request) {
	list := h.availableDrivers
	if list == nil {
		list = driver.Factories(nil).ListAvailable
	}
	writeOK(w, list(r.Context()))
}
