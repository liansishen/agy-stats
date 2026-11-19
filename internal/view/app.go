package view

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"agy-stats/assets"
	"agy-stats/internal/model"
	"agy-stats/internal/stats"
	"agy-stats/internal/syncclient"
	"agy-stats/internal/version"
)

type Actions struct {
	TriggerRefresh     func()
	SetInterval        func(time.Duration)
	SetDataDir         func(string)
	PickDataDir        func() (string, error)
	SaveCSVDialog      func(defaultName string) (string, error)
	HydratePageDetails func([]model.RequestRecord) []model.RequestRecord
	SaveConfig         func(syncclient.Config)
	TestSyncServer     func(serverURL, token string) (string, error)
	MinimizeWindow     func()
	CloseWindow        func()
}

type reqFilterKey struct {
	snapPtr                 *model.Snapshot
	snapRevision            uint64
	snapLen                 int
	deviceID                string
	modelKey                string
	statusIdx               int
	search                  string
	sort                    ui.SortOrder
	includeSubagent         bool
	includeInterruptedSpeed bool
	tpsMode                 int
}

type reqPageKey struct {
	filter   reqFilterKey
	page     int
	pageSize int
}

type App struct {
	actions Actions

	snap *model.Snapshot

	// Cached themes configured with Microsoft YaHei and legible inactive selection.
	lightTheme *ui.Theme
	darkTheme  *ui.Theme
	appIcon    ui.ImageSource

	// Navigation
	activeTab int // 0 = Overview, 1 = Requests

	// Overview time window, device & model filter state (only used in Overview tab)
	windowIdx           int // index into model.WindowLabels (default 0 = Today)
	customStart         time.Time
	customEnd           time.Time
	overviewDeviceID    string // "" = all
	overviewDeviceLabel string // bound to ui.Select
	overviewModelKey    string // "" = all
	overviewModelLabel  string // bound to ui.Select

	// Settings & persisted sync configuration
	themeMode               int // 0 = system, 1 = light, 2 = dark
	refreshMode             int // 0 = 2s, 1 = 5s, 2 = 10s, 3 = off
	tpsMode                 int // 0 = weighted, 1 = arithmetic
	includeSubagent         bool
	includeInterruptedSpeed bool
	settingsOpen            bool
	dataDirInput            string
	syncEnabledInput        bool
	syncServerInput         string
	syncTokenInput          string
	syncDeviceID            string
	syncDeviceNameInput     string
	syncMetadataInput       bool
	syncTestBusy            bool
	syncTestMsg             string
	syncTestErr             bool

	// Overview state
	showCharts        bool
	chartMetric       int // 0 = Total Tokens, 1 = Cost, 2 = Avg TPS, 3 = Eff TPS, 4 = Avg TTFT
	selectedBucketIdx int
	deviceTableState  ui.ListState
	deviceSelectedRow int
	deviceSort        ui.SortOrder
	modelTableState   ui.ListState
	modelSelectedRow  int
	modelSort         ui.SortOrder

	// Requests view state & lazy pagination cache
	reqDeviceID      string // "" = all
	reqDeviceLabel   string // bound to ui.Select
	reqModelKey      string // "" = all
	reqModelLabel    string // bound to ui.Select
	reqStatusLabel   string
	reqSearch        string
	reqTableState    ui.ListState
	reqSelectedRow   int
	reqSort          ui.SortOrder
	reqDetailOpen    bool
	reqPage          int    // 1-based page index
	reqPageSizeLabel string // "50", "100", "200"
	reqFilterCacheKey reqFilterKey
	reqPageCacheKey   reqPageKey
	reqFilteredAll    []model.RequestRecord
	reqFilteredAgg    model.Aggregate
	reqTotalCount     int
	reqTotalPages     int
	reqPageRows       []model.RequestRecord
}

const (
	allDevicesLabel = "全部设备"
	allModelsLabel  = "全部模型"
	defaultFont     = "Microsoft YaHei"
)

var (
	statusFilterLabels = []string{"全部状态", "仅成功", "仅异常(失败/中断)"}
	pageSizeLabels     = []string{"50", "100", "200"}
	refreshLabels      = []string{"2 秒", "5 秒", "10 秒", "关闭"}
	refreshDurations   = []time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second, 0}
	themeLabels        = []string{"跟随系统", "浅色", "深色"}
	tpsModeLabels      = []string{"Token 加权(推荐)", "逐请求算术平均"}
)

func buildThemes() (light, dark *ui.Theme) {
	lt := ui.LightTheme()
	lt.Font = defaultFont
	lt.InactiveAccent = ui.Hex("#475569")
	lt.AccentText = ui.Hex("#ffffff")

	dt := ui.DarkTheme()
	dt.Font = defaultFont
	dt.InactiveAccent = ui.Hex("#475569")
	dt.AccentText = ui.Hex("#ffffff")
	return lt, dt
}

func NewApp(dataDir string, actions Actions) *App {
	now := time.Now()
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	lt, dt := buildThemes()
	appIcon, _ := ui.DecodeBitmap(assets.Icon64PNG)
	return &App{
		actions:                 actions,
		lightTheme:              lt,
		darkTheme:               dt,
		appIcon:                 appIcon,
		activeTab:               0,
		windowIdx:               int(model.WindowToday),
		customStart:             todayStart,
		customEnd:               now.Truncate(time.Minute),
		overviewDeviceLabel:     allDevicesLabel,
		overviewModelLabel:      allModelsLabel,
		themeMode:               0,
		refreshMode:             1, // default 5s
		tpsMode:                 int(model.TPSWeighted),
		includeSubagent:         true,
		includeInterruptedSpeed: false,
		dataDirInput:            dataDir,
		syncMetadataInput:       true,
		showCharts:              true,
		chartMetric:             0,
		selectedBucketIdx:       -1,
		deviceSelectedRow:       -1,
		deviceSort:              ui.SortOrder{Column: "total_tokens", Descending: true},
		modelSelectedRow:        -1,
		modelSort:               ui.SortOrder{Column: "total_tokens", Descending: true},
		reqDeviceLabel:          allDevicesLabel,
		reqModelLabel:           allModelsLabel,
		reqStatusLabel:          statusFilterLabels[0],
		reqSelectedRow:          -1,
		reqSort:                 ui.SortOrder{Column: "time", Descending: true},
		reqDetailOpen:           false,
		reqPage:                 1,
		reqPageSizeLabel:        pageSizeLabels[0], // default 50
		reqTotalPages:           1,
	}
}

func (a *App) SetSnapshot(snap *model.Snapshot) {
	a.snap = snap
	if snap != nil && snap.DataDir != "" && !a.settingsOpen {
		a.dataDirInput = snap.DataDir
	}
}

// ApplyConfig initializes UI and sync settings from persisted configuration.
func (a *App) ApplyConfig(cfg syncclient.Config) {
	if cfg.DataDir != "" {
		a.dataDirInput = cfg.DataDir
	}
	a.themeMode = cfg.ThemeMode
	a.refreshMode = cfg.RefreshMode
	a.tpsMode = cfg.TPSMode
	a.includeSubagent = cfg.IncludeSubagent
	a.includeInterruptedSpeed = cfg.IncludeInterruptedSpeed
	a.syncEnabledInput = cfg.SyncEnabled
	a.syncServerInput = cfg.ServerURL
	a.syncTokenInput = cfg.Token
	a.syncDeviceID = cfg.DeviceID
	a.syncDeviceNameInput = cfg.DeviceName
	a.syncMetadataInput = cfg.SyncMetadata
}

func (a *App) currentConfig() syncclient.Config {
	return syncclient.Config{
		DataDir:                 a.dataDirInput,
		SyncEnabled:             a.syncEnabledInput,
		ServerURL:               a.syncServerInput,
		Token:                   a.syncTokenInput,
		DeviceID:                a.syncDeviceID,
		DeviceName:              a.syncDeviceNameInput,
		SyncMetadata:            a.syncMetadataInput,
		ThemeMode:               a.themeMode,
		RefreshMode:             a.refreshMode,
		TPSMode:                 a.tpsMode,
		IncludeSubagent:         a.includeSubagent,
		IncludeInterruptedSpeed: a.includeInterruptedSpeed,
	}
}

func (a *App) showDeviceUI() bool {
	if a.snap == nil {
		return false
	}
	if a.snap.Sync.Enabled || len(a.snap.Devices) > 1 {
		return true
	}
	seen := ""
	for _, r := range a.snap.Records {
		if r.DeviceID == "" {
			continue
		}
		if seen == "" {
			seen = r.DeviceID
		} else if seen != r.DeviceID {
			return true
		}
	}
	return false
}

func (a *App) tpsModeVal() model.TPSMode {
	if a.tpsMode == 1 {
		return model.TPSArithmetic
	}
	return model.TPSWeighted
}

func (a *App) currentWindow() model.WindowKind {
	if a.windowIdx < 0 || a.windowIdx >= len(model.WindowLabels) {
		return model.WindowToday
	}
	return model.WindowKind(a.windowIdx)
}

func (a *App) reqPageSize() int {
	if n, err := strconv.Atoi(a.reqPageSizeLabel); err == nil && n > 0 {
		return n
	}
	return 50
}

func (a *App) resolvedTheme(c *ui.Context) *ui.Theme {
	switch a.themeMode {
	case 1:
		return a.lightTheme
	case 2:
		return a.darkTheme
	default:
		if c.Theme().Dark {
			return a.darkTheme
		}
		return a.lightTheme
	}
}

func (a *App) View(c *ui.Context) {
	c.OnWindowShortcut(ui.Cmd, ui.KeyR, func() {
		if a.actions.TriggerRefresh != nil {
			a.actions.TriggerRefresh()
		}
	})
	c.OnWindowShortcut(0, ui.KeyF5, func() {
		if a.actions.TriggerRefresh != nil {
			a.actions.TriggerRefresh()
		}
	})
	c.OnWindowShortcut(ui.Cmd, ui.Key1, func() { a.activeTab = 0 })
	c.OnWindowShortcut(ui.Cmd, ui.Key2, func() { a.activeTab = 1 })
	c.OnWindowShortcut(0, ui.KeyEscape, func() {
		if a.activeTab == 1 {
			if a.reqDetailOpen {
				a.reqDetailOpen = false
			} else if a.reqSelectedRow >= 0 {
				a.reqTableState.Choose(-1)
			}
		} else if a.modelSelectedRow >= 0 {
			a.modelTableState.Choose(-1)
		}
	})

	ui.Themed(c, a.resolvedTheme(c)).Fill().Children(func() {
		t := c.Theme()
		root := ui.Column(c).Fill().Background(t.Background).DragWindow()
		_ = root.WindowDoubleClicked()
		root.Children(func() {
			a.renderTopBar(c)
			ui.Divider(c)
			if a.snap == nil {
				ui.Column(c).Grow(1).MinHeight(0).Center().Gap(10).Children(func() {
					ui.Spinner(c)
					ui.Text(c, "正在读取本机 Antigravity CLI 数据...").TextColor(t.TextMuted)
				})
				return
			}
			if a.snap.LastErr != "" {
				ui.Row(c).Shrink(0).Padding(6, 16).Background(t.Danger.Alpha(0.12)).AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Badge(c, "提示").Background(t.Danger).TextColor(t.AccentText)
					ui.Text(c, a.snap.LastErr).FontSize(12).TextColor(t.Danger).SingleLine()
				})
			}

			now := time.Now()
			if a.activeTab == 0 {
				a.renderOverview(c, now)
			} else {
				a.renderRequests(c)
			}
		})

		a.renderSettingsModal(c)
	})
}

func (a *App) renderTopBar(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).Shrink(0).Padding(8, 10, 8, 16).Gap(10).AlignItems(ui.Center).Background(t.Surface).DragWindow().Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(0).Children(func() {
			if a.appIcon != nil {
				ui.Image(c, a.appIcon).Size(22, 22).Shrink(0)
			}
			ui.Text(c, "Antigravity CLI 用量统计").FontSize(15).Bold().NoWrap()
		})

		ui.Tabs(c, &a.activeTab, "总览与模型", "请求明细")

		ui.Spacer(c)

		if a.snap != nil {
			if a.snap.Sync.Enabled {
				a.renderSyncStatusBadge(c, a.snap.Sync)
			}
			ui.Badge(c, fmt.Sprintf("%d 会话 · %d 请求", a.snap.SessionCount, len(a.snap.Records))).
				Tooltip("数据目录: " + a.snap.DataDir)
			if a.snap.FromCache {
				ui.Textf(c, "缓存 %s", a.snap.LoadedAt.Format("15:04:05")).FontSize(12).TextColor(t.TextMuted).NoWrap().
					Tooltip("已优先加载本地缓存，正在后台增量同步最新数据")
			} else {
				ui.Textf(c, "更新于 %s", a.snap.LoadedAt.Format("15:04:05")).FontSize(12).TextColor(t.TextMuted).NoWrap()
			}
		}

		if ui.Button(c, "刷新").Tooltip("立即重新扫描增量数据 (Ctrl+R / F5)").Clicked() {
			if a.actions.TriggerRefresh != nil {
				a.actions.TriggerRefresh()
			}
		}
		if ui.Button(c, "设置").Clicked() {
			if a.snap != nil && a.snap.DataDir != "" {
				a.dataDirInput = a.snap.DataDir
			}
			a.syncTestMsg = ""
			a.syncTestErr = false
			a.settingsOpen = true
		}

		ui.Box(c).Size(1, 18).Margin(0, 2).Background(t.Border)
		a.renderWindowControls(c)
	})
}

func (a *App) renderSyncStatusBadge(c *ui.Context, st model.SyncStatus) {
	t := c.Theme()
	switch {
	case st.Syncing:
		ui.Badge(c, "同步中...").Tooltip("正在连接 " + st.ServerURL)
	case st.Connected:
		label := fmt.Sprintf("已同步 · %d 设备", max(1, st.DeviceCount))
		tip := fmt.Sprintf("已连接 %s", st.ServerURL)
		if !st.LastSyncAt.IsZero() {
			tip += fmt.Sprintf("\n最近同步: %s", st.LastSyncAt.Format("15:04:05"))
		}
		ui.Badge(c, label).Background(t.Success.Alpha(0.16)).TextColor(t.Success).Tooltip(tip)
	case st.LastErr != "":
		tip := fmt.Sprintf("远端同步离线（当前使用本机及缓存数据）\n地址: %s\n原因: %s", st.ServerURL, st.LastErr)
		ui.Badge(c, "同步离线").Background(t.Warning.Alpha(0.18)).TextColor(t.Warning).Tooltip(tip)
	default:
		ui.Badge(c, "等待同步").Tooltip("目标服务: " + st.ServerURL)
	}
}

func (a *App) renderWindowControls(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
		minBtn := ui.Box(c.Key("win-min")).Size(34, 28).Radius(6).Cursor(ui.CursorPointer).
			Role(ui.RoleButton).Label("最小化").Tooltip("最小化")
		minHover := minBtn.Hovered()
		minPress := minBtn.Pressed()
		if minPress {
			minBtn.Background(t.SurfacePressed)
		} else if minHover {
			minBtn.Background(t.SurfaceHover)
		}
		minFg := t.Text
		if !c.WindowActive() && !minHover {
			minFg = t.TextMuted
		}
		minBtn.Draw(func(p *ui.Painter, r ui.Rect) {
			cy := r.Y + r.H/2
			p.Line(r.X+11, cy, r.X+r.W-11, cy, 1.5, minFg)
		})
		if minBtn.Clicked() && a.actions.MinimizeWindow != nil {
			a.actions.MinimizeWindow()
		}

		closeBtn := ui.Box(c.Key("win-close")).Size(34, 28).Radius(6).Cursor(ui.CursorPointer).
			Role(ui.RoleButton).Label("关闭窗口").Tooltip("关闭")
		closeHover := closeBtn.Hovered()
		closePress := closeBtn.Pressed()
		closeFg := t.Text
		switch {
		case closePress:
			closeBtn.Background(t.Danger.Alpha(0.88))
			closeFg = t.AccentText
		case closeHover:
			closeBtn.Background(t.Danger)
			closeFg = t.AccentText
		case !c.WindowActive():
			closeFg = t.TextMuted
		}
		closeBtn.Draw(func(p *ui.Painter, r ui.Rect) {
			cx, cy := r.X+r.W/2, r.Y+r.H/2
			const d float32 = 4.5
			var diag1, diag2 ui.Path
			diag1.MoveTo(cx-d, cy-d).LineTo(cx+d, cy+d)
			diag2.MoveTo(cx+d, cy-d).LineTo(cx-d, cy+d)
			p.StrokePath(&diag1, 1.5, closeFg)
			p.StrokePath(&diag2, 1.5, closeFg)
		})
		if closeBtn.Clicked() && a.actions.CloseWindow != nil {
			a.actions.CloseWindow()
		}
	})
}

func (a *App) renderSettingsModal(c *ui.Context) {
	t := c.Theme()
	ui.Modal(c, &a.settingsOpen, func() {
		ui.Column(c).Width(520).MaxHeight(560).Gap(12).Children(func() {
			ui.Text(c, "统计与界面设置").FontSize(17).Bold()

			ui.Scroll(c).Grow(1).MinHeight(0).Children(func() {
				ui.Column(c).Gap(12).Padding(0, 4, 4, 0).Children(func() {
					ui.Field(c, "Antigravity CLI 数据目录", func() {
						ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
							ui.TextInput(c, &a.dataDirInput).Grow(1)
							if a.actions.PickDataDir != nil {
								if ui.Button(c, "浏览...").Clicked() {
									services := c.Services()
									go func() {
										if dir, err := a.actions.PickDataDir(); err == nil && dir != "" {
											mygo.RunOnMain(func() {
												a.dataDirInput = dir
												if a.actions.SetDataDir != nil {
													a.actions.SetDataDir(dir)
												}
												services.Invalidate()
											})
										}
									}()
								}
							}
						})
					})

					ui.Field(c, "自动刷新频率", func() {
						if ui.Segmented(c, &a.refreshMode, refreshLabels...).Changed() {
							if a.actions.SetInterval != nil {
								a.actions.SetInterval(refreshDurations[a.refreshMode])
							}
						}
					})

					ui.Field(c, "平均流式TPS / TPS 口径", func() {
						ui.Column(c).Gap(4).Children(func() {
							ui.Segmented(c, &a.tpsMode, tpsModeLabels...)
							ui.Text(c, "Token 加权 = 总输出 / 总耗时；算术平均 = 单次请求 TPS 均值").FontSize(11).TextColor(t.TextMuted)
						})
					})

					ui.Field(c, "界面主题", func() {
						ui.Segmented(c, &a.themeMode, themeLabels...)
					})

					ui.Column(c).Gap(6).Children(func() {
						ui.Checkbox(c, &a.includeSubagent, "包含子代理（Subagent）请求")
						ui.Checkbox(c, &a.includeInterruptedSpeed, "将流式中断请求计入平均 TTFT / 耗时 / TPS")
					})

					ui.Divider(c)
					ui.Text(c, "多机汇聚同步（Homeserver / Tailscale）").FontSize(14).Bold()
					ui.Checkbox(c, &a.syncEnabledInput, "启用多机汇聚同步（仅在运行本工具时自动增量上报与拉取）")

					ui.Field(c, "服务端地址", func() {
						ui.TextInput(c, &a.syncServerInput).Placeholder("http://100.x.y.z:8090 或 http://homeserver:8090")
					})

					ui.Field(c, "访问密钥 (AGY_TOKEN，未设置可留空)", func() {
						ui.TextInput(c, &a.syncTokenInput).Password().Placeholder("与服务端 AGY_TOKEN 一致")
					})

					ui.Field(c, "本机设备名称", func() {
						ui.TextInput(c, &a.syncDeviceNameInput).Placeholder("例如：公司台式机 / 家里笔记本")
					})

					ui.Checkbox(c, &a.syncMetadataInput, "同步会话标题与工作区路径（默认开启，不同步聊天正文）")

					ui.Row(c).AlignItems(ui.Center).Gap(10).Wrap().Children(func() {
						btnLabel := "测试连接"
						if a.syncTestBusy {
							btnLabel = "测试中..."
						}
						if ui.Button(c, btnLabel).Disabled(a.syncTestBusy || a.actions.TestSyncServer == nil).Clicked() {
							a.syncTestBusy = true
							a.syncTestMsg = ""
							a.syncTestErr = false
							srvURL := a.syncServerInput
							tok := a.syncTokenInput
							services := c.Services()
							go func() {
								msg, err := a.actions.TestSyncServer(srvURL, tok)
								mygo.RunOnMain(func() {
									a.syncTestBusy = false
									if err != nil {
										a.syncTestErr = true
										a.syncTestMsg = err.Error()
									} else {
										a.syncTestErr = false
										a.syncTestMsg = msg
									}
									services.Invalidate()
								})
							}()
						}
						if a.syncTestMsg != "" {
							col := t.Success
							if a.syncTestErr {
								col = t.Danger
							}
							ui.Text(c, a.syncTestMsg).FontSize(12).TextColor(col)
						}
					})
				})
			})

			ui.Divider(c)
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Textf(c, "版本 %s", version.Summary()).FontSize(11).TextColor(t.TextMuted)
				ui.Spacer(c)
				if ui.Button(c, "恢复默认目录").Clicked() {
					home, _ := os.UserHomeDir()
					a.dataDirInput = filepath.Join(home, ".gemini", "antigravity-cli")
				}
				if ui.PrimaryButton(c, "应用并关闭").Clicked() {
					if a.actions.SetDataDir != nil && a.dataDirInput != "" {
						a.actions.SetDataDir(a.dataDirInput)
					}
					if a.actions.SaveConfig != nil {
						a.actions.SaveConfig(a.currentConfig())
					}
					a.settingsOpen = false
				}
			})
		})
	})
}

func (a *App) openModelInRequests(modelKey, modelDisplay string) {
	a.reqModelKey = modelKey
	a.reqModelLabel = modelDisplay
	if a.overviewDeviceID != "" {
		a.reqDeviceID = a.overviewDeviceID
		a.reqDeviceLabel = a.overviewDeviceLabel
	}
	a.reqPage = 1
	a.reqSelectedRow = -1
	a.reqTableState = ui.ListState{}
	a.activeTab = 1
}

func (a *App) openDeviceInRequests(deviceID, deviceDisplay string) {
	a.reqDeviceID = deviceID
	a.reqDeviceLabel = deviceDisplay
	a.reqModelKey = ""
	a.reqModelLabel = allModelsLabel
	a.reqPage = 1
	a.reqSelectedRow = -1
	a.reqTableState = ui.ListState{}
	a.activeTab = 1
}

func (a *App) resetRequestPage() {
	a.reqPage = 1
	a.reqSelectedRow = -1
	a.reqTableState = ui.ListState{}
}

func (a *App) goToRequestPage(page int) {
	if page < 1 {
		page = 1
	}
	if a.reqTotalPages > 0 && page > a.reqTotalPages {
		page = a.reqTotalPages
	}
	if page == a.reqPage {
		return
	}
	a.reqPage = page
	a.reqSelectedRow = -1
	a.reqTableState = ui.ListState{}
}

func (a *App) ensureRequestPageLoaded(statusIdx int) {
	if a.snap == nil {
		a.reqFilteredAll = nil
		a.reqPageRows = nil
		a.reqTotalCount = 0
		a.reqTotalPages = 1
		a.reqPage = 1
		return
	}

	var snapPtr *model.Snapshot
	if a.snap.Revision == 0 {
		snapPtr = a.snap
	}
	fk := reqFilterKey{
		snapPtr:                 snapPtr,
		snapRevision:            a.snap.Revision,
		snapLen:                 len(a.snap.Records),
		deviceID:                a.reqDeviceID,
		modelKey:                a.reqModelKey,
		statusIdx:               statusIdx,
		search:                  a.reqSearch,
		sort:                    a.reqSort,
		includeSubagent:         a.includeSubagent,
		includeInterruptedSpeed: a.includeInterruptedSpeed,
		tpsMode:                 a.tpsMode,
	}

	if fk != a.reqFilterCacheKey {
		prev := a.reqFilterCacheKey
		hadPrev := prev.snapPtr != nil || prev.snapRevision > 0
		if hadPrev && (fk.deviceID != prev.deviceID ||
			fk.modelKey != prev.modelKey ||
			fk.statusIdx != prev.statusIdx ||
			fk.search != prev.search ||
			fk.sort != prev.sort ||
			fk.includeSubagent != prev.includeSubagent) {
			a.reqPage = 1
			a.reqSelectedRow = -1
			a.reqTableState = ui.ListState{}
		}

		filtered := stats.FilterRecords(a.snap.Records, stats.FilterOptions{
			UseWindow:       false,
			DeviceID:        a.reqDeviceID,
			ModelKey:        a.reqModelKey,
			StatusFilter:    statusIdx,
			IncludeSubagent: a.includeSubagent,
			SearchQuery:     a.reqSearch,
		})
		sorted := a.sortRequests(filtered)
		a.reqFilteredAll = sorted
		a.reqFilteredAgg = stats.ComputeAggregate(sorted, a.tpsModeVal(), a.includeInterruptedSpeed)
		a.reqTotalCount = len(sorted)
		a.reqFilterCacheKey = fk
	}

	pageSize := a.reqPageSize()
	pk := reqPageKey{
		filter:   fk,
		page:     a.reqPage,
		pageSize: pageSize,
	}
	if pk != a.reqPageCacheKey {
		pageSlice, clampedPage, totalPages := stats.SlicePage(a.reqFilteredAll, a.reqPage, pageSize)
		a.reqPage = clampedPage
		a.reqTotalPages = totalPages
		if a.actions.HydratePageDetails != nil && len(pageSlice) > 0 {
			a.reqPageRows = a.actions.HydratePageDetails(pageSlice)
		} else {
			a.reqPageRows = slices.Clone(pageSlice)
		}
		if a.reqSelectedRow >= len(a.reqPageRows) {
			a.reqSelectedRow = -1
		}
		a.reqPageCacheKey = reqPageKey{
			filter:   fk,
			page:     clampedPage,
			pageSize: pageSize,
		}
	}
}

func (a *App) allDeviceOptions(records []model.RequestRecord) (labels []string, idByLabel map[string]string) {
	idByLabel = make(map[string]string)
	seen := make(map[string]string)
	if a.snap != nil {
		for _, d := range a.snap.Devices {
			if d.ID != "" {
				name := d.Name
				if name == "" {
					name = d.ID
				}
				seen[d.ID] = name
			}
		}
	}
	for _, r := range records {
		if r.DeviceID == "" {
			continue
		}
		disp := r.DeviceDisplay()
		if _, ok := seen[r.DeviceID]; !ok || seen[r.DeviceID] == r.DeviceID {
			seen[r.DeviceID] = disp
		}
	}

	labels = make([]string, 0, len(seen)+1)
	labels = append(labels, allDevicesLabel)
	idByLabel[allDevicesLabel] = ""

	keys := make([]string, 0, len(seen))
	for id := range seen {
		keys = append(keys, id)
	}
	slices.Sort(keys)

	names := make([]string, 0, len(keys))
	for _, id := range keys {
		disp := seen[id]
		label := disp
		if existing, dup := idByLabel[label]; dup && existing != id {
			short := id
			if len(short) > 8 {
				short = short[:8]
			}
			label = fmt.Sprintf("%s (%s)", disp, short)
		}
		idByLabel[label] = id
		names = append(names, label)
	}
	slices.Sort(names)
	labels = append(labels, names...)
	return labels, idByLabel
}

func (a *App) allModelOptions(records []model.RequestRecord) (labels []string, keyByLabel map[string]string) {
	keyByLabel = make(map[string]string)
	seen := make(map[string]string)
	for _, r := range records {
		key := r.ModelBase
		disp := r.ModelDisplay()
		if _, ok := seen[key]; !ok || seen[key] == key {
			seen[key] = disp
		}
	}
	labels = make([]string, 0, len(seen)+1)
	labels = append(labels, allModelsLabel)
	keyByLabel[allModelsLabel] = ""

	keys := make([]string, 0, len(seen))
	for key := range seen {
		keys = append(keys, key)
	}
	slices.Sort(keys)

	modelNames := make([]string, 0, len(keys))
	for _, key := range keys {
		disp := seen[key]
		label := disp
		if existingKey, dup := keyByLabel[label]; dup && existingKey != key {
			label = fmt.Sprintf("%s (%s)", disp, key)
		}
		keyByLabel[label] = key
		modelNames = append(modelNames, label)
	}
	slices.Sort(modelNames)
	labels = append(labels, modelNames...)
	return labels, keyByLabel
}

func (a *App) exportFilteredCSV(records []model.RequestRecord) {
	if a.actions.SaveCSVDialog == nil {
		return
	}
	copied := slices.Clone(records)
	hydrate := a.actions.HydratePageDetails
	defaultName := fmt.Sprintf("agy-stats-%s.csv", time.Now().Format("20060102-150405"))
	go func() {
		outPath, err := a.actions.SaveCSVDialog(defaultName)
		if err != nil || outPath == "" {
			return
		}
		if hydrate != nil && len(copied) > 0 {
			copied = hydrate(copied)
		}
		f, err := os.Create(outPath)
		if err != nil {
			mygo.Dialog.Error("导出失败", err.Error())
			return
		}
		err = stats.ExportCSV(f, copied)
		closeErr := f.Close()
		if err != nil {
			mygo.Dialog.Error("导出失败", err.Error())
			return
		}
		if closeErr != nil {
			mygo.Dialog.Error("导出失败", closeErr.Error())
			return
		}
		mygo.Dialog.Message(mygo.MessageOptions{
			Type:    mygo.MessageInfo,
			Title:   "导出完成",
			Message: fmt.Sprintf("已导出 %d 条请求记录至：\n%s", len(copied), outPath),
		})
	}()
}
