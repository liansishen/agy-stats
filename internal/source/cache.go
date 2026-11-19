package source

import (
	"encoding/gob"
	"os"
	"path/filepath"
	"time"

	"agy-stats/internal/model"
)

const diskCacheVersion = 3

type persistedDBEntry struct {
	DBMod      time.Time
	DBSize     int64
	WalMod     time.Time
	WalSize    int64
	MaxGenIdx  int
	MaxStepIdx int
	StepTS     map[int]StepTimestamps
	RawRecords map[int]model.RequestRecord
}

type diskCachePayload struct {
	Version    int
	DataDir    string
	SavedAt    time.Time
	SumMod     time.Time
	SumSize    int64
	SumWalMod  time.Time
	SumWalSize int64
	Summaries  map[string]model.ConversationInfo
	DBs        map[string]*persistedDBEntry
}

func DefaultCachePath() string {
	dir, err := os.UserCacheDir()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, "agy-stats", "cache-v1.gob")
}

// SetCachePath overrides the on-disk cache file location (used in tests or custom setups).
func (s *Store) SetCachePath(path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cachePath = path
}

// LoadDiskCache restores previously indexed data from the local binary cache so
// the UI can render immediately on startup while background incremental sync runs.
func (s *Store) LoadDiskCache() *model.Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.cachePath == "" {
		return nil
	}
	f, err := os.Open(s.cachePath)
	if err != nil {
		return nil
	}
	defer f.Close()

	var payload diskCachePayload
	if err := gob.NewDecoder(f).Decode(&payload); err != nil {
		return nil
	}
	if payload.Version != diskCacheVersion || payload.DataDir != s.dataDir {
		return nil
	}

	s.sumMod = payload.SumMod
	s.sumSize = payload.SumSize
	s.sumWalMod = payload.SumWalMod
	s.sumWalSize = payload.SumWalSize
	s.summaries = payload.Summaries
	if s.summaries == nil {
		s.summaries = make(map[string]model.ConversationInfo)
	}

	s.dbs = make(map[string]*dbCacheEntry, len(payload.DBs))
	for id, p := range payload.DBs {
		if p == nil {
			continue
		}
		stepTS := p.StepTS
		if stepTS == nil {
			stepTS = make(map[int]StepTimestamps)
		}
		rawRecs := p.RawRecords
		if rawRecs == nil {
			rawRecs = make(map[int]model.RequestRecord)
		} else {
			for idx, rec := range rawRecs {
				rec.ModelBase, rec.ModelBaseDisplay = NormalizeBaseModel(rec.ModelBase, rec.ModelBaseDisplay)
				rawRecs[idx] = rec
			}
		}
		s.dbs[id] = &dbCacheEntry{
			dbMod:      p.DBMod,
			dbSize:     p.DBSize,
			walMod:     p.WalMod,
			walSize:    p.WalSize,
			maxGenIdx:  p.MaxGenIdx,
			maxStepIdx: p.MaxStepIdx,
			stepTS:     stepTS,
			rawRecords: rawRecs,
		}
	}

	s.revision++
	s.cachedRecords = s.buildSortedRecordsLocked()
	loadedAt := payload.SavedAt
	if loadedAt.IsZero() {
		loadedAt = time.Now()
	}
	return &model.Snapshot{
		Revision:     s.revision,
		FromCache:    true,
		LoadedAt:     loadedAt,
		DataDir:      s.dataDir,
		SessionCount: len(s.dbs),
		Records:      s.cachedRecords,
	}
}

func (s *Store) saveDiskCacheLocked() {
	if s.cachePath == "" {
		return
	}
	payload := diskCachePayload{
		Version:    diskCacheVersion,
		DataDir:    s.dataDir,
		SavedAt:    time.Now(),
		SumMod:     s.sumMod,
		SumSize:    s.sumSize,
		SumWalMod:  s.sumWalMod,
		SumWalSize: s.sumWalSize,
		Summaries:  s.summaries,
		DBs:        make(map[string]*persistedDBEntry, len(s.dbs)),
	}
	for id, entry := range s.dbs {
		payload.DBs[id] = &persistedDBEntry{
			DBMod:      entry.dbMod,
			DBSize:     entry.dbSize,
			WalMod:     entry.walMod,
			WalSize:    entry.walSize,
			MaxGenIdx:  entry.maxGenIdx,
			MaxStepIdx: entry.maxStepIdx,
			StepTS:     entry.stepTS,
			RawRecords: entry.rawRecords,
		}
	}

	dir := filepath.Dir(s.cachePath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	tmpPath := s.cachePath + ".tmp"
	f, err := os.Create(tmpPath)
	if err != nil {
		return
	}
	encErr := gob.NewEncoder(f).Encode(&payload)
	closeErr := f.Close()
	if encErr != nil || closeErr != nil {
		_ = os.Remove(tmpPath)
		return
	}
	_ = os.Rename(tmpPath, s.cachePath)
}
