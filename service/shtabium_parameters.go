package service

import (
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"github.com/tidwall/gjson"
)

const ShtabiumAdmissionCatalogKey = "shtabium_admission_catalog"

var shtabiumRequestNumber = regexp.MustCompile(`^-?(0|[1-9][0-9]{0,11})(\.[0-9]{1,12})?([eE][+-]?[0-9]{1,2})?$`)

// The immutable catalog admitted by token middleware, not another live metadata
// read, owns parameter validation for this logical request (including WS turns).
func ValidateShtabiumRequestParameters(c *gin.Context, info *relaycommon.RelayInfo) error {
	routeID := c.GetHeader("X-Shtabium-Route")
	if routeID == "" {
		return nil
	}
	value, ok := c.Get(ShtabiumAdmissionCatalogKey)
	if !ok {
		return errors.New("route admission snapshot missing")
	}
	catalog, ok := value.(*ShtabiumCatalog)
	if !ok || !catalog.Usable {
		return errors.New("route admission unavailable")
	}
	var selected *ShtabiumCatalogModel
	for _, route := range catalog.Routes {
		if route.ID != routeID {
			continue
		}
		for i := range route.Models {
			if route.Models[i].ID == info.OriginModelName {
				selected = &route.Models[i]
				break
			}
		}
	}
	if selected == nil {
		return errors.New("model is unavailable on selected route")
	}
	protocol := ""
	switch info.RelayFormat {
	case types.RelayFormatOpenAI:
		protocol = "openai"
	case types.RelayFormatOpenAIResponses:
		protocol = "openai-response"
	case types.RelayFormatOpenAIResponsesCompaction:
		protocol = "openai-response-compact"
	case types.RelayFormatClaude:
		protocol = "anthropic"
	case types.RelayFormatGemini:
		protocol = "gemini"
	}
	if protocol == "" {
		return nil
	} // Other protocol validators retain their own bounded typed contracts.
	if !slices.Contains(selected.Protocols, protocol) {
		return errors.New("protocol is unavailable on selected route")
	}
	body, err := common.Marshal(info.Request)
	if err != nil {
		return errors.New("request parameters could not be inspected")
	}
	allowed := map[string]bool{}
	for _, parameter := range selected.Parameters {
		path, exists := parameter.WirePaths[protocol]
		if !exists {
			continue
		}
		allowed[path] = true
		fact := gjson.GetBytes(body, path)
		if !fact.Exists() {
			continue
		}
		switch parameter.Kind {
		case "enum":
			if fact.Type != gjson.String || !slices.Contains(parameter.Values, fact.Str) {
				return errors.New("unsupported parameter selection: " + parameter.ID)
			}
		case "boolean":
			if fact.Type != gjson.True && fact.Type != gjson.False {
				return errors.New("invalid boolean parameter: " + parameter.ID)
			}
		case "number", "integer":
			if fact.Type != gjson.Number || !shtabiumRequestNumber.MatchString(fact.Raw) || parameter.Minimum == nil || parameter.Maximum == nil || parameter.Step == nil {
				return errors.New("invalid numeric parameter: " + parameter.ID)
			}
			actual, err := decimal.NewFromString(fact.Raw)
			if err != nil {
				return errors.New("invalid numeric parameter: " + parameter.ID)
			}
			minimum, errMin := decimal.NewFromString(*parameter.Minimum)
			maximum, errMax := decimal.NewFromString(*parameter.Maximum)
			step, errStep := decimal.NewFromString(*parameter.Step)
			if errMin != nil || errMax != nil || errStep != nil || !step.IsPositive() || actual.LessThan(minimum) || actual.GreaterThan(maximum) || !actual.Sub(minimum).Mod(step).IsZero() || parameter.Kind == "integer" && !actual.Equal(actual.Truncate(0)) {
				return errors.New("parameter outside allowed bounds: " + parameter.ID)
			}
		default:
			return errors.New("unsupported parameter descriptor")
		}
	}
	controls := []string{"reasoning.effort", "reasoning_effort", "temperature", "top_p", "max_tokens", "max_completion_tokens", "max_output_tokens", "service_tier", "text.verbosity", "verbosity"}
	if protocol == "gemini" {
		controls = []string{"generationConfig.temperature", "generationConfig.topP", "generationConfig.maxOutputTokens", "generationConfig.thinkingConfig.thinkingBudget", "generationConfig.thinkingConfig.thinkingLevel"}
	}
	for _, path := range controls {
		fact := gjson.GetBytes(body, path)
		if fact.Exists() && !allowed[path] {
			return errors.New("parameter not configured for selected model: " + path)
		}
	}
	if selected.OutputLimit != nil {
		maximum, _ := decimal.NewFromString(*selected.OutputLimit)
		for path := range allowed {
			if strings.HasSuffix(path, "max_tokens") || strings.HasSuffix(path, "max_completion_tokens") || strings.HasSuffix(path, "max_output_tokens") || strings.HasSuffix(path, "maxOutputTokens") {
				fact := gjson.GetBytes(body, path)
				if !fact.Exists() {
					continue
				}
				actual, err := decimal.NewFromString(fact.Raw)
				if err != nil || actual.GreaterThan(maximum) {
					return errors.New("output token limit exceeded")
				}
			}
		}
	}
	return nil
}
