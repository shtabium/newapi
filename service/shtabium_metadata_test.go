package service

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
)

func TestShtabiumConfiguredModelParametersReachAdmission(t *testing.T) {
	t.Setenv("SHTABIUM_MODEL_METADATA_FILE", "")
	policy, err := LoadShtabiumMetadata()
	require.NoError(t, err)
	route := ShtabiumRouteID("GPT Official")
	metadata, controls := policy.Model(route, "gpt-6.1-sol", []string{"openai-response"})
	require.Nil(t, metadata)
	require.Empty(t, controls)

	profile := ShtabiumModelMetadata{SourceReference: "https://developers.openai.com/api/docs/models/gpt-6.1-sol", Parameters: []ShtabiumParameter{{ID: "reasoning_effort", DisplayName: "Thinking", Kind: "enum", WirePaths: map[string]string{"openai-response": "reasoning.effort"}, Values: []string{"low", "medium", "high", "xhigh", "max"}}}}
	raw, err := common.Marshal(ShtabiumMetadataPolicy{Version: 1, Routes: map[string]map[string]ShtabiumModelMetadata{route: {"gpt-6.1-sol": profile}}})
	require.NoError(t, err)
	file := filepath.Join(t.TempDir(), "metadata.json")
	require.NoError(t, os.WriteFile(file, raw, 0600))
	t.Setenv("SHTABIUM_MODEL_METADATA_FILE", file)
	policy, err = LoadShtabiumMetadata()
	require.NoError(t, err)
	metadata, controls = policy.Model(route, "gpt-6.1-sol", []string{"openai-response"})
	require.NotNil(t, metadata)
	require.Len(t, controls, 1)
	context, _ := gin.CreateTestContext(httptest.NewRecorder())
	context.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	context.Request.Header.Set("X-Shtabium-Route", route)
	context.Set(ShtabiumAdmissionCatalogKey, &ShtabiumCatalog{Usable: true, Routes: []ShtabiumCatalogRoute{{ID: route, Models: []ShtabiumCatalogModel{{ID: "gpt-6.1-sol", Protocols: []string{"openai-response"}, Parameters: controls}}}}})
	for _, effort := range []string{"low", "medium", "high", "xhigh", "max", "none", "minimal"} {
		info := &relaycommon.RelayInfo{OriginModelName: "gpt-6.1-sol", RelayFormat: types.RelayFormatOpenAIResponses, Request: &dto.OpenAIResponsesRequest{Model: "gpt-6.1-sol", Reasoning: &dto.Reasoning{Effort: effort}}}
		err := ValidateShtabiumRequestParameters(context, info)
		if effort == "none" || effort == "minimal" {
			require.ErrorContains(t, err, "unsupported parameter selection")
		} else {
			require.NoError(t, err)
		}
	}
}

func TestShtabiumReviewedMetadataFixture(t *testing.T) {
	path := os.Getenv("BRIDGE_REVIEWED_METADATA_FIXTURE")
	if path == "" {
		t.Skip("operator metadata fixture probe")
	}
	t.Setenv("SHTABIUM_MODEL_METADATA_FILE", path)
	policy, err := LoadShtabiumMetadata()
	require.NoError(t, err)
	require.NotEmpty(t, policy.Routes)
	for route, models := range policy.Routes {
		for name := range models {
			entry, parameters := policy.Model(route, name, []string{"openai-response"})
			require.NotNil(t, entry)
			require.NotEmpty(t, parameters)
		}
	}
}

func TestShtabiumAdapterMetadataIsExplicitAndValidated(t *testing.T) {
	route := ShtabiumRouteID("GPT Official")
	for _, adapter := range []ShtabiumAdapter{{"gemini", "gemini"}, {"anthropic", "anthropic"}, {"xai", "openai-response"}, {"deepseek", "openai-response"}, {"deepseek", "openai"}, {"kimi", "openai"}, {"kimi", "openai-response"}, {"gemini", "openai"}, {"unknown", "openai-response"}, {"gemini", "https://foreign.example"}} {
		profile := ShtabiumModelMetadata{SourceReference: "https://example.com/qualification", Adapter: &adapter, Parameters: []ShtabiumParameter{}}
		raw, err := common.Marshal(ShtabiumMetadataPolicy{Version: 1, Routes: map[string]map[string]ShtabiumModelMetadata{route: {"opaque-model-id": profile}}})
		require.NoError(t, err)
		file := filepath.Join(t.TempDir(), "metadata.json")
		require.NoError(t, os.WriteFile(file, raw, 0600))
		t.Setenv("SHTABIUM_MODEL_METADATA_FILE", file)
		policy, err := LoadShtabiumMetadata()
		if adapter.valid() {
			require.NoError(t, err)
			metadata, _ := policy.Model(route, "opaque-model-id", []string{adapter.Protocol})
			require.Equal(t, &adapter, metadata.Adapter)
		} else {
			require.ErrorContains(t, err, "invalid provider adapter")
		}
	}
}
