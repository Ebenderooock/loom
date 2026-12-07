package indexers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/ebenderooock/loom/internal/indexers/throttle"
)

// Mount attaches every /api/v1/indexers/* route to r. It does not
// install authentication — the caller wraps r in the project's
// auth.RequireAuth middleware (see internal/server/server.go).
//
// Any RouteMounter passed via ServiceOptions.RouteExtensions is
// invoked here too, sharing the same auth scope as the indexer
// routes. Phase 2e uses this to attach /api/v1/proxies/* without
// editing server.go.
func (s *Service) Mount(r chi.Router) {
	r.Route("/api/v1/indexers", func(r chi.Router) {
		r.Get("/", s.handleList)
		r.Post("/", s.handleCreate)
		r.Post("/search", s.handleSearch)
		r.Post("/search/stream", s.handleSearchStream)
		r.Post("/test", s.handleTestConfig)
		r.Get("/definitions", s.handleListDefinitions)
		r.Get("/stats", s.handleStatistics)
		r.Get("/provider-budgets", s.handleProviderBudgets)
		r.Put("/provider-budgets/{budgetID}", s.handleConfigureProviderBudget)
		r.Route("/{id}", func(r chi.Router) {
			r.Get("/", s.handleGet)
			r.Put("/", s.handleReplace)
			r.Patch("/", s.handlePatch)
			r.Delete("/", s.handleDelete)
			r.Get("/caps", s.handleCaps)
			r.Get("/stats", s.handleStatistics)
			r.Post("/test", s.handleTest)
		})
	})
	for _, ext := range s.routeExtensions {
		if ext != nil {
			ext(r)
		}
	}
	s.mountSearchHealth(r)
	s.mountQueryLog(r)
}

// errorBody is the project-wide error envelope returned by the
// indexer handlers. The shape is documented in docs/api.md.
type errorBody struct {
	Error errorPayload `json:"error"`
}

type errorPayload struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(errorBody{Error: errorPayload{Code: code, Message: msg}})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// --- create ---------------------------------------------------------

type createRequest struct {
	ID         string          `json:"id"`
	Kind       Kind            `json:"kind"`
	Name       string          `json:"name"`
	Enabled    *bool           `json:"enabled,omitempty"`
	Priority   *int            `json:"priority,omitempty"`
	Config     json.RawMessage `json:"config,omitempty"`
	Categories []Category      `json:"categories,omitempty"`
	Tags       []string        `json:"tags,omitempty"`
	ProxyID    string          `json:"proxy_id,omitempty"`

	// Phase 2f rate-limit dials. All optional; when omitted the row
	// stores NULL and the runtime falls back to throttle.Defaults().
	RateLimitPerMin  *int `json:"rate_limit_per_min,omitempty"`
	RateLimitBurst   *int `json:"rate_limit_burst,omitempty"`
	RetryMaxAttempts *int `json:"retry_max_attempts,omitempty"`
}

func (s *Service) handleCreate(w http.ResponseWriter, r *http.Request) {
	if !requireAdminIfPresent(w, r) {
		return
	}
	var req createRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	if req.Kind == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "kind is required")
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "name is required")
		return
	}
	if req.ID == "" {
		req.ID = generateID(req.Kind, req.Name)
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	priority := 25
	if req.Priority != nil {
		priority = *req.Priority
	}

	def := Definition{
		ID:         req.ID,
		Kind:       req.Kind,
		Name:       req.Name,
		Enabled:    enabled,
		Priority:   priority,
		Config:     req.Config,
		Categories: req.Categories,
		Tags:       req.Tags,
		ProxyID:    req.ProxyID,
	}
	saved, err := s.Create(r.Context(), def)
	if err != nil {
		if errors.Is(err, ErrUnknownKind) {
			writeError(w, http.StatusBadRequest, "unknown_kind", err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "create_failed", err.Error())
		return
	}
	if rateLimitPresent(req.RateLimitPerMin, req.RateLimitBurst, req.RetryMaxAttempts) {
		if err := s.SetRateLimit(r.Context(), saved.ID, rateLimitConfigFrom(req.RateLimitPerMin, req.RateLimitBurst, req.RetryMaxAttempts)); err != nil {
			writeError(w, http.StatusInternalServerError, "create_rate_limit_failed", err.Error())
			return
		}
	}
	dh, _ := s.GetWithHealth(r.Context(), saved.ID)
	writeJSON(w, http.StatusCreated, redactDefinitionWithHealth(dh))
}

// --- list / get -----------------------------------------------------

func (s *Service) handleList(w http.ResponseWriter, r *http.Request) {
	defs, err := s.List(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list_failed", err.Error())
		return
	}
	for i := range defs {
		defs[i] = redactDefinitionWithHealth(defs[i])
	}
	writeJSON(w, http.StatusOK, map[string]any{"indexers": defs})
}

func (s *Service) handleGet(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	dh, err := s.GetWithHealth(r.Context(), id)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "indexer not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "get_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, redactDefinitionWithHealth(dh))
}

// --- replace --------------------------------------------------------

type replaceRequest struct {
	Kind       Kind            `json:"kind"`
	Name       string          `json:"name"`
	Enabled    bool            `json:"enabled"`
	Priority   int             `json:"priority"`
	Config     json.RawMessage `json:"config,omitempty"`
	Categories []Category      `json:"categories,omitempty"`
	Tags       []string        `json:"tags,omitempty"`
	ProxyID    string          `json:"proxy_id,omitempty"`

	// Phase 2f rate-limit dials. Same nullable-on-the-wire semantics
	// as createRequest: omit to leave the row's column NULL.
	RateLimitPerMin  *int `json:"rate_limit_per_min,omitempty"`
	RateLimitBurst   *int `json:"rate_limit_burst,omitempty"`
	RetryMaxAttempts *int `json:"retry_max_attempts,omitempty"`
}

func (s *Service) handleReplace(w http.ResponseWriter, r *http.Request) {
	if !requireAdminIfPresent(w, r) {
		return
	}
	id := chi.URLParam(r, "id")
	var req replaceRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	if req.Kind == "" || req.Name == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "kind and name are required")
		return
	}
	current, err := s.Get(r.Context(), id)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "indexer not found")
		} else {
			writeError(w, http.StatusInternalServerError, "get_failed", err.Error())
		}
		return
	}
	config := req.Config
	if len(config) == 0 {
		config = current.Config
	} else {
		config = preserveConfigSecrets(current.Config, config)
	}
	def := Definition{
		ID:         id,
		Kind:       req.Kind,
		Name:       req.Name,
		Enabled:    req.Enabled,
		Priority:   req.Priority,
		Config:     config,
		Categories: req.Categories,
		Tags:       req.Tags,
		ProxyID:    req.ProxyID,
	}
	saved, err := s.Replace(r.Context(), def)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "indexer not found")
			return
		}
		if errors.Is(err, ErrUnknownKind) {
			writeError(w, http.StatusBadRequest, "unknown_kind", err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "replace_failed", err.Error())
		return
	}
	if rateLimitPresent(req.RateLimitPerMin, req.RateLimitBurst, req.RetryMaxAttempts) {
		if err := s.SetRateLimit(r.Context(), saved.ID, rateLimitConfigFrom(req.RateLimitPerMin, req.RateLimitBurst, req.RetryMaxAttempts)); err != nil {
			writeError(w, http.StatusInternalServerError, "replace_rate_limit_failed", err.Error())
			return
		}
	}
	dh, _ := s.GetWithHealth(r.Context(), saved.ID)
	writeJSON(w, http.StatusOK, redactDefinitionWithHealth(dh))
}

// --- patch ----------------------------------------------------------

type patchRequest struct {
	Name     *string         `json:"name,omitempty"`
	Enabled  *bool           `json:"enabled,omitempty"`
	Priority *int            `json:"priority,omitempty"`
	Tags     *[]string       `json:"tags,omitempty"`
	Config   json.RawMessage `json:"config,omitempty"`
	// ProxyID is tri-state on the wire: omitted = unchanged, null or
	// "" = clear, "id" = set. nullableString captures all three.
	ProxyID nullableString `json:"proxy_id,omitempty"`

	// Phase 2f: nil pointers leave the column unchanged; non-nil
	// values overwrite. Pass an explicit 0 to retry_max_attempts to
	// disable retries; pass a positive integer to PerMinute/Burst to
	// override the package default.
	RateLimitPerMin  *int `json:"rate_limit_per_min,omitempty"`
	RateLimitBurst   *int `json:"rate_limit_burst,omitempty"`
	RetryMaxAttempts *int `json:"retry_max_attempts,omitempty"`
}

// nullableString is a JSON-tri-state string. Use .Set to test
// presence and .Value for the (possibly empty) string.
type nullableString struct {
	Set   bool
	Value string
}

func (n *nullableString) UnmarshalJSON(b []byte) error {
	n.Set = true
	if string(b) == "null" {
		n.Value = ""
		return nil
	}
	return json.Unmarshal(b, &n.Value)
}

func (s *Service) handlePatch(w http.ResponseWriter, r *http.Request) {
	if !requireAdminIfPresent(w, r) {
		return
	}
	id := chi.URLParam(r, "id")
	var req patchRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	var saved Definition
	var err error
	if len(req.Config) > 0 {
		current, getErr := s.Get(r.Context(), id)
		if getErr != nil {
			if errors.Is(getErr, ErrNotFound) {
				writeError(w, http.StatusNotFound, "not_found", "indexer not found")
			} else {
				writeError(w, http.StatusInternalServerError, "get_failed", getErr.Error())
			}
			return
		}
		if req.Name != nil {
			current.Name = *req.Name
		}
		if req.Enabled != nil {
			current.Enabled = *req.Enabled
		}
		if req.Priority != nil {
			current.Priority = *req.Priority
		}
		if req.Tags != nil {
			current.Tags = *req.Tags
		}
		if req.ProxyID.Set {
			current.ProxyID = req.ProxyID.Value
		}
		current.Config = preserveConfigSecrets(current.Config, req.Config)
		saved, err = s.Replace(r.Context(), current)
	} else {
		patch := Patch{
			ID:       id,
			Name:     req.Name,
			Enabled:  req.Enabled,
			Priority: req.Priority,
			Tags:     req.Tags,
		}
		if req.ProxyID.Set {
			v := req.ProxyID.Value
			patch.ProxyID = &v
		}
		saved, err = s.Patch(r.Context(), patch)
	}
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "indexer not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "patch_failed", err.Error())
		return
	}
	// Patch keeps the "nil = unchanged" convention for rate-limit
	// fields too: only update when at least one was supplied. We
	// merge with the persisted values so a partial PATCH that only
	// changes burst doesn't blow away PerMinute/MaxRetries.
	if req.RateLimitPerMin != nil || req.RateLimitBurst != nil || req.RetryMaxAttempts != nil {
		current, _ := s.repo.GetRateLimit(r.Context(), saved.ID)
		// Convert "unset" sentinels to nil pointers so the merge is
		// correct: PerMinute=0 → nil; MaxRetries=-1 → nil.
		merged := mergeRateLimit(current, req.RateLimitPerMin, req.RateLimitBurst, req.RetryMaxAttempts)
		if err := s.SetRateLimit(r.Context(), saved.ID, merged); err != nil {
			writeError(w, http.StatusInternalServerError, "patch_rate_limit_failed", err.Error())
			return
		}
	}
	dh, _ := s.GetWithHealth(r.Context(), saved.ID)
	writeJSON(w, http.StatusOK, redactDefinitionWithHealth(dh))
}

// --- delete ---------------------------------------------------------

func (s *Service) handleDelete(w http.ResponseWriter, r *http.Request) {
	if !requireAdminIfPresent(w, r) {
		return
	}
	id := chi.URLParam(r, "id")
	if err := s.Delete(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, "delete_failed", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- test -----------------------------------------------------------

type testResponse struct {
	OK        bool   `json:"ok"`
	LatencyMS int64  `json:"latency_ms"`
	Error     string `json:"error,omitempty"`
}

func (s *Service) handleTest(w http.ResponseWriter, r *http.Request) {
	if !requireAdminIfPresent(w, r) {
		return
	}
	id := chi.URLParam(r, "id")
	h, err := s.TestOne(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "indexer not found")
		return
	}
	out := testResponse{OK: err == nil, LatencyMS: h.LatencyMS}
	if err != nil {
		out.Error = err.Error()
		if current, getErr := s.Get(r.Context(), id); getErr == nil {
			out.Error = redactSecretText(out.Error, configSecretValues(current.Config))
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// handleTestConfig tests an indexer configuration without saving it.
// POST /api/v1/indexers/test  (no {id} param — uses request body)
func (s *Service) handleTestConfig(w http.ResponseWriter, r *http.Request) {
	if !requireAdminIfPresent(w, r) {
		return
	}
	var req createRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	if req.Kind == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "kind is required")
		return
	}

	// Editing clients send the stored ID and their redacted form values.
	// Merge credentials only for the same implementation and never persist
	// the temporary configuration used for this test.
	if req.ID != "" {
		current, err := s.Get(r.Context(), req.ID)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				writeError(w, http.StatusNotFound, "not_found", "indexer not found")
			} else {
				writeError(w, http.StatusInternalServerError, "get_failed", "failed to load indexer")
			}
			return
		}
		if current.Kind == req.Kind {
			req.Config = preserveConfigSecrets(current.Config, req.Config)
		}
	}
	secrets := configSecretValues(req.Config)

	def := Definition{
		ID:      "_test_ephemeral",
		Kind:    req.Kind,
		Name:    req.Name,
		Enabled: true,
		Config:  req.Config,
		ProxyID: req.ProxyID,
	}

	ix, err := build(r.Context(), def)
	if err != nil {
		writeJSON(w, http.StatusOK, testResponse{OK: false, Error: redactSecretText(err.Error(), secrets)})
		return
	}

	timeout := s.healthCheckTimeout
	ctx := r.Context()
	var cancel context.CancelFunc
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	started := time.Now()
	testErr := ix.Test(ctx)
	elapsed := time.Since(started)

	out := testResponse{OK: testErr == nil, LatencyMS: elapsed.Milliseconds()}
	if testErr != nil {
		out.Error = redactSecretText(testErr.Error(), secrets)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Service) handleCaps(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	caps, ok := s.CapsFor(id)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "indexer not found")
		return
	}
	writeJSON(w, http.StatusOK, caps)
}

// --- search ---------------------------------------------------------

type searchRequest struct {
	Query      string     `json:"query"`
	Categories []Category `json:"categories,omitempty"`
	IndexerIDs []string   `json:"indexer_ids,omitempty"`
	IMDBID     string     `json:"imdb_id,omitempty"`
	TVDBID     string     `json:"tvdb_id,omitempty"`
	TMDBID     string     `json:"tmdb_id,omitempty"`
	Season     int        `json:"season,omitempty"`
	Episode    int        `json:"episode,omitempty"`
	Limit      int        `json:"limit,omitempty"`
	TimeoutMS  int        `json:"timeout_ms,omitempty"`
}

func (req searchRequest) toQuery() Query {
	return Query{
		Term:       req.Query,
		Categories: req.Categories,
		IMDBID:     req.IMDBID,
		TVDBID:     req.TVDBID,
		TMDBID:     req.TMDBID,
		Season:     req.Season,
		Episode:    req.Episode,
		Limit:      req.Limit,
	}
}

// hasAnyCriterion returns true when the request carries at least one
// meaningful search input. This prevents completely empty fan-outs
// while still allowing ID-only or category-browse searches.
func (req searchRequest) hasAnyCriterion() bool {
	return strings.TrimSpace(req.Query) != "" ||
		req.IMDBID != "" || req.TVDBID != "" || req.TMDBID != "" ||
		req.Season > 0 || req.Episode > 0 ||
		len(req.Categories) > 0
}

func (s *Service) handleSearch(w http.ResponseWriter, r *http.Request) {
	var req searchRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	// Reject if no search criterion at all.
	if !req.hasAnyCriterion() {
		writeError(w, http.StatusBadRequest, "empty_search", "provide at least a query term, external ID, or category filter")
		return
	}
	q := req.toQuery()
	timeout := time.Duration(req.TimeoutMS) * time.Millisecond
	slog.Debug("handleSearch: received", "timeout_ms", req.TimeoutMS, "resolved_timeout", timeout.String(), "default", s.searchTimeout.String())
	out := s.Search(r.Context(), q, req.IndexerIDs, timeout)
	ScoreResults(out.Results)
	writeJSON(w, http.StatusOK, out)
}

func (s *Service) handleSearchStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming_unsupported", "streaming not supported")
		return
	}

	var req searchRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	if !req.hasAnyCriterion() {
		writeError(w, http.StatusBadRequest, "empty_search", "provide at least a query term, external ID, or category filter")
		return
	}

	q := req.toQuery()
	timeout := time.Duration(req.TimeoutMS) * time.Millisecond

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	events := make(chan StreamEvent, 32)
	go s.SearchStream(r.Context(), q, req.IndexerIDs, timeout, events)

	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case evt, ok := <-events:
			if !ok {
				return
			}
			// Score results inline so streamed results match batch endpoint
			if evt.Type == EventIndexerResult && len(evt.Results) > 0 {
				ScoreResults(evt.Results)
			}
			data, err := json.Marshal(evt)
			if err != nil {
				slog.WarnContext(r.Context(), "sse: marshal error", "error", err)
				continue
			}
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", evt.Type, data)
			flusher.Flush()
			if evt.Type == EventDone {
				return
			}
		case <-heartbeat.C:
			fmt.Fprintf(w, ": heartbeat\n\n")
			flusher.Flush()
		case <-r.Context().Done():
			return
		}
	}
}

// --- definitions ----------------------------------------------------

func (s *Service) handleListDefinitions(w http.ResponseWriter, r *http.Request) {
	if s.definitionLister == nil {
		writeJSON(w, http.StatusOK, map[string]any{"data": []any{}})
		return
	}
	all := s.definitionLister.ListDefinitions()

	type settingJSON struct {
		Name    string `json:"name"`
		Type    string `json:"type,omitempty"`
		Label   string `json:"label,omitempty"`
		Default string `json:"default,omitempty"`
	}
	type defJSON struct {
		ID          string        `json:"id"`
		Name        string        `json:"name"`
		Description string        `json:"description,omitempty"`
		Type        string        `json:"type,omitempty"`
		Language    string        `json:"language,omitempty"`
		Links       []string      `json:"links,omitempty"`
		Settings    []settingJSON `json:"settings,omitempty"`
		Categories  []string      `json:"categories,omitempty"`
	}

	defs := make([]defJSON, 0, len(all))
	for _, d := range all {
		j := defJSON{
			ID:          d.ID,
			Name:        d.Name,
			Description: d.Description,
			Type:        d.Type,
			Language:    d.Language,
			Links:       d.Links,
			Categories:  d.Categories,
		}
		for _, st := range d.Settings {
			j.Settings = append(j.Settings, settingJSON(st))
		}
		defs = append(defs, j)
	}
	sort.Slice(defs, func(i, j int) bool {
		return strings.ToLower(defs[i].Name) < strings.ToLower(defs[j].Name)
	})
	writeJSON(w, http.StatusOK, map[string]any{"data": defs})
}

// rateLimitPresent reports whether any of the three rate-limit fields
// was provided on a request body. Used by handleCreate / handleReplace
// to decide whether to issue the SetRateLimit call.
func rateLimitPresent(perMin, burst, maxRetries *int) bool {
	return perMin != nil || burst != nil || maxRetries != nil
}

// rateLimitConfigFrom maps create/replace request fields into a
// throttle.Config. Unset pointers become "use the default" sentinels
// (zero for PerMinute/Burst, -1 for MaxRetries) so the repository can
// store them as NULL.
func rateLimitConfigFrom(perMin, burst, maxRetries *int) throttle.Config {
	cfg := throttle.Config{MaxRetries: -1}
	if perMin != nil && *perMin > 0 {
		cfg.PerMinute = *perMin
	}
	if burst != nil && *burst > 0 {
		cfg.Burst = *burst
	}
	if maxRetries != nil && *maxRetries >= 0 {
		cfg.MaxRetries = *maxRetries
	}
	return cfg
}

// mergeRateLimit applies a partial PATCH on top of a current Config,
// preserving any fields the caller didn't touch. It accepts the same
// nullable convention as the create/replace request fields.
func mergeRateLimit(current throttle.Config, perMin, burst, maxRetries *int) throttle.Config {
	if perMin != nil {
		if *perMin > 0 {
			current.PerMinute = *perMin
		} else {
			current.PerMinute = 0
		}
	}
	if burst != nil {
		if *burst > 0 {
			current.Burst = *burst
		} else {
			current.Burst = 0
		}
	}
	if maxRetries != nil {
		if *maxRetries >= 0 {
			current.MaxRetries = *maxRetries
		} else {
			current.MaxRetries = -1
		}
	}
	return current
}

// generateID derives a stable, URL-safe slug from kind + name when the
// caller didn't supply one. We keep it boring on purpose: lowercase
// the name, replace non-alphanumeric runs with hyphens, prepend a
// short kind-prefix.
func generateID(kind Kind, name string) string {
	prefix := strings.TrimSpace(string(kind))
	if i := strings.Index(prefix, "/"); i >= 0 {
		prefix = prefix[i+1:]
	}
	if prefix == "" {
		prefix = "indexer"
	}
	slug := strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	prevDash := false
	for _, r := range slug {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			prevDash = false
		default:
			if !prevDash && b.Len() > 0 {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	out := strings.TrimRight(b.String(), "-")
	if out == "" {
		out = "x"
	}
	return prefix + "-" + out
}
