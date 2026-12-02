package service

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	hostreasoning "github.com/QuantumNous/new-api/setting/reasoning"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

type ShtabiumTaskEndpoint struct {
	Protocol string   `json:"protocol"`
	Method   string   `json:"method"`
	Path     string   `json:"path"`
	Modes    []string `json:"modes"`
}
type ShtabiumTaskVariant struct {
	ID          string                               `json:"id"`
	Provider    string                               `json:"provider"`
	DisplayName string                               `json:"displayName"`
	Endpoints   []ShtabiumTaskEndpoint               `json:"endpoints"`
	UsageSchema map[string]jsplugin.UsageFieldSchema `json:"usageSchema"`
	Price       ShtabiumPrice                        `json:"price"`
}

// Task provider variants describe only channels enabled for this exact route
// and model. The public identity is a semantic price contract, never a channel
// selector. Private channel/generation bindings also enter the catalog hash.
func CaptureShtabiumTaskPricing(name string, sources []model.ShtabiumRouteChannel, generation *jsplugin.RoutingGeneration, base *types.RequestPricingSnapshot) ([]ShtabiumTaskVariant, []*types.TaskPricingSnapshot, error) {
	variants := []ShtabiumTaskVariant{}
	snapshots := []*types.TaskPricingSnapshot{}
	seen := map[string]bool{}
	if generation == nil {
		return variants, snapshots, nil
	}
	for _, source := range sources {
		if source.Model != name {
			continue
		}
		mapped := name
		mapping := map[string]string{}
		if source.ModelMapping != nil && strings.TrimSpace(*source.ModelMapping) != "" {
			if err := common.UnmarshalJsonStr(*source.ModelMapping, &mapping); err != nil {
				return nil, nil, err
			}
		}
		visited := map[string]bool{mapped: true}
		for {
			next := mapping[mapped]
			if next == "" {
				next = mapping[hostreasoning.BaseModelName(mapped)]
			}
			if next == "" || next == mapped {
				break
			}
			if visited[next] {
				return nil, nil, errors.New("task catalog model mapping cycle")
			}
			visited[next], mapped = true, next
		}
		channel := &model.Channel{Type: source.ChannelType, Setting: source.Setting}
		for _, plugin := range generation.Plugins() {
			if source.ChannelType == constant.ChannelTypeTaskPlugin || source.ChannelType == constant.ChannelTypeNewAPI {
				if !channel.GetSetting().BindsTaskPlugin(plugin.Meta.Key) {
					continue
				}
			} else if indexed, ok := generation.GetByChannelType(source.ChannelType); !ok || indexed != plugin {
				continue
			}
			declared := func(candidate string) bool {
				return jsplugin.ASCIIFold(candidate) == jsplugin.ASCIIFold(name) || jsplugin.ASCIIFold(candidate) == jsplugin.ASCIIFold(mapped)
			}
			if !slices.ContainsFunc(plugin.Meta.Models, declared) {
				continue
			}
			endpoints := []ShtabiumTaskEndpoint{}
			for _, claim := range plugin.Meta.Protocols {
				if len(claim.Models) > 0 && !slices.ContainsFunc(claim.Models, declared) {
					continue
				}
				definition, ok := jsplugin.HostProtocol(claim.Name)
				if !ok {
					continue
				}
				for _, operation := range definition.Operations {
					if len(operation.BodyKinds) == 0 || slices.Contains(operation.BodyKinds, jsplugin.BodyNone) {
						continue
					}
					for _, method := range operation.Methods {
						endpoints = append(endpoints, ShtabiumTaskEndpoint{Protocol: claim.Name, Method: method, Path: operation.Path, Modes: append([]string{}, claim.Supports...)})
					}
				}
			}
			for _, route := range plugin.Meta.Routes {
				if route.Type == jsplugin.RouteTypeQuery || len(route.Models) > 0 && !slices.ContainsFunc(route.Models, declared) {
					continue
				}
				endpoints = append(endpoints, ShtabiumTaskEndpoint{Protocol: "native-task", Method: route.Method, Path: route.Path, Modes: []string{}})
			}
			if len(endpoints) == 0 {
				continue
			}
			schema, _ := plugin.Meta.UsageForModels(mapped, name)
			schema = jsplugin.CloneUsageSchema(schema)
			if schema == nil {
				schema = map[string]jsplugin.UsageFieldSchema{}
			}
			expression, overridden, configured := billing_setting.ResolveTaskBillingExpr(plugin.Meta.Key, name, mapped)
			price := ShtabiumPrice{State: "unknown", Currency: "USD", Unit: "unknown", BillingModel: name, Components: map[string]string{}, GroupMultiplier: decimal.NewFromFloat(base.PriceData.GroupRatioInfo.GroupRatio).String(), Conditions: []string{}, Limitations: []string{}, ToolCharges: map[string]string{}, ToolChargeUnit: "per_thousand_metered_calls", RequestMultipliers: []ShtabiumPriceMultiplier{}}
			qualified := configured && billing_setting.TaskPriceExpr(expression, overridden, plugin.Meta.RelaysModel(name)) &&
				billing_setting.TaskExprCompatible(expression, schema) && billing_setting.SmokeTestTaskExpr(expression, schema) == nil
			if qualified && billingexpr.UsedVars(expression)["u"] {
				qualified = plugin.Engine != nil && plugin.Engine.HasExport("extractUsage") && plugin.Engine.HasExport("extractUsageOnComplete")
			}
			if qualified {
				semantics := "newapi_task_expression_v1"
				price.State, price.Unit, price.Expression, price.ExpressionSemantics = "conditional", "expression", expression, &semantics
				price.Conditions = []string{"expression returns USD per task from validated provider usage facts, multiplied by groupMultiplier; no /1000000 conversion or additive text tool charges; provider selected by NewAPI"}
			} else {
				price.Limitations = []string{"task_provider_price_requires_qualified_usage_expression"}
			}
			variant := ShtabiumTaskVariant{Provider: plugin.Meta.Key, DisplayName: plugin.Meta.Name, Endpoints: endpoints, UsageSchema: schema, Price: price}
			raw, err := common.Marshal(variant)
			if err != nil {
				return nil, nil, err
			}
			hash := sha256.Sum256(raw)
			variant.ID = hex.EncodeToString(hash[:])
			if !seen[variant.ID] {
				variants = append(variants, variant)
				seen[variant.ID] = true
			}
			if qualified {
				raw, err = common.Marshal(schema)
				if err != nil {
					return nil, nil, err
				}
				schemaHash := sha256.Sum256(raw)
				pricing := *base
				pricing.ModelName, pricing.Expression, pricing.BillingMode = name, expression, billing_setting.BillingModeTieredExpr
				snapshots = append(snapshots, &types.TaskPricingSnapshot{VariantID: variant.ID, ChannelID: source.ChannelID, PluginKey: plugin.Meta.Key, PluginVersion: plugin.Meta.Version, PluginSourceHash: plugin.SourceHash, Generation: generation.Number, ModelName: name, UpstreamModel: mapped, Expression: expression, SchemaRevision: hex.EncodeToString(schemaHash[:]), Pricing: pricing})
			}
			if len(variants) > 256 || len(snapshots) > 1024 {
				return nil, nil, errors.New("task catalog provider bound exceeded")
			}
		}
	}
	return variants, snapshots, nil
}

// BindShtabiumTaskPricing runs before plugin validation/submission. Retries may
// select another admitted provider; they cannot read its newly changed price.
func BindShtabiumTaskPricing(c *gin.Context, info *relaycommon.RelayInfo, pinned jsplugin.PinnedPlugin) error {
	if c == nil || c.Request == nil || c.GetHeader("X-Shtabium-Route") == "" {
		return nil
	}
	value, _ := c.Get(ShtabiumAdmissionCatalogKey)
	catalog, ok := value.(*ShtabiumCatalog)
	if !ok || !catalog.Usable || catalog.CatalogRevision == "" || pinned.Generation == nil || pinned.Plugin == nil {
		return errors.New("task route admission missing")
	}
	path := c.FullPath()
	if path == "" {
		path = c.Request.URL.Path
	}
	if value, exists := c.Get(jsplugin.ContextKeyPinnedRoute); exists {
		if route, ok := value.(jsplugin.PinnedRoute); ok {
			path = route.Route.Path
		}
	}
	if value, exists := c.Get(jsplugin.ContextKeyPinnedEndpoint); exists {
		if endpoint, ok := value.(jsplugin.PinnedEndpoint); ok {
			path = endpoint.Operation.Path
		}
	}
	for _, route := range catalog.Routes {
		if route.ID != c.GetHeader("X-Shtabium-Route") {
			continue
		}
		for _, entry := range route.Models {
			if entry.ID != info.OriginModelName {
				continue
			}
			for _, snapshot := range entry.AdmittedTasks {
				if snapshot.ChannelID != info.ChannelId || snapshot.PluginKey != pinned.Plugin.Meta.Key {
					continue
				}
				if snapshot.Generation != pinned.Generation.Number || snapshot.PluginVersion != pinned.Plugin.Meta.Version || snapshot.PluginSourceHash != pinned.Plugin.SourceHash || snapshot.UpstreamModel != info.UpstreamModelName || snapshot.Pricing.UserGroup != info.UserGroup || snapshot.Pricing.RouteGroup != info.UsingGroup {
					return errors.New("task provider changed; refresh catalog")
				}
				schema, _ := pinned.Plugin.Meta.UsageForModels(info.UpstreamModelName, info.OriginModelName)
				if schema == nil {
					schema = map[string]jsplugin.UsageFieldSchema{}
				}
				raw, err := common.Marshal(schema)
				if err != nil {
					return err
				}
				hash := sha256.Sum256(raw)
				if hex.EncodeToString(hash[:]) != snapshot.SchemaRevision {
					return errors.New("task provider usage contract changed")
				}
				allowed := false
				for _, variant := range entry.TaskVariants {
					if variant.ID == snapshot.VariantID {
						for _, endpoint := range variant.Endpoints {
							if endpoint.Path == path && endpoint.Method == c.Request.Method {
								allowed = true
							}
						}
					}
				}
				if !allowed {
					return errors.New("task endpoint is unavailable on selected route")
				}
				copy := *snapshot
				copy.Pricing.ToolPrices = maps.Clone(snapshot.Pricing.ToolPrices)
				info.AdmittedTaskPricing = &copy
				info.AdmittedPricing = &copy.Pricing
				info.BillingModelName = snapshot.ModelName
				if info.PricingAdmissionAt.IsZero() {
					info.PricingAdmissionAt = time.Now().UTC()
				}
				return nil
			}
		}
	}
	return errors.New("task provider price unavailable; refresh catalog")
}
