package relay

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/vertex"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	bedrock "github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestHostedClaudeToolBudgetChecksFinalAttemptWithoutBlockingLargeHistory(t *testing.T) {
	const route, modelName = "group:test", "claude-opus-5-5"
	const tool = `{"name":"lookup","description":"look up a record","input_schema":{"type":"object"}}`
	for _, tc := range []struct {
		name                                                      string
		limit                                                     int
		managed, passthrough, disk, override, rejected, duplicate bool
	}{
		{name: "equal tool budget with large history and image", limit: len(tool) + 2, managed: true, passthrough: true},
		{name: "qualified wire data counts channel overrides", limit: len(tool) + 2, managed: true, override: true, rejected: true},
		{name: "pass through disk body remains subject to the budget", limit: len(tool) + 1, managed: true, passthrough: true, disk: true, rejected: true},
		{name: "pass through decoder counts the effective declaration list", limit: len(tool) + 1, managed: true, passthrough: true, duplicate: true, rejected: true},
		{name: "no explicit budget", managed: true, override: true},
		{name: "unmanaged route", limit: 1, passthrough: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sends atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				sends.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadGateway)
				_, _ = io.WriteString(w, `{"type":"error","error":{"type":"upstream_error","message":"fixture"}}`)
			}))
			defer upstream.Close()
			raw := `{"model":"` + modelName + `","max_tokens":128,"messages":[{"role":"user","content":[{"type":"text","text":"` + strings.Repeat("history ", 4096) + `"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AA=="}}]}],"tools":[` + tool + `]}`
			if tc.duplicate {
				raw = `{"tools":[],` + raw[1:]
			}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(raw))
			c.Request.Header.Set("Content-Type", "application/json")
			t.Cleanup(func() { common.CleanupBodyStorage(c) })
			if tc.managed {
				c.Request.Header.Set("X-Shtabium-Route", route)
			}
			c.Set(service.ShtabiumAdmissionCatalogKey, &service.ShtabiumCatalog{Usable: true, Routes: []service.ShtabiumCatalogRoute{
				{ID: route, Models: []service.ShtabiumCatalogModel{{ID: modelName, MaxRequestToolBytes: tc.limit}}},
			}})
			common.SetContextKey(c, constant.ContextKeyOriginalModel, modelName)
			common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeAnthropic)
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
			common.SetContextKey(c, constant.ContextKeyChannelKey, "fixture")
			common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{PassThroughBodyEnabled: tc.passthrough})
			if tc.override {
				var expanded []any
				require.NoError(t, common.Unmarshal([]byte(`[`+tool+`,`+strings.Replace(tool, "lookup", "another_tool", 1)+`]`), &expanded))
				common.SetContextKey(c, constant.ContextKeyChannelParamOverride, map[string]any{"operations": []any{map[string]any{"path": "tools", "mode": "set", "value": expanded}}})
			}
			if tc.disk {
				previous := common.GetDiskCacheConfig()
				t.Cleanup(func() { common.SetDiskCacheConfig(previous) })
				common.SetDiskCacheConfig(common.DiskCacheConfig{Enabled: true, ThresholdMB: 1, MaxSizeMB: 8, Path: t.TempDir()})
				c.Request.Body = io.NopCloser(strings.NewReader(strings.Replace(raw, "AA==", strings.Repeat("A", 1<<20), 1)))
				c.Request.ContentLength = int64(len(raw) - 4 + (1 << 20))
				storage, err := common.GetBodyStorage(c)
				require.NoError(t, err)
				require.True(t, storage.IsDisk())
			}
			req, err := helper.GetAndValidateClaudeRequest(c)
			require.NoError(t, err)
			apiErr := ClaudeHelper(c, relaycommon.GenRelayInfoClaude(c, req))
			require.NotNil(t, apiErr)
			if tc.rejected {
				assert.Equal(t, http.StatusRequestEntityTooLarge, apiErr.StatusCode)
				assert.Equal(t, types.ErrorCode("request_tool_budget_exceeded"), apiErr.GetErrorCode())
				assert.Zero(t, sends.Load())
			} else {
				assert.Equal(t, int32(1), sends.Load(), "%v", apiErr)
			}
		})
	}
}

func TestHostedClaudeCacheFollowsOutboundProtocolAndPreservesExplicitPolicy(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set(service.ShtabiumAdmissionCatalogKey, &service.ShtabiumCatalog{})
	info := &relaycommon.RelayInfo{OriginModelName: "claude-fable-5-2", ChannelMeta: &relaycommon.ChannelMeta{}}
	body := []byte("{\"system\":\"stable instructions\",\"messages\":[{\"role\":\"user\",\"content\":\"question\"}]}")
	info.ChannelType = constant.ChannelTypeAnthropic
	ready, path, err := prepareHostedClaudeCache(c, info, &dto.ClaudeRequest{}, body)
	require.NoError(t, err)
	assert.Equal(t, "cache_control.ttl", path)
	assert.Equal(t, "1h", gjson.GetBytes(ready, path).Str)
	assert.Equal(t, "question", gjson.GetBytes(ready, "messages.0.content").Str)

	info.ChannelType = constant.ChannelTypeAws
	ready, path, err = prepareHostedClaudeCache(c, info, &dto.ClaudeRequest{}, body)
	require.NoError(t, err)
	assert.Equal(t, "system.0.cache_control.ttl", path)
	assert.Equal(t, "1h", gjson.GetBytes(ready, path).Str)
	assert.Equal(t, "stable instructions", gjson.GetBytes(ready, "system.0.text").Str)

	info.ChannelType = constant.ChannelTypeVertexAi
	ready, path, err = prepareHostedClaudeCache(c, info, &vertex.VertexAIClaudeRequest{}, body)
	require.NoError(t, err)
	assert.Equal(t, "1h", gjson.GetBytes(ready, path).Str)

	for _, explicit := range []string{
		"{\"cache_control\":{\"type\":\"ephemeral\"}}",
		"{\"tools\":[{\"type\":\"function\",\"cache_control\":{\"type\":\"ephemeral\"}}]}",
		"{\"system\":[{\"type\":\"text\",\"text\":\"x\",\"cache_control\":{\"type\":\"ephemeral\"}}]}",
		"{\"messages\":[{\"role\":\"user\",\"content\":[{\"type\":\"text\",\"text\":\"x\",\"cache_control\":{\"type\":\"ephemeral\"}}]}]}",
	} {
		same, key, err := prepareHostedClaudeCache(c, info, &dto.ClaudeRequest{}, []byte(explicit))
		require.NoError(t, err)
		assert.Empty(t, key)
		assert.Equal(t, explicit, string(same))
	}
	same, path, err := prepareHostedClaudeCache(c, info, &dto.OpenAIResponsesRequest{}, body)
	require.NoError(t, err)
	assert.Empty(t, path)
	assert.Equal(t, body, same)

	unmanaged, _ := gin.CreateTestContext(httptest.NewRecorder())
	same, path, err = prepareHostedClaudeCache(unmanaged, info, &dto.ClaudeRequest{}, body)
	require.NoError(t, err)
	assert.Empty(t, path)
	assert.Equal(t, body, same)
}

func TestHostedClaudeCacheSurvivesResponsesConversion(t *testing.T) {
	const tool = `{"type":"function","name":"lookup","parameters":{"type":"object","properties":{"key":{"type":"string"}}}}`
	raw := `{"model":"claude-fable-5-2","input":[{"role":"user","content":"question"},{"type":"additional_tools","tools":[` + tool +
		`]}],"tools":[` + tool + `],"max_output_tokens":128,"stream":true}`
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(raw))
	c.Set(service.ShtabiumAdmissionCatalogKey, &service.ShtabiumCatalog{})
	common.SetContextKey(c, constant.ContextKeyOriginalModel, "claude-fable-5-2")
	common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeAnthropic)
	var req dto.OpenAIResponsesRequest
	require.NoError(t, common.Unmarshal([]byte(raw), &req))
	info := relaycommon.GenRelayInfoResponses(c, &req)
	_, body, closer, apiErr := PrepareResponsesRequest(c, info, &req)
	require.Nil(t, apiErr)
	defer closer.Close()
	_, wrapsFallback := body.(hostedClaudeCacheBody)
	require.True(t, wrapsFallback)
	wire, err := io.ReadAll(body)
	require.NoError(t, err)
	assert.Equal(t, "1h", gjson.GetBytes(wire, "cache_control.ttl").Str)
	assert.Equal(t, "question", gjson.GetBytes(wire, "messages.0.content.0.text").Str)
	assert.Len(t, gjson.GetBytes(wire, "tools").Array(), 1)
	assert.Equal(t, "string", gjson.GetBytes(wire, "tools.0.input_schema.properties.key.type").Str)
}

func TestHostedClaudeResponsesConversionKeepsStandaloneCodexAppResult(t *testing.T) {
	raw := `{"model":"claude-fable-5-2","input":[{"type":"function_call_output","id":"codex-app-item","name":"open_page","namespace":"connector","output":"synthetic app result"},{"role":"user","content":"question"}],"max_output_tokens":128,"stream":true}`
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(raw))
	common.SetContextKey(c, constant.ContextKeyOriginalModel, "claude-fable-5-2")
	common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeAnthropic)
	var req dto.OpenAIResponsesRequest
	require.NoError(t, common.Unmarshal([]byte(raw), &req))
	info := relaycommon.GenRelayInfoResponses(c, &req)
	_, body, closer, apiErr := PrepareResponsesRequest(c, info, &req)
	require.Nil(t, apiErr)
	defer closer.Close()
	wire, err := io.ReadAll(body)
	require.NoError(t, err)
	assert.Equal(t, "user", gjson.GetBytes(wire, "messages.0.role").Str)
	assert.Equal(t, "Codex tool result from connector.open_page", gjson.GetBytes(wire, "messages.0.content.0.text").Str)
	assert.Equal(t, "synthetic app result", gjson.GetBytes(wire, "messages.0.content.1.text").Str)
	assert.NotContains(t, string(wire), "tool_use_id")
}

type hourlyCacheAdaptor struct {
	channel.Adaptor
	send    func(*gin.Context, []byte, int) (any, error)
	bodies  [][]byte
	handled int
}

func (a *hourlyCacheAdaptor) DoRequest(c *gin.Context, _ *relaycommon.RelayInfo, reader io.Reader) (any, error) {
	body, err := io.ReadAll(reader)
	if err != nil {
		return nil, err
	}
	a.bodies = append(a.bodies, body)
	return a.send(c, body, len(a.bodies))
}

func (a *hourlyCacheAdaptor) DoResponse(_ *gin.Context, resp *http.Response, _ *relaycommon.RelayInfo) (any, *types.NewAPIError) {
	a.handled++
	_ = resp.Body.Close()
	return &dto.Usage{PromptTokens: 12}, nil
}

func TestHostedClaudeCacheRetriesOnlyAnExplicitPreOutputTTLRejection(t *testing.T) {
	rejection := "{\"type\":\"error\",\"error\":{\"type\":\"invalid_request_error\",\"message\":\"cache_control.ttl: 1h is not supported\"}}"
	other := "{\"error\":{\"type\":\"invalid_request_error\",\"message\":\"messages format is invalid\"}}"
	for _, tc := range []struct {
		name      string
		first     string
		transport bool
		output    bool
		twice     bool
		attempts  int
		handled   int
	}{
		{name: "rejected TTL then accepted default", first: rejection, attempts: 2, handled: 1},
		{name: "rejected twice", first: rejection, twice: true, attempts: 2},
		{name: "unrelated 400", first: other, attempts: 1},
		{name: "unknown outcome", transport: true, attempts: 1},
		{name: "response already written", first: rejection, output: true, attempts: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			info := &relaycommon.RelayInfo{RelayFormat: types.RelayFormatOpenAIResponses}
			request := []byte("{\"cache_control\":{\"type\":\"ephemeral\",\"ttl\":\"1h\"},\"messages\":[{\"role\":\"user\",\"content\":\"fixture\"}]}")
			body, closeBody, err := relaycommon.NewOutboundJSONBody(request)
			require.NoError(t, err)
			defer closeBody.Close()
			a := &hourlyCacheAdaptor{send: func(c *gin.Context, _ []byte, n int) (any, error) {
				if tc.transport {
					return nil, errors.New("upstream timeout")
				}
				if tc.output {
					_, _ = c.Writer.WriteString("partial")
				}
				status, data := http.StatusOK, "{}"
				if n == 1 || tc.twice {
					status, data = http.StatusBadRequest, tc.first
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(data))}, nil
			}}
			_, apiErr := runMessagesCapableRelay(c, info, a, hostedClaudeCacheBody{ReplayableBody: body, ttlPath: "cache_control.ttl"})
			assert.Len(t, a.bodies, tc.attempts)
			assert.Equal(t, tc.handled, a.handled)
			if tc.handled == 0 {
				require.NotNil(t, apiErr)
			} else {
				require.Nil(t, apiErr)
			}
			if tc.attempts == 2 {
				assert.JSONEq(t, "{\"cache_control\":{\"type\":\"ephemeral\"},\"messages\":[{\"role\":\"user\",\"content\":\"fixture\"}]}", string(a.bodies[1]))
			}
		})
	}
	awsRejection := &bedrock.ValidationException{Message: common.GetPointer("Prompt caching TTL 1h is not supported for this model")}
	assert.True(t, hourlyClaudeCacheRejected(types.NewErrorWithStatusCode(awsRejection, types.ErrorCodeAwsInvokeError, http.StatusBadRequest)))
	assert.False(t, hourlyClaudeCacheRejected(types.NewErrorWithStatusCode(awsRejection, types.ErrorCodeAwsInvokeError, http.StatusTooManyRequests)))
}
