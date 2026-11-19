package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"agy-stats/internal/model"
	"agy-stats/internal/source"
	"agy-stats/internal/syncclient"
	"agy-stats/internal/view"
	"agy-stats/internal/watcher"
)

func main() {
	cfgPath := syncclient.DefaultConfigPath()
	cfg := syncclient.LoadConfig(cfgPath, source.DefaultDataDir())

	store := source.NewStore(cfg.DataDir)
	syncMgr := syncclient.NewManager(cfg, syncclient.DefaultMirrorCachePath())

	var (
		win    *mygo.Window
		poller *watcher.Poller
		app    *view.App
	)

	actions := view.Actions{
		TriggerRefresh: func() {
			if poller != nil {
				poller.TriggerNow()
			}
		},
		SetInterval: func(d time.Duration) {
			if poller != nil {
				poller.SetInterval(d)
			}
		},
		SetDataDir: func(dir string) {
			if poller != nil {
				poller.SetDataDir(dir)
			}
		},
		PickDataDir: func() (string, error) {
			paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
				Parent:      win,
				Title:       "选择 Antigravity CLI 数据目录",
				DefaultPath: store.DataDir(),
				Directory:   true,
			})
			if err != nil || len(paths) == 0 {
				return "", err
			}
			return paths[0], nil
		},
		SaveCSVDialog: func(defaultName string) (string, error) {
			return mygo.Dialog.Save(mygo.SaveDialogOptions{
				Parent:      win,
				Title:       "导出请求明细为 CSV",
				DefaultPath: defaultName,
				Filters: []mygo.FileFilter{
					{Name: "CSV 文件", Extensions: []string{"csv"}},
				},
			})
		},
		HydratePageDetails: store.HydratePageDetails,
		SaveConfig: func(next syncclient.Config) {
			next.Normalize(source.DefaultDataDir())
			_ = syncclient.SaveConfig(cfgPath, next)
			if poller != nil {
				poller.ApplySyncConfig(next)
			}
		},
		TestSyncServer: func(serverURL, token string) (string, error) {
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer cancel()
			h, err := syncclient.TestConnection(ctx, serverURL, token)
			if err != nil {
				return "", err
			}
			name := h.ServerName
			if name == "" {
				name = "服务端"
			}
			return fmt.Sprintf("连接成功 (%s · %d 台设备 · %d 条请求)", name, h.DeviceCount, h.TotalRecords), nil
		},
		MinimizeWindow: func() {
			if win != nil && !win.IsDestroyed() {
				win.Minimize()
			}
		},
		CloseWindow: func() {
			if win != nil && !win.IsDestroyed() {
				win.Close()
			}
		},
	}

	app = view.NewApp(cfg.DataDir, actions)
	app.ApplyConfig(cfg)
	if cached := store.LoadDiskCache(); cached != nil {
		app.SetSnapshot(syncMgr.MergeSnapshot(cached))
	}

	mygo.App.WhenReady(func() {
		win = mygo.NewWindow(mygo.WindowOptions{
			Title:             "Antigravity CLI 用量统计",
			Width:             1280,
			Height:            820,
			MinWidth:          960,
			MinHeight:         640,
			TitleBarStyle:     mygo.TitleBarHidden,
			HideWindowButtons: true,
			StateKey:          "agy-stats-main",
			Content:           ui.View(app.View),
		})

		poller = watcher.NewPoller(store, syncMgr, refreshModeToDuration(cfg.RefreshMode), func(snap *model.Snapshot) {
			if win != nil && !win.IsDestroyed() {
				win.Update(func() {
					app.SetSnapshot(snap)
				})
			}
		})

		win.OnClose(func(_ *mygo.CloseEvent) {
			poller.Stop()
		})

		poller.Start()
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

func refreshModeToDuration(mode int) time.Duration {
	switch mode {
	case 0:
		return 2 * time.Second
	case 1:
		return 5 * time.Second
	case 2:
		return 10 * time.Second
	case 3:
		return 0
	default:
		return 5 * time.Second
	}
}
