package relay

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/vertex"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

type hostedClaudeCacheBody struct {
	common.ReplayableBody
	ttlPath string
}

// Apply cache policy to a hosted request only once its outbound protocol is
// Anthropic Messages. A Responses-only proxy does not accept these fields.
func prepareHostedClaudeCache(c *gin.Context, info *relaycommon.RelayInfo, converted any, body []byte) ([]byte, string, error) {
	catalog, admitted := c.Get(service.ShtabiumAdmissionCatalogKey)
	if !admitted || catalog == nil {
		return body, "", nil
	}
	switch converted.(type) {
	case *dto.ClaudeRequest, *vertex.VertexAIClaudeRequest:
	default:
		return body, "", nil
	}
	switch info.OriginModelName {
	case "claude-fable-5", "claude-fable-5-1", "claude-fable-5-2",
		"claude-haiku-5-5", "claude-opus-4-6", "claude-opus-4-7",
		"claude-opus-4-8", "claude-opus-5", "claude-opus-5-5",
		"claude-sonnet-4-6", "claude-sonnet-5", "claude-sonnet-5-5":
	default:
		return body, "", nil
	}
	if gjson.GetBytes(body, "cache_control").Exists() ||
		gjson.GetBytes(body, "tools.#(cache_control)").Exists() ||
		gjson.GetBytes(body, "system.#(cache_control)").Exists() {
		return body, "", nil
	}
	turns := gjson.GetBytes(body, "messages").Array()
	for _, turn := range turns {
		if turn.Get("content.#(cache_control)").Exists() {
			return body, "", nil
		}
	}

	cachePath := "cache_control"
	switch info.ChannelType {
	case constant.ChannelTypeAnthropic:
		// The Messages API advances the breakpoint as the conversation grows.
	case constant.ChannelTypeAws, constant.ChannelTypeVertexAi:
		// A content-block checkpoint also works on native endpoints whose
		// automatic (top-level) cache option is model-dependent.
		system := gjson.GetBytes(body, "system")
		if system.Type == gjson.String && strings.TrimSpace(system.Str) != "" {
			var err error
			body, err = sjson.SetBytes(body, "system", []map[string]string{{"type": "text", "text": system.Str}})
			if err != nil {
				return nil, "", err
			}
			system = gjson.GetBytes(body, "system")
		}
		cachePath = ""
		parts := system.Array()
		for i := len(parts) - 1; i >= 0; i-- {
			if parts[i].Get("type").String() == "text" && parts[i].Get("text").String() != "" {
				cachePath = fmt.Sprintf("system.%d.cache_control", i)
				break
			}
		}
		for i := len(turns) - 1; i >= 0 && cachePath == ""; i-- {
			content := turns[i].Get("content")
			if turns[i].Get("role").String() != "user" {
				continue
			}
			if content.Type == gjson.String && strings.TrimSpace(content.Str) != "" {
				var err error
				body, err = sjson.SetBytes(body, fmt.Sprintf("messages.%d.content", i), []map[string]string{{"type": "text", "text": content.Str}})
				if err != nil {
					return nil, "", err
				}
				cachePath = fmt.Sprintf("messages.%d.content.0.cache_control", i)
				break
			}
			parts = content.Array()
			for j := len(parts) - 1; j >= 0; j-- {
				switch parts[j].Get("type").String() {
				case "text", "image", "document", "tool_result":
					cachePath = fmt.Sprintf("messages.%d.content.%d.cache_control", i, j)
				}
				if cachePath != "" {
					break
				}
			}
		}
		if cachePath == "" {
			return body, "", nil
		}
	default:
		return body, "", nil
	}
	body, err := sjson.SetRawBytes(body, cachePath, []byte("{\"type\":\"ephemeral\",\"ttl\":\"1h\"}"))
	return body, cachePath + ".ttl", err
}

func hourlyClaudeCacheRejected(apiErr *types.NewAPIError) bool {
	if apiErr == nil || apiErr.StatusCode != http.StatusBadRequest {
		return false
	}
	upstream, ok := apiErr.RelayError.(types.OpenAIError)
	var message, param string
	if ok && (upstream.Type == "invalid_request_error" || upstream.Type == "INVALID_ARGUMENT") {
		message, param = upstream.Message, upstream.Param
	} else {
		var validation interface {
			ErrorCode() string
			ErrorMessage() string
		}
		if !errors.As(apiErr, &validation) || validation.ErrorCode() != "ValidationException" {
			return false
		}
		message = validation.ErrorMessage()
	}
	message = strings.ToLower(message)
	field := strings.ToLower(param + " " + message)
	cacheField := strings.Contains(field, "cache_control") ||
		strings.Contains(field, "prompt cach")
	if !cacheField || !strings.Contains(field, "ttl") {
		return false
	}
	hour := strings.Contains(message, "1h") || strings.Contains(message, "1 hour")
	five := strings.Contains(message, "5m") || strings.Contains(message, "5 minute")
	return hour && (strings.Contains(message, "not supported") ||
		strings.Contains(message, "does not support") ||
		strings.Contains(message, "unsupported")) ||
		five && (strings.Contains(message, "only") || strings.Contains(message, "should be") ||
			strings.Contains(message, "must be"))
}

func runMessagesCapableRelay(c *gin.Context, info *relaycommon.RelayInfo, adaptor channel.Adaptor, body io.Reader) (any, *types.NewAPIError) {
	run := func(body io.Reader) (any, *types.NewAPIError) {
		result, err := adaptor.DoRequest(c, info, body)
		if err != nil {
			return nil, types.NewOpenAIError(err, types.ErrorCodeDoRequestFailed, http.StatusInternalServerError)
		}
		var response *http.Response
		if result != nil {
			response = result.(*http.Response)
			if response.StatusCode != http.StatusOK {
				return nil, service.RelayErrorHandler(c.Request.Context(), response, false)
			}
			if info.RelayFormat == types.RelayFormatClaude {
				info.IsStream = info.IsStream || strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream")
			}
		}
		return adaptor.DoResponse(c, response, info)
	}
	usage, apiErr := run(body)
	cacheBody, eligible := body.(hostedClaudeCacheBody)
	if !eligible || c.Writer.Written() || c.Request.Context().Err() != nil || !hourlyClaudeCacheRejected(apiErr) {
		return usage, apiErr
	}

	reader, err := cacheBody.NewReader()
	if err != nil {
		return nil, types.NewError(err, types.ErrorCodeReadRequestBodyFailed, types.ErrOptionWithSkipRetry())
	}
	defer reader.Close()
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, types.NewError(err, types.ErrorCodeReadRequestBodyFailed, types.ErrOptionWithSkipRetry())
	}
	// An omitted TTL requests five minutes and also works on Bedrock models
	// that reject the explicit ttl field for their default duration.
	data, err = sjson.DeleteBytes(data, cacheBody.ttlPath)
	if err != nil {
		return nil, types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
	}
	if rejected := requestplugin.Egress(c, info, data); rejected != nil {
		return nil, rejected
	}
	fallback, closer, err := relaycommon.NewOutboundJSONBody(data)
	if err != nil {
		return nil, types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
	}
	defer closer.Close()
	return run(fallback)
}
