package source

import (
	"fmt"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protowire"
)

type GenMetaParsed struct {
	StepIdxs []int
	ErrorMsg string

	ModelBase        string
	ModelBaseDisplay string
	ModelFull        string

	InputUncached  int64
	CacheRead      int64
	CacheCreation  int64
	OutputTokens   int64
	ThinkingTokens int64
	ContentTokens  int64

	ContextSize  int64
	ContextLimit int64

	TTFT      time.Duration
	StreamDur time.Duration

	RequestID  string
	ResponseID string
}

type StepTimestamps struct {
	CreatedAt    time.Time
	FirstTokenAt time.Time
	CompletedAt  time.Time
}

// DecodeGenMetadata decodes a row blob from conversations/*.db gen_metadata.data.
func DecodeGenMetadata(data []byte) (GenMetaParsed, error) {
	var out GenMetaParsed
	b := data
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return out, fmt.Errorf("gen_metadata tag: %w", protowire.ParseError(n))
		}
		b = b[n:]
		switch {
		case num == 1 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return out, fmt.Errorf("gen_metadata.inner: %w", protowire.ParseError(m))
			}
			b = b[m:]
			if err := decodeGenInner(v, &out); err != nil {
				return out, err
			}
		case num == 2 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return out, fmt.Errorf("gen_metadata.step_idxs: %w", protowire.ParseError(m))
			}
			b = b[m:]
			for len(v) > 0 {
				idx, k := protowire.ConsumeVarint(v)
				if k < 0 {
					return out, fmt.Errorf("gen_metadata.step_idx varint: %w", protowire.ParseError(k))
				}
				v = v[k:]
				out.StepIdxs = append(out.StepIdxs, int(idx))
			}
		case num == 2 && typ == protowire.VarintType:
			idx, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return out, fmt.Errorf("gen_metadata.step_idx: %w", protowire.ParseError(m))
			}
			b = b[m:]
			out.StepIdxs = append(out.StepIdxs, int(idx))
		case num == 5 && typ == protowire.BytesType:
			v, m := protowire.ConsumeString(b)
			if m < 0 {
				return out, fmt.Errorf("gen_metadata.error: %w", protowire.ParseError(m))
			}
			b = b[m:]
			out.ErrorMsg = v
		default:
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				return out, fmt.Errorf("gen_metadata skip field %d: %w", num, protowire.ParseError(m))
			}
			b = b[m:]
		}
	}

	out.ModelBase, out.ModelBaseDisplay = NormalizeBaseModel(out.ModelBase, out.ModelFull)
	if out.ModelFull == "" {
		out.ModelFull = out.ModelBaseDisplay
	}
	return out, nil
}

func decodeGenInner(b []byte, out *GenMetaParsed) error {
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return fmt.Errorf("gen_inner tag: %w", protowire.ParseError(n))
		}
		b = b[n:]
		switch {
		case num == 4 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return fmt.Errorf("gen_inner.usage: %w", protowire.ParseError(m))
			}
			b = b[m:]
			if err := decodeModelUsage(v, out); err != nil {
				return err
			}
		case num == 9 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return fmt.Errorf("gen_inner.ctx: %w", protowire.ParseError(m))
			}
			b = b[m:]
			decodeContextStats(v, out)
		case num == 11 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return fmt.Errorf("gen_inner.ttft: %w", protowire.ParseError(m))
			}
			b = b[m:]
			out.TTFT = decodeDuration(v)
		case num == 12 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return fmt.Errorf("gen_inner.stream_dur: %w", protowire.ParseError(m))
			}
			b = b[m:]
			out.StreamDur = decodeDuration(v)
		case num == 19 && typ == protowire.BytesType:
			v, m := protowire.ConsumeString(b)
			if m < 0 {
				return fmt.Errorf("gen_inner.model_base: %w", protowire.ParseError(m))
			}
			b = b[m:]
			out.ModelBase = v
		case num == 20 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return fmt.Errorf("gen_inner.kv: %w", protowire.ParseError(m))
			}
			b = b[m:]
			if k, val := decodeStringPair(v); k == "request_id" {
				out.RequestID = val
			}
		case num == 21 && typ == protowire.BytesType:
			v, m := protowire.ConsumeString(b)
			if m < 0 {
				return fmt.Errorf("gen_inner.model_full: %w", protowire.ParseError(m))
			}
			b = b[m:]
			out.ModelFull = v
		default:
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				return fmt.Errorf("gen_inner skip field %d: %w", num, protowire.ParseError(m))
			}
			b = b[m:]
		}
	}
	return nil
}

func decodeModelUsage(b []byte, out *GenMetaParsed) error {
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return fmt.Errorf("usage tag: %w", protowire.ParseError(n))
		}
		b = b[n:]
		switch {
		case num == 2 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return protowire.ParseError(m)
			}
			b = b[m:]
			out.InputUncached = int64(v)
		case num == 3 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return protowire.ParseError(m)
			}
			b = b[m:]
			out.OutputTokens = int64(v)
		case num == 4 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return protowire.ParseError(m)
			}
			b = b[m:]
			out.CacheCreation = int64(v)
		case num == 5 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return protowire.ParseError(m)
			}
			b = b[m:]
			out.CacheRead = int64(v)
		case num == 9 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return protowire.ParseError(m)
			}
			b = b[m:]
			out.ThinkingTokens = int64(v)
		case num == 10 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return protowire.ParseError(m)
			}
			b = b[m:]
			out.ContentTokens = int64(v)
		case num == 11 && typ == protowire.BytesType:
			v, m := protowire.ConsumeString(b)
			if m < 0 {
				return protowire.ParseError(m)
			}
			b = b[m:]
			out.ResponseID = v
		default:
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				return protowire.ParseError(m)
			}
			b = b[m:]
		}
	}
	return nil
}

func decodeContextStats(b []byte, out *GenMetaParsed) {
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return
		}
		b = b[n:]
		if num == 10 && typ == protowire.BytesType {
			sub, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return
			}
			b = b[m:]
			for len(sub) > 0 {
				snum, styp, sn := protowire.ConsumeTag(sub)
				if sn < 0 {
					return
				}
				sub = sub[sn:]
				if styp == protowire.VarintType && (snum == 1 || snum == 4) {
					v, sm := protowire.ConsumeVarint(sub)
					if sm < 0 {
						return
					}
					sub = sub[sm:]
					if snum == 1 {
						out.ContextSize = int64(v)
					} else {
						out.ContextLimit = int64(v)
					}
				} else {
					sm := protowire.ConsumeFieldValue(snum, styp, sub)
					if sm < 0 {
						return
					}
					sub = sub[sm:]
				}
			}
		} else {
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				return
			}
			b = b[m:]
		}
	}
}

func decodeDuration(b []byte) time.Duration {
	var sec, nanos int64
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return 0
		}
		b = b[n:]
		if typ == protowire.VarintType && (num == 1 || num == 2) {
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return 0
			}
			b = b[m:]
			if num == 1 {
				sec = int64(v)
			} else {
				nanos = int64(v)
			}
		} else {
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				return 0
			}
			b = b[m:]
		}
	}
	if sec < 0 || nanos < 0 {
		return 0
	}
	return time.Duration(sec)*time.Second + time.Duration(nanos)
}

func decodeTimestamp(b []byte) time.Time {
	var sec, nanos int64
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return time.Time{}
		}
		b = b[n:]
		if typ == protowire.VarintType && (num == 1 || num == 2) {
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return time.Time{}
			}
			b = b[m:]
			if num == 1 {
				sec = int64(v)
			} else {
				nanos = int64(v)
			}
		} else {
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				return time.Time{}
			}
			b = b[m:]
		}
	}
	if sec <= 0 {
		return time.Time{}
	}
	return time.Unix(sec, nanos).Local()
}

func decodeStringPair(b []byte) (string, string) {
	var k, v string
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return k, v
		}
		b = b[n:]
		if typ == protowire.BytesType && (num == 1 || num == 2) {
			s, m := protowire.ConsumeString(b)
			if m < 0 {
				return k, v
			}
			b = b[m:]
			if num == 1 {
				k = s
			} else {
				v = s
			}
		} else {
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				return k, v
			}
			b = b[m:]
		}
	}
	return k, v
}

// DecodeStepTimestamps extracts created/first_token/completed timestamps from steps.metadata.
func DecodeStepTimestamps(data []byte) (StepTimestamps, error) {
	var out StepTimestamps
	b := data
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return out, fmt.Errorf("step_meta tag: %w", protowire.ParseError(n))
		}
		b = b[n:]
		switch {
		case num == 1 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			b = b[m:]
			out.CreatedAt = decodeTimestamp(v)
		case num == 6 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			b = b[m:]
			out.FirstTokenAt = decodeTimestamp(v)
		case num == 7 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			b = b[m:]
			out.CompletedAt = decodeTimestamp(v)
		default:
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			b = b[m:]
		}
	}
	return out, nil
}

// NormalizeBaseModel returns (normalizedKey, displayName) for base model grouping.
// Effort/tier suffixes and backend routing aliases (e.g. "gemini-4-hydrogen-tiered-high",
// "gemini-flash-worker-agy", "gemini-pro-orchestrator-neon") are merged under the canonical base model.
func NormalizeBaseModel(rawBase, fullLabel string) (string, string) {
	rawTrim := strings.TrimSpace(rawBase)
	rawLower := strings.ToLower(rawTrim)
	fullTrim := strings.TrimSpace(fullLabel)
	stripped := stripEffortParens(fullTrim)

	rawKey := canonicalizeModelKey(rawLower)
	strippedSlug := canonicalizeModelKey(slugifyModelName(stripped))

	key := rawKey
	if strippedSlug != "" && (key == "" || isCanonicalFamilySlug(strippedSlug)) {
		key = strippedSlug
	}
	orchKey, orchDisp := normalizeOrchestratorLabel(fullTrim)
	if (key == "" || key == "orchestrator") && orchKey != "" {
		key = orchKey
	}
	if key == "" {
		return "unknown", "Unknown"
	}

	display := stripped
	if orchDisp != "" && (display == "" || strings.EqualFold(display, "orchestrator")) {
		display = orchDisp
	}
	if key == "gemini-4-hydrogen" && (display == "" || strings.Contains(strings.ToLower(display), "hydrogen")) {
		display = "Gemini 4 Hydrogen"
	}
	if d, ok := canonicalModelDisplay(key); ok && key != rawLower && (display == "" || strings.EqualFold(display, "orchestrator")) {
		display = d
	}
	if display == "" {
		display = rawTrim
	}
	return key, display
}

func normalizeOrchestratorLabel(fullLabel string) (string, string) {
	lower := strings.ToLower(fullLabel)
	if !strings.HasPrefix(lower, "orchestrator (") || !strings.HasSuffix(lower, ")") {
		return "", ""
	}
	inner := strings.TrimSpace(lower[len("orchestrator (") : len(lower)-1])
	switch inner {
	case "carbon":
		return "gemini-4-carbon", "Gemini 4 Carbon"
	case "neon":
		return "gemini-4-neon", "Gemini 4 Neon"
	case "argon":
		return "gemini-4-argon", "Gemini 4 Argon"
	case "hydrogen":
		return "gemini-4-hydrogen", "Gemini 4 Hydrogen"
	default:
		return "", ""
	}
}

func slugifyModelName(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToLower(strings.Join(strings.Fields(s), "-"))
}

func canonicalizeModelKey(key string) string {
	if key == "" {
		return ""
	}
	if base, _, found := strings.Cut(key, "-tiered"); found && base != "" {
		key = base
	}
	switch {
	case key == "gemini-flash-worker-agy", strings.HasPrefix(key, "gemini-4-hydrogen"):
		return "gemini-4-hydrogen"
	case key == "gemini-pro-orchestrator", key == "gemini-pro-orchestrator-carbon":
		return "gemini-4-carbon"
	case key == "gemini-pro-orchestrator-neon":
		return "gemini-4-neon"
	case key == "gemini-pro-orchestrator-argon":
		return "gemini-4-argon"
	}
	return key
}

func isCanonicalFamilySlug(slug string) bool {
	for _, prefix := range []string{"gemini-", "claude-", "gpt-", "o1-", "o3-", "o4-"} {
		if strings.HasPrefix(slug, prefix) {
			return true
		}
	}
	return false
}

func canonicalModelDisplay(key string) (string, bool) {
	switch key {
	case "gemini-4-hydrogen":
		return "Gemini 4 Hydrogen", true
	case "gemini-4-carbon":
		return "Gemini 4 Carbon", true
	case "gemini-4-neon":
		return "Gemini 4 Neon", true
	case "gemini-4-argon":
		return "Gemini 4 Argon", true
	default:
		return "", false
	}
}

func stripEffortParens(s string) string {
	if !strings.HasSuffix(s, ")") {
		return s
	}
	open := strings.LastIndexByte(s, '(')
	if open <= 0 {
		return s
	}
	return strings.TrimSpace(s[:open])
}
