package view

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"agy-stats/internal/model"
	"agy-stats/internal/stats"
)

func (a *App) renderRequests(c *ui.Context) {
	t := c.Theme()

	scopeRecords := stats.FilterRecords(a.snap.Records, stats.FilterOptions{
		UseWindow:       false,
		IncludeSubagent: a.includeSubagent,
	})
	deviceLabels, devIDByLabel := a.allDeviceOptions(scopeRecords)
	if _, ok := devIDByLabel[a.reqDeviceLabel]; !ok {
		a.reqDeviceLabel = allDevicesLabel
		a.reqDeviceID = ""
	}
	modelLabels, keyByLabel := a.allModelOptions(scopeRecords)
	if _, ok := keyByLabel[a.reqModelLabel]; !ok {
		a.reqModelLabel = allModelsLabel
		a.reqModelKey = ""
	}

	statusIdx := slices.Index(statusFilterLabels, a.reqStatusLabel)
	if statusIdx < 0 {
		statusIdx = 0
		a.reqStatusLabel = statusFilterLabels[0]
	}

	// Lazily filter, paginate, and hydrate extended details only for the active page.
	a.ensureRequestPageLoaded(statusIdx)
	agg := a.reqFilteredAgg

	ui.Column(c).Grow(1).MinHeight(0).Padding(10, 16, 12, 16).Gap(8).Children(func() {
		// Filter toolbar
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(10).Wrap().Children(func() {
			if a.showDeviceUI() {
				ui.Text(c, "设备:").FontSize(12).TextColor(t.TextMuted)
				if ui.Select(c, &a.reqDeviceLabel, deviceLabels).Width(145).Changed() {
					a.reqDeviceID = devIDByLabel[a.reqDeviceLabel]
					a.resetRequestPage()
				}
			}

			ui.Text(c, "模型:").FontSize(12).TextColor(t.TextMuted)
			if ui.Select(c, &a.reqModelLabel, modelLabels).Width(185).Changed() {
				a.reqModelKey = keyByLabel[a.reqModelLabel]
				a.resetRequestPage()
			}

			if ui.Select(c, &a.reqStatusLabel, statusFilterLabels).Width(155).Changed() {
				a.resetRequestPage()
			}
			if ui.SearchField(c, &a.reqSearch).Width(240).Changed() {
				a.resetRequestPage()
			}

			ui.Spacer(c)

			ui.Toggle(c, &a.reqDetailOpen, "显示详情").Tooltip("开关右侧详情浮层（关闭后单击行不会自动弹出，双击行仍可打开）")
			if ui.Button(c, "导出 CSV").Clicked() {
				a.exportFilteredCSV(a.reqFilteredAll)
			}
		})

		// Summary bar for the current filtered request set
		ui.Row(c).Shrink(0).Padding(8, 12).Radius(6).Background(t.Surface).Border(1, t.Border).Gap(16).Wrap().AlignItems(ui.Center).Children(func() {
			summaryItem(c, "筛选请求", fmt.Sprintf("%d 条", agg.TotalCount), t.Text)
			summaryItem(c, "输入", fmtTokens(agg.TotalInput), t.Text)
			summaryItem(c, "输出", fmtTokens(agg.OutputTokens), t.Text)
			summaryItem(c, "缓存输入", fmtTokens(agg.CacheRead), t.Text)
			summaryItem(c, "缓存率", fmtPct(agg.CacheRate, agg.HasCacheRate), cacheColor(t, agg.CacheRate, agg.HasCacheRate))
			summaryItem(c, "金额", fmtUSD(agg.TotalCostUSD, agg.PricedCount > 0 || agg.TotalCount == 0), t.Text)
			summaryItem(c, "平均 TTFT", fmtDur(agg.AvgTTFT, agg.HasTTFT), ttftColor(t, agg.AvgTTFT, agg.HasTTFT))
			summaryItem(c, "平均耗时", fmtDur(agg.AvgTotalDur, agg.HasTotalDur), durColor(t, agg.AvgTotalDur, agg.HasTotalDur))
			summaryItem(c, "流式TPS", fmtTPS(agg.AvgTPS, agg.HasTPS), tpsColor(t, agg.AvgTPS, agg.HasTPS))
			summaryItem(c, "TPS", fmtTPS(agg.AvgEffectiveTPS, agg.HasEffectiveTPS), tpsColor(t, agg.AvgEffectiveTPS, agg.HasEffectiveTPS))
		})

		// Full-width table + floating detail overlay (does not affect table width) + bottom pagination bar
		a.renderRequestListPane(c)
	})
}

func (a *App) renderRequestListPane(c *ui.Context) {
	t := c.Theme()
	rows := a.reqPageRows

	ui.Column(c).Grow(1).MinHeight(0).Gap(8).Children(func() {
		// Table area host: table always occupies 100% width; detail drawer floats above on the right.
		ui.Column(c).Grow(1).MinHeight(0).Children(func() {
			a.renderRequestTable(c, rows)

			if a.reqDetailOpen {
				var sel *model.RequestRecord
				if a.reqSelectedRow >= 0 && a.reqSelectedRow < len(rows) {
					r := rows[a.reqSelectedRow]
					sel = &r
				}
				a.renderRequestDetailOverlay(c, sel)
			}
		})

		// Pagination bar fixed at the bottom (never covered by the floating detail drawer)
		ui.Row(c).Shrink(0).Padding(6, 10).Radius(6).Background(t.Surface).Border(1, t.Border).AlignItems(ui.Center).Gap(10).Wrap().Children(func() {
			ui.Text(c, "每页").FontSize(12).TextColor(t.TextMuted)
			if ui.Select(c, &a.reqPageSizeLabel, pageSizeLabels).Width(76).Changed() {
				a.resetRequestPage()
			}
			ui.Text(c, "条").FontSize(12).TextColor(t.TextMuted)

			ui.Textf(c, "共 %d 条 · 第 %d / %d 页", a.reqTotalCount, a.reqPage, a.reqTotalPages).
				FontSize(12).TextColor(t.TextMuted)

			ui.Spacer(c)

			atFirst := a.reqPage <= 1
			atLast := a.reqPage >= a.reqTotalPages

			if ui.Button(c, "首页").Disabled(atFirst).Clicked() {
				a.goToRequestPage(1)
			}
			if ui.Button(c, "上一页").Disabled(atFirst).Clicked() {
				a.goToRequestPage(a.reqPage - 1)
			}
			if ui.Button(c, "下一页").Disabled(atLast).Clicked() {
				a.goToRequestPage(a.reqPage + 1)
			}
			if ui.Button(c, "末页").Disabled(atLast).Clicked() {
				a.goToRequestPage(a.reqTotalPages)
			}
		})
	})
}

func (a *App) renderRequestTable(c *ui.Context, rows []model.RequestRecord) {
	t := c.Theme()
	showDev := a.showDeviceUI()
	cols := []ui.TableColumn{
		{ID: "time", Title: "时间", Width: 114, Sortable: true, Fixed: true},
	}
	if showDev {
		cols = append(cols, ui.TableColumn{ID: "device", Title: "设备", Width: 96, Sortable: true, Fixed: true})
	}
	cols = append(cols,
		ui.TableColumn{ID: "model", Title: "模型", Width: 162, Sortable: true, Fixed: true},
		ui.TableColumn{ID: "input", Title: "输入", Width: 64, Align: ui.End, Sortable: true, Fixed: true},
		ui.TableColumn{ID: "output", Title: "输出", Width: 62, Align: ui.End, Sortable: true, Fixed: true},
		ui.TableColumn{ID: "cache_input", Title: "缓存输入", Width: 76, Align: ui.End, Sortable: true, Fixed: true},
		ui.TableColumn{ID: "cache_rate", Title: "缓存率", Width: 66, Align: ui.End, Sortable: true, Fixed: true},
		ui.TableColumn{ID: "cost", Title: "金额", Width: 68, Align: ui.End, Sortable: true, Fixed: true},
		ui.TableColumn{ID: "ttft", Title: "TTFT", Width: 66, Align: ui.End, Sortable: true, Fixed: true},
		ui.TableColumn{ID: "duration", Title: "耗时", Width: 72, Align: ui.End, Sortable: true, Fixed: true},
		ui.TableColumn{ID: "stream_tps", Title: "流式TPS", Width: 78, Align: ui.End, Sortable: true, Fixed: true},
		ui.TableColumn{ID: "tps", Title: "TPS", Width: 68, Align: ui.End, Sortable: true, Fixed: true},
		ui.TableColumn{ID: "status", Title: "状态", Width: 64, Align: ui.Center, Sortable: true, Fixed: true},
	)

	a.reqTableState.Key = func(i int) any { return rows[i].ID }
	a.reqTableState.Selected = &a.reqSelectedRow
	a.reqTableState.Sort = &a.reqSort
	a.reqTableState.KeepOffset = true

	ui.Column(c).Grow(1).MinHeight(0).Radius(8).Border(1, t.Border).Background(t.Background).Children(func() {
		if len(rows) == 0 {
			ui.Column(c).Grow(1).MinHeight(0).Center().Children(func() {
				ui.Text(c, "没有符合筛选条件的请求记录").TextColor(t.TextMuted)
			})
			return
		}
		clickedSelectedRow := false
		tbl := ui.Table(c, &a.reqTableState, cols, len(rows), func(row, col int) {
			r := rows[row]
			sel := row == a.reqSelectedRow
			colID := cols[col].ID
			cell := ui.Row(c).FillWidth().Justify(cols[col].Align).Children(func() {
				switch colID {
				case "time":
					ui.Text(c, r.Timestamp.Format("01-02 15:04:05")).FontSize(12).TextColor(cellColor(t, sel, t.Text)).NoWrap()
				case "device":
					ui.Text(c, r.DeviceDisplay()).FontSize(12).TextColor(cellColor(t, sel, t.Text)).SingleLine()
				case "model":
					ui.Text(c, r.ModelDisplay()).FontSize(12).TextColor(cellColor(t, sel, t.Text)).SingleLine()
				case "input":
					ui.Text(c, fmtTokens(r.TotalInput())).FontSize(12).TextColor(cellColor(t, sel, t.Text)).NoWrap()
				case "output":
					ui.Text(c, fmtTokens(r.OutputTokens)).FontSize(12).TextColor(cellColor(t, sel, t.Text)).NoWrap()
				case "cache_input":
					ui.Text(c, fmtTokens(r.CacheRead)).FontSize(12).TextColor(cellColor(t, sel, t.Text)).NoWrap()
				case "cache_rate":
					cr, ok := r.CacheRate()
					ui.Text(c, fmtPct(cr, ok)).FontSize(12).TextColor(cellColor(t, sel, cacheColor(t, cr, ok))).Bold().NoWrap()
				case "cost":
					cost, ok := stats.ComputeRecordCost(r)
					ui.Text(c, fmtUSD(cost.TotalUSD, ok)).FontSize(12).TextColor(cellColor(t, sel, t.Text)).NoWrap()
				case "ttft":
					ui.Text(c, fmtDur(r.TTFT, r.TTFT > 0)).FontSize(12).TextColor(cellColor(t, sel, ttftColor(t, r.TTFT, r.TTFT > 0))).NoWrap()
				case "duration":
					dur := r.TotalDur()
					ui.Text(c, fmtDur(dur, dur > 0)).FontSize(12).TextColor(cellColor(t, sel, durColor(t, dur, dur > 0))).NoWrap()
				case "stream_tps":
					tps, ok := r.TPS()
					ui.Text(c, fmtTPS(tps, ok)).FontSize(12).TextColor(cellColor(t, sel, tpsColor(t, tps, ok))).Bold().NoWrap()
				case "tps":
					etps, ok := r.EffectiveTPS()
					ui.Text(c, fmtTPS(etps, ok)).FontSize(12).TextColor(cellColor(t, sel, tpsColor(t, etps, ok))).Bold().NoWrap()
				case "status":
					ui.Text(c, "● "+r.Status.Label()).FontSize(12).TextColor(cellColor(t, sel, statusColor(t, r.Status))).NoWrap()
				}
			})
			if cell.RowClicked() && sel {
				clickedSelectedRow = true
			}
		}).Grow(1).MinHeight(0)

		if tbl.Submitted() && a.reqSelectedRow >= 0 {
			a.reqDetailOpen = true
		} else if clickedSelectedRow {
			a.reqTableState.Choose(-1)
		}
	})
}

func (a *App) renderRequestDetailOverlay(c *ui.Context, r *model.RequestRecord) {
	t := c.Theme()
	ui.Column(c).
		Absolute().
		Top(8).
		Right(8).
		Bottom(8).
		Width(360).
		ZIndex(20).
		Radius(10).
		Border(1, t.Border).
		Background(t.Surface).
		Shadow(-6, 4, 20, 0, ui.RGBA(0, 0, 0, 0.18)).
		OnClick(func() {}).
		Children(func() {
			// Pinned overlay header
			hdr := ui.Row(c).Shrink(0).Padding(10, 14).AlignItems(ui.Center).Justify(ui.SpaceBetween).DragWindow()
			_ = hdr.WindowDoubleClicked()
			hdr.Children(func() {
				ui.Text(c, "请求详情").FontSize(14).Bold()
				if ui.Button(c, "关闭").Tooltip("关闭详情浮层 (Esc)").Clicked() {
					a.reqDetailOpen = false
				}
			})
			ui.Divider(c)

			// Scrollable overlay body
			ui.Scroll(c).Grow(1).MinHeight(0).Children(func() {
				ui.Column(c).Padding(12, 14).Gap(10).Children(func() {
					if r == nil {
						ui.Text(c, "点击列表中的任意一条请求，可查看完整时间轴、Token 详情与会话来源。").FontSize(12).TextColor(t.TextMuted)
						return
					}

					ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
						ui.Badge(c, r.Status.Label()).Background(statusColor(t, r.Status)).TextColor(t.AccentText)
						if r.IsSubagent {
							ui.Badge(c, "Subagent")
						}
						ui.Text(c, r.ModelDisplay()).FontSize(12).Bold()
					})

					ui.Divider(c)
					detailSectionTitle(c, "Token 与金额")
					detailRow(c, "输入", fmtExactInt(r.TotalInput()))
					detailRow(c, "  未缓存", fmtExactInt(r.InputUncached))
					cr, hasCR := r.CacheRate()
					detailRow(c, "  缓存输入", fmt.Sprintf("%s (%s)", fmtExactInt(r.CacheRead), fmtPct(cr, hasCR)))
					if r.CacheCreation > 0 {
						detailRow(c, "  缓存写入", fmtExactInt(r.CacheCreation))
					}
					detailRow(c, "输出", fmtExactInt(r.OutputTokens))
					if cost, ok := stats.ComputeRecordCost(*r); ok {
						detailRow(c, "金额（API 估算）", fmtUSD(cost.TotalUSD, true))
					}
					if r.ContextSize > 0 {
						ctxStr := fmtTokens(r.ContextSize)
						if r.ContextLimit > 0 {
							ctxStr = fmt.Sprintf("%s / %s (%.1f%%)",
								fmtTokens(r.ContextSize), fmtTokens(r.ContextLimit),
								float64(r.ContextSize)/float64(r.ContextLimit)*100)
						}
						detailRow(c, "上下文占用", ctxStr)
					}

					ui.Divider(c)
					detailSectionTitle(c, "耗时与吞吐")
					detailRow(c, "发起时间", r.Timestamp.Format("2006-01-02 15:04:05.000"))
					if !r.FirstTokenAt.IsZero() {
						detailRow(c, "首字到达", r.FirstTokenAt.Format("15:04:05.000"))
					}
					if !r.CompletedAt.IsZero() {
						detailRow(c, "响应完成", r.CompletedAt.Format("15:04:05.000"))
					}
					detailRow(c, "TTFT", fmtDur(r.TTFT, r.TTFT > 0))
					detailRow(c, "生成耗时", fmtDur(r.StreamDur, r.StreamDur > 0))
					detailRow(c, "耗时", fmtDur(r.TotalDur(), r.TotalDur() > 0))
					tps, okTPS := r.TPS()
					etps, okETPS := r.EffectiveTPS()
					detailRow(c, "流式TPS", fmtTPS(tps, okTPS))
					detailRow(c, "TPS", fmtTPS(etps, okETPS))

					ui.Divider(c)
					detailSectionTitle(c, "会话与标识")
					if r.DeviceID != "" || r.DeviceName != "" {
						detailRow(c, "所属设备", r.DeviceDisplay())
					}
					title := r.ConversationTitle
					if title == "" {
						title = "(无标题)"
					}
					detailRow(c, "所属会话", title)
					if r.Workspace != "" {
						detailRow(c, "工作区", r.Workspace)
					}
					detailRow(c, "基础模型 ID", r.ModelBase)
					if r.ResponseID != "" {
						ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(6).Children(func() {
							ui.Text(c, "Response ID").FontSize(11).TextColor(t.TextMuted)
							if ui.Button(c, "复制").Clicked() {
								c.Services().WriteClipboard(r.ResponseID)
							}
						})
						ui.Text(c, r.ResponseID).FontSize(11).TextColor(t.TextMuted)
					}
					if r.RequestID != "" {
						detailRow(c, "Request ID", r.RequestID)
					}

					if r.ErrorMsg != "" {
						ui.Divider(c)
						detailSectionTitle(c, "错误信息")
						ui.Column(c).Padding(8).Radius(6).Background(t.Danger.Alpha(0.10)).Border(1, t.Danger.Alpha(0.4)).Children(func() {
							ui.Text(c, r.ErrorMsg).FontSize(11).TextColor(t.Danger)
						})
					}
				})
			})
		})
}

func detailSectionTitle(c *ui.Context, title string) {
	ui.Text(c, title).FontSize(12).Bold().TextColor(c.Theme().TextMuted)
}

func detailRow(c *ui.Context, k, v string) {
	t := c.Theme()
	ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Start).Gap(8).Children(func() {
		ui.Text(c, k).FontSize(12).TextColor(t.TextMuted).NoWrap()
		ui.Text(c, v).FontSize(12).TextColor(t.Text)
	})
}

func summaryItem(c *ui.Context, label, val string, col ui.Color) {
	t := c.Theme()
	ui.Row(c).Gap(5).AlignItems(ui.Baseline).Children(func() {
		ui.Text(c, label+":").FontSize(11).TextColor(t.TextMuted)
		ui.Text(c, val).FontSize(12).Bold().TextColor(col)
	})
}

func (a *App) sortRequests(in []model.RequestRecord) []model.RequestRecord {
	out := slices.Clone(in)
	col := a.reqSort.Column
	desc := a.reqSort.Descending
	if col == "" {
		col = "time"
		desc = true
	}
	slices.SortStableFunc(out, func(x, y model.RequestRecord) int {
		var d int
		switch col {
		case "time":
			d = x.Timestamp.Compare(y.Timestamp)
			if d == 0 {
				d = cmp.Compare(x.GenIdx, y.GenIdx)
			}
		case "device":
			d = strings.Compare(strings.ToLower(x.DeviceDisplay()), strings.ToLower(y.DeviceDisplay()))
		case "model":
			d = strings.Compare(strings.ToLower(x.ModelDisplay()), strings.ToLower(y.ModelDisplay()))
		case "input":
			d = cmp.Compare(x.TotalInput(), y.TotalInput())
		case "output":
			d = cmp.Compare(x.OutputTokens, y.OutputTokens)
		case "cache_input":
			d = cmp.Compare(x.CacheRead, y.CacheRead)
		case "cache_rate":
			rx, _ := x.CacheRate()
			ry, _ := y.CacheRate()
			d = cmp.Compare(rx, ry)
		case "cost":
			cx, _ := stats.ComputeRecordCost(x)
			cy, _ := stats.ComputeRecordCost(y)
			d = cmp.Compare(cx.TotalUSD, cy.TotalUSD)
		case "ttft":
			d = cmp.Compare(x.TTFT, y.TTFT)
		case "duration":
			d = cmp.Compare(x.TotalDur(), y.TotalDur())
		case "stream_tps":
			tx, _ := x.TPS()
			ty, _ := y.TPS()
			d = cmp.Compare(tx, ty)
		case "tps":
			ex, _ := x.EffectiveTPS()
			ey, _ := y.EffectiveTPS()
			d = cmp.Compare(ex, ey)
		case "status":
			d = cmp.Compare(x.Status, y.Status)
		default:
			d = x.Timestamp.Compare(y.Timestamp)
		}
		if desc {
			d = -d
		}
		return d
	})
	return out
}
