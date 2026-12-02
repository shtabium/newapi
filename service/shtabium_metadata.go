package service

import (
	"errors"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
)

// Operator-qualified route/model facts, not guessed from model names. This file
// belongs to NewAPI: Core and clients cannot add entitlements or pricing here.
type ShtabiumParameter struct {
	ID           string            `json:"id"`
	DisplayName  string            `json:"displayName"`
	Kind         string            `json:"kind"`
	WirePaths    map[string]string `json:"wirePaths"`
	Values       []string          `json:"values"`
	Minimum      *string           `json:"minimum"`
	Maximum      *string           `json:"maximum"`
	Step         *string           `json:"step"`
	DefaultValue *string           `json:"defaultValue"`
}

// Adapter describes the public wire dialect, never a physical upstream or URL.
// Bridge compiles Codex requests; NewAPI remains the admission/billing owner.
type ShtabiumAdapter struct {
	Provider string `json:"provider"`
	Protocol string `json:"protocol"`
}

func (a ShtabiumAdapter) valid() bool {
	switch a.Provider {
	case "gemini":
		return a.Protocol == "gemini"
	case "anthropic":
		return a.Protocol == "anthropic"
	case "xai":
		return a.Protocol == "openai-response"
	case "deepseek":
		return a.Protocol == "openai-response" || a.Protocol == "openai"
	case "kimi":
		return a.Protocol == "openai" || a.Protocol == "openai-response"
	}
	return false
}

type ShtabiumModelMetadata struct {
	Adapter         *ShtabiumAdapter `json:"adapter,omitempty"`
	SourceReference string           `json:"sourceReference"`
	ContextLimit    *string          `json:"contextLimit"`
	OutputLimit     *string          `json:"outputLimit"`
	// Optional wire budget for tool declarations on Anthropic Messages attempts.
	// Zero leaves requests unchanged; this is not a model context token limit.
	MaxRequestToolBytes int                 `json:"maxRequestToolBytes,omitempty"`
	Parameters          []ShtabiumParameter `json:"parameters"`
}
type ShtabiumMetadataPolicy struct {
	Version int                                         `json:"version"`
	Routes  map[string]map[string]ShtabiumModelMetadata `json:"routes"`
}

var shtabiumParameterID = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
var shtabiumWirePath = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}(\.[A-Za-z][A-Za-z0-9_]{0,63}){0,3}$`)
var shtabiumMetadataDecimal = regexp.MustCompile(`^-?(0|[1-9][0-9]{0,11})(\.[0-9]{1,12})?$`)
var shtabiumMetadataLimit = regexp.MustCompile(`^[1-9][0-9]{0,11}$`)

func LoadShtabiumMetadata() (*ShtabiumMetadataPolicy, error) {
	path := os.Getenv("SHTABIUM_MODEL_METADATA_FILE")
	policy := &ShtabiumMetadataPolicy{Version: 1, Routes: map[string]map[string]ShtabiumModelMetadata{}}
	if path == "" {
		return policy, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, 1024*1024+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > 1024*1024 || common.Unmarshal(raw, policy) != nil || policy.Version != 1 || len(policy.Routes) > 256 {
		return nil, errors.New("invalid model metadata policy")
	}
	for route, models := range policy.Routes {
		if _, err := ShtabiumRouteGroup(route); err != nil || len(models) > 10000 {
			return nil, errors.New("invalid metadata route")
		}
		for name, metadata := range models {
			if strings.TrimSpace(name) == "" || len(name) > 256 || strings.TrimSpace(metadata.SourceReference) == "" || len(metadata.SourceReference) > 512 || len(metadata.Parameters) > 64 {
				return nil, errors.New("invalid model metadata")
			}
			if metadata.Adapter != nil && !metadata.Adapter.valid() {
				return nil, errors.New("invalid provider adapter")
			}
			if metadata.MaxRequestToolBytes < 0 || metadata.MaxRequestToolBytes > 128<<20 {
				return nil, errors.New("invalid request tool byte budget")
			}
			for _, limit := range []*string{metadata.ContextLimit, metadata.OutputLimit} {
				if limit != nil && !shtabiumMetadataLimit.MatchString(*limit) {
					return nil, errors.New("invalid model limit")
				}
			}
			if metadata.ContextLimit != nil && metadata.OutputLimit != nil {
				context, _ := decimal.NewFromString(*metadata.ContextLimit)
				output, _ := decimal.NewFromString(*metadata.OutputLimit)
				if output.GreaterThan(context) {
					return nil, errors.New("output limit exceeds context")
				}
			}
			ids := map[string]bool{}
			wirePaths := map[string]bool{}
			for _, parameter := range metadata.Parameters {
				if ids[parameter.ID] || !shtabiumParameterID.MatchString(parameter.ID) || strings.TrimSpace(parameter.DisplayName) == "" || len(parameter.DisplayName) > 128 || len(parameter.WirePaths) == 0 || len(parameter.WirePaths) > 32 || len(parameter.Values) > 64 {
					return nil, errors.New("invalid parameter descriptor")
				}
				ids[parameter.ID] = true
				for protocol, path := range parameter.WirePaths {
					wireKey := protocol + ":" + path
					if wirePaths[wireKey] {
						return nil, errors.New("duplicate parameter wire path")
					}
					wirePaths[wireKey] = true
					rootPath, _, _ := strings.Cut(path, ".")
					if slices.Contains([]string{"model", "input", "messages", "prompt", "system", "instructions", "tools", "tool_choice", "stream", "previous_response_id", "authorization"}, rootPath) {
						return nil, errors.New("parameter path is not a model option")
					}
					if len(protocol) == 0 || len(protocol) > 128 || !shtabiumWirePath.MatchString(path) {
						return nil, errors.New("invalid parameter wire path")
					}
					for _, part := range strings.Split(path, ".") {
						if part == "constructor" || part == "prototype" || part == "__proto__" {
							return nil, errors.New("unsafe parameter wire path")
						}
					}
				}
				switch parameter.Kind {
				case "enum":
					if len(parameter.Values) == 0 || parameter.Minimum != nil || parameter.Maximum != nil || parameter.Step != nil {
						return nil, errors.New("invalid enum parameter")
					}
					seen := map[string]bool{}
					for _, value := range parameter.Values {
						if len(value) == 0 || len(value) > 128 || seen[value] {
							return nil, errors.New("invalid enum value")
						}
						seen[value] = true
					}
					if parameter.DefaultValue != nil && !slices.Contains(parameter.Values, *parameter.DefaultValue) {
						return nil, errors.New("invalid enum default")
					}
				case "boolean":
					if len(parameter.Values) != 0 || parameter.Minimum != nil || parameter.Maximum != nil || parameter.Step != nil || (parameter.DefaultValue != nil && *parameter.DefaultValue != "true" && *parameter.DefaultValue != "false") {
						return nil, errors.New("invalid boolean parameter")
					}
				case "number", "integer":
					if len(parameter.Values) != 0 || parameter.Minimum == nil || parameter.Maximum == nil || parameter.Step == nil {
						return nil, errors.New("numeric parameter needs explicit bounds and step")
					}
					for _, value := range []*string{parameter.Minimum, parameter.Maximum, parameter.Step, parameter.DefaultValue} {
						if value == nil {
							continue
						}
						if !shtabiumMetadataDecimal.MatchString(*value) {
							return nil, errors.New("invalid parameter number")
						}
						number, _ := decimal.NewFromString(*value)
						if parameter.Kind == "integer" && !number.Equal(number.Truncate(0)) {
							return nil, errors.New("noninteger parameter bound")
						}
					}
					minimum, _ := decimal.NewFromString(*parameter.Minimum)
					maximum, _ := decimal.NewFromString(*parameter.Maximum)
					step, _ := decimal.NewFromString(*parameter.Step)
					if minimum.GreaterThan(maximum) || !step.IsPositive() {
						return nil, errors.New("invalid numeric range")
					}
					if parameter.DefaultValue != nil {
						value, _ := decimal.NewFromString(*parameter.DefaultValue)
						if value.LessThan(minimum) || value.GreaterThan(maximum) || !value.Sub(minimum).Mod(step).IsZero() {
							return nil, errors.New("invalid numeric default")
						}
					}
				default:
					return nil, errors.New("unsupported parameter kind")
				}
			}
		}
	}
	return policy, nil
}

// Project only descriptors for endpoints actually authorized on this route.
// Unknown metadata stays unknown; defaults are descriptive, never injected.
func (p *ShtabiumMetadataPolicy) Model(route, name string, protocols []string) (*ShtabiumModelMetadata, []ShtabiumParameter) {
	metadata, ok := p.Routes[route][name]
	if !ok {
		return nil, []ShtabiumParameter{}
	}
	parameters := []ShtabiumParameter{}
	for _, parameter := range metadata.Parameters {
		paths := map[string]string{}
		for protocol, path := range parameter.WirePaths {
			if slices.Contains(protocols, protocol) {
				paths[protocol] = path
			}
		}
		if len(paths) == 0 {
			continue
		}
		parameter.WirePaths = paths
		if parameter.Values == nil {
			parameter.Values = []string{}
		}
		parameters = append(parameters, parameter)
	}
	return &metadata, parameters
}
