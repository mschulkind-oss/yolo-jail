package setup

import "strings"

type providerInfo struct {
	displayName   string
	defaultBinary string
	installURL    string
}

var providers = map[string]providerInfo{
	"sandvault": {
		displayName:   "SandVault",
		defaultBinary: "sv2",
		installURL:    "https://github.com/webcoyote/sandvault",
	},
}

// Providers returns the closed list of external confinement providers.
func Providers() []string { return []string{"sandvault"} }

func knownProvider(p string) bool {
	_, ok := providers[p]
	return ok
}

func providerDisplayName(p string) string {
	if info, ok := providers[p]; ok {
		return info.displayName
	}
	if p != "" {
		return p
	}
	return "external"
}

func providerInstall(p string) (binary, url string, ok bool) {
	info, ok := providers[p]
	if !ok {
		return "", "", false
	}
	return info.defaultBinary, info.installURL, true
}

func joinProviders() string {
	return strings.Join(Providers(), ", ")
}

// ProviderBinary returns the configured provider binary override, or the
// provider's default binary when provider_bin is unset.
func (s Setup) ProviderBinary() string {
	if s.ProviderBin != "" {
		return s.ProviderBin
	}
	if info, ok := providers[s.Provider]; ok {
		return info.defaultBinary
	}
	return ""
}
