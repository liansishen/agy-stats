package server

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"agy-stats/internal/model"
	"agy-stats/internal/source"
	"agy-stats/internal/syncproto"
)

// DB persists aggregated multi-device request records in a local SQLite database
// (WAL mode, serialized single-writer pool) and maintains a lightweight in-memory
// read cache for sub-millisecond Web overview/request queries.
type DB struct {
	sqlDB *sql.DB

	mu         sync.RWMutex
	latestSeq  int64
	stateRev   uint64
	cacheRev   uint64
	cachedRecs []model.RequestRecord
	cachedDevs []syncproto.DeviceDTO
}

func OpenDB(dbPath string) (*DB, error) {
	if dbPath == "" {
		return nil, fmt.Errorf("db path is required")
	}
	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			return nil, fmt.Errorf("create db dir: %w", err)
		}
	}

	dsn := dbPath
	if dbPath != ":memory:" {
		p := filepath.ToSlash(dbPath)
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		dsn = "file://" + p + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	}

	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// Single connection eliminates SQLITE_BUSY write contention in modernc.org/sqlite.
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)

	d := &DB{sqlDB: sqlDB}
	if err := d.initSchema(); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	if err := d.loadInitialState(); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	if err := d.normalizeStoredModels(); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	return d, nil
}

func (d *DB) Close() error {
	if d == nil || d.sqlDB == nil {
		return nil
	}
	return d.sqlDB.Close()
}

func (d *DB) initSchema() error {
	const ddl = `
CREATE TABLE IF NOT EXISTS devices (
	device_id TEXT PRIMARY KEY,
	device_name TEXT NOT NULL,
	os TEXT NOT NULL DEFAULT '',
	arch TEXT NOT NULL DEFAULT '',
	last_seen_ms INTEGER NOT NULL DEFAULT 0,
	updated_ms INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS requests (
	id TEXT PRIMARY KEY,
	device_id TEXT NOT NULL,
	account TEXT NOT NULL DEFAULT '',
	conversation_id TEXT NOT NULL,
	gen_idx INTEGER NOT NULL,
	conversation_title TEXT NOT NULL DEFAULT '',
	workspace TEXT NOT NULL DEFAULT '',
	is_subagent INTEGER NOT NULL DEFAULT 0,
	timestamp_ms INTEGER NOT NULL,
	first_token_ms INTEGER NOT NULL DEFAULT 0,
	completed_ms INTEGER NOT NULL DEFAULT 0,
	model_base TEXT NOT NULL,
	model_base_display TEXT NOT NULL,
	input_uncached INTEGER NOT NULL DEFAULT 0,
	cache_read INTEGER NOT NULL DEFAULT 0,
	cache_creation INTEGER NOT NULL DEFAULT 0,
	output_tokens INTEGER NOT NULL DEFAULT 0,
	context_size INTEGER NOT NULL DEFAULT 0,
	context_limit INTEGER NOT NULL DEFAULT 0,
	ttft_ns INTEGER NOT NULL DEFAULT 0,
	stream_dur_ns INTEGER NOT NULL DEFAULT 0,
	response_id TEXT NOT NULL DEFAULT '',
	status INTEGER NOT NULL DEFAULT 0,
	content_hash INTEGER NOT NULL DEFAULT 0,
	server_seq INTEGER NOT NULL,
	updated_ms INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_requests_seq ON requests(server_seq);
CREATE INDEX IF NOT EXISTS idx_requests_ts ON requests(timestamp_ms DESC);
CREATE INDEX IF NOT EXISTS idx_requests_device_ts ON requests(device_id, timestamp_ms DESC);
`
	_, err := d.sqlDB.Exec(ddl)
	if err != nil {
		return fmt.Errorf("init schema: %w", err)
	}
	return nil
}

func (d *DB) loadInitialState() error {
	var maxSeq sql.NullInt64
	if err := d.sqlDB.QueryRow(`SELECT MAX(server_seq) FROM requests`).Scan(&maxSeq); err != nil {
		return err
	}
	d.mu.Lock()
	if maxSeq.Valid {
		d.latestSeq = maxSeq.Int64
	}
	d.stateRev = 1
	d.mu.Unlock()
	return nil
}

// normalizeStoredModels migrates persisted request rows whose model_base or model_base_display
// changes under current NormalizeBaseModel rules, keeping content_hash and server_seq consistent.
func (d *DB) normalizeStoredModels() error {
	type modelPair struct {
		base string
		disp string
	}

	rows, err := d.sqlDB.Query(`SELECT DISTINCT model_base, model_base_display FROM requests`)
	if err != nil {
		return err
	}
	var stalePairs []modelPair
	for rows.Next() {
		var mb, md string
		if err := rows.Scan(&mb, &md); err != nil {
			_ = rows.Close()
			return err
		}
		normBase, normDisp := source.NormalizeBaseModel(mb, md)
		if normBase != mb || normDisp != md {
			stalePairs = append(stalePairs, modelPair{base: mb, disp: md})
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()

	if len(stalePairs) == 0 {
		return nil
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	tx, err := d.sqlDB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var toUpdate []syncproto.RecordDTO
	for _, pair := range stalePairs {
		mRows, err := tx.Query(`
SELECT
	id, device_id, account, conversation_id, gen_idx, conversation_title, workspace, is_subagent,
	timestamp_ms, first_token_ms, completed_ms,
	model_base, model_base_display,
	input_uncached, cache_read, cache_creation, output_tokens,
	context_size, context_limit, ttft_ns, stream_dur_ns,
	response_id, status
FROM requests
WHERE model_base = ? AND model_base_display = ?
`, pair.base, pair.disp)
		if err != nil {
			return err
		}
		for mRows.Next() {
			var dto syncproto.RecordDTO
			var subInt, statusInt int
			if err := mRows.Scan(
				&dto.ID, &dto.DeviceID, &dto.Account, &dto.ConversationID, &dto.GenIdx,
				&dto.ConversationTitle, &dto.Workspace, &subInt,
				&dto.TimestampMs, &dto.FirstTokenMs, &dto.CompletedMs,
				&dto.ModelBase, &dto.ModelBaseDisplay,
				&dto.InputUncached, &dto.CacheRead, &dto.CacheCreation, &dto.OutputTokens,
				&dto.ContextSize, &dto.ContextLimit, &dto.TTFTNs, &dto.StreamDurNs,
				&dto.ResponseID, &statusInt,
			); err != nil {
				_ = mRows.Close()
				return err
			}
			dto.IsSubagent = subInt != 0
			dto.Status = uint8(statusInt)
			toUpdate = append(toUpdate, dto)
		}
		if err := mRows.Err(); err != nil {
			_ = mRows.Close()
			return err
		}
		_ = mRows.Close()
	}

	if len(toUpdate) == 0 {
		return nil
	}

	updStmt, err := tx.Prepare(`
UPDATE requests
SET model_base = ?, model_base_display = ?, content_hash = ?, server_seq = ?, updated_ms = ?
WHERE id = ?
`)
	if err != nil {
		return err
	}
	defer updStmt.Close()

	seq := d.latestSeq
	nowMs := time.Now().UnixMilli()
	for _, dto := range toUpdate {
		dto.ModelBase, dto.ModelBaseDisplay = source.NormalizeBaseModel(dto.ModelBase, dto.ModelBaseDisplay)
		hash := int64(dto.ContentHash())
		seq++
		if _, err := updStmt.Exec(dto.ModelBase, dto.ModelBaseDisplay, hash, seq, nowMs, dto.ID); err != nil {
			return fmt.Errorf("normalize request %s: %w", dto.ID, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return err
	}
	d.latestSeq = seq
	d.stateRev++
	return nil
}

// UpsertBatch registers/updates the reporting device and idempotently upserts its records.
// Only records that are new or whose ContentHash changed advance server_seq.
func (d *DB) UpsertBatch(ctx context.Context, req syncproto.IngestRequest) (syncproto.IngestResponse, error) {
	devID := strings.TrimSpace(req.DeviceID)
	if devID == "" {
		return syncproto.IngestResponse{}, fmt.Errorf("device_id is required")
	}
	devName := strings.TrimSpace(req.DeviceName)
	if devName == "" {
		devName = devID
	}

	nowMs := time.Now().UnixMilli()

	d.mu.Lock()
	defer d.mu.Unlock()

	tx, err := d.sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return syncproto.IngestResponse{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
INSERT INTO devices (device_id, device_name, os, arch, last_seen_ms, updated_ms)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(device_id) DO UPDATE SET
	device_name = excluded.device_name,
	os = CASE WHEN excluded.os != '' THEN excluded.os ELSE devices.os END,
	arch = CASE WHEN excluded.arch != '' THEN excluded.arch ELSE devices.arch END,
	last_seen_ms = excluded.last_seen_ms,
	updated_ms = excluded.updated_ms
`, devID, devName, strings.TrimSpace(req.OS), strings.TrimSpace(req.Arch), nowMs, nowMs); err != nil {
		return syncproto.IngestResponse{}, fmt.Errorf("upsert device: %w", err)
	}

	selStmt, err := tx.PrepareContext(ctx, `SELECT content_hash FROM requests WHERE id = ?`)
	if err != nil {
		return syncproto.IngestResponse{}, err
	}
	defer selStmt.Close()

	insStmt, err := tx.PrepareContext(ctx, `
INSERT INTO requests (
	id, device_id, account, conversation_id, gen_idx, conversation_title, workspace, is_subagent,
	timestamp_ms, first_token_ms, completed_ms,
	model_base, model_base_display,
	input_uncached, cache_read, cache_creation, output_tokens,
	context_size, context_limit, ttft_ns, stream_dur_ns,
	response_id, status, content_hash, server_seq, updated_ms
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	device_id = excluded.device_id,
	account = excluded.account,
	conversation_id = excluded.conversation_id,
	gen_idx = excluded.gen_idx,
	conversation_title = excluded.conversation_title,
	workspace = excluded.workspace,
	is_subagent = excluded.is_subagent,
	timestamp_ms = excluded.timestamp_ms,
	first_token_ms = excluded.first_token_ms,
	completed_ms = excluded.completed_ms,
	model_base = excluded.model_base,
	model_base_display = excluded.model_base_display,
	input_uncached = excluded.input_uncached,
	cache_read = excluded.cache_read,
	cache_creation = excluded.cache_creation,
	output_tokens = excluded.output_tokens,
	context_size = excluded.context_size,
	context_limit = excluded.context_limit,
	ttft_ns = excluded.ttft_ns,
	stream_dur_ns = excluded.stream_dur_ns,
	response_id = excluded.response_id,
	status = excluded.status,
	content_hash = excluded.content_hash,
	server_seq = excluded.server_seq,
	updated_ms = excluded.updated_ms
`)
	if err != nil {
		return syncproto.IngestResponse{}, err
	}
	defer insStmt.Close()

	accepted := 0
	updated := 0
	seq := d.latestSeq

	for _, rec := range req.Records {
		rec.ID = strings.TrimSpace(rec.ID)
		if rec.ID == "" {
			continue
		}
		rec.DeviceID = devID
		rec.ModelBase, rec.ModelBaseDisplay = source.NormalizeBaseModel(rec.ModelBase, rec.ModelBaseDisplay)

		hash := int64(rec.ContentHash())
		accepted++

		var existingHash int64
		err := selStmt.QueryRowContext(ctx, rec.ID).Scan(&existingHash)
		if err == nil && existingHash == hash {
			continue
		}
		if err != nil && err != sql.ErrNoRows {
			return syncproto.IngestResponse{}, err
		}

		seq++
		subInt := 0
		if rec.IsSubagent {
			subInt = 1
		}
		if _, err := insStmt.ExecContext(ctx,
			rec.ID, rec.DeviceID, rec.Account, rec.ConversationID, rec.GenIdx,
			rec.ConversationTitle, rec.Workspace, subInt,
			rec.TimestampMs, rec.FirstTokenMs, rec.CompletedMs,
			rec.ModelBase, rec.ModelBaseDisplay,
			rec.InputUncached, rec.CacheRead, rec.CacheCreation, rec.OutputTokens,
			rec.ContextSize, rec.ContextLimit, rec.TTFTNs, rec.StreamDurNs,
			rec.ResponseID, int(rec.Status), hash, seq, nowMs,
		); err != nil {
			return syncproto.IngestResponse{}, fmt.Errorf("upsert request %s: %w", rec.ID, err)
		}
		updated++
	}

	if err := tx.Commit(); err != nil {
		return syncproto.IngestResponse{}, err
	}

	d.latestSeq = seq
	d.stateRev++

	return syncproto.IngestResponse{
		Accepted:  accepted,
		Updated:   updated,
		LatestSeq: seq,
	}, nil
}

// GetChanges returns incremental records with server_seq > sinceSeq along with all current devices.
func (d *DB) GetChanges(ctx context.Context, sinceSeq int64, limit int) (syncproto.ChangesResponse, error) {
	if limit <= 0 {
		limit = 1000
	}
	if limit > 5000 {
		limit = 5000
	}

	d.mu.RLock()
	defer d.mu.RUnlock()

	devices, devNames, err := d.listDevicesLocked(ctx)
	if err != nil {
		return syncproto.ChangesResponse{}, err
	}

	rows, err := d.sqlDB.QueryContext(ctx, `
SELECT
	id, device_id, account, conversation_id, gen_idx, conversation_title, workspace, is_subagent,
	timestamp_ms, first_token_ms, completed_ms,
	model_base, model_base_display,
	input_uncached, cache_read, cache_creation, output_tokens,
	context_size, context_limit, ttft_ns, stream_dur_ns,
	response_id, status, server_seq
FROM requests
WHERE server_seq > ?
ORDER BY server_seq ASC
LIMIT ?
`, sinceSeq, limit+1)
	if err != nil {
		return syncproto.ChangesResponse{}, err
	}
	defer rows.Close()

	recs := make([]syncproto.RecordDTO, 0, min(limit, 256))
	hasMore := false
	nextSeq := sinceSeq

	for rows.Next() {
		if len(recs) >= limit {
			hasMore = true
			break
		}
		var r syncproto.RecordDTO
		var subInt, statusInt int
		if err := rows.Scan(
			&r.ID, &r.DeviceID, &r.Account, &r.ConversationID, &r.GenIdx,
			&r.ConversationTitle, &r.Workspace, &subInt,
			&r.TimestampMs, &r.FirstTokenMs, &r.CompletedMs,
			&r.ModelBase, &r.ModelBaseDisplay,
			&r.InputUncached, &r.CacheRead, &r.CacheCreation, &r.OutputTokens,
			&r.ContextSize, &r.ContextLimit, &r.TTFTNs, &r.StreamDurNs,
			&r.ResponseID, &statusInt, &r.ServerSeq,
		); err != nil {
			return syncproto.ChangesResponse{}, err
		}
		r.IsSubagent = subInt != 0
		r.Status = uint8(statusInt)
		if name := devNames[r.DeviceID]; name != "" {
			r.DeviceName = name
		}
		if r.ServerSeq > nextSeq {
			nextSeq = r.ServerSeq
		}
		recs = append(recs, r)
	}
	if err := rows.Err(); err != nil {
		return syncproto.ChangesResponse{}, err
	}

	return syncproto.ChangesResponse{
		Records: recs,
		Devices: devices,
		NextSeq: nextSeq,
		HasMore: hasMore,
	}, nil
}

func (d *DB) ListDevices(ctx context.Context) ([]syncproto.DeviceDTO, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	devs, _, err := d.listDevicesLocked(ctx)
	return devs, err
}

func (d *DB) listDevicesLocked(ctx context.Context) ([]syncproto.DeviceDTO, map[string]string, error) {
	rows, err := d.sqlDB.QueryContext(ctx, `
SELECT d.device_id, d.device_name, d.os, d.arch, d.last_seen_ms, COUNT(r.id)
FROM devices d
LEFT JOIN requests r ON r.device_id = d.device_id
GROUP BY d.device_id
ORDER BY d.device_name ASC, d.device_id ASC
`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	var out []syncproto.DeviceDTO
	names := make(map[string]string)
	for rows.Next() {
		var dev syncproto.DeviceDTO
		if err := rows.Scan(&dev.ID, &dev.Name, &dev.OS, &dev.Arch, &dev.LastSeenMs, &dev.RecordCount); err != nil {
			return nil, nil, err
		}
		names[dev.ID] = dev.Name
		out = append(out, dev)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return out, names, nil
}

func (d *DB) Counts(ctx context.Context) (totalRecords, deviceCount int, err error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if err = d.sqlDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM requests`).Scan(&totalRecords); err != nil {
		return 0, 0, err
	}
	if err = d.sqlDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM devices`).Scan(&deviceCount); err != nil {
		return 0, 0, err
	}
	return totalRecords, deviceCount, nil
}

// AllRecords returns a cached slice of all request records (sorted descending by timestamp)
// along with all registered devices for fast Web API aggregation.
func (d *DB) AllRecords(ctx context.Context) ([]model.RequestRecord, []syncproto.DeviceDTO, error) {
	d.mu.RLock()
	if d.cacheRev == d.stateRev && d.cachedRecs != nil {
		recs := d.cachedRecs
		devs := d.cachedDevs
		d.mu.RUnlock()
		return recs, devs, nil
	}
	d.mu.RUnlock()

	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cacheRev == d.stateRev && d.cachedRecs != nil {
		return d.cachedRecs, d.cachedDevs, nil
	}

	devs, devNames, err := d.listDevicesLocked(ctx)
	if err != nil {
		return nil, nil, err
	}

	rows, err := d.sqlDB.QueryContext(ctx, `
SELECT
	id, device_id, account, conversation_id, gen_idx, conversation_title, workspace, is_subagent,
	timestamp_ms, first_token_ms, completed_ms,
	model_base, model_base_display,
	input_uncached, cache_read, cache_creation, output_tokens,
	context_size, context_limit, ttft_ns, stream_dur_ns,
	response_id, status
FROM requests
ORDER BY timestamp_ms DESC, gen_idx DESC, id DESC
`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	recs := make([]model.RequestRecord, 0, 256)
	for rows.Next() {
		var dto syncproto.RecordDTO
		var subInt, statusInt int
		if err := rows.Scan(
			&dto.ID, &dto.DeviceID, &dto.Account, &dto.ConversationID, &dto.GenIdx,
			&dto.ConversationTitle, &dto.Workspace, &subInt,
			&dto.TimestampMs, &dto.FirstTokenMs, &dto.CompletedMs,
			&dto.ModelBase, &dto.ModelBaseDisplay,
			&dto.InputUncached, &dto.CacheRead, &dto.CacheCreation, &dto.OutputTokens,
			&dto.ContextSize, &dto.ContextLimit, &dto.TTFTNs, &dto.StreamDurNs,
			&dto.ResponseID, &statusInt,
		); err != nil {
			return nil, nil, err
		}
		dto.IsSubagent = subInt != 0
		dto.Status = uint8(statusInt)
		if name := devNames[dto.DeviceID]; name != "" {
			dto.DeviceName = name
		}
		recs = append(recs, dto.ToModel(true))
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}

	slices.SortFunc(recs, func(a, b model.RequestRecord) int {
		if c := b.Timestamp.Compare(a.Timestamp); c != 0 {
			return c
		}
		if c := cmp.Compare(b.GenIdx, a.GenIdx); c != 0 {
			return c
		}
		return cmp.Compare(b.ID, a.ID)
	})

	d.cachedRecs = recs
	d.cachedDevs = devs
	d.cacheRev = d.stateRev
	return recs, devs, nil
}
