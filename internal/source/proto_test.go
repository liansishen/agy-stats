package source

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protowire"
)

func TestNormalizeBaseModel(t *testing.T) {
	cases := []struct {
		rawBase  string
		full     string
		wantKey  string
		wantDisp string
	}{
		{"gemini-4-hydrogen", "Gemini 4 Hydrogen (XHigh)", "gemini-4-hydrogen", "Gemini 4 Hydrogen"},
		{"gemini-4-hydrogen-tiered-high", "Gemini 4 Hydrogen (High)", "gemini-4-hydrogen", "Gemini 4 Hydrogen"},
		{"gemini-4-hydrogen-tiered-high", "", "gemini-4-hydrogen", "Gemini 4 Hydrogen"},
		{"gemini-flash-worker-agy", "Gemini 4 Hydrogen (Orchestrator)", "gemini-4-hydrogen", "Gemini 4 Hydrogen"},
		{"gemini-flash-worker-agy", "", "gemini-4-hydrogen", "Gemini 4 Hydrogen"},
		{"", "Gemini 4 Hydrogen (High)", "gemini-4-hydrogen", "Gemini 4 Hydrogen"},
		{"gemini-4-hydrogen-preview", "Gemini 4 Hydrogen Preview (High)", "gemini-4-hydrogen", "Gemini 4 Hydrogen"},
		{"gemini-4-carbon-tiered-high", "Gemini 4 Carbon (High)", "gemini-4-carbon", "Gemini 4 Carbon"},
		{"", "Gemini 4 Carbon (High)", "gemini-4-carbon", "Gemini 4 Carbon"},
		{"gemini-4-neon", "", "gemini-4-neon", "gemini-4-neon"},
		{"gemini-pro-orchestrator", "Orchestrator (Carbon)", "gemini-4-carbon", "Gemini 4 Carbon"},
		{"gemini-pro-orchestrator", "Orchestrator", "gemini-4-carbon", "Gemini 4 Carbon"},
		{"gemini-pro-orchestrator", "", "gemini-4-carbon", "Gemini 4 Carbon"},
		{"gemini-pro-orchestrator-carbon", "Orchestrator (Carbon)", "gemini-4-carbon", "Gemini 4 Carbon"},
		{"gemini-pro-orchestrator-neon", "Orchestrator (Neon)", "gemini-4-neon", "Gemini 4 Neon"},
		{"gemini-pro-orchestrator-neon", "Orchestrator", "gemini-4-neon", "Gemini 4 Neon"},
		{"gemini-pro-orchestrator-neon", "", "gemini-4-neon", "Gemini 4 Neon"},
		{"gemini-pro-orchestrator-argon", "Orchestrator (Argon)", "gemini-4-argon", "Gemini 4 Argon"},
		{"gemini-pro-orchestrator-argon", "Orchestrator", "gemini-4-argon", "Gemini 4 Argon"},
		{"", "Orchestrator (Carbon)", "gemini-4-carbon", "Gemini 4 Carbon"},
		{"", "Orchestrator (Neon)", "gemini-4-neon", "Gemini 4 Neon"},
		{"", "Orchestrator (Argon)", "gemini-4-argon", "Gemini 4 Argon"},
		{"", "", "unknown", "Unknown"},
	}
	for _, tc := range cases {
		gotKey, gotDisp := NormalizeBaseModel(tc.rawBase, tc.full)
		if gotKey != tc.wantKey || gotDisp != tc.wantDisp {
			t.Errorf("NormalizeBaseModel(%q, %q) = (%q, %q), want (%q, %q)",
				tc.rawBase, tc.full, gotKey, gotDisp, tc.wantKey, tc.wantDisp)
		}
	}
}

func TestDecodeGenMetadataAndStepTimestamps(t *testing.T) {
	// Build a synthetic gen_metadata protobuf message matching the real wire layout.
	var usage []byte
	usage = protowire.AppendTag(usage, 2, protowire.VarintType)
	usage = protowire.AppendVarint(usage, 3868)
	usage = protowire.AppendTag(usage, 3, protowire.VarintType)
	usage = protowire.AppendVarint(usage, 335)
	usage = protowire.AppendTag(usage, 5, protowire.VarintType)
	usage = protowire.AppendVarint(usage, 10692)
	usage = protowire.AppendTag(usage, 9, protowire.VarintType)
	usage = protowire.AppendVarint(usage, 240)
	usage = protowire.AppendTag(usage, 10, protowire.VarintType)
	usage = protowire.AppendVarint(usage, 95)
	usage = protowire.AppendTag(usage, 11, protowire.BytesType)
	usage = protowire.AppendString(usage, "resp-abc")

	var ttft []byte
	ttft = protowire.AppendTag(ttft, 1, protowire.VarintType)
	ttft = protowire.AppendVarint(ttft, 2)
	ttft = protowire.AppendTag(ttft, 2, protowire.VarintType)
	ttft = protowire.AppendVarint(ttft, 500_000_000)

	var stream []byte
	stream = protowire.AppendTag(stream, 1, protowire.VarintType)
	stream = protowire.AppendVarint(stream, 1)
	stream = protowire.AppendTag(stream, 2, protowire.VarintType)
	stream = protowire.AppendVarint(stream, 250_000_000)

	var inner []byte
	inner = protowire.AppendTag(inner, 4, protowire.BytesType)
	inner = protowire.AppendBytes(inner, usage)
	inner = protowire.AppendTag(inner, 11, protowire.BytesType)
	inner = protowire.AppendBytes(inner, ttft)
	inner = protowire.AppendTag(inner, 12, protowire.BytesType)
	inner = protowire.AppendBytes(inner, stream)
	inner = protowire.AppendTag(inner, 19, protowire.BytesType)
	inner = protowire.AppendString(inner, "gemini-4-hydrogen")
	inner = protowire.AppendTag(inner, 21, protowire.BytesType)
	inner = protowire.AppendString(inner, "Gemini 4 Hydrogen (XHigh)")

	var packedSteps []byte
	packedSteps = protowire.AppendVarint(packedSteps, 3)
	packedSteps = protowire.AppendVarint(packedSteps, 4)

	var top []byte
	top = protowire.AppendTag(top, 1, protowire.BytesType)
	top = protowire.AppendBytes(top, inner)
	top = protowire.AppendTag(top, 2, protowire.BytesType)
	top = protowire.AppendBytes(top, packedSteps)

	got, err := DecodeGenMetadata(top)
	if err != nil {
		t.Fatalf("DecodeGenMetadata failed: %v", err)
	}
	if got.InputUncached != 3868 || got.CacheRead != 10692 || got.OutputTokens != 335 {
		t.Fatalf("unexpected tokens: %+v", got)
	}
	if got.ThinkingTokens != 240 || got.ContentTokens != 95 {
		t.Fatalf("unexpected thinking split: %+v", got)
	}
	if got.TTFT != 2500*time.Millisecond || got.StreamDur != 1250*time.Millisecond {
		t.Fatalf("unexpected durations: ttft=%v stream=%v", got.TTFT, got.StreamDur)
	}
	if got.ModelBase != "gemini-4-hydrogen" || got.ModelBaseDisplay != "Gemini 4 Hydrogen" || got.ModelFull != "Gemini 4 Hydrogen (XHigh)" {
		t.Fatalf("unexpected model names: %+v", got)
	}
	if len(got.StepIdxs) != 2 || got.StepIdxs[0] != 3 || got.StepIdxs[1] != 4 {
		t.Fatalf("unexpected step idxs: %v", got.StepIdxs)
	}
	if got.ResponseID != "resp-abc" {
		t.Fatalf("unexpected response id: %q", got.ResponseID)
	}
}

func TestStoreSyncRealLocalDirIfPresent(t *testing.T) {
	dir := DefaultDataDir()
	if _, err := os.Stat(filepath.Join(dir, "conversations")); err != nil {
		t.Skip("local antigravity-cli conversations dir not present")
	}
	store := NewStore(dir)
	cacheFile := filepath.Join(t.TempDir(), "cache-v1.gob")
	store.SetCachePath(cacheFile)
	snap, err := store.Sync()
	if err != nil {
		t.Fatalf("Sync failed: %v", err)
	}
	if len(snap.Records) == 0 {
		t.Fatalf("expected non-empty records from %s", dir)
	}
	// Verify all Hydrogen variants merge into a single canonical base model key and display name.
	hydrogenKeys := make(map[string]string)
	for _, r := range snap.Records {
		if strings.Contains(strings.ToLower(r.ModelBase), "hydrogen") ||
			strings.Contains(strings.ToLower(r.ModelBaseDisplay), "hydrogen") ||
			strings.Contains(strings.ToLower(r.ModelBase), "flash-worker") {
			hydrogenKeys[r.ModelBase] = r.ModelBaseDisplay
		}
		if strings.Contains(strings.ToLower(r.ModelBase), "orchestrator") ||
			strings.EqualFold(strings.TrimSpace(r.ModelBaseDisplay), "orchestrator") {
			t.Fatalf("expected orchestrator record to normalize to underlying base model, got key=%q disp=%q", r.ModelBase, r.ModelBaseDisplay)
		}
	}
	if len(hydrogenKeys) > 1 {
		t.Fatalf("expected all Hydrogen variants to merge into 1 model, got %v", hydrogenKeys)
	}
	for k, d := range hydrogenKeys {
		if k != "gemini-4-hydrogen" || d != "Gemini 4 Hydrogen" {
			t.Fatalf("unexpected merged Hydrogen entry: key=%q disp=%q", k, d)
		}
	}
	// Verify descending timestamp order and incremental second sync consistency.
	for i := 1; i < len(snap.Records); i++ {
		if snap.Records[i].Timestamp.After(snap.Records[i-1].Timestamp) {
			t.Fatalf("records not sorted descending at %d: %v > %v", i, snap.Records[i].Timestamp, snap.Records[i-1].Timestamp)
		}
	}
	snap2, err := store.Sync()
	if err != nil {
		t.Fatalf("second Sync failed: %v", err)
	}
	if len(snap2.Records) < len(snap.Records) {
		t.Fatalf("second sync shrunk records: %d < %d", len(snap2.Records), len(snap.Records))
	}

	// Verify disk cache persistence & instant cold-start restore.
	store2 := NewStore(dir)
	store2.SetCachePath(cacheFile)
	cached := store2.LoadDiskCache()
	if cached == nil || !cached.FromCache || len(cached.Records) != len(snap2.Records) {
		t.Fatalf("disk cache restore mismatch: cached=%v", cached != nil)
	}
	snap3, err := store2.Sync()
	if err != nil {
		t.Fatalf("incremental sync after cache load failed: %v", err)
	}
	if len(snap3.Records) < len(cached.Records) {
		t.Fatalf("sync after cache shrunk records: %d < %d", len(snap3.Records), len(cached.Records))
	}

	// Verify lazy page detail hydration works against real SQLite files.
	sampleN := min(5, len(snap2.Records))
	sample := snap2.Records[:sampleN]
	if sample[0].DetailLoaded {
		t.Fatalf("expected index record to start with DetailLoaded=false")
	}
	hydrated := store.HydratePageDetails(sample)
	if len(hydrated) != sampleN || !hydrated[0].DetailLoaded {
		t.Fatalf("expected HydratePageDetails to load %d rows with DetailLoaded=true", sampleN)
	}
}
