package model

import (
	"time"
)

type RequestStatus uint8

const (
	StatusOK RequestStatus = iota
	StatusInterrupted
	StatusFailed
)

func (s RequestStatus) Label() string {
	switch s {
	case StatusInterrupted:
		return "中断"
	case StatusFailed:
		return "失败"
	default:
		return "成功"
	}
}

type RequestRecord struct {
	ID                string
	ConversationID    string
	GenIdx            int
	ConversationTitle string
	Workspace         string
	IsSubagent        bool

	Timestamp    time.Time
	FirstTokenAt time.Time
	CompletedAt  time.Time

	ModelBase        string // normalized base key, e.g. "gemini-4-hydrogen"
	ModelBaseDisplay string // display name for base model, e.g. "Gemini 4 Hydrogen"

	DeviceID   string // stable device identifier (e.g. installation_id)
	DeviceName string // human-friendly device name (e.g. "Homeserver", hostname)
	Account    string // reserved for optional multi-account tracking

	InputUncached int64
	CacheRead     int64
	CacheCreation int64
	OutputTokens  int64

	ContextSize  int64
	ContextLimit int64

	TTFT      time.Duration
	StreamDur time.Duration

	RequestID  string
	ResponseID string
	ErrorMsg   string
	Status     RequestStatus

	// DetailLoaded marks whether conversation metadata and extended per-request detail
	// fields have been materialized for the active page.
	DetailLoaded bool
}

// TotalInput returns total prompt tokens read by the model (uncached + cache read + cache creation).
func (r RequestRecord) TotalInput() int64 {
	return r.InputUncached + r.CacheRead + r.CacheCreation
}

// CacheRate returns cache hit ratio in [0, 1] and whether the denominator is positive.
func (r RequestRecord) CacheRate() (float64, bool) {
	denom := r.TotalInput()
	if denom <= 0 {
		return 0, false
	}
	return float64(r.CacheRead) / float64(denom), true
}

// TotalDur returns end-to-end request duration (TTFT + streaming duration).
func (r RequestRecord) TotalDur() time.Duration {
	return r.TTFT + r.StreamDur
}

// TPS returns pure generation throughput (output_tokens / stream_dur).
func (r RequestRecord) TPS() (float64, bool) {
	if r.OutputTokens <= 0 || r.StreamDur <= 0 {
		return 0, false
	}
	return float64(r.OutputTokens) / r.StreamDur.Seconds(), true
}

// EffectiveTPS returns end-to-end throughput including TTFT (output_tokens / (ttft + stream_dur)).
func (r RequestRecord) EffectiveTPS() (float64, bool) {
	total := r.TotalDur()
	if r.OutputTokens <= 0 || total <= 0 {
		return 0, false
	}
	return float64(r.OutputTokens) / total.Seconds(), true
}

// ModelDisplay returns the base model display name.
func (r RequestRecord) ModelDisplay() string {
	if r.ModelBaseDisplay != "" {
		return r.ModelBaseDisplay
	}
	return r.ModelBase
}

// DeviceDisplay returns the human-friendly device name for this request.
func (r RequestRecord) DeviceDisplay() string {
	if r.DeviceName != "" {
		return r.DeviceName
	}
	if r.DeviceID != "" {
		return r.DeviceID
	}
	return "本机"
}

type ConversationInfo struct {
	ID        string
	Title     string
	Workspace string
	ParentID  string
}

type WindowKind int

const (
	WindowToday WindowKind = iota
	WindowYesterday
	Window24h
	Window7d
	Window30d
	WindowAll
	WindowCustom
)

var WindowLabels = []string{"今日", "昨日", "近 24h", "近 7 天", "近 30 天", "全部", "自定义"}

type TPSMode int

const (
	TPSWeighted TPSMode = iota
	TPSArithmetic
)

type Aggregate struct {
	TotalCount       int
	OKCount          int
	InterruptedCount int
	FailedCount      int
	SessionCount     int

	TotalInput    int64
	InputUncached int64
	CacheRead     int64
	CacheCreation int64
	OutputTokens  int64

	CacheRate    float64
	HasCacheRate bool

	AvgTTFT     time.Duration
	P50TTFT     time.Duration
	P95TTFT     time.Duration
	HasTTFT     bool
	AvgTotalDur time.Duration
	HasTotalDur bool

	AvgTPS          float64
	HasTPS          bool
	AvgEffectiveTPS float64
	HasEffectiveTPS bool

	TotalStreamDur time.Duration
	TotalFullDur   time.Duration

	TotalCostUSD      float64
	InputCostUSD      float64
	CacheInputCostUSD float64
	OutputCostUSD     float64
	PricedCount       int
	UnpricedCount     int
}

type ModelSummary struct {
	Key         string
	DisplayName string
	Agg         Aggregate
}

type DeviceInfo struct {
	ID          string
	Name        string
	OS          string
	Arch        string
	LastSeenAt  time.Time
	RecordCount int
	IsLocal     bool
}

type DeviceSummary struct {
	DeviceID    string
	DisplayName string
	Agg         Aggregate
}

type SyncStatus struct {
	Enabled     bool
	Connected   bool
	Syncing     bool
	ServerURL   string
	LastSyncAt  time.Time
	LastErr     string
	DeviceCount int
	RemoteCount int
}

type TimeBucket struct {
	Label         string
	Start         time.Time
	End           time.Time
	InputUncached int64
	CacheRead     int64
	OutputTokens  int64
	Requests      int
}

type Snapshot struct {
	Revision     uint64
	FromCache    bool
	LoadedAt     time.Time
	DataDir      string
	SessionCount int
	Records      []RequestRecord
	Devices      []DeviceInfo
	Sync         SyncStatus
	LastErr      string
}
