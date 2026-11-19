package server

import (
	"context"
	"log"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/google/uuid"

	"agy-stats/internal/source"
	"agy-stats/internal/syncproto"
)

// LocalIngesterConfig configures optional direct local CLI log ingestion on the
// server host itself (e.g. a headless Ubuntu Homeserver running Antigravity CLI).
type LocalIngesterConfig struct {
	DataDir      string
	DeviceID     string
	DeviceName   string
	Interval     time.Duration
	SyncMetadata bool
}

// LocalIngester periodically scans the local Antigravity CLI directory in read-only
// mode and writes new/changed records straight into the server DB.
type LocalIngester struct {
	db           *DB
	store        *source.Store
	deviceID     string
	deviceName   string
	interval     time.Duration
	syncMetadata bool
	syncedHashes map[string]uint64
}

func NewLocalIngester(db *DB, cfg LocalIngesterConfig) *LocalIngester {
	dir := strings.TrimSpace(cfg.DataDir)
	st := source.NewStore(dir)
	// Disable desktop disk cache on the server host; the server's own SQLite is the store.
	st.SetCachePath("")

	devID := strings.TrimSpace(cfg.DeviceID)
	if devID == "" {
		devID = source.ReadInstallationID(dir)
	}
	if devID == "" {
		host, _ := os.Hostname()
		if host != "" {
			devID = "host-" + strings.ToLower(strings.TrimSpace(host))
		} else {
			devID = uuid.NewString()
		}
	}

	devName := strings.TrimSpace(cfg.DeviceName)
	if devName == "" {
		host, _ := os.Hostname()
		if host != "" {
			devName = host
		} else {
			devName = "Homeserver"
		}
	}

	interval := cfg.Interval
	if interval <= 0 {
		interval = 30 * time.Second
	}

	return &LocalIngester{
		db:           db,
		store:        st,
		deviceID:     devID,
		deviceName:   devName,
		interval:     interval,
		syncMetadata: cfg.SyncMetadata,
		syncedHashes: make(map[string]uint64),
	}
}

func (l *LocalIngester) Run(ctx context.Context) {
	l.scanOnce(ctx)
	ticker := time.NewTicker(l.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			l.scanOnce(ctx)
		}
	}
}

func (l *LocalIngester) scanOnce(ctx context.Context) {
	snap, err := l.store.Sync()
	if err != nil {
		log.Printf("[local-ingest] scan %s failed: %v", l.store.DataDir(), err)
		return
	}
	if snap == nil {
		return
	}

	var delta []syncproto.RecordDTO
	pending := make(map[string]uint64)
	for _, rec := range snap.Records {
		dto := syncproto.FromModel(rec, l.deviceID, l.deviceName, l.syncMetadata)
		h := dto.ContentHash()
		if prev, ok := l.syncedHashes[dto.ID]; ok && prev == h {
			continue
		}
		delta = append(delta, dto)
		pending[dto.ID] = h
	}

	if len(delta) == 0 && len(l.syncedHashes) > 0 {
		return
	}

	// Batch upsert in chunks of 500 to keep transactions snappy.
	const batchSize = 500
	if len(delta) == 0 {
		// Register device heartbeat on first empty scan.
		_, err := l.db.UpsertBatch(ctx, syncproto.IngestRequest{
			DeviceID:   l.deviceID,
			DeviceName: l.deviceName,
			OS:         runtime.GOOS,
			Arch:       runtime.GOARCH,
		})
		if err != nil {
			log.Printf("[local-ingest] register device failed: %v", err)
		}
		return
	}

	totalUpdated := 0
	for start := 0; start < len(delta); start += batchSize {
		end := min(start+batchSize, len(delta))
		res, err := l.db.UpsertBatch(ctx, syncproto.IngestRequest{
			DeviceID:   l.deviceID,
			DeviceName: l.deviceName,
			OS:         runtime.GOOS,
			Arch:       runtime.GOARCH,
			Records:    delta[start:end],
		})
		if err != nil {
			log.Printf("[local-ingest] upsert batch failed: %v", err)
			return
		}
		for _, dto := range delta[start:end] {
			l.syncedHashes[dto.ID] = pending[dto.ID]
		}
		totalUpdated += res.Updated
	}

	if totalUpdated > 0 {
		log.Printf("[local-ingest] device=%s (%s) ingested %d updated records (total scanned: %d)",
			l.deviceName, l.deviceID, totalUpdated, len(snap.Records))
	}
}
