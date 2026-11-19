package view

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"

	"agy-stats/internal/model"
	"agy-stats/internal/stats"
)

func (a *App) renderOverview(c *ui.Context, now time.Time) {
	t := c.Theme()
	win := a.currentWindow()

	scopeRecords := stats.FilterRecords(a.snap.Records, stats.FilterOptions{
		UseWindow:       false,
		IncludeSubagent: a.includeSubagent,
	})
	deviceLabels, devIDByLabel := a.allDeviceOptions(scopeRecords)
	if _, ok := devIDByLabel[a.overviewDeviceLabel]; !ok {
		a.overviewDeviceLabel = allDevicesLabel
		a.overviewDeviceID = ""
	}
	modelLabels, keyByLabel := a.allModelOptions(scopeRecords)
	if _, ok := keyByLabel[a.overviewModelLabel]; !ok {
		a.overviewModelLabel = allModelsLabel
		a.overviewModelKey = ""
	}

	filtered := stats.FilterRecords(a.snap.Records, stats.FilterOptions{
		UseWindow:       true,
		Window:          win,
		Now:             now,
		CustomStart:     a.customStart,
		CustomEnd:       a.customEnd,
		DeviceID:        a.overviewDeviceID,
		ModelKey:        a.overviewModelKey,
		IncludeSubagent: a.includeSubagent,
	})
	agg := stats.ComputeAggregate(filtered, a.tpsModeVal(), a.includeInterruptedSpeed)
	models := stats.GroupByModel(filtered, a.tpsModeVal(), a.includeInterruptedSpeed)
	devices := stats.GroupByDevice(filtered, a.tpsModeVal(), a.includeInterruptedSpeed)
	buckets := stats.BuildTimeBuckets(filtered, win, now, a.customStart, a.customEnd)

	ui.Scroll(c).Grow(1).MinHeight(0).Children(func() {
		ui.Column(c).Padding(12, 16, 16, 16).Gap(14).Children(func() {
			a.renderWindowBar(c, now, deviceLabels, devIDByLabel, modelLabels, keyByLabel)
			a.renderKPIGrid(c, agg)

			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Text(c, "趋势与模型对比").FontSize(14).Bold()
				label := "收起图表"
				if !a.showCharts {
					label = "展开图表"
				}
				if ui.Button(c, label).Clicked() {
					a.showCharts = !a.showCharts
				}
			})

			if a.showCharts {
				ui.Grid(c).ColumnTracks(ui.Fr(3).Min(380), ui.Fr(2).Min(300)).Gap(12).Children(func() {
					a.renderTokenTrendCard(c, buckets)
					a.renderModelCompareCard(c, models)
				})
			}

			if a.showDeviceUI() && len(devices) > 0 {
				a.renderDeviceSummaryCard(c, devices)
			}

			a.renderModelSummaryCard(c, models)

			if len(filtered) == 0 {
				ui.Column(c).Padding(20).Center().Radius(8).Border(1, t.Border).Background(t.Surface).Children(func() {
					ui.Text(c, "当前时间窗口内暂无请求记录，可切换上方时间窗口查看历史数据。").TextColor(t.TextMuted)
				})
			}
		})
	})
}

func (a *App) renderWindowBar(c *ui.Context, now time.Time, deviceLabels []string, devIDByLabel map[string]string, modelLabels []string, keyByLabel map[string]string) {
	t := c.Theme()
	ui.Column(c).Padding(10, 12).Radius(8).Background(t.Surface).Border(1, t.Border).Gap(8).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(10).Wrap().Children(func() {
			ui.Text(c, "统计窗口:").FontSize(12).TextColor(t.TextMuted)
			if ui.Segmented(c, &a.windowIdx, model.WindowLabels...).Changed() {
				a.selectedBucketIdx = -1
			}
			ui.Text(c, windowRangeHint(a.currentWindow(), now, a.customStart, a.customEnd)).FontSize(12).TextColor(t.TextMuted).NoWrap()

			ui.Spacer(c)

			if a.showDeviceUI() {
				ui.Text(c, "设备:").FontSize(12).TextColor(t.TextMuted)
				if ui.Select(c, &a.overviewDeviceLabel, deviceLabels).Width(145).Changed() {
					a.overviewDeviceID = devIDByLabel[a.overviewDeviceLabel]
					a.selectedBucketIdx = -1
					a.deviceTableState.Choose(-1)
				}
			}

			ui.Text(c, "模型:").FontSize(12).TextColor(t.TextMuted)
			if ui.Select(c, &a.overviewModelLabel, modelLabels).Width(175).Changed() {
				a.overviewModelKey = keyByLabel[a.overviewModelLabel]
				a.selectedBucketIdx = -1
				a.modelTableState.Choose(-1)
			}
		})

		if a.currentWindow() == model.WindowCustom {
			ui.Row(c).AlignItems(ui.Center).Gap(10).Wrap().Children(func() {
				ui.Text(c, "开始时间:").FontSize(12).TextColor(t.TextMuted)
				if ui.DateInput(c, &a.customStart).Changed() {
					a.selectedBucketIdx = -1
				}
				if ui.TimeInput(c, &a.customStart).Changed() {
					a.selectedBucketIdx = -1
				}

				ui.Text(c, "结束时间:").FontSize(12).TextColor(t.TextMuted)
				if ui.DateInput(c, &a.customEnd).Changed() {
					a.selectedBucketIdx = -1
				}
				if ui.TimeInput(c, &a.customEnd).Changed() {
					a.selectedBucketIdx = -1
				}

				if a.customEnd.Truncate(time.Minute).Before(a.customStart.Truncate(time.Minute)) {
					ui.Text(c, "结束时间早于开始时间").FontSize(12).TextColor(t.Danger)
				}
			})
		}
	})
}

func (a *App) renderKPIGrid(c *ui.Context, agg model.Aggregate) {
	t := c.Theme()
	ui.Grid(c).Columns(3).Gap(10).Children(func() {
		// 1. Requests
		subReq := fmt.Sprintf("成功 %d · 中断 %d · 失败 %d · %d 会话",
			agg.OKCount, agg.InterruptedCount, agg.FailedCount, agg.SessionCount)
		kpiCard(c, "请求次数", fmtExactInt(int64(agg.TotalCount)), t.Text, subReq, nil)

		// 2. Input Token (with cache rate inside parentheses next to total token count)
		ui.Column(c).Padding(12, 14).Radius(8).Background(t.Surface).Border(1, t.Border).Gap(5).Children(func() {
			ui.Text(c, "输入 Token").FontSize(12).TextColor(t.TextMuted)
			ui.Row(c).Gap(6).AlignItems(ui.Baseline).Children(func() {
				ui.Text(c, fmtTokens(agg.TotalInput)).FontSize(23).Bold().TextColor(t.Text).SingleLine()
				if agg.HasCacheRate {
					ui.Textf(c, "(%s)", fmtPct(agg.CacheRate, true)).FontSize(15).Bold().
						TextColor(cacheColor(t, agg.CacheRate, true)).NoWrap()
				}
			})
			ui.Textf(c, "未缓存 %s · 缓存输入 %s", fmtTokens(agg.InputUncached), fmtTokens(agg.CacheRead)).
				FontSize(11).TextColor(t.TextMuted).SingleLine()
		})

		// 3. Output Token
		subOut := "单次均值 --"
		if agg.TotalCount > 0 {
			avgOut := agg.OutputTokens / int64(agg.TotalCount)
			subOut = fmt.Sprintf("单次均值 %s / 次", fmtTokens(avgOut))
		}
		kpiCard(c, "输出 Token", fmtTokens(agg.OutputTokens), t.Text, subOut, nil)

		// 4. Total Cost (calculated by official API pricing)
		hasCost := agg.PricedCount > 0 || agg.TotalCount == 0
		subCost := fmt.Sprintf("输入 %s · 缓存输入 %s · 输出 %s",
			fmtUSD(agg.InputCostUSD, hasCost),
			fmtUSD(agg.CacheInputCostUSD, hasCost),
			fmtUSD(agg.OutputCostUSD, hasCost))
		if agg.UnpricedCount > 0 {
			subCost += fmt.Sprintf(" · %d 条未定价", agg.UnpricedCount)
		}
		ui.Column(c).Padding(12, 14).Radius(8).Background(t.Surface).Border(1, t.Border).Gap(5).
			Tooltip("按模型官方 API 定价计算（美元）").
			Children(func() {
				ui.Text(c, "总金额").FontSize(12).TextColor(t.TextMuted)
				ui.Text(c, fmtUSD(agg.TotalCostUSD, hasCost)).FontSize(23).Bold().TextColor(t.Text).SingleLine()
				ui.Text(c, subCost).FontSize(11).TextColor(t.TextMuted).SingleLine()
			})

		// 5. Avg TTFT & Avg Total Duration
		ui.Column(c).Padding(12, 14).Radius(8).Background(t.Surface).Border(1, t.Border).Gap(6).Children(func() {
			ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "平均 TTFT / 耗时").FontSize(12).TextColor(t.TextMuted)
				ui.Textf(c, "P50 %s · P95 %s", fmtDur(agg.P50TTFT, agg.HasTTFT), fmtDur(agg.P95TTFT, agg.HasTTFT)).
					FontSize(11).TextColor(t.TextMuted)
			})
			ui.Row(c).Gap(16).AlignItems(ui.Baseline).Children(func() {
				ui.Column(c).Gap(2).Children(func() {
					ui.Text(c, fmtDur(agg.AvgTTFT, agg.HasTTFT)).FontSize(22).Bold().TextColor(ttftColor(t, agg.AvgTTFT, agg.HasTTFT))
					ui.Text(c, "TTFT").FontSize(11).TextColor(t.TextMuted)
				})
				ui.Column(c).Gap(2).Children(func() {
					ui.Text(c, fmtDur(agg.AvgTotalDur, agg.HasTotalDur)).FontSize(22).Bold().TextColor(durColor(t, agg.AvgTotalDur, agg.HasTotalDur))
					ui.Text(c, "耗时").FontSize(11).TextColor(t.TextMuted)
				})
			})
		})

		// 6. Avg Stream TPS & TPS
		modeHint := "Token 加权均值"
		if a.tpsMode == 1 {
			modeHint = "逐请求算术均值"
		}
		ui.Column(c).Padding(12, 14).Radius(8).Background(t.Surface).Border(1, t.Border).Gap(6).Children(func() {
			ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "平均流式TPS / TPS").FontSize(12).TextColor(t.TextMuted)
				ui.Text(c, modeHint).FontSize(11).TextColor(t.TextMuted)
			})
			ui.Row(c).Gap(16).AlignItems(ui.Baseline).Children(func() {
				ui.Column(c).Gap(2).Children(func() {
					ui.Text(c, fmtTPS(agg.AvgTPS, agg.HasTPS)).FontSize(22).Bold().TextColor(tpsColor(t, agg.AvgTPS, agg.HasTPS))
					ui.Text(c, "流式TPS").FontSize(11).TextColor(t.TextMuted)
				})
				ui.Column(c).Gap(2).Children(func() {
					ui.Text(c, fmtTPS(agg.AvgEffectiveTPS, agg.HasEffectiveTPS)).FontSize(22).Bold().TextColor(tpsColor(t, agg.AvgEffectiveTPS, agg.HasEffectiveTPS))
					ui.Text(c, "TPS").FontSize(11).TextColor(t.TextMuted)
				})
			})
		})
	})
}

func kpiCard(c *ui.Context, title, value string, valColor ui.Color, subtitle string, extra func()) {
	t := c.Theme()
	ui.Column(c).Padding(12, 14).Radius(8).Background(t.Surface).Border(1, t.Border).Gap(5).Children(func() {
		ui.Text(c, title).FontSize(12).TextColor(t.TextMuted)
		ui.Text(c, value).FontSize(23).Bold().TextColor(valColor).SingleLine()
		if extra != nil {
			extra()
		}
		ui.Text(c, subtitle).FontSize(11).TextColor(t.TextMuted).SingleLine()
	})
}

func (a *App) renderTokenTrendCard(c *ui.Context, buckets []model.TimeBucket) {
	t := c.Theme()
	ui.Column(c).Padding(12, 14).Radius(8).Background(t.Surface).Border(1, t.Border).Gap(8).Children(func() {
		ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Token 用量时间分布").FontSize(13).Bold()
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				legendDot(c, colorCacheRead, "缓存输入")
				legendDot(c, colorInputUncached, "输入")
				legendDot(c, colorOutput, "输出")
			})
		})

		if len(buckets) == 0 {
			ui.Column(c).Height(180).Center().Children(func() {
				ui.Text(c, "暂无趋势数据").TextColor(t.TextMuted)
			})
			return
		}

		labels := make([]string, len(buckets))
		maxTotal := 0.0
		for i, b := range buckets {
			labels[i] = b.Label
			tot := float64(b.CacheRead + b.InputUncached + b.OutputTokens)
			if tot > maxTotal {
				maxTotal = tot
			}
		}
		if maxTotal <= 0 {
			maxTotal = 1
		}

		x := chart.NewBand(labels...).Padding(0.22, 0.08)
		y := chart.NewLinear(0, maxTotal).Nice(4)
		y.Format = func(v float64) string {
			if v <= 0 {
				return "0"
			}
			return fmtTokens(int64(v))
		}
		yTicks := y.Ticks(4)
		allXTicks := x.Ticks()
		step := max(1, len(allXTicks)/8)
		var xTicks []chart.Tick
		for i, tk := range allXTicks {
			if i%step == 0 || i == len(allXTicks)-1 {
				xTicks = append(xTicks, tk)
			}
		}

		if a.selectedBucketIdx >= len(buckets) {
			a.selectedBucketIdx = -1
		}
		infoLine := "点击或悬停柱条查看该时段详细 Token 用量"
		if a.selectedBucketIdx >= 0 {
			b := buckets[a.selectedBucketIdx]
			infoLine = fmt.Sprintf("[%s] %d 次请求 · 缓存输入 %s · 输入 %s · 输出 %s",
				b.Label, b.Requests, fmtTokens(b.CacheRead), fmtTokens(b.InputUncached), fmtTokens(b.OutputTokens))
		}
		ui.Text(c, infoLine).FontSize(11).TextColor(t.TextMuted).SingleLine()

		axisLbl := func(_ chart.Side, tk chart.Tick) {
			ui.Text(c, tk.Label).NoWrap().FontSize(10).TextColor(t.TextMuted)
		}
		chart.Plot(c, chart.Axes{Left: yTicks, Bottom: xTicks, Label: axisLbl}, func(area ui.Element) {
			area.Draw(func(p *ui.Painter, r ui.Rect) {
				for _, tk := range yTicks {
					p.Line(r.X, chart.Y(r, tk.At), r.X+r.W, chart.Y(r, tk.At), 1, t.Border)
				}
			})
			for i, b := range buckets {
				band := x.Band(i)
				tip := fmt.Sprintf("%s (%d 请求)\n缓存输入: %s\n输入: %s\n输出: %s",
					b.Label, b.Requests, fmtTokens(b.CacheRead), fmtTokens(b.InputUncached), fmtTokens(b.OutputTokens))
				v0 := float64(b.CacheRead)
				v1 := v0 + float64(b.InputUncached)
				v2 := v1 + float64(b.OutputTokens)
				if v2 <= 0 {
					continue
				}
				dim := a.selectedBucketIdx >= 0 && a.selectedBucketIdx != i
				drawSeg := func(key string, lo, hi float64, col ui.Color) {
					if hi <= lo {
						return
					}
					if dim {
						col = col.Alpha(0.35)
					}
					el := chart.Rect(c.Key(key), band, y.Span(lo, hi)).Background(col).Radius(2).Tooltip(tip).Cursor(ui.CursorPointer)
					if el.Clicked() {
						if a.selectedBucketIdx == i {
							a.selectedBucketIdx = -1
						} else {
							a.selectedBucketIdx = i
						}
					}
				}
				drawSeg(fmt.Sprintf("c-%d", i), 0, v0, colorCacheRead)
				drawSeg(fmt.Sprintf("i-%d", i), v0, v1, colorInputUncached)
				drawSeg(fmt.Sprintf("o-%d", i), v1, v2, colorOutput)
			}
		}).Height(165).GapX(6).GapY(4)
	})
}

func (a *App) renderModelCompareCard(c *ui.Context, models []model.ModelSummary) {
	t := c.Theme()
	ui.Column(c).Padding(12, 14).Radius(8).Background(t.Surface).Border(1, t.Border).Gap(8).Children(func() {
		ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "模型横向对比").FontSize(13).Bold()
			ui.Segmented(c, &a.chartMetric, "Token", "金额", "流式TPS", "TPS", "TTFT")
		})

		if len(models) == 0 {
			ui.Column(c).Height(180).Center().Children(func() {
				ui.Text(c, "暂无模型数据").TextColor(t.TextMuted)
			})
			return
		}

		limit := min(len(models), 6)
		vals := make([]float64, limit)
		maxVal := 0.0
		for i := range limit {
			m := models[i]
			switch a.chartMetric {
			case 0:
				vals[i] = float64(m.Agg.TotalInput + m.Agg.OutputTokens)
			case 1:
				vals[i] = m.Agg.TotalCostUSD
			case 2:
				vals[i] = m.Agg.AvgTPS
			case 3:
				vals[i] = m.Agg.AvgEffectiveTPS
			case 4:
				vals[i] = m.Agg.AvgTTFT.Seconds()
			}
			if vals[i] > maxVal {
				maxVal = vals[i]
			}
		}
		if maxVal <= 0 {
			maxVal = 1
		}

		ui.Column(c).Gap(10).Grow(1).Justify(ui.Center).Children(func() {
			for i := range limit {
				m := models[i]
				col := modelPalette[i%len(modelPalette)]
				ratio := vals[i] / maxVal
				var valText string
				switch a.chartMetric {
				case 0:
					valText = fmtTokens(int64(vals[i]))
				case 1:
					valText = fmtUSD(m.Agg.TotalCostUSD, m.Agg.PricedCount > 0)
				case 2:
					valText = fmtTPS(m.Agg.AvgTPS, m.Agg.HasTPS)
				case 3:
					valText = fmtTPS(m.Agg.AvgEffectiveTPS, m.Agg.HasEffectiveTPS)
				case 4:
					valText = fmtDur(m.Agg.AvgTTFT, m.Agg.HasTTFT)
				}
				row := ui.Column(c).Gap(4).Cursor(ui.CursorPointer).Tooltip("点击查看该模型请求明细").Children(func() {
					ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
						ui.Text(c, m.DisplayName).FontSize(12).SingleLine()
						ui.Text(c, valText).FontSize(12).Bold().TextColor(col).NoWrap()
					})
					ui.Progress(c, ratio).TextColor(col).Height(7)
				})
				if row.Clicked() {
					a.openModelInRequests(m.Key, m.DisplayName)
				}
			}
		})
	})
}

func (a *App) renderDeviceSummaryCard(c *ui.Context, devices []model.DeviceSummary) {
	t := c.Theme()
	sorted := a.sortDeviceSummaries(devices)

	ui.Column(c).Padding(12, 14).Radius(8).Background(t.Surface).Border(1, t.Border).Gap(8).Children(func() {
		ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
			title := fmt.Sprintf("各设备使用汇总（共 %d 台设备，双击设备行查看请求）", len(sorted))
			ui.Text(c, title).FontSize(13).Bold()
			if a.deviceSelectedRow >= 0 && a.deviceSelectedRow < len(sorted) {
				sel := sorted[a.deviceSelectedRow]
				if ui.PrimaryButton(c, fmt.Sprintf("查看 %s 的请求", sel.DisplayName)).Clicked() {
					a.openDeviceInRequests(sel.DeviceID, sel.DisplayName)
				}
			}
		})

		cols := []ui.TableColumn{
			{ID: "device", Title: "设备", Width: 168, Sortable: true, Fixed: true},
			{ID: "reqs", Title: "请求数", Width: 68, Align: ui.End, Sortable: true, Fixed: true},
			{ID: "input", Title: "输入", Width: 72, Align: ui.End, Sortable: true, Fixed: true},
			{ID: "output", Title: "输出", Width: 72, Align: ui.End, Sortable: true, Fixed: true},
			{ID: "cache_input", Title: "缓存输入", Width: 82, Align: ui.End, Sortable: true, Fixed: true},
			{ID: "cache_rate", Title: "缓存率", Width: 70, Align: ui.End, Sortable: true, Fixed: true},
			{ID: "cost", Title: "金额", Width: 74, Align: ui.End, Sortable: true, Fixed: true},
			{ID: "ttft", Title: "TTFT", Width: 72, Align: ui.End, Sortable: true, Fixed: true},
			{ID: "duration", Title: "耗时", Width: 74, Align: ui.End, Sortable: true, Fixed: true},
			{ID: "stream_tps", Title: "流式TPS", Width: 82, Align: ui.End, Sortable: true, Fixed: true},
			{ID: "tps", Title: "TPS", Width: 74, Align: ui.End, Sortable: true, Fixed: true},
		}

		a.deviceTableState.Key = func(i int) any { return sorted[i].DeviceID }
		a.deviceTableState.Selected = &a.deviceSelectedRow
		a.deviceTableState.Sort = &a.deviceSort

		tableHeight := float32(max(110, min(260, 40+len(sorted)*34)))
		clickedSelectedRow := false
		tbl := ui.Table(c, &a.deviceTableState, cols, len(sorted), func(row, col int) {
			d := sorted[row]
			agg := d.Agg
			sel := row == a.deviceSelectedRow
			cell := ui.Row(c).FillWidth().Justify(cols[col].Align).Children(func() {
				switch col {
				case 0:
					ui.Text(c, d.DisplayName).Bold().TextColor(cellColor(t, sel, t.Text)).SingleLine()
				case 1:
					ui.Textf(c, "%d", agg.TotalCount).TextColor(cellColor(t, sel, t.Text)).NoWrap()
				case 2:
					ui.Text(c, fmtTokens(agg.TotalInput)).TextColor(cellColor(t, sel, t.Text)).NoWrap()
				case 3:
					ui.Text(c, fmtTokens(agg.OutputTokens)).TextColor(cellColor(t, sel, t.Text)).NoWrap()
				case 4:
					ui.Text(c, fmtTokens(agg.CacheRead)).TextColor(cellColor(t, sel, t.Text)).NoWrap()
				case 5:
					ui.Text(c, fmtPct(agg.CacheRate, agg.HasCacheRate)).TextColor(cellColor(t, sel, cacheColor(t, agg.CacheRate, agg.HasCacheRate))).Bold().NoWrap()
				case 6:
					ui.Text(c, fmtUSD(agg.TotalCostUSD, agg.PricedCount > 0)).TextColor(cellColor(t, sel, t.Text)).NoWrap()
				case 7:
					ui.Text(c, fmtDur(agg.AvgTTFT, agg.HasTTFT)).TextColor(cellColor(t, sel, ttftColor(t, agg.AvgTTFT, agg.HasTTFT))).NoWrap()
				case 8:
					ui.Text(c, fmtDur(agg.AvgTotalDur, agg.HasTotalDur)).TextColor(cellColor(t, sel, durColor(t, agg.AvgTotalDur, agg.HasTotalDur))).NoWrap()
				case 9:
					ui.Text(c, fmtTPS(agg.AvgTPS, agg.HasTPS)).TextColor(cellColor(t, sel, tpsColor(t, agg.AvgTPS, agg.HasTPS))).Bold().NoWrap()
				case 10:
					ui.Text(c, fmtTPS(agg.AvgEffectiveTPS, agg.HasEffectiveTPS)).TextColor(cellColor(t, sel, tpsColor(t, agg.AvgEffectiveTPS, agg.HasEffectiveTPS))).Bold().NoWrap()
				}
			})
			if cell.RowClicked() && sel {
				clickedSelectedRow = true
			}
		}).Height(tableHeight)

		if tbl.Submitted() && a.deviceSelectedRow >= 0 && a.deviceSelectedRow < len(sorted) {
			sel := sorted[a.deviceSelectedRow]
			a.openDeviceInRequests(sel.DeviceID, sel.DisplayName)
		} else if clickedSelectedRow {
			a.deviceTableState.Choose(-1)
		}
	})
}

func (a *App) sortDeviceSummaries(in []model.DeviceSummary) []model.DeviceSummary {
	out := slices.Clone(in)
	col := a.deviceSort.Column
	desc := a.deviceSort.Descending
	if col == "" {
		col = "total_tokens"
		desc = true
	}
	slices.SortStableFunc(out, func(x, y model.DeviceSummary) int {
		var d int
		switch col {
		case "device":
			d = strings.Compare(strings.ToLower(x.DisplayName), strings.ToLower(y.DisplayName))
		case "reqs":
			d = cmp.Compare(x.Agg.TotalCount, y.Agg.TotalCount)
		case "input":
			d = cmp.Compare(x.Agg.TotalInput, y.Agg.TotalInput)
		case "output":
			d = cmp.Compare(x.Agg.OutputTokens, y.Agg.OutputTokens)
		case "cache_input":
			d = cmp.Compare(x.Agg.CacheRead, y.Agg.CacheRead)
		case "cache_rate":
			d = cmp.Compare(x.Agg.CacheRate, y.Agg.CacheRate)
		case "cost":
			d = cmp.Compare(x.Agg.TotalCostUSD, y.Agg.TotalCostUSD)
		case "ttft":
			d = cmp.Compare(x.Agg.AvgTTFT, y.Agg.AvgTTFT)
		case "duration":
			d = cmp.Compare(x.Agg.AvgTotalDur, y.Agg.AvgTotalDur)
		case "stream_tps":
			d = cmp.Compare(x.Agg.AvgTPS, y.Agg.AvgTPS)
		case "tps":
			d = cmp.Compare(x.Agg.AvgEffectiveTPS, y.Agg.AvgEffectiveTPS)
		default:
			d = cmp.Compare(x.Agg.TotalInput+x.Agg.OutputTokens, y.Agg.TotalInput+y.Agg.OutputTokens)
		}
		if desc {
			d = -d
		}
		return d
	})
	return out
}

func (a *App) renderModelSummaryCard(c *ui.Context, models []model.ModelSummary) {
	t := c.Theme()
	sorted := a.sortModelSummaries(models)

	ui.Column(c).Padding(12, 14).Radius(8).Background(t.Surface).Border(1, t.Border).Gap(8).Children(func() {
		ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
			title := fmt.Sprintf("各模型使用明细（共 %d 个模型，双击模型行查看请求）", len(sorted))
			ui.Text(c, title).FontSize(13).Bold()
			if a.modelSelectedRow >= 0 && a.modelSelectedRow < len(sorted) {
				sel := sorted[a.modelSelectedRow]
				if ui.PrimaryButton(c, fmt.Sprintf("查看 %s 的请求", sel.DisplayName)).Clicked() {
					a.openModelInRequests(sel.Key, sel.DisplayName)
				}
			}
		})

		cols := []ui.TableColumn{
			{ID: "model", Title: "模型", Width: 168, Sortable: true, Fixed: true},
			{ID: "reqs", Title: "请求数", Width: 68, Align: ui.End, Sortable: true, Fixed: true},
			{ID: "input", Title: "输入", Width: 72, Align: ui.End, Sortable: true, Fixed: true},
			{ID: "output", Title: "输出", Width: 72, Align: ui.End, Sortable: true, Fixed: true},
			{ID: "cache_input", Title: "缓存输入", Width: 82, Align: ui.End, Sortable: true, Fixed: true},
			{ID: "cache_rate", Title: "缓存率", Width: 70, Align: ui.End, Sortable: true, Fixed: true},
			{ID: "cost", Title: "金额", Width: 74, Align: ui.End, Sortable: true, Fixed: true},
			{ID: "ttft", Title: "TTFT", Width: 72, Align: ui.End, Sortable: true, Fixed: true},
			{ID: "duration", Title: "耗时", Width: 74, Align: ui.End, Sortable: true, Fixed: true},
			{ID: "stream_tps", Title: "流式TPS", Width: 82, Align: ui.End, Sortable: true, Fixed: true},
			{ID: "tps", Title: "TPS", Width: 74, Align: ui.End, Sortable: true, Fixed: true},
		}

		a.modelTableState.Key = func(i int) any { return sorted[i].Key }
		a.modelTableState.Selected = &a.modelSelectedRow
		a.modelTableState.Sort = &a.modelSort

		tableHeight := float32(max(160, min(360, 40+len(sorted)*34)))
		clickedSelectedRow := false
		tbl := ui.Table(c, &a.modelTableState, cols, len(sorted), func(row, col int) {
			m := sorted[row]
			agg := m.Agg
			sel := row == a.modelSelectedRow
			cell := ui.Row(c).FillWidth().Justify(cols[col].Align).Children(func() {
				switch col {
				case 0:
					ui.Text(c, m.DisplayName).Bold().TextColor(cellColor(t, sel, t.Text)).SingleLine()
				case 1:
					ui.Textf(c, "%d", agg.TotalCount).TextColor(cellColor(t, sel, t.Text)).NoWrap()
				case 2:
					ui.Text(c, fmtTokens(agg.TotalInput)).TextColor(cellColor(t, sel, t.Text)).NoWrap()
				case 3:
					ui.Text(c, fmtTokens(agg.OutputTokens)).TextColor(cellColor(t, sel, t.Text)).NoWrap()
				case 4:
					ui.Text(c, fmtTokens(agg.CacheRead)).TextColor(cellColor(t, sel, t.Text)).NoWrap()
				case 5:
					ui.Text(c, fmtPct(agg.CacheRate, agg.HasCacheRate)).TextColor(cellColor(t, sel, cacheColor(t, agg.CacheRate, agg.HasCacheRate))).Bold().NoWrap()
				case 6:
					ui.Text(c, fmtUSD(agg.TotalCostUSD, agg.PricedCount > 0)).TextColor(cellColor(t, sel, t.Text)).NoWrap()
				case 7:
					ui.Text(c, fmtDur(agg.AvgTTFT, agg.HasTTFT)).TextColor(cellColor(t, sel, ttftColor(t, agg.AvgTTFT, agg.HasTTFT))).NoWrap()
				case 8:
					ui.Text(c, fmtDur(agg.AvgTotalDur, agg.HasTotalDur)).TextColor(cellColor(t, sel, durColor(t, agg.AvgTotalDur, agg.HasTotalDur))).NoWrap()
				case 9:
					ui.Text(c, fmtTPS(agg.AvgTPS, agg.HasTPS)).TextColor(cellColor(t, sel, tpsColor(t, agg.AvgTPS, agg.HasTPS))).Bold().NoWrap()
				case 10:
					ui.Text(c, fmtTPS(agg.AvgEffectiveTPS, agg.HasEffectiveTPS)).TextColor(cellColor(t, sel, tpsColor(t, agg.AvgEffectiveTPS, agg.HasEffectiveTPS))).Bold().NoWrap()
				}
			})
			if cell.RowClicked() && sel {
				clickedSelectedRow = true
			}
		}).Height(tableHeight)

		if tbl.Submitted() && a.modelSelectedRow >= 0 && a.modelSelectedRow < len(sorted) {
			sel := sorted[a.modelSelectedRow]
			a.openModelInRequests(sel.Key, sel.DisplayName)
		} else if clickedSelectedRow {
			a.modelTableState.Choose(-1)
		}
	})
}

func (a *App) sortModelSummaries(in []model.ModelSummary) []model.ModelSummary {
	out := slices.Clone(in)
	col := a.modelSort.Column
	desc := a.modelSort.Descending
	if col == "" {
		col = "total_tokens"
		desc = true
	}
	slices.SortStableFunc(out, func(x, y model.ModelSummary) int {
		var d int
		switch col {
		case "model":
			d = strings.Compare(strings.ToLower(x.DisplayName), strings.ToLower(y.DisplayName))
		case "reqs":
			d = cmp.Compare(x.Agg.TotalCount, y.Agg.TotalCount)
		case "input":
			d = cmp.Compare(x.Agg.TotalInput, y.Agg.TotalInput)
		case "output":
			d = cmp.Compare(x.Agg.OutputTokens, y.Agg.OutputTokens)
		case "cache_input":
			d = cmp.Compare(x.Agg.CacheRead, y.Agg.CacheRead)
		case "cache_rate":
			d = cmp.Compare(x.Agg.CacheRate, y.Agg.CacheRate)
		case "cost":
			d = cmp.Compare(x.Agg.TotalCostUSD, y.Agg.TotalCostUSD)
		case "ttft":
			d = cmp.Compare(x.Agg.AvgTTFT, y.Agg.AvgTTFT)
		case "duration":
			d = cmp.Compare(x.Agg.AvgTotalDur, y.Agg.AvgTotalDur)
		case "stream_tps":
			d = cmp.Compare(x.Agg.AvgTPS, y.Agg.AvgTPS)
		case "tps":
			d = cmp.Compare(x.Agg.AvgEffectiveTPS, y.Agg.AvgEffectiveTPS)
		default:
			d = cmp.Compare(x.Agg.TotalInput+x.Agg.OutputTokens, y.Agg.TotalInput+y.Agg.OutputTokens)
		}
		if desc {
			d = -d
		}
		return d
	})
	return out
}

func legendDot(c *ui.Context, col ui.Color, label string) {
	ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Size(8, 8).Radius(2).Background(col)
		ui.Text(c, label).FontSize(11).TextColor(c.Theme().TextMuted)
	})
}
