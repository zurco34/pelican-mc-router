package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/zurco34/pelican-mc-router/internal/monitoring"
)

type monitoringHistory interface {
	History(context.Context, string, string) (monitoring.HistoryReport, error)
}

func (s *Server) readMonitoringHistory(w http.ResponseWriter, r *http.Request) {
	service, ok := s.monitor.(monitoringHistory)
	if !ok {
		writeJSONError(w, http.StatusServiceUnavailable, "monitoring history unavailable")
		return
	}
	id := r.URL.Query().Get("server_id")
	if len(id) > 128 {
		writeJSONError(w, http.StatusBadRequest, "invalid server identity")
		return
	}
	window := r.URL.Query().Get("range")
	if window == "" {
		window = "24h"
	}
	report, err := service.History(r.Context(), id, window)
	switch {
	case errors.Is(err, monitoring.ErrHistoryRange):
		writeJSONError(w, http.StatusBadRequest, "choose 1h, 24h, 7d or 30d")
	case errors.Is(err, monitoring.ErrNotFound):
		writeJSONError(w, http.StatusNotFound, "server unavailable")
	case err != nil:
		writeJSONError(w, http.StatusServiceUnavailable, "monitoring history unavailable")
	default:
		writeJSON(w, http.StatusOK, report)
	}
}
