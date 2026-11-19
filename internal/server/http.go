package server

import (
	"cmp"
	"compress/gzip"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"agy-stats/assets"
	"agy-stats/internal/model"
	"agy-stats/internal/stats"
	"agy-stats/internal/syncproto"
	"agy-stats/internal/version"
)

const maxIngestBodyBytes = 8 << 20 // 8 MiB compressed/uncompressed payload limit

type ServerConfig struct {
	Token      string
	ServerName string
}

type Handler struct {
	db         *DB
	token      string
	serverName string
	mux        *http.ServeMux
}

func NewHandler(db *DB, cfg ServerConfig) *Handler {
	h := &Handler{
		db:         db,
		token:      strings.TrimSpace(cfg.Token),
		serverName: strings.TrimSpace(cfg.ServerName),
		mux:        http.NewServeMux(),
	}
	h.routes()
	return h
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mux.ServeHTTP(w, r)
}

func (h *Handler) routes() {
	// Embedded static Web UI shell (no data exposed without auth)
	h.mux.HandleFunc("GET /", h.handleIndex)
	h.mux.HandleFunc("GET /app.css", h.handleStatic("web/app.css", "text/css; charset=utf-8"))
	h.mux.HandleFunc("GET /app.js", h.handleStatic("web/app.js", "application/javascript; charset=utf-8"))
	h.mux.HandleFunc("GET /favicon.png", h.handleFavicon)
	h.mux.HandleFunc("GET /api/v1/auth-info", h.handleAuthInfo)

	// Authenticated API endpoints
	h.mux.HandleFunc("GET /api/v1/health", h.requireAuth(h.handleHealth))
	h.mux.HandleFunc("POST /api/v1/ingest", h.requireAuth(h.handleIngest))
	h.mux.HandleFunc("GET /api/v1/changes", h.requireAuth(h.handleChanges))
	h.mux.HandleFunc("GET /api/v1/devices", h.requireAuth(h.handleDevices))
	h.mux.HandleFunc("GET /api/v1/stats/overview", h.requireAuth(h.handleStatsOverview))
	h.mux.HandleFunc("GET /api/v1/stats/requests", h.requireAuth(h.handleStatsRequests))
	h.mux.HandleFunc("GET /api/v1/stats/export.csv", h.requireAuth(h.handleStatsExportCSV))
}

func (h *Handler) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.token != "" {
			auth := strings.TrimSpace(r.Header.Get("Authorization"))
			const prefix = "Bearer "
			if !strings.HasPrefix(auth, prefix) {
				writeJSONError(w, http.StatusUnauthorized, "unauthorized: missing bearer token")
				return
			}
			got := strings.TrimSpace(strings.TrimPrefix(auth, prefix))
			if subtle.ConstantTimeCompare([]byte(got), []byte(h.token)) != 1 {
				writeJSONError(w, http.StatusUnauthorized, "unauthorized: invalid token")
				return
			}
		}
		next(w, r)
	}
}

func (h *Handler) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	b, err := webFS.ReadFile("web/index.html")
	if err != nil {
		http.Error(w, "web ui not found", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(b)
}

func (h *Handler) handleStatic(name, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		b, err := webFS.ReadFile(name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(b)
	}
}

func (h *Handler) handleFavicon(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(assets.Icon64PNG)
}

func (h *Handler) handleAuthInfo(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"auth_required": h.token != "",
		"server_name":   h.serverName,
		"version":       syncproto.ProtocolVersion,
	})
}

func (h *Handler) handleHealth(w http.ResponseWriter, r *http.Request) {
	totalRecs, devCount, err := h.db.Counts(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, syncproto.HealthResponse{
		OK:           true,
		Version:      syncproto.ProtocolVersion,
		AppVersion:   version.Version,
		ServerTimeMs: time.Now().UnixMilli(),
		TotalRecords: totalRecs,
		DeviceCount:  devCount,
		AuthRequired: h.token != "",
		ServerName:   h.serverName,
	})
}

func (h *Handler) handleIngest(w http.ResponseWriter, r *http.Request) {
	body := http.MaxBytesReader(w, r.Body, maxIngestBodyBytes)
	defer body.Close()

	var reader io.Reader = body
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("Content-Encoding")), "gzip") {
		gz, err := gzip.NewReader(body)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid gzip body")
			return
		}
		defer gz.Close()
		reader = io.LimitReader(gz, maxIngestBodyBytes*4)
	}

	var req syncproto.IngestRequest
	if err := json.NewDecoder(reader).Decode(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSONError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		writeJSONError(w, http.StatusBadRequest, "invalid json payload: "+err.Error())
		return
	}
	if strings.TrimSpace(req.DeviceID) == "" {
		writeJSONError(w, http.StatusBadRequest, "device_id is required")
		return
	}
	if len(req.Records) > 2000 {
		writeJSONError(w, http.StatusBadRequest, "too many records in single batch (max 2000)")
		return
	}

	res, err := h.db.UpsertBatch(r.Context(), req)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *Handler) handleChanges(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	sinceSeq, _ := strconv.ParseInt(q.Get("since_seq"), 10, 64)
	if sinceSeq < 0 {
		sinceSeq = 0
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 {
		limit = 1000
	}

	res, err := h.db.GetChanges(r.Context(), sinceSeq, limit)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *Handler) handleDevices(w http.ResponseWriter, r *http.Request) {
	devs, err := h.db.ListDevices(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, syncproto.DevicesResponse{Devices: devs})
}

func (h *Handler) handleStatsOverview(w http.ResponseWriter, r *http.Request) {
	recs, allDevs, err := h.db.AllRecords(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	q := r.URL.Query()
	now := time.Now()
	win := parseWindowKind(q.Get("window"))
	customStart := parseUnixMs(q.Get("start"))
	customEnd := parseUnixMs(q.Get("end"))
	deviceID := strings.TrimSpace(q.Get("device"))
	modelKey := strings.TrimSpace(q.Get("model"))
	includeSub := parseBoolDefault(q.Get("subagent"), true)
	tpsMode := parseTPSMode(q.Get("tps_mode"))
	includeInterrupted := parseBoolDefault(q.Get("interrupted"), false)

	scopeRecords := stats.FilterRecords(recs, stats.FilterOptions{
		UseWindow:       false,
		IncludeSubagent: includeSub,
	})
	allModels := collectModelOptions(scopeRecords)

	filtered := stats.FilterRecords(recs, stats.FilterOptions{
		UseWindow:       true,
		Window:          win,
		Now:             now,
		CustomStart:     customStart,
		CustomEnd:       customEnd,
		DeviceID:        deviceID,
		ModelKey:        modelKey,
		IncludeSubagent: includeSub,
	})

	agg := stats.ComputeAggregate(filtered, tpsMode, includeInterrupted)
	models := stats.GroupByModel(filtered, tpsMode, includeInterrupted)
	devices := stats.GroupByDevice(filtered, tpsMode, includeInterrupted)
	buckets := stats.BuildTimeBuckets(filtered, win, now, customStart, customEnd)

	modelDTOs := make([]syncproto.ModelSummaryDTO, len(models))
	for i, m := range models {
		modelDTOs[i] = syncproto.ModelSummaryDTO{
			Key:         m.Key,
			DisplayName: m.DisplayName,
			Agg:         syncproto.AggregateToDTO(m.Agg),
		}
	}
	deviceDTOs := make([]syncproto.DeviceSummaryDTO, len(devices))
	for i, d := range devices {
		deviceDTOs[i] = syncproto.DeviceSummaryDTO{
			DeviceID:    d.DeviceID,
			DisplayName: d.DisplayName,
			Agg:         syncproto.AggregateToDTO(d.Agg),
		}
	}
	bucketDTOs := make([]syncproto.TimeBucketDTO, len(buckets))
	for i, b := range buckets {
		bucketDTOs[i] = syncproto.TimeBucketDTO{
			Label:         b.Label,
			StartMs:       b.Start.UnixMilli(),
			EndMs:         b.End.UnixMilli(),
			InputUncached: b.InputUncached,
			CacheRead:     b.CacheRead,
			OutputTokens:  b.OutputTokens,
			Requests:      b.Requests,
		}
	}

	sessions := make(map[string]struct{})
	for _, rec := range recs {
		sessions[rec.ConversationID] = struct{}{}
	}

	writeJSON(w, http.StatusOK, syncproto.OverviewResponse{
		GeneratedAtMs: now.UnixMilli(),
		TotalRecords:  len(recs),
		SessionCount:  len(sessions),
		RangeHint:     formatWindowRangeHint(win, now, customStart, customEnd),
		Agg:           syncproto.AggregateToDTO(agg),
		Buckets:       bucketDTOs,
		Models:        modelDTOs,
		Devices:       deviceDTOs,
		AllDevices:    allDevs,
		AllModels:     allModels,
	})
}

func (h *Handler) handleStatsRequests(w http.ResponseWriter, r *http.Request) {
	recs, allDevs, err := h.db.AllRecords(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	q := r.URL.Query()
	includeSub := parseBoolDefault(q.Get("subagent"), true)
	tpsMode := parseTPSMode(q.Get("tps_mode"))
	includeInterrupted := parseBoolDefault(q.Get("interrupted"), false)
	statusFilter, _ := strconv.Atoi(q.Get("status"))

	scopeRecords := stats.FilterRecords(recs, stats.FilterOptions{
		UseWindow:       false,
		IncludeSubagent: includeSub,
	})
	allModels := collectModelOptions(scopeRecords)

	filtered := stats.FilterRecords(recs, stats.FilterOptions{
		UseWindow:       false,
		DeviceID:        strings.TrimSpace(q.Get("device")),
		ModelKey:        strings.TrimSpace(q.Get("model")),
		StatusFilter:    statusFilter,
		IncludeSubagent: includeSub,
		SearchQuery:     q.Get("q"),
	})

	sortCol := strings.TrimSpace(q.Get("sort"))
	sortDesc := parseBoolDefault(q.Get("desc"), true)
	sorted := sortRequestRecords(filtered, sortCol, sortDesc)

	page, _ := strconv.Atoi(q.Get("page"))
	if page < 1 {
		page = 1
	}
	pageSize, _ := strconv.Atoi(q.Get("page_size"))
	if pageSize <= 0 || pageSize > 500 {
		pageSize = 50
	}

	pageSlice, clampedPage, totalPages := stats.SlicePage(sorted, page, pageSize)
	agg := stats.ComputeAggregate(sorted, tpsMode, includeInterrupted)

	rows := make([]syncproto.RequestRowDTO, len(pageSlice))
	for i, rec := range pageSlice {
		cr, hasCR := rec.CacheRate()
		tps, hasTPS := rec.TPS()
		etps, hasETPS := rec.EffectiveTPS()
		cost, hasCost := stats.ComputeRecordCost(rec)
		row := syncproto.RequestRowDTO{
			ID:                rec.ID,
			DeviceID:          rec.DeviceID,
			DeviceName:        rec.DeviceDisplay(),
			ConversationID:    rec.ConversationID,
			ConversationTitle: rec.ConversationTitle,
			Workspace:         rec.Workspace,
			IsSubagent:        rec.IsSubagent,
			TimestampMs:       rec.Timestamp.UnixMilli(),
			ModelBase:         rec.ModelBase,
			ModelDisplay:      rec.ModelDisplay(),
			TotalInput:        rec.TotalInput(),
			InputUncached:     rec.InputUncached,
			CacheRead:         rec.CacheRead,
			CacheCreation:     rec.CacheCreation,
			OutputTokens:      rec.OutputTokens,
			CacheRate:         cr,
			HasCacheRate:      hasCR,
			ContextSize:       rec.ContextSize,
			ContextLimit:      rec.ContextLimit,
			TTFTMs:            rec.TTFT.Milliseconds(),
			StreamDurMs:       rec.StreamDur.Milliseconds(),
			TotalDurMs:        rec.TotalDur().Milliseconds(),
			TPS:               tps,
			HasTPS:            hasTPS,
			EffectiveTPS:      etps,
			HasEffectiveTPS:   hasETPS,
			CostUSD:           cost.TotalUSD,
			HasCost:           hasCost,
			Status:            uint8(rec.Status),
			StatusLabel:       rec.Status.Label(),
			ResponseID:        rec.ResponseID,
		}
		if !rec.FirstTokenAt.IsZero() {
			row.FirstTokenMs = rec.FirstTokenAt.UnixMilli()
		}
		if !rec.CompletedAt.IsZero() {
			row.CompletedMs = rec.CompletedAt.UnixMilli()
		}
		rows[i] = row
	}

	writeJSON(w, http.StatusOK, syncproto.RequestsResponse{
		Total:      len(sorted),
		Page:       clampedPage,
		PageSize:   pageSize,
		TotalPages: totalPages,
		Agg:        syncproto.AggregateToDTO(agg),
		Rows:       rows,
		AllDevices: allDevs,
		AllModels:  allModels,
	})
}

func (h *Handler) handleStatsExportCSV(w http.ResponseWriter, r *http.Request) {
	recs, _, err := h.db.AllRecords(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	q := r.URL.Query()
	includeSub := parseBoolDefault(q.Get("subagent"), true)
	statusFilter, _ := strconv.Atoi(q.Get("status"))

	filtered := stats.FilterRecords(recs, stats.FilterOptions{
		UseWindow:       false,
		DeviceID:        strings.TrimSpace(q.Get("device")),
		ModelKey:        strings.TrimSpace(q.Get("model")),
		StatusFilter:    statusFilter,
		IncludeSubagent: includeSub,
		SearchQuery:     q.Get("q"),
	})
	sorted := sortRequestRecords(filtered, strings.TrimSpace(q.Get("sort")), parseBoolDefault(q.Get("desc"), true))

	filename := fmt.Sprintf("agy-stats-%s.csv", time.Now().Format("20060102-150405"))
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	_ = stats.ExportCSV(w, sorted)
}

func collectModelOptions(records []model.RequestRecord) []syncproto.ModelOptionDTO {
	seen := make(map[string]string)
	for _, r := range records {
		key := r.ModelBase
		disp := r.ModelDisplay()
		if _, ok := seen[key]; !ok || seen[key] == key {
			seen[key] = disp
		}
	}
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]syncproto.ModelOptionDTO, 0, len(keys))
	for _, k := range keys {
		out = append(out, syncproto.ModelOptionDTO{Key: k, Label: seen[k]})
	}
	slices.SortFunc(out, func(a, b syncproto.ModelOptionDTO) int {
		return strings.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label))
	})
	return out
}

func sortRequestRecords(in []model.RequestRecord, col string, desc bool) []model.RequestRecord {
	out := slices.Clone(in)
	if col == "" {
		col = "time"
	}
	slices.SortStableFunc(out, func(x, y model.RequestRecord) int {
		var d int
		switch col {
		case "time":
			d = x.Timestamp.Compare(y.Timestamp)
			if d == 0 {
				d = cmp.Compare(x.GenIdx, y.GenIdx)
			}
		case "device":
			d = strings.Compare(strings.ToLower(x.DeviceDisplay()), strings.ToLower(y.DeviceDisplay()))
		case "model":
			d = strings.Compare(strings.ToLower(x.ModelDisplay()), strings.ToLower(y.ModelDisplay()))
		case "input":
			d = cmp.Compare(x.TotalInput(), y.TotalInput())
		case "output":
			d = cmp.Compare(x.OutputTokens, y.OutputTokens)
		case "cache_input":
			d = cmp.Compare(x.CacheRead, y.CacheRead)
		case "cache_rate":
			rx, _ := x.CacheRate()
			ry, _ := y.CacheRate()
			d = cmp.Compare(rx, ry)
		case "cost":
			cx, _ := stats.ComputeRecordCost(x)
			cy, _ := stats.ComputeRecordCost(y)
			d = cmp.Compare(cx.TotalUSD, cy.TotalUSD)
		case "ttft":
			d = cmp.Compare(x.TTFT, y.TTFT)
		case "duration":
			d = cmp.Compare(x.TotalDur(), y.TotalDur())
		case "stream_tps":
			tx, _ := x.TPS()
			ty, _ := y.TPS()
			d = cmp.Compare(tx, ty)
		case "tps":
			ex, _ := x.EffectiveTPS()
			ey, _ := y.EffectiveTPS()
			d = cmp.Compare(ex, ey)
		case "status":
			d = cmp.Compare(x.Status, y.Status)
		default:
			d = x.Timestamp.Compare(y.Timestamp)
		}
		if desc {
			d = -d
		}
		return d
	})
	return out
}

func parseWindowKind(s string) model.WindowKind {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "yesterday":
		return model.WindowYesterday
	case "24h":
		return model.Window24h
	case "7d":
		return model.Window7d
	case "30d":
		return model.Window30d
	case "all":
		return model.WindowAll
	case "custom":
		return model.WindowCustom
	default:
		return model.WindowToday
	}
}

func parseTPSMode(s string) model.TPSMode {
	if strings.EqualFold(strings.TrimSpace(s), "arithmetic") {
		return model.TPSArithmetic
	}
	return model.TPSWeighted
}

func parseBoolDefault(s string, def bool) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return def
	}
	return s == "1" || s == "true" || s == "yes"
}

func parseUnixMs(s string) time.Time {
	ms, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil || ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms).Local()
}

func formatWindowRangeHint(kind model.WindowKind, now, customStart, customEnd time.Time) string {
	loc := now.Location()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	switch kind {
	case model.WindowToday:
		return today.Format("01-02 00:00") + " ~ 现在"
	case model.WindowYesterday:
		y := today.AddDate(0, 0, -1)
		return y.Format("01-02 00:00") + " ~ " + y.Format("01-02 23:59")
	case model.Window24h:
		return now.Add(-24*time.Hour).Format("01-02 15:04") + " ~ 现在"
	case model.Window7d:
		return today.AddDate(0, 0, -6).Format("01-02") + " ~ 今日"
	case model.Window30d:
		return today.AddDate(0, 0, -29).Format("01-02") + " ~ 今日"
	case model.WindowCustom:
		if customStart.IsZero() || customEnd.IsZero() {
			return "自定义时间范围"
		}
		return customStart.Format("2006-01-02 15:04") + " ~ " + customEnd.Format("2006-01-02 15:04")
	default:
		return "全部历史记录"
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}
