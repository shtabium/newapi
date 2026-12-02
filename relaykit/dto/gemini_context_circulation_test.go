package dto

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGeminiNativeContextCirculationRoundTrip(t *testing.T) {
	raw := []byte(`{"contents":[{"role":"model","parts":[{"toolCall":{"id":"s1","toolType":"GOOGLE_SEARCH","args":{"query":"synthetic"}},"thoughtSignature":"signed-call"},{"toolResponse":{"id":"s1","toolType":"GOOGLE_SEARCH","response":{"result":"synthetic"}},"thoughtSignature":"signed-result"}]}],"tools":[{"googleSearch":{}},{"functionDeclarations":[{"name":"client","parametersJsonSchema":{"type":"object"}}]}],"toolConfig":{"includeServerSideToolInvocations":true}}`)
	var request GeminiChatRequest
	require.NoError(t, json.Unmarshal(raw, &request))
	require.NotNil(t, request.ToolConfig.IncludeServerSideToolInvocations)
	require.True(t, *request.ToolConfig.IncludeServerSideToolInvocations)
	encoded, err := json.Marshal(request)
	require.NoError(t, err)
	var before, after map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &before))
	require.NoError(t, json.Unmarshal(encoded, &after))
	for _, key := range []string{"contents", "tools", "toolConfig"} {
		require.JSONEq(t, string(before[key]), string(after[key]), key)
	}
}
