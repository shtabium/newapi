package service

import (
	"crypto/sha256"
	"fmt"
	"sync"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const historyScopeKey = "shtabium.responses.scope"

// Process-local, bounded positive evidence only. Never cache conversation data,
// credentials or raw provider fields. Eviction or restart means unknown origin.
var historyOrigins = struct {
	sync.Mutex
	known map[[32]byte]bool
	ring  [32768][32]byte
	next  int
}{known: make(map[[32]byte]bool)}

func historyKey(scope [32]byte, field, value string) [32]byte {
	h := sha256.New()
	h.Write(scope[:])
	h.Write([]byte(field))
	h.Write([]byte(value))
	return [32]byte(h.Sum(nil))
}

func ObserveShtabiumHistory(c *gin.Context, body []byte) {
	v, ok := c.Get(historyScopeKey)
	if !ok || gjson.GetBytes(body, "error").Type != gjson.Null {
		return
	}
	scope := v.([32]byte)
	record := func(item gjson.Result) {
		for _, field := range []string{"encrypted_content", "encrypted_function_args"} {
			value := item.Get(field)
			if value.Type != gjson.String || value.Str == "" {
				continue
			}
			key := historyKey(scope, field, value.Str)
			historyOrigins.Lock()
			if !historyOrigins.known[key] {
				delete(historyOrigins.known, historyOrigins.ring[historyOrigins.next])
				historyOrigins.ring[historyOrigins.next] = key
				historyOrigins.next = (historyOrigins.next + 1) % len(historyOrigins.ring)
				historyOrigins.known[key] = true
			}
			historyOrigins.Unlock()
		}
	}
	for _, path := range []string{"output", "response.output"} {
		for _, item := range gjson.GetBytes(body, path).Array() {
			record(item)
		}
	}
	if gjson.GetBytes(body, "type").Str == "response.output_item.done" {
		record(gjson.GetBytes(body, "item"))
	}
}

// Recompute after mapping on every attempt. A route may use several upstream
// accounts. Never replay a previous attempt's raw body after sanitization.
func PrepareShtabiumHistory(c *gin.Context, info *relaycommon.RelayInfo, req *dto.OpenAIResponsesRequest) (changed bool, compatible bool) {
	if _, ok := c.Get(ShtabiumAdmissionCatalogKey); !ok {
		return false, true
	}
	scope := sha256.Sum256([]byte(fmt.Sprintf("%d/%d/%d/%q/%q/%q/%q/%q", info.UserId, info.TokenId, info.ChannelId, info.ChannelBaseUrl, info.UpstreamModelName, info.Organization, info.ApiKey, c.GetHeader("X-Shtabium-Route"))))
	c.Set(historyScopeKey, scope)
	if req.PreviousResponseID != "" || len(req.Conversation) > 0 && string(req.Conversation) != "null" {
		return false, false
	}
	input := gjson.ParseBytes(req.Input)
	if !input.IsArray() {
		return false, true
	}
	items := make([]gjson.Result, 0)
	for _, item := range input.Array() {
		kind := item.Get("type").Str
		compact := kind == "compaction" || kind == "context_compaction" || kind == "compaction_summary"
		if compact && item.Get("encrypted_content").Str == "" {
			return false, false
		}
		skip := false
		for _, field := range []string{"encrypted_content", "encrypted_function_args"} {
			value := item.Get(field)
			if !value.Exists() {
				continue
			}
			key := historyKey(scope, field, value.Str)
			historyOrigins.Lock()
			known := historyOrigins.known[key]
			historyOrigins.Unlock()
			if known && value.Type == gjson.String {
				continue
			}
			if compact || field == "encrypted_function_args" && item.Get("arguments").Type != gjson.String {
				return false, false
			}
			changed = true
			if kind == "reasoning" {
				skip = true
				continue
			}
			clean, err := sjson.Delete(item.Raw, field)
			if err != nil {
				return false, false
			}
			item = gjson.Parse(clean)
		}
		if !skip {
			items = append(items, item)
		}
	}
	if changed {
		if len(items) == 0 {
			return false, false
		}
		raw := make([]byte, 0, len(req.Input))
		raw = append(raw, '[')
		for i, item := range items {
			if i != 0 {
				raw = append(raw, ',')
			}
			raw = append(raw, item.Raw...)
		}
		req.Input = append(raw, ']')
	}
	return changed, true
}
