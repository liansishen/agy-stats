package syncproto

import (
	"encoding/binary"
	"hash/fnv"
	"strings"
	"time"

	"agy-stats/internal/model"
)

const ProtocolVersion = 1

// DeviceDTO describes a registered client device on the aggregation server.
type DeviceDTO struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	OS          string `json:"os,omitempty"`
	Arch        string `json:"arch,omitempty"`
	LastSeenMs  int64  `json:"last_seen_ms"`
	RecordCount int    `json:"record_count"`
}

func (d DeviceDTO) ToModel(localDeviceID string) model.DeviceInfo {
	var lastSeen time.Time
	if d.LastSeenMs > 0 {
		lastSeen = time.UnixMilli(d.LastSeenMs).Local()
	}
	return model.DeviceInfo{
		ID:          d.ID,
		Name:        d.Name,
		OS:          d.OS,
		Arch:        d.Arch,
		LastSeenAt:  lastSeen,
		RecordCount: d.RecordCount,
		IsLocal:     d.ID != "" && d.ID == localDeviceID,
	}
}

// RecordDTO is the wire representation of a single RequestRecord synced across devices.
type RecordDTO struct {
	ID                string `json:"id"`
	DeviceID          string `json:"device_id,omitempty"`
	DeviceName        string `json:"device_name,omitempty"`
	Account           string `json:"account,omitempty"`
	ConversationID    string `json:"conversation_id"`
	GenIdx            int    `json:"gen_idx"`
	ConversationTitle string `json:"conversation_title,omitempty"`
	Workspace         string `json:"workspace,omitempty"`
	IsSubagent        bool   `json:"is_subagent,omitempty"`

	TimestampMs  int64 `json:"timestamp_ms"`
	FirstTokenMs int64 `json:"first_token_ms,omitempty"`
	CompletedMs  int64 `json:"completed_ms,omitempty"`

	ModelBase        string `json:"model_base"`
	ModelBaseDisplay string `json:"model_base_display"`

	InputUncached int64 `json:"input_uncached,omitempty"`
	CacheRead     int64 `json:"cache_read,omitempty"`
	CacheCreation int64 `json:"cache_creation,omitempty"`
	OutputTokens  int64 `json:"output_tokens,omitempty"`

	ContextSize  int64 `json:"context_size,omitempty"`
	ContextLimit int64 `json:"context_limit,omitempty"`

	TTFTNs      int64 `json:"ttft_ns,omitempty"`
	StreamDurNs int64 `json:"stream_dur_ns,omitempty"`

	ResponseID string `json:"response_id,omitempty"`
	Status     uint8  `json:"status,omitempty"`
	ServerSeq  int64  `json:"server_seq,omitempty"`
}

// FromModel converts a local RequestRecord into a wire RecordDTO.
// If includeMeta is false, conversation title and workspace path are omitted.
func FromModel(r model.RequestRecord, deviceID, deviceName string, includeMeta bool) RecordDTO {
	dto := RecordDTO{
		ID:               r.ID,
		DeviceID:         deviceID,
		DeviceName:       deviceName,
		Account:          r.Account,
		ConversationID:   r.ConversationID,
		GenIdx:           r.GenIdx,
		IsSubagent:       r.IsSubagent,
		ModelBase:        r.ModelBase,
		ModelBaseDisplay: r.ModelBaseDisplay,
		InputUncached:    r.InputUncached,
		CacheRead:        r.CacheRead,
		CacheCreation:    r.CacheCreation,
		OutputTokens:     r.OutputTokens,
		ContextSize:      r.ContextSize,
		ContextLimit:     r.ContextLimit,
		TTFTNs:           int64(r.TTFT),
		StreamDurNs:      int64(r.StreamDur),
		ResponseID:       r.ResponseID,
		Status:           uint8(r.Status),
	}
	if !r.Timestamp.IsZero() {
		dto.TimestampMs = r.Timestamp.UnixMilli()
	}
	if !r.FirstTokenAt.IsZero() {
		dto.FirstTokenMs = r.FirstTokenAt.UnixMilli()
	}
	if !r.CompletedAt.IsZero() {
		dto.CompletedMs = r.CompletedAt.UnixMilli()
	}
	if includeMeta {
		dto.ConversationTitle = r.ConversationTitle
		dto.Workspace = r.Workspace
	}
	return dto
}

// ToModel converts a synced wire RecordDTO into a RequestRecord.
// Remote records are marked DetailLoaded=true so the desktop UI does not try
// to open missing local SQLite files when viewing their details.
func (r RecordDTO) ToModel(markDetailLoaded bool) model.RequestRecord {
	rec := model.RequestRecord{
		ID:                r.ID,
		ConversationID:    r.ConversationID,
		GenIdx:            r.GenIdx,
		ConversationTitle: r.ConversationTitle,
		Workspace:         r.Workspace,
		IsSubagent:        r.IsSubagent,
		ModelBase:         r.ModelBase,
		ModelBaseDisplay:  r.ModelBaseDisplay,
		DeviceID:          r.DeviceID,
		DeviceName:        r.DeviceName,
		Account:           r.Account,
		InputUncached:     r.InputUncached,
		CacheRead:         r.CacheRead,
		CacheCreation:     r.CacheCreation,
		OutputTokens:      r.OutputTokens,
		ContextSize:       r.ContextSize,
		ContextLimit:      r.ContextLimit,
		TTFT:              time.Duration(r.TTFTNs),
		StreamDur:         time.Duration(r.StreamDurNs),
		ResponseID:        r.ResponseID,
		Status:            model.RequestStatus(r.Status),
		DetailLoaded:      markDetailLoaded,
	}
	if r.TimestampMs > 0 {
		rec.Timestamp = time.UnixMilli(r.TimestampMs).Local()
	}
	if r.FirstTokenMs > 0 {
		rec.FirstTokenAt = time.UnixMilli(r.FirstTokenMs).Local()
	}
	if r.CompletedMs > 0 {
		rec.CompletedAt = time.UnixMilli(r.CompletedMs).Local()
	}
	return rec
}

// ContentHash returns a stable FNV-1a 64-bit fingerprint of all payload fields
// (excluding ServerSeq and DeviceName, since DeviceName lives on the devices table).
func (r RecordDTO) ContentHash() uint64 {
	h := fnv.New64a()
	writeStr := func(s string) {
		var buf [4]byte
		binary.LittleEndian.PutUint32(buf[:], uint32(len(s)))
		_, _ = h.Write(buf[:])
		_, _ = h.Write([]byte(s))
	}
	writeI64 := func(v int64) {
		var buf [8]byte
		binary.LittleEndian.PutUint64(buf[:], uint64(v))
		_, _ = h.Write(buf[:])
	}

	writeStr(r.ID)
	writeStr(r.DeviceID)
	writeStr(r.Account)
	writeStr(r.ConversationID)
	writeI64(int64(r.GenIdx))
	writeStr(r.ConversationTitle)
	writeStr(r.Workspace)
	if r.IsSubagent {
		writeI64(1)
	} else {
		writeI64(0)
	}
	writeI64(r.TimestampMs)
	writeI64(r.FirstTokenMs)
	writeI64(r.CompletedMs)
	writeStr(r.ModelBase)
	writeStr(r.ModelBaseDisplay)
	writeI64(r.InputUncached)
	writeI64(r.CacheRead)
	writeI64(r.CacheCreation)
	writeI64(r.OutputTokens)
	writeI64(r.ContextSize)
	writeI64(r.ContextLimit)
	writeI64(r.TTFTNs)
	writeI64(r.StreamDurNs)
	writeStr(r.ResponseID)
	writeI64(int64(r.Status))
	return h.Sum64()
}

type HealthResponse struct {
	OK           bool   `json:"ok"`
	Version      int    `json:"version"`
	AppVersion   string `json:"app_version,omitempty"`
	ServerTimeMs int64  `json:"server_time_ms"`
	TotalRecords int    `json:"total_records"`
	DeviceCount  int    `json:"device_count"`
	AuthRequired bool   `json:"auth_required"`
	ServerName   string `json:"server_name,omitempty"`
}

type IngestRequest struct {
	DeviceID   string      `json:"device_id"`
	DeviceName string      `json:"device_name"`
	OS         string      `json:"os,omitempty"`
	Arch       string      `json:"arch,omitempty"`
	Records    []RecordDTO `json:"records"`
}

type IngestResponse struct {
	Accepted  int   `json:"accepted"`
	Updated   int   `json:"updated"`
	LatestSeq int64 `json:"latest_seq"`
}

type ChangesResponse struct {
	Records []RecordDTO `json:"records"`
	Devices []DeviceDTO `json:"devices"`
	NextSeq int64       `json:"next_seq"`
	HasMore bool        `json:"has_more"`
}

type DevicesResponse struct {
	Devices []DeviceDTO `json:"devices"`
}

// AggregateDTO mirrors model.Aggregate for JSON consumption by the embedded Web UI.
type AggregateDTO struct {
	TotalCount       int     `json:"total_count"`
	OKCount          int     `json:"ok_count"`
	InterruptedCount int     `json:"interrupted_count"`
	FailedCount      int     `json:"failed_count"`
	SessionCount     int     `json:"session_count"`
	TotalInput       int64   `json:"total_input"`
	InputUncached    int64   `json:"input_uncached"`
	CacheRead        int64   `json:"cache_read"`
	CacheCreation    int64   `json:"cache_creation"`
	OutputTokens     int64   `json:"output_tokens"`
	CacheRate        float64 `json:"cache_rate"`
	HasCacheRate     bool    `json:"has_cache_rate"`
	AvgTTFTMs        int64   `json:"avg_ttft_ms"`
	P50TTFTMs        int64   `json:"p50_ttft_ms"`
	P95TTFTMs        int64   `json:"p95_ttft_ms"`
	HasTTFT          bool    `json:"has_ttft"`
	AvgTotalDurMs    int64   `json:"avg_total_dur_ms"`
	HasTotalDur      bool    `json:"has_total_dur"`
	AvgTPS           float64 `json:"avg_tps"`
	HasTPS           bool    `json:"has_tps"`
	AvgEffectiveTPS  float64 `json:"avg_effective_tps"`
	HasEffectiveTPS  bool    `json:"has_effective_tps"`
	TotalCostUSD     float64 `json:"total_cost_usd"`
	InputCostUSD     float64 `json:"input_cost_usd"`
	CacheInputCostUSD float64 `json:"cache_input_cost_usd"`
	OutputCostUSD    float64 `json:"output_cost_usd"`
	PricedCount      int     `json:"priced_count"`
	UnpricedCount    int     `json:"unpriced_count"`
}

func AggregateToDTO(a model.Aggregate) AggregateDTO {
	return AggregateDTO{
		TotalCount:        a.TotalCount,
		OKCount:           a.OKCount,
		InterruptedCount:  a.InterruptedCount,
		FailedCount:       a.FailedCount,
		SessionCount:      a.SessionCount,
		TotalInput:        a.TotalInput,
		InputUncached:     a.InputUncached,
		CacheRead:         a.CacheRead,
		CacheCreation:     a.CacheCreation,
		OutputTokens:      a.OutputTokens,
		CacheRate:         a.CacheRate,
		HasCacheRate:      a.HasCacheRate,
		AvgTTFTMs:         a.AvgTTFT.Milliseconds(),
		P50TTFTMs:         a.P50TTFT.Milliseconds(),
		P95TTFTMs:         a.P95TTFT.Milliseconds(),
		HasTTFT:           a.HasTTFT,
		AvgTotalDurMs:     a.AvgTotalDur.Milliseconds(),
		HasTotalDur:       a.HasTotalDur,
		AvgTPS:            a.AvgTPS,
		HasTPS:            a.HasTPS,
		AvgEffectiveTPS:   a.AvgEffectiveTPS,
		HasEffectiveTPS:   a.HasEffectiveTPS,
		TotalCostUSD:      a.TotalCostUSD,
		InputCostUSD:      a.InputCostUSD,
		CacheInputCostUSD: a.CacheInputCostUSD,
		OutputCostUSD:     a.OutputCostUSD,
		PricedCount:       a.PricedCount,
		UnpricedCount:     a.UnpricedCount,
	}
}

type ModelSummaryDTO struct {
	Key         string       `json:"key"`
	DisplayName string       `json:"display_name"`
	Agg         AggregateDTO `json:"agg"`
}

type DeviceSummaryDTO struct {
	DeviceID    string       `json:"device_id"`
	DisplayName string       `json:"display_name"`
	Agg         AggregateDTO `json:"agg"`
}

type TimeBucketDTO struct {
	Label         string `json:"label"`
	StartMs       int64  `json:"start_ms"`
	EndMs         int64  `json:"end_ms"`
	InputUncached int64  `json:"input_uncached"`
	CacheRead     int64  `json:"cache_read"`
	OutputTokens  int64  `json:"output_tokens"`
	Requests      int    `json:"requests"`
}

type ModelOptionDTO struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

type OverviewResponse struct {
	GeneratedAtMs int64              `json:"generated_at_ms"`
	TotalRecords  int                `json:"total_records"`
	SessionCount  int                `json:"session_count"`
	RangeHint     string             `json:"range_hint"`
	Agg           AggregateDTO       `json:"agg"`
	Buckets       []TimeBucketDTO    `json:"buckets"`
	Models        []ModelSummaryDTO  `json:"models"`
	Devices       []DeviceSummaryDTO `json:"devices"`
	AllDevices    []DeviceDTO        `json:"all_devices"`
	AllModels     []ModelOptionDTO   `json:"all_models"`
}

type RequestRowDTO struct {
	ID                string  `json:"id"`
	DeviceID          string  `json:"device_id"`
	DeviceName        string  `json:"device_name"`
	ConversationID    string  `json:"conversation_id"`
	ConversationTitle string  `json:"conversation_title"`
	Workspace         string  `json:"workspace"`
	IsSubagent        bool    `json:"is_subagent"`
	TimestampMs       int64   `json:"timestamp_ms"`
	FirstTokenMs      int64   `json:"first_token_ms,omitempty"`
	CompletedMs       int64   `json:"completed_ms,omitempty"`
	ModelBase         string  `json:"model_base"`
	ModelDisplay      string  `json:"model_display"`
	TotalInput        int64   `json:"total_input"`
	InputUncached     int64   `json:"input_uncached"`
	CacheRead         int64   `json:"cache_read"`
	CacheCreation     int64   `json:"cache_creation"`
	OutputTokens      int64   `json:"output_tokens"`
	CacheRate         float64 `json:"cache_rate"`
	HasCacheRate      bool    `json:"has_cache_rate"`
	ContextSize       int64   `json:"context_size,omitempty"`
	ContextLimit      int64   `json:"context_limit,omitempty"`
	TTFTMs            int64   `json:"ttft_ms"`
	StreamDurMs       int64   `json:"stream_dur_ms"`
	TotalDurMs        int64   `json:"total_dur_ms"`
	TPS               float64 `json:"tps"`
	HasTPS            bool    `json:"has_tps"`
	EffectiveTPS      float64 `json:"effective_tps"`
	HasEffectiveTPS   bool    `json:"has_effective_tps"`
	CostUSD           float64 `json:"cost_usd"`
	HasCost           bool    `json:"has_cost"`
	Status            uint8   `json:"status"`
	StatusLabel       string  `json:"status_label"`
	ResponseID        string  `json:"response_id,omitempty"`
}

type RequestsResponse struct {
	Total      int              `json:"total"`
	Page       int              `json:"page"`
	PageSize   int              `json:"page_size"`
	TotalPages int              `json:"total_pages"`
	Agg        AggregateDTO     `json:"agg"`
	Rows       []RequestRowDTO  `json:"rows"`
	AllDevices []DeviceDTO      `json:"all_devices"`
	AllModels  []ModelOptionDTO `json:"all_models"`
}

// NormalizeServerURL cleans user-provided server addresses.
func NormalizeServerURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if !strings.HasPrefix(s, "http://") && !strings.HasPrefix(s, "https://") {
		s = "http://" + s
	}
	return strings.TrimRight(s, "/")
}
