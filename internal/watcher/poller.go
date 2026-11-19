package watcher

import (
	"context"
	"sync"
	"time"

	"agy-stats/internal/model"
	"agy-stats/internal/source"
	"agy-stats/internal/syncclient"
)

// Poller runs incremental local store syncs in the background and, when a
// syncclient.Manager is attached, coordinates non-blocking remote push/pull
// with automatic backoff when offline.
type Poller struct {
	store      *source.Store
	syncMgr    *syncclient.Manager
	onSnapshot func(*model.Snapshot)

	mu            sync.Mutex
	interval      time.Duration
	lastLocalSnap *model.Snapshot
	lastLocalRev  uint64
	trigger       chan struct{}
	remoteTrigger chan struct{}
	ctx           context.Context
	cancel        context.CancelFunc
	stopped       bool
}

func NewPoller(store *source.Store, syncMgr *syncclient.Manager, interval time.Duration, onSnapshot func(*model.Snapshot)) *Poller {
	ctx, cancel := context.WithCancel(context.Background())
	return &Poller{
		store:         store,
		syncMgr:       syncMgr,
		onSnapshot:    onSnapshot,
		interval:      interval,
		trigger:       make(chan struct{}, 1),
		remoteTrigger: make(chan struct{}, 1),
		ctx:           ctx,
		cancel:        cancel,
	}
}

func (p *Poller) Start() {
	go p.loop()
	if p.syncMgr != nil {
		go p.remoteLoop()
	}
}

func (p *Poller) TriggerNow() {
	select {
	case p.trigger <- struct{}{}:
	default:
	}
	p.triggerRemote()
}

func (p *Poller) triggerRemote() {
	if p.syncMgr == nil {
		return
	}
	select {
	case p.remoteTrigger <- struct{}{}:
	default:
	}
}

func (p *Poller) SetInterval(d time.Duration) {
	p.mu.Lock()
	p.interval = d
	p.mu.Unlock()
	p.TriggerNow()
}

func (p *Poller) SetDataDir(dir string) {
	p.store.SetDataDir(dir)
	p.TriggerNow()
}

// ApplySyncConfig hot-reloads multi-device sync settings and triggers an immediate sync.
func (p *Poller) ApplySyncConfig(cfg syncclient.Config) {
	if p.syncMgr != nil {
		p.syncMgr.UpdateConfig(cfg)
	}
	if cfg.DataDir != "" && cfg.DataDir != p.store.DataDir() {
		p.store.SetDataDir(cfg.DataDir)
	}
	p.emitCurrent()
	p.TriggerNow()
}

func (p *Poller) Stop() {
	p.mu.Lock()
	if !p.stopped {
		p.stopped = true
		p.cancel()
	}
	p.mu.Unlock()
}

func (p *Poller) currentInterval() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.interval
}

func (p *Poller) loop() {
	p.syncLocalOnce()
	for {
		d := p.currentInterval()
		if d <= 0 {
			select {
			case <-p.ctx.Done():
				return
			case <-p.trigger:
				p.syncLocalOnce()
			}
			continue
		}
		timer := time.NewTimer(d)
		select {
		case <-p.ctx.Done():
			timer.Stop()
			return
		case <-p.trigger:
			timer.Stop()
			p.syncLocalOnce()
		case <-timer.C:
			p.syncLocalOnce()
		}
	}
}

func (p *Poller) syncLocalOnce() {
	snap, _ := p.store.Sync()
	if snap == nil {
		return
	}
	p.mu.Lock()
	revChanged := snap.Revision != p.lastLocalRev || p.lastLocalSnap == nil
	p.lastLocalSnap = snap
	p.lastLocalRev = snap.Revision
	p.mu.Unlock()

	p.emitMerged(snap)
	if revChanged {
		p.triggerRemote()
	}
}

func (p *Poller) remoteLoop() {
	const baseInterval = 15 * time.Second
	backoff := baseInterval

	// Wait briefly for the first local scan to populate lastLocalSnap before syncing.
	select {
	case <-p.ctx.Done():
		return
	case <-p.remoteTrigger:
	case <-time.After(800 * time.Millisecond):
	}

	for {
		if p.syncMgr.Enabled() {
			localSnap := p.getLastLocalSnap()
			if localSnap != nil {
				syncCtx, cancel := context.WithTimeout(p.ctx, 15*time.Second)
				_, err := p.syncMgr.Sync(syncCtx, localSnap.Records)
				cancel()
				if err != nil {
					if backoff < 60*time.Second {
						backoff *= 2
						if backoff > 60*time.Second {
							backoff = 60 * time.Second
						}
					}
				} else {
					backoff = baseInterval
				}
				p.emitCurrent()
			}
		} else {
			backoff = baseInterval
		}

		timer := time.NewTimer(backoff)
		select {
		case <-p.ctx.Done():
			timer.Stop()
			return
		case <-p.remoteTrigger:
			timer.Stop()
			backoff = baseInterval
		case <-timer.C:
		}
	}
}

func (p *Poller) getLastLocalSnap() *model.Snapshot {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastLocalSnap
}

func (p *Poller) emitCurrent() {
	if snap := p.getLastLocalSnap(); snap != nil {
		p.emitMerged(snap)
	}
}

func (p *Poller) emitMerged(localSnap *model.Snapshot) {
	if localSnap == nil || p.onSnapshot == nil {
		return
	}
	out := localSnap
	if p.syncMgr != nil {
		out = p.syncMgr.MergeSnapshot(localSnap)
	}
	p.onSnapshot(out)
}
