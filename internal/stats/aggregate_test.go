package stats

import (
	"bytes"
	"math"
	"strings"
	"testing"
	"time"

	"agy-stats/internal/model"
)

func TestComputeAggregateWeightedAndArithmetic(t *testing.T) {
	now := time.Date(2026, 11, 19, 14, 0, 0, 0, time.Local)
	recs := []model.RequestRecord{
		{
			ID:               "c1:0",
			ConversationID:   "c1",
			Timestamp:        now.Add(-10 * time.Minute),
			ModelBase:        "gemini-4-carbon",
			ModelBaseDisplay: "Gemini 4 Carbon",
			InputUncached:    1000,
			CacheRead:        9000,
			OutputTokens:     200,
			TTFT:             2 * time.Second,
			StreamDur:        2 * time.Second, // TPS = 100, EffTPS = 50
			Status:           model.StatusOK,
		},
		{
			ID:               "c1:1",
			ConversationID:   "c1",
			Timestamp:        now.Add(-5 * time.Minute),
			ModelBase:        "gemini-4-carbon",
			ModelBaseDisplay: "Gemini 4 Carbon",
			InputUncached:    2000,
			CacheRead:        8000,
			OutputTokens:     600,
			TTFT:             4 * time.Second,
			StreamDur:        3 * time.Second, // TPS = 200, EffTPS = 600/7 ≈ 85.714
			Status:           model.StatusOK,
		},
		{
			ID:               "c1:2",
			ConversationID:   "c1",
			Timestamp:        now.Add(-2 * time.Minute),
			ModelBase:        "gemini-4-carbon",
			ModelBaseDisplay: "Gemini 4 Carbon",
			ErrorMsg:         "request failed",
			Status:           model.StatusFailed,
		},
	}

	// Token-weighted mode:
	// sum(output) = 800, sum(stream) = 5s => AvgTPS = 160
	// sum(full) = 11s => AvgEffectiveTPS = 800/11 ≈ 72.727
	// cache rate = 17000 / 20000 = 0.85
	// avg TTFT = (2 + 4) / 2 = 3s
	w := ComputeAggregate(recs, model.TPSWeighted, false)
	if w.TotalCount != 3 || w.OKCount != 2 || w.FailedCount != 1 {
		t.Fatalf("unexpected counts: %+v", w)
	}
	if w.TotalInput != 20000 || w.CacheRead != 17000 || w.OutputTokens != 800 {
		t.Fatalf("unexpected tokens: %+v", w)
	}
	if math.Abs(w.CacheRate-0.85) > 1e-6 {
		t.Fatalf("unexpected cache rate: %v", w.CacheRate)
	}
	if w.AvgTTFT != 3*time.Second {
		t.Fatalf("unexpected avg TTFT: %v", w.AvgTTFT)
	}
	if !w.HasTotalDur || w.AvgTotalDur != 5500*time.Millisecond {
		t.Fatalf("unexpected avg total dur: %v (has=%v)", w.AvgTotalDur, w.HasTotalDur)
	}
	if math.Abs(w.AvgTPS-160.0) > 1e-6 {
		t.Fatalf("unexpected weighted AvgTPS: %v", w.AvgTPS)
	}
	if math.Abs(w.AvgEffectiveTPS-(800.0/11.0)) > 1e-6 {
		t.Fatalf("unexpected weighted AvgEffectiveTPS: %v", w.AvgEffectiveTPS)
	}

	// Arithmetic mode: AvgTPS = (100 + 200) / 2 = 150
	a := ComputeAggregate(recs, model.TPSArithmetic, false)
	if math.Abs(a.AvgTPS-150.0) > 1e-6 {
		t.Fatalf("unexpected arithmetic AvgTPS: %v", a.AvgTPS)
	}

	// Always merges by base model.
	byBase := GroupByModel(recs, model.TPSWeighted, false)
	if len(byBase) != 1 || byBase[0].DisplayName != "Gemini 4 Carbon" || byBase[0].Key != "gemini-4-carbon" {
		t.Fatalf("unexpected base grouping: %+v", byBase)
	}
}

func TestWindowFilterCustomAndCSVExport(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 11, 19, 14, 0, 0, 0, loc)
	recs := []model.RequestRecord{
		{ID: "today", Timestamp: time.Date(2026, 11, 19, 9, 30, 45, 0, loc), ModelBase: "m1", ModelBaseDisplay: "M1", InputUncached: 100, CacheRead: 300, OutputTokens: 50, TTFT: time.Second, StreamDur: time.Second},
		{ID: "yday-late", Timestamp: time.Date(2026, 11, 18, 22, 0, 0, 0, loc), ModelBase: "m1", ModelBaseDisplay: "M1", InputUncached: 100, CacheRead: 100, OutputTokens: 40, TTFT: time.Second, StreamDur: time.Second},
		{ID: "yday-early", Timestamp: time.Date(2026, 11, 18, 8, 0, 0, 0, loc), ModelBase: "m2", ModelBaseDisplay: "M2", InputUncached: 100, CacheRead: 0, OutputTokens: 30, TTFT: time.Second, StreamDur: time.Second},
	}

	today := FilterRecords(recs, FilterOptions{UseWindow: true, Window: model.WindowToday, Now: now, IncludeSubagent: true})
	if len(today) != 1 || today[0].ID != "today" {
		t.Fatalf("today filter got %+v", today)
	}

	yday := FilterRecords(recs, FilterOptions{UseWindow: true, Window: model.WindowYesterday, Now: now, IncludeSubagent: true})
	if len(yday) != 2 {
		t.Fatalf("yesterday filter got %d records, want 2", len(yday))
	}

	h24 := FilterRecords(recs, FilterOptions{UseWindow: true, Window: model.Window24h, Now: now, IncludeSubagent: true})
	if len(h24) != 2 {
		t.Fatalf("24h filter got %d records, want 2 (today + yday-late)", len(h24))
	}

	// Custom window [2026-11-18 21:00, 2026-11-19 09:30] should include yday-late and today (09:30:45 falls in 09:30 minute).
	cStart := time.Date(2026, 11, 18, 21, 0, 0, 0, loc)
	cEnd := time.Date(2026, 11, 19, 9, 30, 0, 0, loc)
	custom := FilterRecords(recs, FilterOptions{
		UseWindow:       true,
		Window:          model.WindowCustom,
		Now:             now,
		CustomStart:     cStart,
		CustomEnd:       cEnd,
		IncludeSubagent: true,
	})
	if len(custom) != 2 {
		t.Fatalf("custom window filter got %d records, want 2", len(custom))
	}

	buckets := BuildTimeBuckets(custom, model.WindowCustom, now, cStart, cEnd)
	if len(buckets) == 0 {
		t.Fatalf("expected non-empty custom time buckets")
	}

	// Inverted custom window returns zero records.
	inverted := FilterRecords(recs, FilterOptions{
		UseWindow:       true,
		Window:          model.WindowCustom,
		Now:             now,
		CustomStart:     cEnd,
		CustomEnd:       cStart,
		IncludeSubagent: true,
	})
	if len(inverted) != 0 {
		t.Fatalf("inverted custom window got %d records, want 0", len(inverted))
	}

	var buf bytes.Buffer
	if err := ExportCSV(&buf, recs); err != nil {
		t.Fatalf("ExportCSV failed: %v", err)
	}
	text := buf.String()
	if !strings.HasPrefix(text, "\xef\xbb\xbf时间,模型,输入,输出,缓存输入,缓存率(%),TTFT(s),耗时(s),流式TPS(tok/s),TPS(tok/s),金额(USD),状态,") {
		t.Fatalf("CSV missing expected header: %q", text[:min(140, len(text))])
	}
	if strings.Contains(text, "思考") {
		t.Fatalf("CSV should not include thinking token columns")
	}
	if strings.Count(text, "\n") != 4 {
		t.Fatalf("expected 4 CSV lines (header + 3 rows), got %d", strings.Count(text, "\n"))
	}
}

func TestSlicePage(t *testing.T) {
	items := make([]int, 125)
	for i := range items {
		items[i] = i
	}

	p1, page, total := SlicePage(items, 1, 50)
	if len(p1) != 50 || page != 1 || total != 3 || p1[0] != 0 || p1[49] != 49 {
		t.Fatalf("page 1 mismatch: len=%d page=%d total=%d", len(p1), page, total)
	}

	p3, page, total := SlicePage(items, 3, 50)
	if len(p3) != 25 || page != 3 || total != 3 || p3[0] != 100 || p3[24] != 124 {
		t.Fatalf("page 3 mismatch: len=%d page=%d total=%d", len(p3), page, total)
	}

	// Out-of-range page clamps to last page.
	clamped, page, total := SlicePage(items, 99, 50)
	if len(clamped) != 25 || page != 3 || total != 3 {
		t.Fatalf("clamped page mismatch: len=%d page=%d total=%d", len(clamped), page, total)
	}

	// Empty input yields 1 total page and nil slice.
	empty, page, total := SlicePage([]int(nil), 1, 50)
	if len(empty) != 0 || page != 1 || total != 1 {
		t.Fatalf("empty slice mismatch: len=%d page=%d total=%d", len(empty), page, total)
	}
}

func TestPricingAndAggregateCost(t *testing.T) {
	nov := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)

	rHydro := model.RequestRecord{
		ModelBase:     "gemini-4-hydrogen",
		Timestamp:     nov,
		InputUncached: 1_000_000, // $1.50
		CacheRead:     1_000_000, // $0.075
		OutputTokens:  1_000_000, // $7.50
	}
	cHydro, ok := ComputeRecordCost(rHydro)
	if !ok || math.Abs(cHydro.TotalUSD-9.075) > 1e-6 {
		t.Fatalf("unexpected hydrogen cost: %+v ok=%v", cHydro, ok)
	}

	// Carbon always uses standard list price ($4.00 / $0.20 / $20.00), without promotional discounts.
	rCarbon := model.RequestRecord{
		ModelBase:     "gemini-4-carbon",
		Timestamp:     nov,
		InputUncached: 1_000_000, // $4.00
		CacheRead:     1_000_000, // $0.20
		OutputTokens:  1_000_000, // $20.00
	}
	cCarbon, ok := ComputeRecordCost(rCarbon)
	if !ok || math.Abs(cCarbon.TotalUSD-24.20) > 1e-6 {
		t.Fatalf("unexpected carbon standard cost: %+v ok=%v", cCarbon, ok)
	}

	// Gemini 3.8 Flash also uses standard list price ($1.50 / $0.15 / $7.50), without promotional discounts.
	rFlash38 := model.RequestRecord{
		ModelBase:     "gemini-3.8-flash",
		Timestamp:     nov,
		InputUncached: 1_000_000, // $1.50
		CacheRead:     1_000_000, // $0.15
		OutputTokens:  1_000_000, // $7.50
	}
	cFlash38, ok := ComputeRecordCost(rFlash38)
	if !ok || math.Abs(cFlash38.TotalUSD-9.15) > 1e-6 {
		t.Fatalf("unexpected 3.8 flash standard cost: %+v ok=%v", cFlash38, ok)
	}

	rUnknown := model.RequestRecord{
		ModelBase:     "custom-unpriced-model",
		Timestamp:     nov,
		InputUncached: 1000,
	}
	agg := ComputeAggregate([]model.RequestRecord{rHydro, rUnknown}, model.TPSWeighted, false)
	if agg.PricedCount != 1 || agg.UnpricedCount != 1 {
		t.Fatalf("unexpected priced counts: priced=%d unpriced=%d", agg.PricedCount, agg.UnpricedCount)
	}
	if math.Abs(agg.TotalCostUSD-9.075) > 1e-6 {
		t.Fatalf("unexpected aggregate cost: %v", agg.TotalCostUSD)
	}
}
