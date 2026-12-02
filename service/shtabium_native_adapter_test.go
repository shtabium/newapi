package service

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestShtabiumNativeAdapterControlsMatchFinalWireValues(t *testing.T) {
	for _, protocol := range []string{"gemini", "anthropic"} {
		t.Run(protocol, func(t *testing.T) {
			effortPath, limitPath, maximum := "generationConfig.thinkingConfig.thinkingLevel", "generationConfig.maxOutputTokens", "65536"
			var format types.RelayFormat = types.RelayFormatGemini
			valid := `{"contents":[{"role":"user","parts":[{"text":"synthetic"}]}],"generationConfig":{"maxOutputTokens":16384,"thinkingConfig":{"thinkingLevel":"high"}},"toolConfig":{"includeServerSideToolInvocations":true}}`
			badEnum := `{"generationConfig":{"maxOutputTokens":16384,"thinkingConfig":{"thinkingLevel":"HIGH"}}}`
			badLimit := `{"generationConfig":{"maxOutputTokens":65537,"thinkingConfig":{"thinkingLevel":"high"}}}`
			if protocol == "anthropic" {
				effortPath, limitPath, maximum = "output_config.effort", "max_tokens", "128000"
				format = types.RelayFormatClaude
				valid = `{"model":"claude-opus-5-5","messages":[{"role":"user","content":"synthetic"}],"max_tokens":16384,"thinking":{"type":"adaptive","display":"summarized"},"output_config":{"effort":"high"}}`
				badEnum = `{"model":"claude-opus-5-5","max_tokens":16384,"output_config":{"effort":"HIGH"}}`
				badLimit = `{"model":"claude-opus-5-5","max_tokens":128001,"output_config":{"effort":"high"}}`
			}
			minimum, step := "1", "1"
			parameters := []ShtabiumParameter{
				{ID: "reasoning_effort", Kind: "enum", WirePaths: map[string]string{"openai-response": "reasoning.effort", protocol: effortPath}, Values: []string{"low", "medium", "high"}},
				{ID: "max_output_tokens", Kind: "integer", WirePaths: map[string]string{"openai-response": "max_output_tokens", protocol: limitPath}, Minimum: &minimum, Maximum: &maximum, Step: &step},
			}
			context, _ := gin.CreateTestContext(httptest.NewRecorder())
			context.Request = httptest.NewRequest("POST", "/synthetic-native", nil)
			context.Request.Header.Set("X-Shtabium-Route", "group:owned")
			context.Set(ShtabiumAdmissionCatalogKey, &ShtabiumCatalog{Usable: true, Routes: []ShtabiumCatalogRoute{{ID: "group:owned", Models: []ShtabiumCatalogModel{{ID: "synthetic", Protocols: []string{protocol, "openai-response"}, Parameters: parameters, OutputLimit: &maximum}}}}})
			for _, test := range []struct{ body, error string }{{valid, ""}, {badEnum, "unsupported parameter selection"}, {badLimit, "parameter outside allowed bounds"}} {
				// Decode afresh so a previous request cannot leave optional controls behind.
				var request dto.Request = &dto.GeminiChatRequest{}
				if protocol == "anthropic" {
					request = &dto.ClaudeRequest{}
				}
				require.NoError(t, common.Unmarshal([]byte(test.body), request))
				info := &relaycommon.RelayInfo{OriginModelName: "synthetic", RelayFormat: format, Request: request}
				err := ValidateShtabiumRequestParameters(context, info)
				if test.error == "" {
					require.NoError(t, err)
				} else {
					require.ErrorContains(t, err, test.error)
				}
			}
		})
	}
}
