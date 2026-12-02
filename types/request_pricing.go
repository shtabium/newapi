package types

// RequestPricingSnapshot is owner-only admission evidence. Catalog projection
// and execution share these exact values; it is never supplied by a client.
// Keep request-specific ratios/quantities on PriceData, not in this snapshot.
type RequestPricingSnapshot struct {
	ModelName                 string
	UserGroup                 string
	RouteGroup                string
	BillingMode               string
	Expression                string
	PriceConfigured           bool
	RatioConfigured           bool
	PriceData                 PriceData
	ToolPrices                map[string]float64
	GeminiAudioPrice          float64
	QuotaPerUnit              float64
	PreConsumeMultiplier      float64
	EnableFreeModelPreConsume bool
}

// A provider variant is selected by the channel owner, never by a client
// physical-channel override. One admitted catalog may cover several variants.
type TaskPricingSnapshot struct {
	VariantID        string
	ChannelID        int
	PluginKey        string
	PluginVersion    string
	Generation       uint64 `json:"-"`
	PluginSourceHash string
	ModelName        string
	UpstreamModel    string
	Expression       string
	SchemaRevision   string
	Pricing          RequestPricingSnapshot
}
