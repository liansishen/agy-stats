package view

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"

	"agy-stats/internal/model"
)

var (
	colorInputUncached = ui.Hex("#3b82f6")
	colorCacheRead     = ui.Hex("#10b981")
	colorOutput        = ui.Hex("#f59e0b")

	modelPalette = []ui.Color{
		ui.Hex("#3b82f6"),
		ui.Hex("#10b981"),
		ui.Hex("#f59e0b"),
		ui.Hex("#8b5cf6"),
		ui.Hex("#ec4899"),
		ui.Hex("#06b6d4"),
		ui.Hex("#f97316"),
	}
)

func fmtTokens(n int64) string {
	switch {
	case n >= 1_000_000_000:
		return fmt.Sprintf("%.2fB", float64(n)/1_000_000_000)
	case n >= 1_000_000:
		return fmt.Sprintf("%.2fM", float64(n)/1_000_000)
	case n >= 10_000:
		return fmt.Sprintf("%.1fk", float64(n)/1_000)
	case n >= 1_000:
		return fmt.Sprintf("%.2fk", float64(n)/1_000)
	default:
		return fmt.Sprintf("%d", n)
	}
}

func fmtExactInt(n int64) string {
	s := fmt.Sprintf("%d", n)
	if len(s) <= 3 {
		return s
	}
	var out []byte
	rem := len(s) % 3
	if rem > 0 {
		out = append(out, s[:rem]...)
	}
	for i := rem; i < len(s); i += 3 {
		if len(out) > 0 {
			out = append(out, ',')
		}
		out = append(out, s[i:i+3]...)
	}
	return string(out)
}

func fmtPct(ratio float64, ok bool) string {
	if !ok {
		return "--"
	}
	return fmt.Sprintf("%.1f%%", ratio*100)
}

func fmtDur(d time.Duration, ok bool) string {
	if !ok || d <= 0 {
		return "--"
	}
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	if d < time.Minute {
		return fmt.Sprintf("%.2fs", d.Seconds())
	}
	mins := int(d / time.Minute)
	secs := (d % time.Minute).Seconds()
	return fmt.Sprintf("%dm%.1fs", mins, secs)
}

func fmtTPS(v float64, ok bool) string {
	if !ok || v <= 0 {
		return "--"
	}
	return fmt.Sprintf("%.1f/s", v)
}

func fmtUSD(v float64, ok bool) string {
	if !ok {
		return "--"
	}
	switch {
	case v == 0:
		return "$0.00"
	case v < 0.01:
		return fmt.Sprintf("$%.4f", v)
	case v < 1.0:
		return fmt.Sprintf("$%.3f", v)
	default:
		return fmt.Sprintf("$%.2f", v)
	}
}

func cacheColor(t *ui.Theme, rate float64, ok bool) ui.Color {
	if !ok {
		return t.TextMuted
	}
	switch {
	case rate >= 0.80:
		return t.Success
	case rate >= 0.50:
		return t.Warning
	default:
		return t.Danger
	}
}

func ttftColor(t *ui.Theme, d time.Duration, ok bool) ui.Color {
	if !ok || d <= 0 {
		return t.TextMuted
	}
	switch {
	case d >= 8*time.Second:
		return t.Danger
	case d >= 4*time.Second:
		return t.Warning
	default:
		return t.Success
	}
}

func durColor(t *ui.Theme, d time.Duration, ok bool) ui.Color {
	if !ok || d <= 0 {
		return t.TextMuted
	}
	switch {
	case d >= 30*time.Second:
		return t.Danger
	case d >= 10*time.Second:
		return t.Warning
	default:
		return t.Success
	}
}

func tpsColor(t *ui.Theme, v float64, ok bool) ui.Color {
	if !ok || v <= 0 {
		return t.TextMuted
	}
	switch {
	case v >= 100:
		return t.Success
	case v >= 40:
		return t.Warning
	default:
		return t.Danger
	}
}

func statusColor(t *ui.Theme, st model.RequestStatus) ui.Color {
	switch st {
	case model.StatusFailed:
		return t.Danger
	case model.StatusInterrupted:
		return t.Warning
	default:
		return t.Success
	}
}

// cellColor ensures table cell text stays legible on both active and inactive selected rows.
func cellColor(t *ui.Theme, selected bool, normal ui.Color) ui.Color {
	if selected {
		return t.AccentText
	}
	return normal
}

func windowRangeHint(kind model.WindowKind, now, customStart, customEnd time.Time) string {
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
