package common

// PublicContentPagesEnabled temporarily disables the upstream public content
// pages in the Shtabium deployment. Their implementations remain in the source.
const PublicContentPagesEnabled = false

// ConsoleHeaderNavModules applies the deployment policy without changing saved
// settings or the model square's authentication requirement.
func ConsoleHeaderNavModules(raw string) string {
	if PublicContentPagesEnabled {
		return raw
	}
	modules := make(map[string]any)
	if err := UnmarshalJsonStr(raw, &modules); err != nil || modules == nil {
		modules = make(map[string]any)
	}
	modules["console"] = true
	for _, name := range []string{"home", "rankings", "docs", "about"} {
		modules[name] = false
	}
	encoded, _ := Marshal(modules)
	return string(encoded)
}
