package stats

import (
	"cmp"
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"agy-stats/internal/model"
)

type FilterOptions struct {
	UseWindow       bool
	Window          model.WindowKind
	Now             time.Time
	CustomStart     time.Time
	CustomEnd       time.Time
	DeviceID        string // device filter; empty means all devices
	ModelKey        string // normalized base model key; empty means all models
	StatusFilter    int    // 0: all, 1: ok only, 2: abnormal only
	IncludeSubagent bool
	SearchQuery     string
}

// WindowRange computes [start, end) bounds in local timezone for the given window kind.
func WindowRange(kind model.WindowKind, now, customStart, customEnd time.Time) (time.Time, time.Time) {
	loc := now.Location()
	startOfToday := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	switch kind {
	case model.WindowToday:
		return startOfToday, now.Add(time.Second)
	case model.WindowYesterday:
		return startOfToday.AddDate(0, 0, -1), startOfToday
	case model.Window24h:
		return now.Add(-24 * time.Hour), now.Add(time.Second)
	case model.Window7d:
		return startOfToday.AddDate(0, 0, -6), now.Add(time.Second)
	case model.Window30d:
		return startOfToday.AddDate(0, 0, -29), now.Add(time.Second)
	case model.WindowCustom:
		if customStart.IsZero() || customEnd.IsZero() {
			return time.Time{}, time.Time{}
		}
		st := customStart.In(loc).Truncate(time.Minute)
		en := customEnd.In(loc).Truncate(time.Minute).Add(time.Minute)
		return st, en
	default:
		return time.Time{}, time.Time{}
	}
}

func FilterRecords(records []model.RequestRecord, opts FilterOptions) []model.RequestRecord {
	var start, end time.Time
	if opts.UseWindow && opts.Window != model.WindowAll {
		start, end = WindowRange(opts.Window, opts.Now, opts.CustomStart, opts.CustomEnd)
		if !start.IsZero() && !end.IsZero() && !start.Before(end) {
			return nil
		}
	}
	q := strings.ToLower(strings.TrimSpace(opts.SearchQuery))

	out := make([]model.RequestRecord, 0, len(records))
	for _, r := range records {
		if !opts.IncludeSubagent && r.IsSubagent {
			continue
		}
		if !start.IsZero() && (r.Timestamp.Before(start) || !r.Timestamp.Before(end)) {
			continue
		}
		if opts.DeviceID != "" && r.DeviceID != opts.DeviceID {
			continue
		}
		if opts.ModelKey != "" && r.ModelBase != opts.ModelKey {
			continue
		}
		switch opts.StatusFilter {
		case 1:
			if r.Status != model.StatusOK {
				continue
			}
		case 2:
			if r.Status == model.StatusOK {
				continue
			}
		}
		if q != "" {
			if !strings.Contains(strings.ToLower(r.ConversationTitle), q) &&
				!strings.Contains(strings.ToLower(r.Workspace), q) &&
				!strings.Contains(strings.ToLower(r.ResponseID), q) &&
				!strings.Contains(strings.ToLower(r.ModelDisplay()), q) &&
				!strings.Contains(strings.ToLower(r.ModelBase), q) &&
				!strings.Contains(strings.ToLower(r.DeviceDisplay()), q) &&
				!strings.Contains(strings.ToLower(r.DeviceID), q) {
				continue
			}
		}
		out = append(out, r)
	}
	return out
}

func ComputeAggregate(records []model.RequestRecord, tpsMode model.TPSMode, includeInterruptedSpeed bool) model.Aggregate {
	var agg model.Aggregate
	sessions := make(map[string]struct{})
	ttfts := make([]time.Duration, 0, len(records))

	var (
		sumTTFT        time.Duration
		sumAllTotalDur time.Duration
		totalDurCount  int
		speedOutTokens int64
		sumStreamDur   time.Duration
		sumFullDur     time.Duration
		sumTPS         float64
		tpsCount       int
		sumEffTPS      float64
		effTPSCount    int
	)

	for _, r := range records {
		agg.TotalCount++
		sessions[r.ConversationID] = struct{}{}
		switch r.Status {
		case model.StatusOK:
			agg.OKCount++
		case model.StatusInterrupted:
			agg.InterruptedCount++
		case model.StatusFailed:
			agg.FailedCount++
		}

		agg.InputUncached += r.InputUncached
		agg.CacheRead += r.CacheRead
		agg.CacheCreation += r.CacheCreation
		agg.TotalInput += r.TotalInput()
		agg.OutputTokens += r.OutputTokens

		if cost, ok := ComputeRecordCost(r); ok {
			agg.InputCostUSD += cost.InputUSD
			agg.CacheInputCostUSD += cost.CacheInputUSD
			agg.OutputCostUSD += cost.OutputUSD
			agg.TotalCostUSD += cost.TotalUSD
			agg.PricedCount++
		} else {
			agg.UnpricedCount++
		}

		if r.Status == model.StatusFailed {
			continue
		}
		if r.Status == model.StatusInterrupted && !includeInterruptedSpeed {
			continue
		}

		if r.TTFT > 0 {
			ttfts = append(ttfts, r.TTFT)
			sumTTFT += r.TTFT
		}
		if total := r.TotalDur(); total > 0 {
			sumAllTotalDur += total
			totalDurCount++
		}
		if r.OutputTokens > 0 && r.StreamDur > 0 {
			speedOutTokens += r.OutputTokens
			sumStreamDur += r.StreamDur
			if tps, ok := r.TPS(); ok {
				sumTPS += tps
				tpsCount++
			}
			total := r.TotalDur()
			if total > 0 {
				sumFullDur += total
				if etps, ok := r.EffectiveTPS(); ok {
					sumEffTPS += etps
					effTPSCount++
				}
			}
		}
	}

	agg.SessionCount = len(sessions)
	agg.TotalStreamDur = sumStreamDur
	agg.TotalFullDur = sumFullDur

	if agg.TotalInput > 0 {
		agg.CacheRate = float64(agg.CacheRead) / float64(agg.TotalInput)
		agg.HasCacheRate = true
	}

	if len(ttfts) > 0 {
		slices.Sort(ttfts)
		agg.AvgTTFT = sumTTFT / time.Duration(len(ttfts))
		agg.P50TTFT = percentileDuration(ttfts, 0.50)
		agg.P95TTFT = percentileDuration(ttfts, 0.95)
		agg.HasTTFT = true
	}
	if totalDurCount > 0 {
		agg.AvgTotalDur = sumAllTotalDur / time.Duration(totalDurCount)
		agg.HasTotalDur = true
	}

	if tpsMode == model.TPSArithmetic {
		if tpsCount > 0 {
			agg.AvgTPS = sumTPS / float64(tpsCount)
			agg.HasTPS = true
		}
		if effTPSCount > 0 {
			agg.AvgEffectiveTPS = sumEffTPS / float64(effTPSCount)
			agg.HasEffectiveTPS = true
		}
	} else {
		if speedOutTokens > 0 && sumStreamDur > 0 {
			agg.AvgTPS = float64(speedOutTokens) / sumStreamDur.Seconds()
			agg.HasTPS = true
		}
		if speedOutTokens > 0 && sumFullDur > 0 {
			agg.AvgEffectiveTPS = float64(speedOutTokens) / sumFullDur.Seconds()
			agg.HasEffectiveTPS = true
		}
	}

	return agg
}

func percentileDuration(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(math.Ceil(p*float64(len(sorted)))) - 1
	idx = max(0, min(len(sorted)-1, idx))
	return sorted[idx]
}

// GroupByModel always merges requests by normalized base model.
func GroupByModel(records []model.RequestRecord, tpsMode model.TPSMode, includeInterruptedSpeed bool) []model.ModelSummary {
	type bucket struct {
		display string
		recs    []model.RequestRecord
	}
	groups := make(map[string]*bucket)
	for _, r := range records {
		key := r.ModelBase
		g, ok := groups[key]
		if !ok {
			g = &bucket{display: r.ModelDisplay()}
			groups[key] = g
		}
		if g.display == "" || g.display == key {
			if d := r.ModelDisplay(); d != "" {
				g.display = d
			}
		}
		g.recs = append(g.recs, r)
	}

	out := make([]model.ModelSummary, 0, len(groups))
	for key, g := range groups {
		out = append(out, model.ModelSummary{
			Key:         key,
			DisplayName: g.display,
			Agg:         ComputeAggregate(g.recs, tpsMode, includeInterruptedSpeed),
		})
	}

	slices.SortFunc(out, func(a, b model.ModelSummary) int {
		if c := cmp.Compare(b.Agg.TotalInput+b.Agg.OutputTokens, a.Agg.TotalInput+a.Agg.OutputTokens); c != 0 {
			return c
		}
		return cmp.Compare(a.DisplayName, b.DisplayName)
	})
	return out
}

// GroupByDevice groups requests by DeviceID and computes aggregate stats per device.
func GroupByDevice(records []model.RequestRecord, tpsMode model.TPSMode, includeInterruptedSpeed bool) []model.DeviceSummary {
	type bucket struct {
		display string
		recs    []model.RequestRecord
	}
	groups := make(map[string]*bucket)
	for _, r := range records {
		key := r.DeviceID
		if key == "" {
			key = "local"
		}
		g, ok := groups[key]
		if !ok {
			g = &bucket{display: r.DeviceDisplay()}
			groups[key] = g
		}
		if g.display == "" || g.display == key || g.display == "本机" {
			if d := r.DeviceDisplay(); d != "" {
				g.display = d
			}
		}
		g.recs = append(g.recs, r)
	}

	out := make([]model.DeviceSummary, 0, len(groups))
	for key, g := range groups {
		out = append(out, model.DeviceSummary{
			DeviceID:    key,
			DisplayName: g.display,
			Agg:         ComputeAggregate(g.recs, tpsMode, includeInterruptedSpeed),
		})
	}

	slices.SortFunc(out, func(a, b model.DeviceSummary) int {
		if c := cmp.Compare(b.Agg.TotalInput+b.Agg.OutputTokens, a.Agg.TotalInput+a.Agg.OutputTokens); c != 0 {
			return c
		}
		return cmp.Compare(a.DisplayName, b.DisplayName)
	})
	return out
}

// SlicePage returns the 1-based page slice, clamped page number, and total pages.
func SlicePage[T any](items []T, page, pageSize int) ([]T, int, int) {
	if pageSize <= 0 {
		pageSize = 50
	}
	total := len(items)
	if total == 0 {
		return nil, 1, 1
	}
	totalPages := (total + pageSize - 1) / pageSize
	if page < 1 {
		page = 1
	}
	if page > totalPages {
		page = totalPages
	}
	start := (page - 1) * pageSize
	end := min(total, start+pageSize)
	return items[start:end], page, totalPages
}

// BuildTimeBuckets builds evenly spaced buckets for the token trend stacked bar chart.
func BuildTimeBuckets(records []model.RequestRecord, kind model.WindowKind, now, customStart, customEnd time.Time) []model.TimeBucket {
	loc := now.Location()
	startOfToday := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)

	var buckets []model.TimeBucket
	switch kind {
	case model.WindowToday:
		for h := range 24 {
			st := startOfToday.Add(time.Duration(h) * time.Hour)
			buckets = append(buckets, model.TimeBucket{
				Label: fmt.Sprintf("%02d", h),
				Start: st,
				End:   st.Add(time.Hour),
			})
		}
	case model.WindowYesterday:
		yday := startOfToday.AddDate(0, 0, -1)
		for h := range 24 {
			st := yday.Add(time.Duration(h) * time.Hour)
			buckets = append(buckets, model.TimeBucket{
				Label: fmt.Sprintf("%02d", h),
				Start: st,
				End:   st.Add(time.Hour),
			})
		}
	case model.Window24h:
		base := now.Truncate(time.Hour).Add(-23 * time.Hour)
		for h := range 24 {
			st := base.Add(time.Duration(h) * time.Hour)
			buckets = append(buckets, model.TimeBucket{
				Label: st.Format("15"),
				Start: st,
				End:   st.Add(time.Hour),
			})
		}
	case model.Window7d:
		for d := -6; d <= 0; d++ {
			st := startOfToday.AddDate(0, 0, d)
			buckets = append(buckets, model.TimeBucket{
				Label: st.Format("01-02"),
				Start: st,
				End:   st.AddDate(0, 0, 1),
			})
		}
	case model.Window30d:
		for d := -29; d <= 0; d++ {
			st := startOfToday.AddDate(0, 0, d)
			buckets = append(buckets, model.TimeBucket{
				Label: st.Format("01-02"),
				Start: st,
				End:   st.AddDate(0, 0, 1),
			})
		}
	case model.WindowCustom:
		st, en := WindowRange(model.WindowCustom, now, customStart, customEnd)
		if st.IsZero() || !st.Before(en) {
			return nil
		}
		span := en.Sub(st)
		if span <= 48*time.Hour {
			hourStart := st.Truncate(time.Hour)
			crossDay := st.YearDay() != en.Add(-time.Nanosecond).YearDay() || st.Year() != en.Add(-time.Nanosecond).Year()
			for cur := hourStart; cur.Before(en); cur = cur.Add(time.Hour) {
				lbl := cur.Format("15")
				if crossDay {
					lbl = cur.Format("01-02 15")
				}
				buckets = append(buckets, model.TimeBucket{
					Label: lbl,
					Start: cur,
					End:   cur.Add(time.Hour),
				})
			}
		} else {
			startDay := time.Date(st.Year(), st.Month(), st.Day(), 0, 0, 0, 0, loc)
			endDay := time.Date(en.Year(), en.Month(), en.Day(), 0, 0, 0, 0, loc)
			days := int(endDay.Sub(startDay)/(24*time.Hour)) + 1
			if days > 60 {
				startDay = endDay.AddDate(0, 0, -59)
				days = 60
			}
			for i := range days {
				cur := startDay.AddDate(0, 0, i)
				buckets = append(buckets, model.TimeBucket{
					Label: cur.Format("01-02"),
					Start: cur,
					End:   cur.AddDate(0, 0, 1),
				})
			}
		}
	case model.WindowAll:
		if len(records) == 0 {
			return nil
		}
		minT, maxT := records[0].Timestamp, records[0].Timestamp
		for _, r := range records[1:] {
			if r.Timestamp.Before(minT) {
				minT = r.Timestamp
			}
			if r.Timestamp.After(maxT) {
				maxT = r.Timestamp
			}
		}
		startDay := time.Date(minT.Year(), minT.Month(), minT.Day(), 0, 0, 0, 0, loc)
		endDay := time.Date(maxT.Year(), maxT.Month(), maxT.Day(), 0, 0, 0, 0, loc)
		days := int(endDay.Sub(startDay)/(24*time.Hour)) + 1
		if days <= 1 {
			for h := range 24 {
				st := startDay.Add(time.Duration(h) * time.Hour)
				buckets = append(buckets, model.TimeBucket{
					Label: fmt.Sprintf("%02d", h),
					Start: st,
					End:   st.Add(time.Hour),
				})
			}
		} else {
			if days > 60 {
				startDay = endDay.AddDate(0, 0, -59)
				days = 60
			}
			for i := range days {
				st := startDay.AddDate(0, 0, i)
				buckets = append(buckets, model.TimeBucket{
					Label: st.Format("01-02"),
					Start: st,
					End:   st.AddDate(0, 0, 1),
				})
			}
		}
	}

	if len(buckets) == 0 {
		return nil
	}

	for _, r := range records {
		for i := range buckets {
			if !r.Timestamp.Before(buckets[i].Start) && r.Timestamp.Before(buckets[i].End) {
				buckets[i].InputUncached += r.InputUncached
				buckets[i].CacheRead += r.CacheRead
				buckets[i].OutputTokens += r.OutputTokens
				buckets[i].Requests++
				break
			}
		}
	}
	return buckets
}

func ExportCSV(w io.Writer, records []model.RequestRecord) error {
	if _, err := w.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
		return err
	}
	cw := csv.NewWriter(w)
	header := []string{
		"时间", "模型",
		"输入", "输出", "缓存输入", "缓存率(%)",
		"TTFT(s)", "耗时(s)", "流式TPS(tok/s)", "TPS(tok/s)",
		"金额(USD)", "状态", "会话标题", "工作区", "子代理", "ResponseID", "错误信息", "设备",
	}
	if err := cw.Write(header); err != nil {
		return err
	}
	for _, r := range records {
		cacheRateStr := ""
		if cr, ok := r.CacheRate(); ok {
			cacheRateStr = fmt.Sprintf("%.2f", cr*100)
		}
		tpsStr := ""
		if tps, ok := r.TPS(); ok {
			tpsStr = fmt.Sprintf("%.2f", tps)
		}
		effTPSStr := ""
		if etps, ok := r.EffectiveTPS(); ok {
			effTPSStr = fmt.Sprintf("%.2f", etps)
		}
		costStr := ""
		if cost, ok := ComputeRecordCost(r); ok {
			costStr = fmt.Sprintf("%.6f", cost.TotalUSD)
		}
		subStr := "否"
		if r.IsSubagent {
			subStr = "是"
		}
		row := []string{
			r.Timestamp.Format("2006-01-02 15:04:05.000"),
			r.ModelDisplay(),
			strconv.FormatInt(r.TotalInput(), 10),
			strconv.FormatInt(r.OutputTokens, 10),
			strconv.FormatInt(r.CacheRead, 10),
			cacheRateStr,
			fmt.Sprintf("%.3f", r.TTFT.Seconds()),
			fmt.Sprintf("%.3f", r.TotalDur().Seconds()),
			tpsStr,
			effTPSStr,
			costStr,
			r.Status.Label(),
			r.ConversationTitle,
			r.Workspace,
			subStr,
			r.ResponseID,
			r.ErrorMsg,
			r.DeviceDisplay(),
		}
		if err := cw.Write(row); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}
