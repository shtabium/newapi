package service

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/shopspring/decimal"
)

type ShtabiumPrice struct {
	State               string                    `json:"state"`
	Currency            string                    `json:"currency"`
	Unit                string                    `json:"unit"`
	BillingModel        string                    `json:"billingModel"`
	BaseSource          string                    `json:"baseSource,omitempty"`
	BaseComponents      map[string]string         `json:"baseComponents"`
	Components          map[string]string         `json:"components"`
	Expression          string                    `json:"expression,omitempty"`
	GroupMultiplier     string                    `json:"groupMultiplier"`
	Conditions          []string                  `json:"conditions"`
	Limitations         []string                  `json:"limitations"`
	ToolCharges         map[string]string         `json:"toolCharges"`
	ToolChargeUnit      string                    `json:"toolChargeUnit"`
	RequestMultipliers  []ShtabiumPriceMultiplier `json:"requestMultipliers"`
	ExpressionSemantics *string                   `json:"expressionSemantics"`
}

type ShtabiumPriceMultiplier struct {
	Condition  string `json:"condition"`
	Multiplier string `json:"multiplier"`
}
type ShtabiumCatalogModel struct {
	Adapter             *ShtabiumAdapter                  `json:"adapter,omitempty"`
	AdmittedPricing     *hosttypes.RequestPricingSnapshot `json:"-"`
	AdmittedTasks       []*hosttypes.TaskPricingSnapshot  `json:"-"`
	TaskVariants        []ShtabiumTaskVariant             `json:"taskVariants"`
	ID                  string                            `json:"id"`
	Protocols           []string                          `json:"protocols"`
	Price               ShtabiumPrice                     `json:"price"`
	Parameters          []ShtabiumParameter               `json:"parameters"`
	ContextLimit        *string                           `json:"contextLimit"`
	OutputLimit         *string                           `json:"outputLimit"`
	MaxRequestToolBytes int                               `json:"-"`
	Limitations         []string                          `json:"limitations"`
}
type ShtabiumCatalogRoute struct {
	ID          string                 `json:"id"`
	DisplayName string                 `json:"displayName"`
	Description string                 `json:"description"`
	Models      []ShtabiumCatalogModel `json:"models"`
}
type ShtabiumCatalog struct {
	Usable          bool                   `json:"usable"`
	Restriction     *string                `json:"restriction"`
	AccessID        string                 `json:"accessId"`
	CustomerID      string                 `json:"customerId"`
	AccessRevision  string                 `json:"accessRevision"`
	CatalogRevision string                 `json:"catalogRevision"`
	ObservedAt      time.Time              `json:"observedAt"`
	ValidUntil      time.Time              `json:"validUntil"`
	Routes          []ShtabiumCatalogRoute `json:"routes"`
	Limitations     []string               `json:"limitations"`
}

func ShtabiumRouteID(group string) string {
	return "group:" + base64.RawURLEncoding.EncodeToString([]byte(group))
}
func ShtabiumRouteGroup(id string) (string, error) {
	raw, ok := strings.CutPrefix(id, "group:")
	if !ok {
		return "", model.ErrCoreInput
	}
	value, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || len(value) == 0 || len(value) > 64 || ShtabiumRouteID(string(value)) != id {
		return "", model.ErrCoreInput
	}
	return string(value), nil
}
func ShtabiumTokenGroups(userGroup string, token *model.Token) ([]string, error) {
	if token.Group == "auto" {
		if _, ok := GetUserUsableGroups(userGroup)["auto"]; !ok {
			return []string{}, nil
		}
		if token.AutoGroups == "" {
			return GetUserAutoGroup(userGroup), nil
		}
		groups, err := token.GetAutoGroups()
		if err != nil {
			return nil, err
		}
		return FilterUserTokenAutoGroups(userGroup, groups), nil
	}
	group := token.Group
	if group == "" {
		group = userGroup
	}
	if !IsUserSelectableGroup(userGroup, group) {
		return []string{}, nil
	}
	return []string{group}, nil
}

func ExportShtabiumCatalog(access *model.ShtabiumApplicationAccess, token *model.Token, user *model.User) (*ShtabiumCatalog, error) {
	if model.ShtabiumAccessState(access, token) != "active" {
		return nil, model.ErrCoreAccessRevoked
	}
	groups, err := ShtabiumTokenGroups(user.Group, token)
	if err != nil {
		return nil, err
	}
	revision, err := model.ShtabiumAccessRevision(access, token, user)
	if err != nil {
		return nil, err
	}
	metadataPolicy, err := LoadShtabiumMetadata()
	if err != nil {
		return nil, err
	}
	catalog := &ShtabiumCatalog{AccessID: access.ID, CustomerID: access.CustomerID, AccessRevision: revision, Routes: []ShtabiumCatalogRoute{}, Limitations: []string{}}
	generation := jsplugin.DefaultRegistry.Generation()
	catalog.Usable, catalog.Restriction = model.ShtabiumAccessUsability(access, token)
	restrictions := token.GetModelLimitsMap()
	for _, group := range groups {
		routeModels, err := model.ShtabiumRouteModels(group)
		if err != nil {
			return nil, err
		}
		sources, err := model.ShtabiumRouteChannels(group)
		if err != nil {
			return nil, err
		}
		names := make([]string, 0, len(routeModels))
		for name := range routeModels {
			names = append(names, name)
		}
		sort.Strings(names)
		label := GetUserUsableGroups(user.Group)[group]
		if strings.TrimSpace(label) == "" {
			label = group
		}
		route := ShtabiumCatalogRoute{ID: ShtabiumRouteID(group), DisplayName: group, Description: label, Models: []ShtabiumCatalogModel{}}
		for _, name := range names {
			if token.ModelLimitsEnabled && !restrictions[name] {
				continue
			}
			protocols := routeModels[name]
			snapshot, err := CaptureShtabiumPricing(name, user.Group, group)
			if err != nil {
				return nil, err
			}
			price, err := projectShtabiumPrice(name, snapshot)
			if err != nil {
				return nil, err
			}
			entry := ShtabiumCatalogModel{AdmittedPricing: snapshot, ID: name, Protocols: protocols, Price: price, Parameters: []ShtabiumParameter{}, Limitations: []string{}}
			entry.TaskVariants, entry.AdmittedTasks, err = CaptureShtabiumTaskPricing(name, sources, generation, snapshot)
			if err != nil {
				return nil, err
			}
			metadata, parameters := metadataPolicy.Model(route.ID, name, protocols)
			if metadata == nil {
				entry.Limitations = append(entry.Limitations, "parameter_metadata_not_configured")
			} else {
				if metadata.Adapter != nil {
					if !slices.Contains(protocols, metadata.Adapter.Protocol) {
						return nil, errors.New("qualified adapter protocol unavailable")
					}
					entry.Adapter = metadata.Adapter
				}
				entry.Parameters = parameters
				entry.ContextLimit = metadata.ContextLimit
				entry.OutputLimit = metadata.OutputLimit
				entry.MaxRequestToolBytes = metadata.MaxRequestToolBytes
			}
			route.Models = append(route.Models, entry)
		}
		catalog.Routes = append(catalog.Routes, route)
	}
	// Timestamp-free normalized content hash, including real token policy and prices.
	pricing := []*hosttypes.RequestPricingSnapshot{}
	taskPricing := []*hosttypes.TaskPricingSnapshot{}
	for _, route := range catalog.Routes {
		for _, entry := range route.Models {
			pricing = append(pricing, entry.AdmittedPricing)
			taskPricing = append(taskPricing, entry.AdmittedTasks...)
		}
	}
	raw, err := common.Marshal(struct {
		Catalog        *ShtabiumCatalog
		Pricing        []*hosttypes.RequestPricingSnapshot
		TaskPricing    []*hosttypes.TaskPricingSnapshot
		MetadataPolicy *ShtabiumMetadataPolicy
	}{catalog, pricing, taskPricing, metadataPolicy})
	if err != nil {
		return nil, err
	}
	hash := sha256.Sum256(raw)
	catalog.CatalogRevision = hex.EncodeToString(hash[:])
	catalog.ObservedAt = time.Now().UTC()
	// Freshness of this discovery observation, never an authorization lease.
	// Inference independently resolves current access and freezes admission.
	catalog.ValidUntil = catalog.ObservedAt.Add(5 * time.Minute)
	return catalog, nil
}

// Projection reads the same live price getters/resolver as request admission.
// Complex expressions remain explicit contracts, never fabricated flat prices.
func ShtabiumEffectivePrice(name, userGroup, routeGroup string) (ShtabiumPrice, error) {
	snapshot, err := CaptureShtabiumPricing(name, userGroup, routeGroup)
	if err != nil {
		return ShtabiumPrice{}, err
	}
	return projectShtabiumPrice(name, snapshot)
}

func projectShtabiumPrice(name string, snapshot *hosttypes.RequestPricingSnapshot) (ShtabiumPrice, error) {
	billingName := snapshot.ModelName
	result := ShtabiumPrice{State: "unknown", Currency: "USD", Unit: "unknown", BillingModel: billingName, BaseSource: "configured", BaseComponents: map[string]string{}, Components: map[string]string{}, Conditions: []string{}, Limitations: []string{}, ToolCharges: map[string]string{}, ToolChargeUnit: "per_thousand_metered_calls", RequestMultipliers: []ShtabiumPriceMultiplier{}}
	multiplier := snapshot.PriceData.GroupRatioInfo.GroupRatio
	if math.IsNaN(multiplier) || math.IsInf(multiplier, 0) || multiplier < 0 {
		return result, errors.New("invalid group pricing")
	}
	group := decimal.NewFromFloat(multiplier)
	result.GroupMultiplier = group.String()
	for tool, value := range snapshot.ToolPrices {
		if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
			return result, errors.New("invalid tool pricing")
		}
		result.ToolCharges[tool] = decimal.NewFromFloat(value).Mul(group).String()
	}
	result.Conditions = append(result.Conditions, "toolCharges are additive USD per 1000 calls recorded by NewAPI; schedule presence does not enable a tool; explicit zero is free, absence is unconfigured")
	if snapshot.BillingMode == billing_setting.BillingModeTieredExpr {
		expression, ok := snapshot.Expression, snapshot.Expression != ""
		if !ok || strings.TrimSpace(expression) == "" {
			result.Limitations = append(result.Limitations, "model_price_unconfigured")
			return result, nil
		}
		if _, err := billingexpr.CompileFromCache(expression); err != nil {
			result.Limitations = append(result.Limitations, "model_expression_invalid")
			return result, nil
		}
		if billingexpr.UsedVars(expression)["u"] {
			result.Limitations = append(result.Limitations, "task_provider_expression_requires_provider_qualified_catalog")
			return result, nil
		}
		result.State = "conditional"
		result.Unit = "expression"
		result.Expression = expression
		semantics := "newapi_token_expression_v1"
		result.ExpressionSemantics = &semantics
		result.Conditions = append(result.Conditions, "expression uses NewAPI-normalized usage and request conditions; its result / 1000000 * groupMultiplier is USD before additive tool charges; fixed() scales USD internally")
		return result, nil
	}
	if value, ok := snapshot.PriceData.ModelPrice, snapshot.PriceConfigured; ok {
		if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
			return result, errors.New("invalid request pricing")
		}
		result.State = "known"
		result.Unit = "per_request"
		result.BaseComponents["request"] = decimal.NewFromFloat(value).String()
		result.Components["request"] = decimal.NewFromFloat(value).Mul(group).String()
		if common.IsImageGenerationModel(name) {
			result.State = "conditional"
			result.Unit = "per_image"
			result.Conditions = append(result.Conditions, "per-image base multiplies the validated outbound quantity; requestMultipliers multiply the base when their NewAPI expression condition matches")
		}
		// Reuse the owner's legacy DTO-derived rules, keyed by the original
		// request model just like request admission (not a channel alias).
		details := model.ResolveLegacyBillingDetails(name, model.PricingValues{"ModelPrice": value}, nil)
		for _, rule := range details.RequestRules {
			result.RequestMultipliers = append(result.RequestMultipliers, ShtabiumPriceMultiplier{Condition: rule.Condition, Multiplier: decimal.NewFromFloat(rule.Multiplier).String()})
		}
		return result, nil
	}
	ratio, configured := snapshot.PriceData.ModelRatio, snapshot.RatioConfigured
	if !configured {
		result.Limitations = append(result.Limitations, "model_price_unconfigured")
		return result, nil
	}
	perUSD := decimal.NewFromFloat(snapshot.QuotaPerUnit)
	if math.IsNaN(ratio) || math.IsInf(ratio, 0) || ratio < 0 {
		return result, errors.New("invalid token pricing")
	}
	base := decimal.NewFromFloat(ratio).Mul(decimal.NewFromInt(1000000)).Div(perUSD).Mul(group)
	baseBeforeGroup := decimal.NewFromFloat(ratio).Mul(decimal.NewFromInt(1000000)).Div(perUSD)
	completion := snapshot.PriceData.CompletionRatio
	cache := snapshot.PriceData.CacheRatio
	write := snapshot.PriceData.CacheCreationRatio
	image := snapshot.PriceData.ImageRatio
	audioInput := snapshot.PriceData.AudioRatio
	audioOutput := audioInput * snapshot.PriceData.AudioCompletionRatio
	components := map[string]float64{
		"input":         1,
		"output":        completion,
		"cachedInput":   cache,
		"cacheWrite":    write,
		"cacheWrite1h":  write * 6 / 3.75,
		"cacheWrite12h": write * 2,
		"imageInput":    image,
		"audioInput":    audioInput,
		"audioOutput":   audioOutput,
	}
	for component, value := range components {
		if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
			return result, errors.New("invalid component pricing")
		}
		result.BaseComponents[component] = baseBeforeGroup.Mul(decimal.NewFromFloat(value)).String()
		result.Components[component] = base.Mul(decimal.NewFromFloat(value)).String()
	}
	if nativeAudio := snapshot.GeminiAudioPrice; nativeAudio > 0 {
		if math.IsNaN(nativeAudio) || math.IsInf(nativeAudio, 0) {
			return result, errors.New("invalid native audio pricing")
		}
		result.Components["geminiAudioInput"] = decimal.NewFromFloat(nativeAudio).Mul(group).String()
		result.Conditions = append(result.Conditions, "Gemini native audio input uses its separate per-million-token price")
	}
	result.State = "known"
	result.Unit = "per_million_tokens"
	result.Conditions = append(result.Conditions, "components apply to NewAPI-normalized usage; 1h/12h cache-write components apply only when the upstream reports those TTL categories")
	return result, nil
}
