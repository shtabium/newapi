package service

import (
	"errors"
	"maps"
	"math"

	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

// CaptureShtabiumPricing reads each source once. The catalog revision covers
// this raw snapshot as well as its display projection, including settings whose
// effect would otherwise disappear during decimal formatting.
func CaptureShtabiumPricing(name, userGroup, routeGroup string) (*types.RequestPricingSnapshot, error) {
	name = model.ResolveBillingModelName(name)
	price, priced := ratio_setting.GetModelPrice(name, false)
	if !priced {
		price = 0
	}
	ratio, configured, _ := ratio_setting.GetModelRatio(name)
	cache, _ := ratio_setting.GetCacheRatio(name)
	write, _ := ratio_setting.GetCreateCacheRatio(name)
	image, _ := ratio_setting.GetImageRatio(name)
	group := types.GroupRatioInfo{GroupRatio: ratio_setting.GetGroupRatio(routeGroup), GroupSpecialRatio: -1}
	if special, ok := ratio_setting.GetGroupGroupRatio(userGroup, routeGroup); ok {
		group = types.GroupRatioInfo{GroupRatio: special, GroupSpecialRatio: special, HasSpecialRatio: true}
	}
	multiplier, err := operation_setting.InputPreConsumeMultiplier()
	if err != nil {
		return nil, err
	}
	units, _, err := model.ShtabiumQuotaConversion()
	if err != nil {
		return nil, err
	}
	unit, _ := decimal.NewFromString(units)
	expression, _ := billing_setting.GetBillingExpr(name)
	snapshot := &types.RequestPricingSnapshot{
		ModelName: name, UserGroup: userGroup, RouteGroup: routeGroup,
		BillingMode: billing_setting.GetBillingMode(name), Expression: expression,
		PriceConfigured: priced, RatioConfigured: configured,
		PriceData: types.PriceData{ModelPrice: price, UsePrice: priced, ModelRatio: ratio,
			CompletionRatio: ratio_setting.GetCompletionRatio(name), CacheRatio: cache,
			CacheCreationRatio: write, CacheCreation5mRatio: write,
			CacheCreation1hRatio:  write * types.ClaudeCacheCreation1hMultiplier,
			CacheCreation12hRatio: write * types.OpenAICacheCreation12hMultiplier,
			ImageRatio:            image, AudioRatio: ratio_setting.GetAudioRatio(name),
			AudioCompletionRatio: ratio_setting.GetAudioCompletionRatio(name), GroupRatioInfo: group},
		ToolPrices:       operation_setting.EffectiveToolPricesForModel(name),
		GeminiAudioPrice: operation_setting.GetGeminiInputAudioPricePerMillionTokens(name),
		QuotaPerUnit:     unit.InexactFloat64(), PreConsumeMultiplier: multiplier,
		EnableFreeModelPreConsume: operation_setting.GetQuotaSetting().EnableFreeModelPreConsume,
	}
	for _, value := range []float64{price, ratio, cache, write, image, group.GroupRatio,
		snapshot.PriceData.CompletionRatio, snapshot.PriceData.AudioRatio, snapshot.PriceData.AudioCompletionRatio,
		snapshot.GeminiAudioPrice, snapshot.QuotaPerUnit, snapshot.PreConsumeMultiplier} {
		if value < 0 || math.IsNaN(value) || math.IsInf(value, 0) {
			return nil, errors.New("invalid admission pricing")
		}
	}
	if snapshot.QuotaPerUnit <= 0 || snapshot.PreConsumeMultiplier <= 0 {
		return nil, errors.New("invalid admission conversion")
	}
	return snapshot, nil
}

// BindShtabiumRequestPricing binds only an owner-generated, revision-checked
// catalog entry. No client amount or model-name guess can create a snapshot.
func BindShtabiumRequestPricing(c *gin.Context, info *relaycommon.RelayInfo) error {
	// Internal ordinary pricing callers can have a context without an HTTP
	// request. They have no managed route to bind.
	if c == nil || c.Request == nil {
		if info != nil && info.AdmittedPricing != nil {
			return errors.New("route admission request missing")
		}
		return nil
	}
	routeID := c.GetHeader("X-Shtabium-Route")
	if routeID == "" {
		return nil
	}
	value, _ := c.Get(ShtabiumAdmissionCatalogKey)
	catalog, ok := value.(*ShtabiumCatalog)
	if !ok || !catalog.Usable || catalog.CatalogRevision == "" {
		return errors.New("route admission pricing missing")
	}
	for _, route := range catalog.Routes {
		if route.ID != routeID {
			continue
		}
		for _, entry := range route.Models {
			if entry.ID != info.OriginModelName {
				continue
			}
			snapshot := entry.AdmittedPricing
			if snapshot == nil || entry.Price.State == "unknown" || snapshot.UserGroup != info.UserGroup || snapshot.RouteGroup != info.UsingGroup {
				return errors.New("route pricing unavailable; refresh catalog")
			}
			if info.AdmittedPricing != nil {
				if info.AdmittedPricing.ModelName != snapshot.ModelName || info.AdmittedPricing.RouteGroup != snapshot.RouteGroup {
					return errors.New("in-flight route pricing cannot change")
				}
				return nil
			}
			copy := *snapshot
			copy.ToolPrices = maps.Clone(snapshot.ToolPrices)
			info.AdmittedPricing = &copy
			info.BillingModelName = snapshot.ModelName
			return nil
		}
	}
	return errors.New("route model pricing unavailable")
}
