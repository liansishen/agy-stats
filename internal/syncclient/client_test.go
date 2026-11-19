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
