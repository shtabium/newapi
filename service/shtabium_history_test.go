package service

import (
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"testing"
)

func TestShtabiumHistoryReroute(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	c.Set(ShtabiumAdmissionCatalogKey, true)
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelId: 1, UpstreamModelName: "a", ApiKey: "first"}}
	req := &dto.OpenAIResponsesRequest{}
	PrepareShtabiumHistory(c, info, req)
	ObserveShtabiumHistory(c, []byte(`{"output":[{"type":"compaction","encrypted_content":"opaque"}]}`))
	ObserveShtabiumHistory(c, []byte(`{"type":"response.output_item.done","item":{"type":"reasoning","encrypted_content":"secret"}}`))
	req.Input = []byte(`[{"type":"compaction","encrypted_content":"opaque"},{"type":"reasoning","encrypted_content":"secret"}]`)
	changed, ok := PrepareShtabiumHistory(c, info, req)
	require.True(t, ok)
	require.False(t, changed)
	info.ApiKey = "rotated"
	_, ok = PrepareShtabiumHistory(c, info, req)
	require.False(t, ok)
	info.ApiKey = "first"
	info.ChannelId = 2
	_, ok = PrepareShtabiumHistory(c, info, req)
	require.False(t, ok)
	info.ChannelId = 1
	info.UpstreamModelName = "b"
	req.Input = []byte(`[{"type":"reasoning","encrypted_content":"secret"},{"type":"function_call","call_id":"t","arguments":"{}"},{"type":"function_call_output","call_id":"t","output":"ok"}]`)
	changed, ok = PrepareShtabiumHistory(c, info, req)
	require.True(t, ok && changed)
	require.JSONEq(t, `[{"type":"function_call","call_id":"t","arguments":"{}"},{"type":"function_call_output","call_id":"t","output":"ok"}]`, string(req.Input))
}
