package syncclient

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/gob"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"agy-stats/internal/model"
	"agy-stats/internal/source"
	"agy-stats/internal/syncproto"
)

const mirrorCacheVersion = 1

type mirrorCachePayload struct {
	Version       int
	ServerURL     string
	DeviceID      string
	LastSeq       int64
	SyncedHashes  map[string]uint64
	RemoteRecords map[string]model.RequestRecord
	Devices       map[string]model.DeviceInfo
	LastSyncAt    time.Time
}

// Manager coordinates incremental push/pull against the aggregation server
// and merges remote records with local real-time snapshots.
type Manager struct {
	mu         sync.Mutex
	cfg        Config
	mirrorPath string
	httpClient *http.Client

	lastSeq        int64
	deviceSynced   bool
	syncedHashes   map[string]uint64
	remoteRecords  map[string]model.RequestRecord
	devices        map[string]model.DeviceInfo
	status         model.SyncStatus
	mergeRevision  uint64
}

func NewManager(cfg Config, mirrorPath string) *Manager {
	cfg.Normalize("")
	m := &Manager{
		cfg:        cfg,
		mirrorPath: mirrorPath,
		httpClient: &http.Client{Timeout: 10 * time.Second},
		syncedHashes:  make(map[string]uint64),
		remoteRecords: make(map[string]model.RequestRecord),
		devices:       make(map[string]model.DeviceInfo),
		status: model.SyncStatus{
			Enabled:   cfg.SyncEnabled && cfg.ServerURL != "",
			ServerURL: cfg.ServerURL,
		},
	}
	m.loadMirrorLocked()
	return m
}

func (m *Manager) Config() Config {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

func (m *Manager) Enabled() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg.SyncEnabled && m.cfg.ServerURL != ""
}

// UpdateConfig hot-reloads sync settings. Changing ServerURL resets the remote mirror;
// changing DeviceName or SyncMetadata schedules a metadata re-push.
func (m *Manager) UpdateConfig(next Config) {
	next.Normalize(m.cfg.DataDir)
	m.mu.Lock()
	defer m.mu.Unlock()

	urlChanged := next.ServerURL != m.cfg.ServerURL
	metaChanged := next.SyncMetadata != m.cfg.SyncMetadata || next.DeviceID != m.cfg.DeviceID
	nameChanged := next.DeviceName != m.cfg.DeviceName

	m.cfg = next
	if urlChanged {
		m.lastSeq = 0
		m.deviceSynced = false
		m.syncedHashes = make(map[string]uint64)
		m.remoteRecords = make(map[string]model.RequestRecord)
		m.devices = make(map[string]model.DeviceInfo)
		m.status.LastSyncAt = time.Time{}
		m.status.Connected = false
		m.status.LastErr = ""
		m.saveMirrorLocked()
	} else {
		if metaChanged {
			m.syncedHashes = make(map[string]uint64)
			m.deviceSynced = false
		}
		if nameChanged {
			m.deviceSynced = false
		}
	}
	m.status.Enabled = next.SyncEnabled && next.ServerURL != ""
	m.status.ServerURL = next.ServerURL
	if !m.status.Enabled {
		m.status.Connected = false
		m.status.Syncing = false
		m.status.LastErr = ""
	}
	m.mergeRevision++
}

func (m *Manager) Status() model.SyncStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status
}

// TestConnection verifies reachability and token auth against GET /api/v1/health.
func TestConnection(ctx context.Context, serverURL, token string) (syncproto.HealthResponse, error) {
	base := syncproto.NormalizeServerURL(serverURL)
	if base == "" {
		return syncproto.HealthResponse{}, fmt.Errorf("请先填写服务端地址")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v1/health", nil)
	if err != nil {
		return syncproto.HealthResponse{}, err
	}
	if tok := strings.TrimSpace(token); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	client := &http.Client{Timeout: 6 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return syncproto.HealthResponse{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		return syncproto.HealthResponse{}, fmt.Errorf("访问密钥（Token）无效")
	}
	if resp.StatusCode != http.StatusOK {
		return syncproto.HealthResponse{}, fmt.Errorf("服务端返回 HTTP %d", resp.StatusCode)
	}
	var out syncproto.HealthResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return syncproto.HealthResponse{}, fmt.Errorf("解析响应失败: %w", err)
	}
	return out, nil
}

// Sync performs incremental push of changed local records followed by incremental
// pull of remote changes since lastSeq. Returns true if remote state changed.
func (m *Manager) Sync(ctx context.Context, localRecords []model.RequestRecord) (changed bool, err error) {
	m.mu.Lock()
	if !m.cfg.SyncEnabled || m.cfg.ServerURL == "" {
		m.mu.Unlock()
		return false, nil
	}
	cfg := m.cfg
	sinceSeq := m.lastSeq
	deviceSynced := m.deviceSynced
	knownHashes := make(map[string]uint64, len(m.syncedHashes))
	for k, v := range m.syncedHashes {
		knownHashes[k] = v
	}
	m.status.Syncing = true
	m.mu.Unlock()

	defer func() {
		m.mu.Lock()
		m.status.Syncing = false
		m.mu.Unlock()
	}()

	// 1. Identify new or updated local records to push.
	var toPush []syncproto.RecordDTO
	pushedHashes := make(map[string]uint64)
	for _, rec := range localRecords {
		dto := syncproto.FromModel(rec, cfg.DeviceID, cfg.DeviceName, cfg.SyncMetadata)
		h := dto.ContentHash()
		if prev, ok := knownHashes[dto.ID]; ok && prev == h {
			continue
		}
		toPush = append(toPush, dto)
		pushedHashes[dto.ID] = h
	}

	// Push in gzipped chunks of 200 (or send an empty heartbeat if device info changed).
	const batchSize = 200
	if len(toPush) > 0 {
		for start := 0; start < len(toPush); start += batchSize {
			end := min(start+batchSize, len(toPush))
			batch := toPush[start:end]
			if _, err := m.postIngest(ctx, cfg, batch); err != nil {
				m.recordSyncError(err)
				return false, err
			}
			m.mu.Lock()
			if m.cfg.ServerURL == cfg.ServerURL {
				for _, dto := range batch {
					m.syncedHashes[dto.ID] = pushedHashes[dto.ID]
				}
				m.deviceSynced = true
			}
			m.mu.Unlock()
		}
	} else if !deviceSynced {
		if _, err := m.postIngest(ctx, cfg, nil); err != nil {
			m.recordSyncError(err)
			return false, err
		}
		m.mu.Lock()
		if m.cfg.ServerURL == cfg.ServerURL {
			m.deviceSynced = true
		}
		m.mu.Unlock()
	}

	// 2. Pull incremental remote changes since sinceSeq.
	curSeq := sinceSeq
	var pulled []syncproto.RecordDTO
	var latestDevices []syncproto.DeviceDTO
	for page := 0; page < 100; page++ {
		res, err := m.getChanges(ctx, cfg, curSeq, 1000)
		if err != nil {
			m.recordSyncError(err)
			return false, err
		}
		latestDevices = res.Devices
		pulled = append(pulled, res.Records...)
		if res.NextSeq > curSeq {
			curSeq = res.NextSeq
		}
		if !res.HasMore {
			break
		}
	}

	// 3. Apply pulled records & device metadata to mirror cache.
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cfg.ServerURL != cfg.ServerURL {
		return false, nil
	}

	remoteChanged := false
	for _, dto := range pulled {
		rec := dto.ToModel(true)
		rec.ModelBase, rec.ModelBaseDisplay = source.NormalizeBaseModel(rec.ModelBase, rec.ModelBaseDisplay)
		m.remoteRecords[rec.ID] = rec
		remoteChanged = true
	}

	devChanged := len(latestDevices) != len(m.devices)
	nextDevs := make(map[string]model.DeviceInfo, len(latestDevices))
	for _, d := range latestDevices {
		info := d.ToModel(cfg.DeviceID)
		if prev, ok := m.devices[info.ID]; !ok || prev.Name != info.Name || prev.RecordCount != info.RecordCount {
			devChanged = true
		}
		nextDevs[info.ID] = info
	}
	m.devices = nextDevs

	if curSeq > m.lastSeq {
		m.lastSeq = curSeq
	}
	now := time.Now()
	wasDisconnected := !m.status.Connected || m.status.LastErr != ""
	m.status = model.SyncStatus{
		Enabled:     true,
		Connected:   true,
		Syncing:     false,
		ServerURL:   cfg.ServerURL,
		LastSyncAt:  now,
		LastErr:     "",
		DeviceCount: len(m.devices),
		RemoteCount: m.countRemoteOnlyLocked(),
	}

	if remoteChanged || devChanged || len(toPush) > 0 || wasDisconnected {
		m.mergeRevision++
		m.saveMirrorLocked()
		return true, nil
	}
	return false, nil
}

func (m *Manager) countRemoteOnlyLocked() int {
	n := 0
	for _, r := range m.remoteRecords {
		if r.DeviceID != m.cfg.DeviceID {
			n++
		}
	}
	return n
}

func (m *Manager) recordSyncError(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.status.Connected = false
	m.status.Syncing = false
	m.status.LastErr = err.Error()
	m.mergeRevision++
}

func (m *Manager) postIngest(ctx context.Context, cfg Config, recs []syncproto.RecordDTO) (syncproto.IngestResponse, error) {
	payload := syncproto.IngestRequest{
		DeviceID:   cfg.DeviceID,
		DeviceName: cfg.DeviceName,
		OS:         runtime.GOOS,
		Arch:       runtime.GOARCH,
		Records:    recs,
	}
	var rawBuf bytes.Buffer
	gz := gzip.NewWriter(&rawBuf)
	if err := json.NewEncoder(gz).Encode(&payload); err != nil {
		_ = gz.Close()
		return syncproto.IngestResponse{}, err
	}
	if err := gz.Close(); err != nil {
		return syncproto.IngestResponse{}, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.ServerURL+"/api/v1/ingest", &rawBuf)
	if err != nil {
		return syncproto.IngestResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", "gzip")
	if cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
	}

	resp, err := m.httpClient.Do(req)
	if err != nil {
		return syncproto.IngestResponse{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		return syncproto.IngestResponse{}, fmt.Errorf("认证失败（请检查 Token）")
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return syncproto.IngestResponse{}, fmt.Errorf("上传失败 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out syncproto.IngestResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return syncproto.IngestResponse{}, err
	}
	return out, nil
}

func (m *Manager) getChanges(ctx context.Context, cfg Config, sinceSeq int64, limit int) (syncproto.ChangesResponse, error) {
	endpoint := fmt.Sprintf("%s/api/v1/changes?since_seq=%d&limit=%d", cfg.ServerURL, sinceSeq, limit)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return syncproto.ChangesResponse{}, err
	}
	if cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
	}
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return syncproto.ChangesResponse{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		return syncproto.ChangesResponse{}, fmt.Errorf("认证失败（请检查 Token）")
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return syncproto.ChangesResponse{}, fmt.Errorf("拉取失败 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out syncproto.ChangesResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return syncproto.ChangesResponse{}, err
	}
	return out, nil
}

// MergeSnapshot combines real-time local records with the cached remote mirror.
// Local records always take precedence over remote copies with the same ID.
func (m *Manager) MergeSnapshot(localSnap *model.Snapshot) *model.Snapshot {
	if localSnap == nil {
		return nil
	}

	m.mu.Lock()
	cfg := m.cfg
	status := m.status
	mergeRev := m.mergeRevision
	devMap := make(map[string]model.DeviceInfo, len(m.devices)+1)
	for k, v := range m.devices {
		devMap[k] = v
	}
	var remoteCopy []model.RequestRecord
	if cfg.SyncEnabled && cfg.ServerURL != "" {
		remoteCopy = make([]model.RequestRecord, 0, len(m.remoteRecords))
		for _, r := range m.remoteRecords {
			remoteCopy = append(remoteCopy, r)
		}
	}
	m.mu.Unlock()

	localSeen := make(map[string]struct{}, len(localSnap.Records))
	merged := make([]model.RequestRecord, 0, len(localSnap.Records)+len(remoteCopy))

	for _, r := range localSnap.Records {
		r.DeviceID = cfg.DeviceID
		r.DeviceName = cfg.DeviceName
		localSeen[r.ID] = struct{}{}
		merged = append(merged, r)
	}

	if cfg.SyncEnabled && cfg.ServerURL != "" {
		for _, r := range remoteCopy {
			if _, exists := localSeen[r.ID]; exists {
				continue
			}
			if dev, ok := devMap[r.DeviceID]; ok && dev.Name != "" {
				r.DeviceName = dev.Name
			}
			merged = append(merged, r)
		}
	}

	slices.SortFunc(merged, func(a, b model.RequestRecord) int {
		if c := b.Timestamp.Compare(a.Timestamp); c != 0 {
			return c
		}
		if c := cmp.Compare(b.GenIdx, a.GenIdx); c != 0 {
			return c
		}
		return cmp.Compare(b.ID, a.ID)
	})

	sessions := make(map[string]struct{}, len(merged)/4+1)
	recCountByDev := make(map[string]int)
	for _, r := range merged {
		sessions[r.ConversationID] = struct{}{}
		recCountByDev[r.DeviceID]++
	}

	// Ensure local device is always represented accurately.
	localInfo := devMap[cfg.DeviceID]
	localInfo.ID = cfg.DeviceID
	localInfo.Name = cfg.DeviceName
	localInfo.OS = runtime.GOOS
	localInfo.Arch = runtime.GOARCH
	localInfo.IsLocal = true
	localInfo.RecordCount = recCountByDev[cfg.DeviceID]
	devMap[cfg.DeviceID] = localInfo

	devices := make([]model.DeviceInfo, 0, len(devMap))
	for id, info := range devMap {
		if info.RecordCount == 0 {
			info.RecordCount = recCountByDev[id]
		}
		info.IsLocal = id == cfg.DeviceID
		if !cfg.SyncEnabled && !info.IsLocal {
			continue
		}
		devices = append(devices, info)
	}
	slices.SortFunc(devices, func(a, b model.DeviceInfo) int {
		if a.IsLocal != b.IsLocal {
			if a.IsLocal {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})

	if status.Enabled {
		status.DeviceCount = len(devices)
	}

	return &model.Snapshot{
		Revision:     localSnap.Revision*1000003 + mergeRev,
		FromCache:    localSnap.FromCache,
		LoadedAt:     localSnap.LoadedAt,
		DataDir:      localSnap.DataDir,
		SessionCount: len(sessions),
		Records:      merged,
		Devices:      devices,
		Sync:         status,
		LastErr:      localSnap.LastErr,
	}
}

func (m *Manager) loadMirrorLocked() {
	if m.mirrorPath == "" || m.cfg.ServerURL == "" {
		return
	}
	f, err := os.Open(m.mirrorPath)
	if err != nil {
		return
	}
	defer f.Close()

	var p mirrorCachePayload
	if err := gob.NewDecoder(f).Decode(&p); err != nil {
		return
	}
	if p.Version != mirrorCacheVersion || p.ServerURL != m.cfg.ServerURL || p.DeviceID != m.cfg.DeviceID {
		return
	}
	m.lastSeq = p.LastSeq
	if p.SyncedHashes != nil {
		m.syncedHashes = p.SyncedHashes
	}
	if p.RemoteRecords != nil {
		for id, rec := range p.RemoteRecords {
			rec.ModelBase, rec.ModelBaseDisplay = source.NormalizeBaseModel(rec.ModelBase, rec.ModelBaseDisplay)
			p.RemoteRecords[id] = rec
		}
		m.remoteRecords = p.RemoteRecords
	}
	if p.Devices != nil {
		m.devices = p.Devices
	}
	m.status.LastSyncAt = p.LastSyncAt
	m.status.DeviceCount = len(m.devices)
	m.status.RemoteCount = m.countRemoteOnlyLocked()
}

func (m *Manager) saveMirrorLocked() {
	if m.mirrorPath == "" {
		return
	}
	p := mirrorCachePayload{
		Version:       mirrorCacheVersion,
		ServerURL:     m.cfg.ServerURL,
		DeviceID:      m.cfg.DeviceID,
		LastSeq:       m.lastSeq,
		SyncedHashes:  m.syncedHashes,
		RemoteRecords: m.remoteRecords,
		Devices:       m.devices,
		LastSyncAt:    m.status.LastSyncAt,
	}
	if err := os.MkdirAll(filepath.Dir(m.mirrorPath), 0o755); err != nil {
		return
	}
	tmp := m.mirrorPath + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return
	}
	encErr := gob.NewEncoder(f).Encode(&p)
	closeErr := f.Close()
	if encErr != nil || closeErr != nil {
		_ = os.Remove(tmp)
		return
	}
	_ = os.Rename(tmp, m.mirrorPath)
}

// PushOnce uploads all provided local records in batches to serverURL.
// Used by headless CLI push helpers on machines without a GUI.
func PushOnce(ctx context.Context, serverURL, token, deviceID, deviceName string, syncMeta bool, records []model.RequestRecord) (int, error) {
	cfg := Config{
		SyncEnabled:  true,
		ServerURL:    syncproto.NormalizeServerURL(serverURL),
		Token:        strings.TrimSpace(token),
		DeviceID:     strings.TrimSpace(deviceID),
		DeviceName:   strings.TrimSpace(deviceName),
		SyncMetadata: syncMeta,
	}
	cfg.Normalize("")
	if cfg.ServerURL == "" {
		return 0, fmt.Errorf("server url is required")
	}
	mgr := &Manager{
		cfg:        cfg,
		httpClient: &http.Client{Timeout: 15 * time.Second},
	}
	dtos := make([]syncproto.RecordDTO, 0, len(records))
	for _, r := range records {
		dtos = append(dtos, syncproto.FromModel(r, cfg.DeviceID, cfg.DeviceName, cfg.SyncMetadata))
	}
	if len(dtos) == 0 {
		_, err := mgr.postIngest(ctx, cfg, nil)
		return 0, err
	}
	totalUpdated := 0
	const batchSize = 200
	for start := 0; start < len(dtos); start += batchSize {
		end := min(start+batchSize, len(dtos))
		res, err := mgr.postIngest(ctx, cfg, dtos[start:end])
		if err != nil {
			return totalUpdated, err
		}
		totalUpdated += res.Updated
	}
	return totalUpdated, nil
}
