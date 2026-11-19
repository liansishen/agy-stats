package view

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"agy-stats/internal/model"
)

func TestAppHeadlessOverviewCustomWindowAndLazyPagination(t *testing.T) {
	now := time.Now()
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	const totalRecords = 75
	records := make([]model.RequestRecord, 0, totalRecords)
	for i := range totalRecords {
		// Keep every synthetic record strictly inside today [todayStart, now) even near midnight.
		ts := now.Add(-time.Duration(i+1) * time.Second)
		if ts.Before(todayStart) {
			ts = todayStart.Add(time.Duration(totalRecords-i) * time.Millisecond)
		}
		records = append(records, model.RequestRecord{
			ID:                fmt.Sprintf("c1:%d", i),
			ConversationID:    "c1",
			GenIdx:            i,
			ConversationTitle: "测试会话",
			Workspace:         "D:/Projects/agy-stats",
			Timestamp:         ts,
			ModelBase:         "gemini-4-neon",
			ModelBaseDisplay:  "Gemini 4 Neon",
			InputUncached:     2500,
			CacheRead:         47500,
			OutputTokens:      600,
			TTFT:              2 * time.Second,
			StreamDur:         2 * time.Second,
			ResponseID:        fmt.Sprintf("resp-%d", i),
			Status:            model.StatusOK,
		})
	}

	var (
		hydrateCalls  []int
		minimizeCount int
		closeCount    int
	)
	app := NewApp("C:/mock/antigravity-cli", Actions{
		HydratePageDetails: func(rows []model.RequestRecord) []model.RequestRecord {
			hydrateCalls = append(hydrateCalls, len(rows))
			out := slices.Clone(rows)
			for i := range out {
				out[i].ContextSize = 50000
				out[i].ContextLimit = 512000
				out[i].RequestID = "req-" + out[i].ID
				out[i].DetailLoaded = true
			}
			return out
		},
		MinimizeWindow: func() { minimizeCount++ },
		CloseWindow:    func() { closeCount++ },
	})
	if app.lightTheme.Font != "Microsoft YaHei" || app.darkTheme.Font != "Microsoft YaHei" {
		t.Fatalf("expected default font Microsoft YaHei, got light=%q dark=%q", app.lightTheme.Font, app.darkTheme.Font)
	}

	app.SetSnapshot(&model.Snapshot{
		Revision:     1,
		FromCache:    true,
		LoadedAt:     now,
		DataDir:      "C:/mock/antigravity-cli",
		SessionCount: 1,
		Records:      records,
	})

	const winW, winH = 1280, 820
	tester := ui.NewTester(app.View, winW, winH)
	tester.Frame()

	// Cached snapshot renders immediately with cache badge and overview model filter on the far right of window row.
	if !tester.HasText("缓存 "+now.Format("15:04:05")) {
		t.Fatalf("expected cached timestamp indicator in top bar")
	}
	if !tester.HasText("统计窗口:") || !tester.HasText("自定义") || !tester.HasText("全部模型") {
		t.Fatalf("overview missing window selector, 自定义 option, or 全部模型 dropdown")
	}
	customRect, ok1 := tester.Find("自定义")
	modelFilterRect, ok2 := tester.Find("全部模型")
	if !ok1 || !ok2 || modelFilterRect.X <= customRect.X {
		t.Fatalf("expected overview model filter dropdown on the right of window bar: custom=%+v model=%+v", customRect, modelFilterRect)
	}
	if !tester.HasText("Gemini 4 Neon") {
		t.Fatalf("overview missing base model name")
	}
	// Table 输入 column shows total input (75 * 50,000 = 3.75M in overview, 50.0k per row in requests).
	if !tester.HasText("3.75M") {
		t.Fatalf("overview table missing total input 3.75M")
	}
	if !tester.HasText("(95.0%)") || !tester.HasText("总金额") || !tester.HasText("$1.77") || !tester.HasText("300.0/s") || !tester.HasText("150.0/s") {
		t.Fatalf("overview missing expected KPI values (cache rate in parens, total cost $1.77, or TPS)")
	}
	for _, col := range []string{"模型", "请求数", "输入", "输出", "缓存输入", "缓存率", "金额", "TTFT", "耗时", "流式TPS", "TPS"} {
		if !tester.HasText(col) {
			t.Fatalf("overview model table missing column header %q", col)
		}
	}
	for _, forbidden := range []string{"思考占比", "思考输出", "基础模型合并", "按模型+档位", "缓存读取", "缓存命中", "新输入", "纯生成速度", "含TTFT"} {
		if tester.HasText(forbidden) {
			t.Fatalf("overview unexpectedly rendered removed or ununified text %q", forbidden)
		}
	}
	if len(hydrateCalls) != 0 {
		t.Fatalf("expected 0 lazy detail hydrations while on Overview tab, got %d", len(hydrateCalls))
	}

	// Switch to custom time window and verify start/end pickers render.
	app.windowIdx = int(model.WindowCustom)
	tester.Frame()
	if !tester.HasText("开始时间:") || !tester.HasText("结束时间:") {
		t.Fatalf("custom time window did not render start/end time selectors")
	}

	// Switch to Requests tab: lazy-loads page 1 (50 rows); detail starts disabled.
	app.activeTab = 1
	tester.Frame()

	if len(hydrateCalls) != 1 || hydrateCalls[0] != 50 {
		t.Fatalf("expected 1 hydration call for 50 rows on page 1, got %v", hydrateCalls)
	}
	if app.reqDetailOpen {
		t.Fatalf("expected floating detail drawer to start closed")
	}
	for _, col := range []string{"时间", "模型", "输入", "输出", "缓存输入", "缓存率", "金额", "TTFT", "耗时", "流式TPS", "TPS", "状态"} {
		if !tester.HasText(col) {
			t.Fatalf("requests table missing column header %q", col)
		}
	}
	statusRectClosed, ok := tester.Find("状态")
	if !ok {
		t.Fatalf("could not find 状态 column header when detail closed")
	}
	if statusRectClosed.X+statusRectClosed.W > 1080 {
		t.Fatalf("requests table columns too wide, 状态 header right edge=%v exceeds 1080", statusRectClosed.X+statusRectClosed.W)
	}
	// Requests table 输入 column displays total input (2500 + 47500 = 50.0k).
	if !tester.HasText("50.0k") {
		t.Fatalf("requests table missing per-row total input 50.0k")
	}

	// Clicking an already-selected row again (after double-click window) toggles deselection back to -1.
	rowRect, ok := tester.Find("50.0k")
	if !ok {
		t.Fatalf("could not find row cell 50.0k to test click-to-deselect")
	}
	tester.ClickAt(rowRect.X+rowRect.W/2, rowRect.Y+rowRect.H/2)
	tester.Frame()
	if app.reqSelectedRow < 0 {
		t.Fatalf("expected clicking row to select it, got reqSelectedRow=%d", app.reqSelectedRow)
	}
	tester.Advance(time.Second)
	tester.ClickAt(rowRect.X+rowRect.W/2, rowRect.Y+rowRect.H/2)
	tester.Frame()
	if app.reqSelectedRow != -1 {
		t.Fatalf("expected clicking selected row again to deselect it, got reqSelectedRow=%d", app.reqSelectedRow)
	}

	// Pressing Escape also deselects a selected row when detail overlay is closed.
	tester.Advance(time.Second)
	tester.ClickAt(rowRect.X+rowRect.W/2, rowRect.Y+rowRect.H/2)
	tester.Frame()
	if app.reqSelectedRow < 0 {
		t.Fatalf("expected row to be selected before Esc test")
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if app.reqSelectedRow != -1 {
		t.Fatalf("expected Esc to deselect row, got reqSelectedRow=%d", app.reqSelectedRow)
	}

	// Single-selecting row 0 while detail toggle is OFF must keep detail hidden.
	app.reqSelectedRow = 0
	tester.Frame()
	if app.reqDetailOpen || tester.HasText("请求详情") {
		t.Fatalf("single row selection should not force-open detail overlay when disabled")
	}

	// Explicitly enable detail toggle: floating detail opens on top without shifting table columns.
	app.reqDetailOpen = true
	tester.Frame()

	if !tester.HasText("请求详情") || !tester.HasText("关闭") {
		t.Fatalf("floating detail drawer missing header or close button")
	}
	if !tester.HasText("共 75 条 · 第 1 / 2 页") {
		t.Fatalf("requests pagination missing expected page 1/2 summary")
	}
	if !tester.HasText("req-c1:0") || !tester.HasText("resp-0") || !tester.HasText("测试会话") {
		t.Fatalf("requests detail pane missing hydrated fields")
	}
	statusRectOpen, ok := tester.Find("状态")
	if !ok {
		t.Fatalf("could not find 状态 column header when detail open")
	}
	if statusRectOpen.X != statusRectClosed.X || statusRectOpen.W != statusRectClosed.W {
		t.Fatalf("floating detail changed table layout: closed=%+v open=%+v", statusRectClosed, statusRectOpen)
	}
	for _, forbidden := range []string{"跟随顶部时间窗口", "统计窗口:", "思考输出", "缓存读取"} {
		if tester.HasText(forbidden) {
			t.Fatalf("requests tab unexpectedly rendered %q", forbidden)
		}
	}

	// Verify pagination bar stays completely inside the 820px window height.
	nextRect, ok := tester.Find("下一页")
	if !ok {
		t.Fatalf("could not find 下一页 button in requests view")
	}
	if nextRect.Y+nextRect.H > winH {
		t.Fatalf("pagination bar clipped past window bottom: rect=%+v winH=%d", nextRect, winH)
	}

	// Inactive window with selected row renders cleanly.
	tester.SetWindowActive(false)
	tester.Frame()
	tester.SetWindowActive(true)

	// Switch to page 2: triggers second hydration only for the remaining 25 rows.
	app.goToRequestPage(2)
	tester.Frame()
	if len(hydrateCalls) != 2 || hydrateCalls[1] != 25 {
		t.Fatalf("expected second hydration call for 25 rows on page 2, got %v", hydrateCalls)
	}
	if !tester.HasText("共 75 条 · 第 2 / 2 页") {
		t.Fatalf("requests pagination missing expected page 2/2 summary")
	}

	// Re-rendering the same page should hit cache with no additional hydration calls.
	tester.Frame()
	if len(hydrateCalls) != 2 {
		t.Fatalf("expected cached page 2 not to re-hydrate, got %v", hydrateCalls)
	}

	// Changing page size to 100 resets to page 1 and hydrates all 75 rows.
	app.reqPageSizeLabel = "100"
	app.resetRequestPage()
	tester.Frame()
	if len(hydrateCalls) != 3 || hydrateCalls[2] != 75 {
		t.Fatalf("expected third hydration call for 75 rows after page size=100, got %v", hydrateCalls)
	}
	if !tester.HasText("共 75 条 · 第 1 / 1 页") {
		t.Fatalf("requests pagination missing expected page 1/1 summary after page size change")
	}

	// Settings modal renders cleanly.
	app.settingsOpen = true
	tester.Frame()
	if !tester.HasText("统计与界面设置") {
		t.Fatalf("settings modal did not render")
	}
	app.settingsOpen = false
	tester.Frame()

	// Custom-drawn window minimize & close buttons respond to clicks.
	if err := tester.Click("最小化"); err != nil {
		t.Fatalf("failed to click custom minimize button: %v", err)
	}
	if err := tester.Click("关闭窗口"); err != nil {
		t.Fatalf("failed to click custom close button: %v", err)
	}
	if minimizeCount != 1 || closeCount != 1 {
		t.Fatalf("expected minimize=1 close=1, got minimize=%d close=%d", minimizeCount, closeCount)
	}
}

func TestAppHeadlessMultiDeviceOverviewAndRequests(t *testing.T) {
	now := time.Now()
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	ts1 := now.Add(-10 * time.Second)
	if ts1.Before(todayStart) {
		ts1 = todayStart.Add(20 * time.Millisecond)
	}
	ts2 := now.Add(-20 * time.Second)
	if ts2.Before(todayStart) {
		ts2 = todayStart.Add(10 * time.Millisecond)
	}

	app := NewApp("C:/mock/antigravity-cli", Actions{})
	app.SetSnapshot(&model.Snapshot{
		Revision:     2,
		LoadedAt:     now,
		DataDir:      "C:/mock/antigravity-cli",
		SessionCount: 2,
		Sync: model.SyncStatus{
			Enabled:     true,
			Connected:   true,
			ServerURL:   "http://100.64.0.10:8090",
			DeviceCount: 2,
			LastSyncAt:  now,
		},
		Devices: []model.DeviceInfo{
			{ID: "dev-pc", Name: "PC-Home", IsLocal: true, RecordCount: 1},
			{ID: "dev-hs", Name: "Homeserver", IsLocal: false, RecordCount: 1},
		},
		Records: []model.RequestRecord{
			{
				ID:               "c1:0",
				ConversationID:   "c1",
				DeviceID:         "dev-pc",
				DeviceName:       "PC-Home",
				Timestamp:        ts1,
				ModelBase:        "gemini-4-hydrogen",
				ModelBaseDisplay: "Gemini 4 Hydrogen",
				InputUncached:    1000,
				CacheRead:        9000,
				OutputTokens:     400,
				TTFT:             time.Second,
				StreamDur:        2 * time.Second,
				Status:           model.StatusOK,
			},
			{
				ID:               "c2:0",
				ConversationID:   "c2",
				DeviceID:         "dev-hs",
				DeviceName:       "Homeserver",
				Timestamp:        ts2,
				ModelBase:        "gemini-4-neon",
				ModelBaseDisplay: "Gemini 4 Neon",
				InputUncached:    2000,
				CacheRead:        8000,
				OutputTokens:     600,
				TTFT:             2 * time.Second,
				StreamDur:        3 * time.Second,
				Status:           model.StatusOK,
				DetailLoaded:     true,
			},
		},
	})

	tester := ui.NewTester(app.View, 1280, 820)
	tester.Frame()

	for _, want := range []string{"已同步 · 2 设备", "全部设备", "各设备使用汇总", "PC-Home", "Homeserver"} {
		if !tester.HasText(want) {
			t.Fatalf("multi-device overview missing expected text %q", want)
		}
	}

	app.activeTab = 1
	tester.Frame()
	if !tester.HasText("设备") || !tester.HasText("Homeserver") || !tester.HasText("PC-Home") {
		t.Fatalf("multi-device requests tab missing device column or rows")
	}

	app.settingsOpen = true
	tester.Frame()
	if !tester.HasText("多机汇聚同步（Homeserver / Tailscale）") || !tester.HasText("测试连接") {
		t.Fatalf("settings modal missing multi-device sync controls")
	}
}
