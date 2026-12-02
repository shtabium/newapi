package reasoning

import (
	kitreasoning "github.com/QuantumNous/new-api/relaykit/relayconvert/reasoning"
	"github.com/QuantumNous/new-api/setting/model_setting"
)

// ResolveBillingModelName is shared by request billing and token-catalog export.
// The caller supplies the owner's current configured-price predicate.
func ResolveBillingModelName(origin string, hasConfigured func(string) bool) string {
	var candidates []string
	if !kitreasoning.ParseModelModifiers(origin).HasModifiers() {
		candidates = append(candidates, origin)
	}
	candidates = append(candidates, CanonicalBillingModelNames(origin)...)
	base := BaseModelName(origin)
	if deepSeekBase, _, _, ok := kitreasoning.ParseDeepSeekV4ThinkingSuffix(base); ok && !model_setting.ShouldPreserveThinkingSuffix(base) {
		candidates = append(candidates, deepSeekBase)
	}
	candidates = append(candidates, base)
	seen := map[string]bool{}
	for _, name := range candidates {
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		if hasConfigured(name) {
			return name
		}
	}
	return base
}
