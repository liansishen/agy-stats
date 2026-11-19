package source

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"agy-stats/internal/model"
)

type dbCacheEntry struct {
	dbMod      time.Time
	dbSize     int64
	walMod     time.Time
	walSize    int64
	maxGenIdx  int
	maxStepIdx int
	stepTS     map[int]StepTimestamps
	rawRecords map[int]model.RequestRecord
}

// Store incrementally reads Antigravity CLI SQLite databases in read-only mode.
type Store struct {
	mu            sync.Mutex
	dataDir       string
	cachePath     string
	dbs           map[string]*dbCacheEntry
	sumMod        time.Time
	sumSize       int64
	sumWalMod     time.Time
	sumWalSize    int64
	summaries     map[string]model.ConversationInfo
	revision      uint64
	cachedRecords []model.RequestRecord
}

func NewStore(dataDir string) *Store {
	return &Store{
		dataDir:   dataDir,
		cachePath: DefaultCachePath(),
		dbs:       make(map[string]*dbCacheEntry),
		summaries: make(map[string]model.ConversationInfo),
	}
}

func DefaultDataDir() string {
	if env := strings.TrimSpace(os.Getenv("AGY_DATA_DIR")); env != "" {
		return env
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".gemini/antigravity-cli"
	}
	return filepath.Join(home, ".gemini", "antigravity-cli")
}

// ReadInstallationID returns the stable UUID from <dataDir>/installation_id if present.
func ReadInstallationID(dataDir string) string {
	if strings.TrimSpace(dataDir) == "" {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(dataDir, "installation_id"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func (s *Store) SetDataDir(dir string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if dir == s.dataDir {
		return
	}
	s.dataDir = dir
	s.dbs = make(map[string]*dbCacheEntry)
	s.summaries = make(map[string]model.ConversationInfo)
	s.sumMod = time.Time{}
	s.sumSize = 0
	s.sumWalMod = time.Time{}
	s.sumWalSize = 0
	s.cachedRecords = nil
	s.revision++
}

func (s *Store) DataDir() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dataDir
}

func (s *Store) Sync() (*model.Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	dir := s.dataDir
	var warnMsgs []string
	dirty := false

	if sumChanged, err := s.syncSummariesLocked(dir); err != nil {
		warnMsgs = append(warnMsgs, err.Error())
	} else if sumChanged {
		dirty = true
	}

	convDir := filepath.Join(dir, "conversations")
	entries, err := os.ReadDir(convDir)
	if err != nil {
		return &model.Snapshot{
			Revision: s.revision,
			LoadedAt: time.Now(),
			DataDir:  dir,
			LastErr:  fmt.Sprintf("读取目录失败: %v", err),
		}, err
	}

	seen := make(map[string]bool)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".db") {
			continue
		}
		convID := strings.TrimSuffix(entry.Name(), ".db")
		seen[convID] = true
		dbPath := filepath.Join(convDir, entry.Name())
		if dbChanged, err := s.syncConversationLocked(convID, dbPath); err != nil {
			warnMsgs = append(warnMsgs, fmt.Sprintf("%s: %v", convID[:min(8, len(convID))], err))
		} else if dbChanged {
			dirty = true
		}
	}

	for id := range s.dbs {
		if !seen[id] {
			delete(s.dbs, id)
			dirty = true
		}
	}

	if dirty || s.revision == 0 || s.cachedRecords == nil {
		s.revision++
		s.cachedRecords = s.buildSortedRecordsLocked()
		s.saveDiskCacheLocked()
	}

	return &model.Snapshot{
		Revision:     s.revision,
		FromCache:    false,
		LoadedAt:     time.Now(),
		DataDir:      dir,
		SessionCount: len(s.dbs),
		Records:      s.cachedRecords,
		LastErr:      strings.Join(warnMsgs, "; "),
	}, nil
}

func (s *Store) buildSortedRecordsLocked() []model.RequestRecord {
	var all []model.RequestRecord
	for convID, cache := range s.dbs {
		info := s.summaries[convID]
		for _, rec := range cache.rawRecords {
			rec.ConversationTitle = info.Title
			rec.Workspace = info.Workspace
			rec.IsSubagent = info.ParentID != ""
			all = append(all, rec)
		}
	}

	slices.SortFunc(all, func(a, b model.RequestRecord) int {
		if c := b.Timestamp.Compare(a.Timestamp); c != 0 {
			return c
		}
		if c := cmp.Compare(b.GenIdx, a.GenIdx); c != 0 {
			return c
		}
		return cmp.Compare(b.ID, a.ID)
	})
	return all
}

// HydratePageDetails lazily loads detailed per-request fields (context size/limit,
// request/response IDs, error text, and first-token/completed timestamps) from disk
// only for the rows belonging to the currently requested page.
func (s *Store) HydratePageDetails(pageRows []model.RequestRecord) []model.RequestRecord {
	if len(pageRows) == 0 {
		return nil
	}
	s.mu.Lock()
	dir := s.dataDir
	summaries := make(map[string]model.ConversationInfo, len(s.summaries))
	for k, v := range s.summaries {
		summaries[k] = v
	}
	s.mu.Unlock()

	out := slices.Clone(pageRows)
	byConv := make(map[string][]int)
	for i := range out {
		if !out[i].DetailLoaded {
			byConv[out[i].ConversationID] = append(byConv[out[i].ConversationID], i)
		}
	}

	convDir := filepath.Join(dir, "conversations")
	for convID, rowIdxs := range byConv {
		dbPath := filepath.Join(convDir, convID+".db")
		db, err := openReadOnlySQLite(dbPath)
		if err != nil {
			continue
		}
		info := summaries[convID]
		for _, pos := range rowIdxs {
			rec := &out[pos]
			var blob []byte
			if err := db.QueryRow(`SELECT data FROM gen_metadata WHERE idx = ?`, rec.GenIdx).Scan(&blob); err != nil {
				continue
			}
			parsed, err := DecodeGenMetadata(blob)
			if err != nil {
				continue
			}
			rec.ContextSize = parsed.ContextSize
			rec.ContextLimit = parsed.ContextLimit
			rec.RequestID = parsed.RequestID
			rec.ResponseID = parsed.ResponseID
			rec.ErrorMsg = parsed.ErrorMsg
			rec.ConversationTitle = info.Title
			rec.Workspace = info.Workspace
			rec.IsSubagent = info.ParentID != ""

			for _, sidx := range parsed.StepIdxs {
				var smeta []byte
				if err := db.QueryRow(`SELECT metadata FROM steps WHERE idx = ?`, sidx).Scan(&smeta); err == nil && len(smeta) > 0 {
					if ts, err := DecodeStepTimestamps(smeta); err == nil && !ts.CreatedAt.IsZero() {
						rec.FirstTokenAt = ts.FirstTokenAt
						rec.CompletedAt = ts.CompletedAt
						break
					}
				}
			}
			rec.DetailLoaded = true
		}
		db.Close()
	}
	return out
}

func (s *Store) syncSummariesLocked(dir string) (bool, error) {
	dbPath := filepath.Join(dir, "conversation_summaries.db")
	dbMod, dbSize, ok := statFile(dbPath)
	if !ok {
		return false, nil
	}
	walMod, walSize, _ := statFile(dbPath + "-wal")
	if dbMod.Equal(s.sumMod) && dbSize == s.sumSize && walMod.Equal(s.sumWalMod) && walSize == s.sumWalSize {
		return false, nil
	}

	db, err := openReadOnlySQLite(dbPath)
	if err != nil {
		return false, err
	}
	defer db.Close()

	rows, err := db.Query(`SELECT conversation_id, title, workspace_uris, parent_conversation_id FROM conversation_summaries`)
	if err != nil {
		return false, err
	}
	defer rows.Close()

	next := make(map[string]model.ConversationInfo)
	for rows.Next() {
		var id, title, wsJSON, parentID string
		if err := rows.Scan(&id, &title, &wsJSON, &parentID); err != nil {
			continue
		}
		next[id] = model.ConversationInfo{
			ID:        id,
			Title:     title,
			Workspace: parseWorkspaceURI(wsJSON),
			ParentID:  parentID,
		}
	}
	if err := rows.Err(); err != nil {
		return false, err
	}

	s.summaries = next
	s.sumMod, s.sumSize = dbMod, dbSize
	s.sumWalMod, s.sumWalSize = walMod, walSize
	return true, nil
}

func (s *Store) syncConversationLocked(convID, dbPath string) (bool, error) {
	dbMod, dbSize, ok := statFile(dbPath)
	if !ok {
		return false, nil
	}
	walMod, walSize, _ := statFile(dbPath + "-wal")

	cache, exists := s.dbs[convID]
	if exists && dbMod.Equal(cache.dbMod) && dbSize == cache.dbSize && walMod.Equal(cache.walMod) && walSize == cache.walSize {
		return false, nil
	}

	db, err := openReadOnlySQLite(dbPath)
	if err != nil {
		return false, err
	}
	defer db.Close()

	if !exists {
		cache = &dbCacheEntry{
			maxGenIdx:  -1,
			maxStepIdx: -1,
			stepTS:     make(map[int]StepTimestamps),
			rawRecords: make(map[int]model.RequestRecord),
		}
		s.dbs[convID] = cache
	}

	stepStart := max(0, cache.maxStepIdx)
	if err := loadStepsIncremental(db, stepStart, cache); err != nil {
		return false, err
	}

	genStart := max(0, cache.maxGenIdx)
	if err := loadGenMetaIncremental(db, convID, genStart, cache); err != nil {
		return false, err
	}

	fillMissingTimestamps(cache, dbMod)

	cache.dbMod, cache.dbSize = dbMod, dbSize
	cache.walMod, cache.walSize = walMod, walSize
	return true, nil
}

func loadStepsIncremental(db *sql.DB, startIdx int, cache *dbCacheEntry) error {
	rows, err := db.Query(`SELECT idx, metadata FROM steps WHERE idx >= ? ORDER BY idx ASC`, startIdx)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var idx int
		var meta []byte
		if err := rows.Scan(&idx, &meta); err != nil {
			continue
		}
		if idx > cache.maxStepIdx {
			cache.maxStepIdx = idx
		}
		if len(meta) == 0 {
			continue
		}
		if ts, err := DecodeStepTimestamps(meta); err == nil && !ts.CreatedAt.IsZero() {
			cache.stepTS[idx] = ts
		}
	}
	return rows.Err()
}

func loadGenMetaIncremental(db *sql.DB, convID string, startIdx int, cache *dbCacheEntry) error {
	rows, err := db.Query(`SELECT idx, data FROM gen_metadata WHERE idx >= ? ORDER BY idx ASC`, startIdx)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var idx int
		var blob []byte
		if err := rows.Scan(&idx, &blob); err != nil {
			continue
		}
		if idx > cache.maxGenIdx {
			cache.maxGenIdx = idx
		}
		parsed, err := DecodeGenMetadata(blob)
		if err != nil {
			continue
		}

		var ts StepTimestamps
		for _, sidx := range parsed.StepIdxs {
			if found, ok := cache.stepTS[sidx]; ok {
				ts = found
				break
			}
		}

		status := model.StatusOK
		if parsed.ErrorMsg != "" {
			if parsed.OutputTokens > 0 {
				status = model.StatusInterrupted
			} else {
				status = model.StatusFailed
			}
		}

		// Store summary metrics + lightweight context/timestamp fields for overview/index
		// and multi-device sync; extended detail fields (RequestID, ErrorMsg) are hydrated
		// lazily per page via HydratePageDetails.
		rec := model.RequestRecord{
			ID:               fmt.Sprintf("%s:%d", convID, idx),
			ConversationID:   convID,
			GenIdx:           idx,
			Timestamp:        ts.CreatedAt,
			FirstTokenAt:     ts.FirstTokenAt,
			CompletedAt:      ts.CompletedAt,
			ModelBase:        parsed.ModelBase,
			ModelBaseDisplay: parsed.ModelBaseDisplay,
			InputUncached:    parsed.InputUncached,
			CacheRead:        parsed.CacheRead,
			CacheCreation:    parsed.CacheCreation,
			OutputTokens:     parsed.OutputTokens,
			ContextSize:      parsed.ContextSize,
			ContextLimit:     parsed.ContextLimit,
			TTFT:             parsed.TTFT,
			StreamDur:        parsed.StreamDur,
			ResponseID:       parsed.ResponseID,
			Status:           status,
		}
		cache.rawRecords[idx] = rec
	}
	return rows.Err()
}

func fillMissingTimestamps(cache *dbCacheEntry, fallbackTime time.Time) {
	if len(cache.rawRecords) == 0 {
		return
	}
	idxs := make([]int, 0, len(cache.rawRecords))
	hasMissing := false
	for idx, rec := range cache.rawRecords {
		idxs = append(idxs, idx)
		if rec.Timestamp.IsZero() {
			hasMissing = true
		}
	}
	if !hasMissing {
		return
	}
	slices.Sort(idxs)
	var lastValid time.Time
	for _, idx := range idxs {
		rec := cache.rawRecords[idx]
		if !rec.Timestamp.IsZero() {
			lastValid = rec.Timestamp
			continue
		}
		if !lastValid.IsZero() {
			rec.Timestamp = lastValid
			cache.rawRecords[idx] = rec
		}
	}
	var nextValid time.Time
	for i := len(idxs) - 1; i >= 0; i-- {
		idx := idxs[i]
		rec := cache.rawRecords[idx]
		if !rec.Timestamp.IsZero() {
			nextValid = rec.Timestamp
			continue
		}
		if !nextValid.IsZero() {
			rec.Timestamp = nextValid
		} else {
			rec.Timestamp = fallbackTime
		}
		cache.rawRecords[idx] = rec
	}
}

func openReadOnlySQLite(path string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	slash := filepath.ToSlash(abs)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	u := url.URL{
		Scheme:   "file",
		Path:     slash,
		RawQuery: "mode=ro&_pragma=busy_timeout(1500)&_pragma=query_only(1)",
	}
	return sql.Open("sqlite", u.String())
}

func statFile(path string) (time.Time, int64, bool) {
	fi, err := os.Stat(path)
	if err != nil {
		return time.Time{}, 0, false
	}
	return fi.ModTime(), fi.Size(), true
}

func parseWorkspaceURI(wsJSON string) string {
	var uris []string
	if err := json.Unmarshal([]byte(wsJSON), &uris); err != nil || len(uris) == 0 {
		return ""
	}
	raw := uris[0]
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "file" {
		return raw
	}
	p := u.Path
	if len(p) >= 3 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	return p
}
