package indexers

import (
	"net/http"
	"sort"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/ebenderooock/loom/internal/indexerstats"
)

func (s *Service) handleStatistics(w http.ResponseWriter, r *http.Request) {
	if s.statistics == nil {
		writeError(w, http.StatusServiceUnavailable, "statistics_unavailable", "Indexer statistics are not configured")
		return
	}
	days := 30
	if value := r.URL.Query().Get("days"); value != "" {
		n, err := strconv.Atoi(value)
		if err != nil || (n != 7 && n != 30 && n != 90) {
			writeError(w, http.StatusBadRequest, "invalid_period", "days must be 7, 30, or 90")
			return
		}
		days = n
	}
	media := r.URL.Query().Get("media_type")
	if media != "" && media != "movie" && media != "tv" && media != "music" && media != "other" {
		writeError(w, http.StatusBadRequest, "invalid_media_type", "media_type must be movie, tv, music, or other")
		return
	}
	report, err := s.statistics.Report(r.Context(), days, media)
	if err != nil {
		s.logger.Error("query indexer statistics", "error", err)
		writeError(w, http.StatusInternalServerError, "statistics_failed", "Could not load indexer statistics")
		return
	}
	defs, err := s.repo.List(r.Context())
	if err != nil {
		s.logger.Error("query indexer statistics definitions", "error", err)
		writeError(w, http.StatusInternalServerError, "statistics_failed", "Could not load indexer identities")
		return
	}
	byID := map[string]int{}
	for i := range report.Data {
		byID[report.Data[i].IndexerID] = i
	}
	for _, def := range defs {
		i, exists := byID[def.ID]
		if !exists {
			i = len(report.Data)
			report.Data = append(report.Data, indexerstats.NewRow(def.ID, def.Name))
		}
		report.Data[i].IndexerName = def.Name
		report.Data[i].Configured = true
		report.Data[i].Enabled = def.Enabled
	}
	if id := chi.URLParam(r, "id"); id != "" {
		for _, row := range report.Data {
			if row.IndexerID == id {
				report.Data = []indexerstats.Row{row}
				writeJSON(w, http.StatusOK, report)
				return
			}
		}
		writeError(w, http.StatusNotFound, "not_found", "No configured or retained indexer with this ID")
		return
	}
	sort.Slice(report.Data, func(i, j int) bool { return report.Data[i].IndexerName < report.Data[j].IndexerName })
	writeJSON(w, http.StatusOK, report)
}
