package syncclient

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"agy-stats/internal/model"
	"agy-stats/internal/server"
)

func TestMultiDeviceEndToEndSyncMergeAndOfflineFallback(t *testing.T) {
	db, err := server.OpenDB(filepath.Join(t.TempDir(), "server.db"))
	if err != nil {
		t.Fatalf("OpenDB: %v", err)
	}
	defer db.Close()

	const token = "tailnet-secret"
	srv := httptest.NewServer(server.NewHandler(db, server.ServerConfig{
		Token:      token,
		ServerName: "Homeserver",
	}))
	defer srv.Close()

	// Verify TestConnection helper.
	health, err := TestConnection(context.Background(), srv.URL, token)
	if err != nil || !health.OK {
		t.Fatalf("TestConnection failed: %v %+v", err, health)
	}
	if _, err := TestConnection(context.Background(), srv.URL, "wrong"); err == nil {
		t.Fatalf("expected TestConnection to fail with wrong token")
	}

	mirrorA := filepath.Join(t.TempDir(), "mirror-a.gob")
	mirrorB := filepath.Join(t.TempDir(), "mirror-b.gob")

	cfgA := Config{
		DataDir:      t.TempDir(),
		SyncEnabled:  true,
		ServerURL:    srv.URL,
		Token:        token,
		DeviceID:     "pc-a-id",
		DeviceName:   "PC-Home",
		SyncMetadata: true,
	}
	cfgB := Config{
		DataDir:      t.TempDir(),
		SyncEnabled:  true,
		ServerURL:    srv.URL,
		Token:        token,
		DeviceID:     "pc-b-id",
		DeviceName:   "PC-Work",
		SyncMetadata: true,
	}

	mgrA := NewManager(cfgA, mirrorA)
	mgrB := NewManager(cfgB, mirrorB)

	now := time.Now().Truncate(time.Second)
	localA := []model.RequestRecord{
		{
			ID:                "ca:0",
			ConversationID:    "ca",
			GenIdx:            0,
			ConversationTitle: "Home Task",
			Workspace:         "D:/Home",
			Timestamp:         now.Add(-5 * time.Minute),
			ModelBase:         "gemini-4-hydrogen",
			ModelBaseDisplay:  "Gemini 4 Hydrogen",
			InputUncached:     1000,
			CacheRead:         4000,
			OutputTokens:      300,
			TTFT:              time.Second,
			StreamDur:         2 * time.Second,
			Status:            model.StatusOK,
		},
	}
	localB := []model.RequestRecord{
		{
			ID:                "cb:0",
			ConversationID:    "cb",
			GenIdx:            0,
			ConversationTitle: "Work Task",
			Workspace:         "E:/Work",
			Timestamp:         now.Add(-2 * time.Minute),
			ModelBase:         "gemini-4-carbon",
			ModelBaseDisplay:  "Gemini 4 Carbon",
			InputUncached:     2000,
			CacheRead:         8000,
			OutputTokens:      500,
			TTFT:              2 * time.Second,
			StreamDur:         3 * time.Second,
			Status:            model.StatusOK,
		},
	}

	// Both devices sync.
	if _, err := mgrA.Sync(context.Background(), localA); err != nil {
		t.Fatalf("mgrA.Sync: %v", err)
	}
	if _, err := mgrB.Sync(context.Background(), localB); err != nil {
		t.Fatalf("mgrB.Sync: %v", err)
	}
	// PC-A pulls PC-B's record.
	changed, err := mgrA.Sync(context.Background(), localA)
	if err != nil || !changed {
		t.Fatalf("mgrA second sync: changed=%v err=%v", changed, err)
	}

	mergedA := mgrA.MergeSnapshot(&model.Snapshot{
		Revision: 1,
		LoadedAt: now,
		Records:  localA,
	})
	if len(mergedA.Records) != 2 || len(mergedA.Devices) != 2 || !mergedA.Sync.Connected {
		t.Fatalf("unexpected merged snapshot on A: recs=%d devs=%d sync=%+v",
			len(mergedA.Records), len(mergedA.Devices), mergedA.Sync)
	}
	// Local record retains DetailLoaded=false; remote record has DetailLoaded=true.
	var foundLocal, foundRemote bool
	for _, r := range mergedA.Records {
		if r.ID == "ca:0" {
			foundLocal = true
			if r.DetailLoaded || r.DeviceName != "PC-Home" {
				t.Fatalf("unexpected local record in merge: %+v", r)
			}
		}
		if r.ID == "cb:0" {
			foundRemote = true
			if !r.DetailLoaded || r.DeviceName != "PC-Work" || r.ConversationTitle != "Work Task" {
				t.Fatalf("unexpected remote record in merge: %+v", r)
			}
		}
	}
	if !foundLocal || !foundRemote {
		t.Fatalf("missing expected records: local=%v remote=%v", foundLocal, foundRemote)
	}

	// PC-B renames itself; PC-A picks up the new display name.
	cfgB.DeviceName = "PC-Office-Pro"
	mgrB.UpdateConfig(cfgB)
	if _, err := mgrB.Sync(context.Background(), localB); err != nil {
		t.Fatalf("mgrB rename sync: %v", err)
	}
	if _, err := mgrA.Sync(context.Background(), localA); err != nil {
		t.Fatalf("mgrA pull rename: %v", err)
	}
	mergedAfterRename := mgrA.MergeSnapshot(&model.Snapshot{Revision: 2, LoadedAt: now, Records: localA})
	for _, r := range mergedAfterRename.Records {
		if r.ID == "cb:0" && r.DeviceName != "PC-Office-Pro" {
			t.Fatalf("expected renamed device PC-Office-Pro, got %q", r.DeviceName)
		}
	}

	// Cold restart from mirror cache works offline even after server shuts down.
	srv.Close()
	mgrARestarted := NewManager(cfgA, mirrorA)
	if _, err := mgrARestarted.Sync(context.Background(), localA); err == nil {
		t.Fatalf("expected sync error when server is closed")
	}
	offlineSnap := mgrARestarted.MergeSnapshot(&model.Snapshot{Revision: 3, LoadedAt: now, Records: localA})
	if len(offlineSnap.Records) != 2 || offlineSnap.Sync.Connected || offlineSnap.Sync.LastErr == "" {
		t.Fatalf("expected offline mirror fallback with 2 records, got recs=%d sync=%+v",
			len(offlineSnap.Records), offlineSnap.Sync)
	}

	// Config persistence round-trip preserves default SyncMetadata=true.
	cfgFile := filepath.Join(t.TempDir(), "config.json")
	if err := SaveConfig(cfgFile, cfgA); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	loaded := LoadConfig(cfgFile, cfgA.DataDir)
	if !loaded.SyncEnabled || !loaded.SyncMetadata || loaded.ServerURL != cfgA.ServerURL || loaded.DeviceName != "PC-Home" {
		t.Fatalf("LoadConfig mismatch: %+v", loaded)
	}
}

func TestMirrorCacheNormalizesLegacyOrchestratorModels(t *testing.T) {
	mirrorPath := filepath.Join(t.TempDir(), "mirror-legacy.gob")
	cfg := Config{
		DataDir:     t.TempDir(),
		SyncEnabled: true,
		ServerURL:   "http://127.0.0.1:8090",
		DeviceID:    "pc-local",
		DeviceName:  "LocalPC",
	}
	now := time.Now().Truncate(time.Second)

	mgr1 := NewManager(cfg, mirrorPath)
	mgr1.mu.Lock()
	mgr1.remoteRecords["rem:0"] = model.RequestRecord{
		ID:               "rem:0",
		DeviceID:         "pc-remote",
		DeviceName:       "RemotePC",
		ConversationID:   "rem",
		GenIdx:           0,
		Timestamp:        now.Add(-2 * time.Minute),
		ModelBase:        "gemini-pro-orchestrator",
		ModelBaseDisplay: "Orchestrator",
		DetailLoaded:     true,
	}
	mgr1.remoteRecords["rem:1"] = model.RequestRecord{
		ID:               "rem:1",
		DeviceID:         "pc-remote",
		DeviceName:       "RemotePC",
		ConversationID:   "rem",
		GenIdx:           1,
		Timestamp:        now.Add(-1 * time.Minute),
		ModelBase:        "gemini-pro-orchestrator-neon",
		ModelBaseDisplay: "Orchestrator",
		DetailLoaded:     true,
	}
	mgr1.saveMirrorLocked()
	mgr1.mu.Unlock()

	mgr2 := NewManager(cfg, mirrorPath)
	snap := mgr2.MergeSnapshot(&model.Snapshot{
		Revision: 1,
		LoadedAt: now,
	})
	if len(snap.Records) != 2 {
		t.Fatalf("expected 2 restored remote records, got %d", len(snap.Records))
	}
	got := make(map[string]model.RequestRecord, len(snap.Records))
	for _, r := range snap.Records {
		got[r.ID] = r
	}
	if got["rem:0"].ModelBase != "gemini-4-carbon" || got["rem:0"].ModelBaseDisplay != "Gemini 4 Carbon" {
		t.Fatalf("expected rem:0 normalized to Gemini 4 Carbon, got %+v", got["rem:0"])
	}
	if got["rem:1"].ModelBase != "gemini-4-neon" || got["rem:1"].ModelBaseDisplay != "Gemini 4 Neon" {
		t.Fatalf("expected rem:1 normalized to Gemini 4 Neon, got %+v", got["rem:1"])
	}
}
