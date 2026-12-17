package gateway

import "encoding/json"

// openAIUsage also aligns an existing top-level cache count for clients that
// read it before OpenAI's nested count. Fields the upstream omitted stay absent.
func openAIUsage(raw json.RawMessage) (json.RawMessage, bool) {
	out, changed := openAIUsageDetails(raw)
	if !bodyHas(out, `"cached_tokens"`) {
		return out, changed
	}
	var m map[string]json.RawMessage
	if decodeJSON(out, &m) != nil || m == nil {
		return out, changed
	}
	top, had := m["cached_tokens"]
	if !had {
		return out, changed
	}
	var cu cUsage
	if decodeJSON(out, &cu) != nil {
		return out, changed
	}
	u := cu.usage()
	if u.CacheRead == 0 && u.CacheWrite == 0 {
		return out, changed
	}
	var n float64
	if json.Unmarshal(top, &n) == nil && n == float64(u.CacheRead) {
		return out, changed
	}
	m["cached_tokens"], _ = marshalPlain(u.CacheRead)
	aligned, err := marshalPlain(m)
	if err != nil {
		return out, changed
	}
	return aligned, true
}
