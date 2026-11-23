package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agy-stats/internal/model"
	"agy-stats/internal/syncproto"
)

func TestServerAuthIngestChangesAndWebStats(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "stats.db")
	db, err := OpenDB(dbPath)
	if err != nil {
		t.Fatalf("OpenDB failed: %v", err)
	}
	defer db.Close()

	const secret = "test-secret-token-123"
	h := NewHandler(db, ServerConfig{
		Token:      secret,
		ServerName: "Homeserver-Test",
	})
	ts := httptest.NewServer(h)
	defer ts.Close()

	// 1. Static Web shell & auth-info are accessible without auth.
	for _, tc := range []struct {
		path string
		want string
	}{
		{"/", "Antigravity CLI 用量统计"},
		{"/app.css", "--c-cache"},
		{"/app.js", "/api/v1/stats/overview"},
		{"/favicon.png", "\x89PNG"},
		{"/api/v1/auth-info", `"auth_required":true`},
	} {
		resp, err := http.Get(ts.URL + tc.path)
		if err != nil {
			t.Fatalf("GET %s failed: %v", tc.path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status=%d", tc.path, resp.StatusCode)
		}
		if !strings.Contains(string(body), tc.want) {
			t.Fatalf("GET %s missing %q", tc.path, tc.want)
		}
	}

	// 2. Protected API rejects missing or invalid token.
	resp, err := http.Get(ts.URL + "/api/v1/health")
	if err != nil {
		t.Fatalf("health req: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp.StatusCode)
	}

	// Helper for authenticated requests.
	doReq := func(method, path string, body []byte, gz bool) *http.Response {
		var rdr io.Reader
		if body != nil {
			if gz {
				var buf bytes.Buffer
				gw := gzip.NewWriter(&buf)
				_, _ = gw.Write(body)
				_ = gw.Close()
				rdr = &buf
			} else {
				rdr = bytes.NewReader(body)
			}
		}
		req, err := http.NewRequest(method, ts.URL+path, rdr)
		if err != nil {
			t.Fatalf("new req: %v", err)
		}
		req.Header.Set("Authorization", "Bearer "+secret)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
			if gz {
				req.Header.Set("Content-Encoding", "gzip")
			}
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("do req %s %s: %v", method, path, err)
		}
		return res
	}

	now := time.Now().Truncate(time.Second)

	// 3. Gzip ingest from PC-A (including Hydrogen alias normalization).
	ingestA := syncproto.IngestRequest{
		DeviceID:   "dev-a",
		DeviceName: "PC-Work",
		OS:         "windows",
		Arch:       "amd64",
		Records: []syncproto.RecordDTO{
			syncproto.FromModel(model.RequestRecord{
				ID:                "conv-a:0",
				ConversationID:    "conv-a",
				GenIdx:            0,
				ConversationTitle: "多机同步开发",
				Workspace:         "D:/Projects/agy-stats",
				Timestamp:         now.Add(-2 * time.Minute),
				ModelBase:         "gemini-4-hydrogen-tiered-high",
				ModelBaseDisplay:  "Gemini 4 Hydrogen (High)",
				InputUncached:     1000,
				CacheRead:         9000,
				OutputTokens:      400,
				TTFT:              2 * time.Second,
				StreamDur:         2 * time.Second,
				Status:            model.StatusOK,
			}, "dev-a", "PC-Work", true),
		},
	}
	rawA, _ := json.Marshal(ingestA)
	resA := doReq(http.MethodPost, "/api/v1/ingest", rawA, true)
	var ingResA syncproto.IngestResponse
	_ = json.NewDecoder(resA.Body).Decode(&ingResA)
	resA.Body.Close()
	if resA.StatusCode != http.StatusOK || ingResA.Accepted != 1 || ingResA.Updated != 1 || ingResA.LatestSeq != 1 {
		t.Fatalf("unexpected ingest A response: status=%d %+v", resA.StatusCode, ingResA)
	}

	// Re-sending identical payload must be idempotent and NOT advance server_seq.
	resA2 := doReq(http.MethodPost, "/api/v1/ingest", rawA, false)
	var ingResA2 syncproto.IngestResponse
	_ = json.NewDecoder(resA2.Body).Decode(&ingResA2)
	resA2.Body.Close()
	if ingResA2.Updated != 0 || ingResA2.LatestSeq != 1 {
		t.Fatalf("idempotent re-ingest advanced seq: %+v", ingResA2)
	}

	// 4. Ingest from Homeserver (PC-B).
	ingestB := syncproto.IngestRequest{
		DeviceID:   "dev-hs",
		DeviceName: "Homeserver",
		OS:         "linux",
		Arch:       "amd64",
		Records: []syncproto.RecordDTO{
			syncproto.FromModel(model.RequestRecord{
				ID:                "conv-b:0",
				ConversationID:    "conv-b",
				GenIdx:            0,
				ConversationTitle: "服务端部署",
				Workspace:         "/home/user/infra",
				Timestamp:         now.Add(-1 * time.Minute),
				ModelBase:         "gemini-4-neon",
				ModelBaseDisplay:  "Gemini 4 Neon",
				InputUncached:     2000,
				CacheRead:         8000,
				OutputTokens:      600,
				TTFT:              1 * time.Second,
				StreamDur:         3 * time.Second,
				Status:            model.StatusOK,
			}, "dev-hs", "Homeserver", true),
		},
	}
	rawB, _ := json.Marshal(ingestB)
	resB := doReq(http.MethodPost, "/api/v1/ingest", rawB, true)
	var ingResB syncproto.IngestResponse
	_ = json.NewDecoder(resB.Body).Decode(&ingResB)
	resB.Body.Close()
	if ingResB.Updated != 1 || ingResB.LatestSeq != 2 {
		t.Fatalf("unexpected ingest B response: %+v", ingResB)
	}

	// 5. Incremental changes pagination (limit=1).
	ch1Resp := doReq(http.MethodGet, "/api/v1/changes?since_seq=0&limit=1", nil, false)
	var ch1 syncproto.ChangesResponse
	_ = json.NewDecoder(ch1Resp.Body).Decode(&ch1)
	ch1Resp.Body.Close()
	if len(ch1.Records) != 1 || !ch1.HasMore || ch1.NextSeq != 1 || ch1.Records[0].ModelBase != "gemini-4-hydrogen" {
		t.Fatalf("unexpected changes page 1: %+v", ch1)
	}

	ch2Resp := doReq(http.MethodGet, "/api/v1/changes?since_seq=1&limit=10", nil, false)
	var ch2 syncproto.ChangesResponse
	_ = json.NewDecoder(ch2Resp.Body).Decode(&ch2)
	ch2Resp.Body.Close()
	if len(ch2.Records) != 1 || ch2.HasMore || ch2.NextSeq != 2 || len(ch2.Devices) != 2 {
		t.Fatalf("unexpected changes page 2: %+v", ch2)
	}

	// 6. Web overview stats endpoint.
	ovResp := doReq(http.MethodGet, "/api/v1/stats/overview?window=all", nil, false)
	var ov syncproto.OverviewResponse
	_ = json.NewDecoder(ovResp.Body).Decode(&ov)
	ovResp.Body.Close()
	if ov.TotalRecords != 2 || ov.Agg.TotalCount != 2 || len(ov.Devices) != 2 || len(ov.Models) != 2 {
		t.Fatalf("unexpected overview response: total=%d agg=%+v devs=%d models=%d",
			ov.TotalRecords, ov.Agg, len(ov.Devices), len(ov.Models))
	}

	// Filter overview by single device.
	ovDevResp := doReq(http.MethodGet, "/api/v1/stats/overview?window=all&device=dev-hs", nil, false)
	var ovDev syncproto.OverviewResponse
	_ = json.NewDecoder(ovDevResp.Body).Decode(&ovDev)
	ovDevResp.Body.Close()
	if ovDev.Agg.TotalCount != 1 || ovDev.Agg.OutputTokens != 600 {
		t.Fatalf("unexpected filtered device overview: %+v", ovDev.Agg)
	}

	// 7. Web requests pagination & CSV export.
	reqResp := doReq(http.MethodGet, "/api/v1/stats/requests?page=1&page_size=50&q=Homeserver", nil, false)
	var reqList syncproto.RequestsResponse
	_ = json.NewDecoder(reqResp.Body).Decode(&reqList)
	reqResp.Body.Close()
	if reqList.Total != 1 || len(reqList.Rows) != 1 || reqList.Rows[0].DeviceName != "Homeserver" {
		t.Fatalf("unexpected requests response: %+v", reqList)
	}

	csvResp := doReq(http.MethodGet, "/api/v1/stats/export.csv", nil, false)
	csvBytes, _ := io.ReadAll(csvResp.Body)
	csvResp.Body.Close()
	if csvResp.StatusCode != http.StatusOK || !strings.Contains(string(csvBytes), "Homeserver") || !strings.Contains(string(csvBytes), "PC-Work") {
		t.Fatalf("unexpected csv export: status=%d body=%q", csvResp.StatusCode, string(csvBytes))
	}

	// 8. Health check reports accurate totals.
	hResp := doReq(http.MethodGet, "/api/v1/health", nil, false)
	var health syncproto.HealthResponse
	_ = json.NewDecoder(hResp.Body).Decode(&health)
	hResp.Body.Close()
	if !health.OK || health.TotalRecords != 2 || health.DeviceCount != 2 {
		t.Fatalf("unexpected health: %+v", health)
	}

	// Quick sanity check on DB.ListDevices directly.
	devs, err := db.ListDevices(context.Background())
	if err != nil || len(devs) != 2 {
		t.Fatalf("ListDevices failed: err=%v devs=%+v", err, devs)
	}
}

func TestOpenDBNormalizesStoredOrchestratorModels(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "legacy.db")

	db1, err := OpenDB(dbPath)
	if err != nil {
		t.Fatalf("OpenDB initial: %v", err)
	}
	nowMs := time.Now().Truncate(time.Second).UnixMilli()
	if _, err := db1.sqlDB.ExecContext(ctx, `
INSERT INTO devices (device_id, device_name, os, arch, last_seen_ms, updated_ms)
VALUES ('dev-legacy', 'LegacyPC', 'linux', 'amd64', ?, ?)
`, nowMs, nowMs); err != nil {
		db1.Close()
		t.Fatalf("insert device: %v", err)
	}
	for i, legacy := range []struct {
		id   string
		base string
		disp string
	}{
		{"conv-legacy:0", "gemini-pro-orchestrator", "Orchestrator"},
		{"conv-legacy:1", "gemini-pro-orchestrator-neon", "Orchestrator"},
	} {
		seq := int64(i + 1)
		if _, err := db1.sqlDB.ExecContext(ctx, `
INSERT INTO requests (
	id, device_id, account, conversation_id, gen_idx, conversation_title, workspace, is_subagent,
	timestamp_ms, first_token_ms, completed_ms,
	model_base, model_base_display,
	input_uncached, cache_read, cache_creation, output_tokens,
	context_size, context_limit, ttft_ns, stream_dur_ns,
	response_id, status, content_hash, server_seq, updated_ms
) VALUES (?, 'dev-legacy', '', 'conv-legacy', ?, 'Legacy Orch', '/repo', 0, ?, 0, 0, ?, ?, 1000, 2000, 0, 300, 3000, 512000, 1000000000, 2000000000, '', 0, 12345, ?, ?)
`, legacy.id, i, nowMs+int64(i*1000), legacy.base, legacy.disp, seq, nowMs); err != nil {
			db1.Close()
			t.Fatalf("insert legacy row %s: %v", legacy.id, err)
		}
	}
	if err := db1.Close(); err != nil {
		t.Fatalf("close db1: %v", err)
	}

	db2, err := OpenDB(dbPath)
	if err != nil {
		t.Fatalf("OpenDB reopen: %v", err)
	}
	defer db2.Close()

	recs, _, err := db2.AllRecords(ctx)
	if err != nil || len(recs) != 2 {
		t.Fatalf("AllRecords after migration: len=%d err=%v", len(recs), err)
	}
	gotByID := make(map[string]model.RequestRecord, len(recs))
	for _, r := range recs {
		gotByID[r.ID] = r
	}
	if gotByID["conv-legacy:0"].ModelBase != "gemini-4-carbon" || gotByID["conv-legacy:0"].ModelBaseDisplay != "Gemini 4 Carbon" {
		t.Fatalf("unexpected carbon migration: %+v", gotByID["conv-legacy:0"])
	}
	if gotByID["conv-legacy:1"].ModelBase != "gemini-4-neon" || gotByID["conv-legacy:1"].ModelBaseDisplay != "Gemini 4 Neon" {
		t.Fatalf("unexpected neon migration: %+v", gotByID["conv-legacy:1"])
	}

	ch, err := db2.GetChanges(ctx, 2, 100)
	if err != nil {
		t.Fatalf("GetChanges after migration: %v", err)
	}
	if len(ch.Records) != 2 || ch.NextSeq != 4 || ch.HasMore {
		t.Fatalf("expected 2 updated records with seq 3..4, got %+v", ch)
	}

	// Re-ingesting the same record under legacy labels must remain idempotent after normalization.
	ingRes, err := db2.UpsertBatch(ctx, syncproto.IngestRequest{
		DeviceID:   "dev-legacy",
		DeviceName: "LegacyPC",
		Records: []syncproto.RecordDTO{
			syncproto.FromModel(model.RequestRecord{
				ID:                "conv-legacy:0",
				ConversationID:    "conv-legacy",
				GenIdx:            0,
				ConversationTitle: "Legacy Orch",
				Workspace:         "/repo",
				Timestamp:         time.UnixMilli(nowMs),
				ModelBase:         "gemini-pro-orchestrator",
				ModelBaseDisplay:  "Orchestrator",
				InputUncached:     1000,
				CacheRead:         2000,
				OutputTokens:      300,
				ContextSize:       3000,
				ContextLimit:      512000,
				TTFT:              time.Second,
				StreamDur:         2 * time.Second,
				Status:            model.StatusOK,
			}, "dev-legacy", "LegacyPC", true),
		},
	})
	if err != nil {
		t.Fatalf("idempotent UpsertBatch after migration: %v", err)
	}
	if ingRes.Updated != 0 || ingRes.LatestSeq != 4 {
		t.Fatalf("expected idempotent re-ingest (updated=0, latestSeq=4), got %+v", ingRes)
	}

	if err := db2.Close(); err != nil {
		t.Fatalf("close db2: %v", err)
	}
	db3, err := OpenDB(dbPath)
	if err != nil {
		t.Fatalf("OpenDB third open: %v", err)
	}
	defer db3.Close()
	ch3, err := db3.GetChanges(ctx, 4, 100)
	if err != nil || len(ch3.Records) != 0 || ch3.NextSeq != 4 {
		t.Fatalf("expected no-op on subsequent reopen, got %+v err=%v", ch3, err)
	}
}
