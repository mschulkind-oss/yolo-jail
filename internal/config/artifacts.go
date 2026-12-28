package config

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/sharedartifacts"
)

const (
	artifactCatalogsKey = "artifact_catalogs"
	artifactsKey        = "artifacts"
)

// ArtifactCatalogConfig is one parsed [[artifact_catalogs]] declaration.
type ArtifactCatalogConfig struct {
	Name          string                     `json:"name"`
	URL           string                     `json:"url"`
	RequiresAuth  bool                       `json:"requires_auth,omitempty"`
	CredentialRef string                     `json:"credential_ref,omitempty"`
	Headers       map[string]string          `json:"headers,omitempty"`
	TrustClass    sharedartifacts.TrustClass `json:"trust_class"`
	NeedsApproval bool                       `json:"needs_approval"`
}

// ArtifactConfig is one parsed [[artifacts]] declaration.
type ArtifactConfig struct {
	Ref           string                        `json:"ref,omitempty"`
	URL           string                        `json:"url,omitempty"`
	SHA256        string                        `json:"sha256,omitempty"`
	Format        sharedartifacts.ArchiveFormat `json:"format,omitempty"`
	Target        string                        `json:"target,omitempty"`
	Mode          sharedartifacts.ExposureMode  `json:"mode,omitempty"`
	TierHint      string                        `json:"tier_hint,omitempty"`
	RequiresAuth  bool                          `json:"requires_auth,omitempty"`
	CredentialRef string                        `json:"credential_ref,omitempty"`
	Headers       map[string]string             `json:"headers,omitempty"`
	AllowFullCopy bool                          `json:"allow_full_copy,omitempty"`
	TrustClass    sharedartifacts.TrustClass    `json:"trust_class"`
	NeedsApproval bool                          `json:"needs_approval"`
	// Approved is never parsed from TOML: ResolveArtifactApprovals sets it from the user ceiling,
	// the workspace requests, and the host-only approval record.
	Approved bool `json:"-"`
}

var knownArtifactCatalogKeys = set("name", "url", "requires_auth", "credential_ref", "headers")
var knownArtifactKeys = set(
	"ref", "url", "sha256", "format", "target", "mode", "tier_hint",
	"requires_auth", "credential_ref", "headers", "allow_full_copy",
)

var validArtifactFormats = map[string]sharedartifacts.ArchiveFormat{
	string(sharedartifacts.FormatRaw):   sharedartifacts.FormatRaw,
	string(sharedartifacts.FormatTar):   sharedartifacts.FormatTar,
	string(sharedartifacts.FormatTarGz): sharedartifacts.FormatTarGz,
	string(sharedartifacts.FormatTgz):   sharedartifacts.FormatTgz,
	string(sharedartifacts.FormatZip):   sharedartifacts.FormatZip,
}

func isHostFilesystemPath(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	if strings.HasPrefix(s, "/") || strings.HasPrefix(s, "~/") || s == "~" ||
		strings.HasPrefix(s, "./") || strings.HasPrefix(s, "../") {
		return true
	}
	if u, err := url.Parse(s); err == nil {
		if strings.EqualFold(u.Scheme, "file") {
			return true
		}
		if u.Scheme == "" && !strings.Contains(s, "://") {
			return true
		}
	}
	return false
}

func validateArtifactCatalogs(cfg *jsonx.OrderedMap, workspace string, errs *[]string, edit ...*editValidationContext) {
	if wsCfg, err := loadValidationWorkspaceConfig(workspace, edit...); err == nil && wsCfg != nil {
		if wsRaw, ok := wsCfg.Get(artifactCatalogsKey); ok && wsRaw != nil {
			if items, ok := wsRaw.([]any); ok {
				for i, item := range items {
					m, ok := asMap(item)
					if !ok {
						continue
					}
					if rawURL, ok := m.Get("url"); ok {
						if urlStr, ok := rawURL.(string); ok && isHostFilesystemPath(urlStr) {
							add(errs, fmt.Sprintf("config.artifact_catalogs[%d].url: workspace config can never name host filesystem paths (%q); use a public HTTP(S) URL or declare local catalogs in your user config", i, urlStr))
						}
					}
				}
			}
		}
	}

	raw, present := cfg.Get(artifactCatalogsKey)
	if !present || raw == nil {
		return
	}
	items, ok := raw.([]any)
	if !ok {
		add(errs, "config.artifact_catalogs: expected a list")
		return
	}
	seenNames := make(map[string]string, len(items))
	for i, item := range items {
		path := fmt.Sprintf("config.artifact_catalogs[%d]", i)
		m, ok := asMap(item)
		if !ok {
			add(errs, path+": expected an object")
			continue
		}
		reportUnknownKeys(m, knownArtifactCatalogKeys, path, errs)

		name := strings.TrimSpace(readOptionalStringField(m, "name", path+".name", errs))
		if name == "" {
			add(errs, path+".name: catalog name is required")
		}
		rawURL := strings.TrimSpace(readOptionalStringField(m, "url", path+".url", errs))
		if rawURL == "" {
			add(errs, path+".url: catalog URL is required")
		}
		reqAuth := readOptionalBoolField(m, "requires_auth", path+".requires_auth", errs)
		credRef := strings.TrimSpace(readOptionalStringField(m, "credential_ref", path+".credential_ref", errs))
		headers := readOptionalStringMapField(m, "headers", path+".headers", errs)

		if name != "" && rawURL != "" {
			if prev, exists := seenNames[name]; exists && prev != rawURL {
				add(errs, fmt.Sprintf("%s: conflicting URLs for artifact catalog %q (%q vs %q)", path, name, prev, rawURL))
			} else {
				seenNames[name] = rawURL
			}
		}

		if rawURL != "" {
			if _, err := sharedartifacts.ClassifyCatalog(sharedartifacts.CatalogSource{
				Name:          name,
				URL:           rawURL,
				RequiresAuth:  reqAuth,
				CredentialRef: credRef,
				Headers:       headers,
			}); err != nil {
				add(errs, fmt.Sprintf("%s: %v", path, err))
			}
		}
	}
}

func validateArtifacts(cfg *jsonx.OrderedMap, workspace string, errs *[]string, edit ...*editValidationContext) {
	if wsCfg, err := loadValidationWorkspaceConfig(workspace, edit...); err == nil && wsCfg != nil {
		if wsRaw, ok := wsCfg.Get(artifactsKey); ok && wsRaw != nil {
			if items, ok := wsRaw.([]any); ok {
				for i, item := range items {
					m, ok := asMap(item)
					if !ok {
						continue
					}
					if rawURL, ok := m.Get("url"); ok {
						if urlStr, ok := rawURL.(string); ok && isHostFilesystemPath(urlStr) {
							add(errs, fmt.Sprintf("config.artifacts[%d].url: workspace config can never name host filesystem paths (%q); use a public HTTP(S) URL or catalog ref, or declare local artifacts in your user config", i, urlStr))
						}
					}
					if rawHint, ok := m.Get("tier_hint"); ok {
						if hintStr, ok := rawHint.(string); ok && strings.ContainsAny(hintStr, `/\~.`) {
							add(errs, fmt.Sprintf("config.artifacts[%d].tier_hint: workspace config can never name host filesystem paths (%q); use \"default\", \"fast\", or \"cold\"", i, hintStr))
						}
					}
				}
			}
		}
	}

	raw, present := cfg.Get(artifactsKey)
	if !present || raw == nil {
		return
	}
	items, ok := raw.([]any)
	if !ok {
		add(errs, "config.artifacts: expected a list")
		return
	}

	seenDigests := make(map[string]string, len(items))
	for i, item := range items {
		path := fmt.Sprintf("config.artifacts[%d]", i)
		m, ok := asMap(item)
		if !ok {
			add(errs, path+": expected an object")
			continue
		}
		reportUnknownKeys(m, knownArtifactKeys, path, errs)

		ref := strings.TrimSpace(readOptionalStringField(m, "ref", path+".ref", errs))
		rawURL := strings.TrimSpace(readOptionalStringField(m, "url", path+".url", errs))
		sha := strings.TrimSpace(readOptionalStringField(m, "sha256", path+".sha256", errs))
		format := strings.TrimSpace(readOptionalStringField(m, "format", path+".format", errs))
		_ = readOptionalStringField(m, "target", path+".target", errs)
		mode := strings.TrimSpace(readOptionalStringField(m, "mode", path+".mode", errs))
		tierHint := strings.TrimSpace(readOptionalStringField(m, "tier_hint", path+".tier_hint", errs))
		reqAuth := readOptionalBoolField(m, "requires_auth", path+".requires_auth", errs)
		credRef := strings.TrimSpace(readOptionalStringField(m, "credential_ref", path+".credential_ref", errs))
		headers := readOptionalStringMapField(m, "headers", path+".headers", errs)
		_ = readOptionalBoolField(m, "allow_full_copy", path+".allow_full_copy", errs)

		if ref == "" && rawURL == "" {
			add(errs, path+": either ref or url is required")
		}
		if sha != "" {
			if err := sharedartifacts.ValidateDigest(sha); err != nil {
				add(errs, fmt.Sprintf("%s.sha256: %v", path, err))
			}
		}
		if format != "" {
			if _, ok := validArtifactFormats[format]; !ok {
				add(errs, fmt.Sprintf("%s.format: invalid format %q (expected raw, tar, tar.gz, tgz, or zip; tar.zst is unsupported in v1)", path, format))
			}
		}
		if mode != "" && mode != string(sharedartifacts.ModeRO) && mode != string(sharedartifacts.ModeCOW) {
			add(errs, fmt.Sprintf("%s.mode: invalid mode %q (expected \"ro\" or \"cow\")", path, mode))
		}
		if tierHint != "" &&
			tierHint != string(sharedartifacts.TierDefault) &&
			tierHint != string(sharedartifacts.TierFast) &&
			tierHint != string(sharedartifacts.TierCold) {
			add(errs, fmt.Sprintf("%s.tier_hint: invalid tier_hint %q (expected \"default\", \"fast\", or \"cold\")", path, tierHint))
		}

		if rawURL != "" {
			if _, err := sharedartifacts.ClassifyArtifact(sharedartifacts.ArtifactSource{
				URL:           rawURL,
				SHA256:        sha,
				RequiresAuth:  reqAuth,
				CredentialRef: credRef,
				Headers:       headers,
			}); err != nil {
				add(errs, fmt.Sprintf("%s: %v", path, err))
			}
		}

		key := ref
		if key == "" {
			key = rawURL
		}
		if key != "" && sha != "" {
			if prev, exists := seenDigests[key]; exists {
				if prev != sha {
					add(errs, fmt.Sprintf("%s: conflicting sha256 digests for %q (%s vs %s)", path, key, prev, sha))
				}
			} else {
				seenDigests[key] = sha
			}
		}
	}
}

// LoadArtifactCatalogs parses and classifies [[artifact_catalogs]] from cfg.
func LoadArtifactCatalogs(cfg *jsonx.OrderedMap) ([]ArtifactCatalogConfig, error) {
	if cfg == nil {
		return nil, nil
	}
	raw, ok := cfg.Get(artifactCatalogsKey)
	if !ok || raw == nil {
		return nil, nil
	}
	items, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("config.artifact_catalogs: expected a list")
	}
	out := make([]ArtifactCatalogConfig, 0, len(items))
	seen := make(map[string]string, len(items))
	for i, item := range items {
		m, ok := asMap(item)
		if !ok {
			return nil, fmt.Errorf("config.artifact_catalogs[%d]: expected an object", i)
		}
		name, _ := stringField(m, "name")
		rawURL, _ := stringField(m, "url")
		reqAuth, _ := boolField(m, "requires_auth")
		credRef, _ := stringField(m, "credential_ref")
		headers := stringMapField(m, "headers")
		name = strings.TrimSpace(name)
		rawURL = strings.TrimSpace(rawURL)
		credRef = strings.TrimSpace(credRef)

		if prev, exists := seen[name]; exists {
			if prev != rawURL {
				return nil, fmt.Errorf("conflicting URLs for artifact catalog %q: %q vs %q", name, prev, rawURL)
			}
			continue
		}
		seen[name] = rawURL

		cls, err := sharedartifacts.ClassifyCatalog(sharedartifacts.CatalogSource{
			Name:          name,
			URL:           rawURL,
			RequiresAuth:  reqAuth,
			CredentialRef: credRef,
			Headers:       headers,
		})
		if err != nil {
			return nil, fmt.Errorf("config.artifact_catalogs[%d]: %w", i, err)
		}
		out = append(out, ArtifactCatalogConfig{
			Name:          name,
			URL:           rawURL,
			RequiresAuth:  reqAuth,
			CredentialRef: credRef,
			Headers:       headers,
			TrustClass:    cls.Class,
			NeedsApproval: cls.NeedsApproval,
		})
	}
	return out, nil
}

// LoadArtifacts parses, deduplicates, and classifies [[artifacts]] from cfg.
func LoadArtifacts(cfg *jsonx.OrderedMap) ([]ArtifactConfig, error) {
	if cfg == nil {
		return nil, nil
	}
	raw, ok := cfg.Get(artifactsKey)
	if !ok || raw == nil {
		return nil, nil
	}
	items, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("config.artifacts: expected a list")
	}
	out := make([]ArtifactConfig, 0, len(items))
	seen := make(map[string]string, len(items))
	for i, item := range items {
		m, ok := asMap(item)
		if !ok {
			return nil, fmt.Errorf("config.artifacts[%d]: expected an object", i)
		}
		ref, _ := stringField(m, "ref")
		rawURL, _ := stringField(m, "url")
		sha, _ := stringField(m, "sha256")
		format, _ := stringField(m, "format")
		target, _ := stringField(m, "target")
		mode, _ := stringField(m, "mode")
		tierHint, _ := stringField(m, "tier_hint")
		reqAuth, _ := boolField(m, "requires_auth")
		credRef, _ := stringField(m, "credential_ref")
		allowFullCopy, _ := boolField(m, "allow_full_copy")
		headers := stringMapField(m, "headers")

		ref = strings.TrimSpace(ref)
		rawURL = strings.TrimSpace(rawURL)
		sha = strings.TrimSpace(sha)
		format = strings.TrimSpace(format)
		target = strings.TrimSpace(target)
		mode = strings.TrimSpace(mode)
		tierHint = strings.TrimSpace(tierHint)
		credRef = strings.TrimSpace(credRef)

		if mode == "" {
			mode = string(sharedartifacts.ModeRO)
		}
		if format == "" {
			format = string(sharedartifacts.FormatRaw)
		}

		key := ref
		if key == "" {
			key = rawURL
		}
		if key != "" && sha != "" {
			if prev, exists := seen[key]; exists {
				if prev != sha {
					return nil, fmt.Errorf("conflicting sha256 digests for artifact %q: %s vs %s", key, prev, sha)
				}
				continue
			}
			seen[key] = sha
		}

		trust := sharedartifacts.TrustPublic
		needsApproval := false
		if rawURL != "" {
			cls, err := sharedartifacts.ClassifyArtifact(sharedartifacts.ArtifactSource{
				URL:           rawURL,
				SHA256:        sha,
				RequiresAuth:  reqAuth,
				CredentialRef: credRef,
				Headers:       headers,
			})
			if err != nil {
				return nil, fmt.Errorf("config.artifacts[%d]: %w", i, err)
			}
			trust = cls.Class
			needsApproval = cls.NeedsApproval
		} else if reqAuth || credRef != "" || len(headers) > 0 {
			trust = sharedartifacts.TrustPrivate
			needsApproval = true
		}

		out = append(out, ArtifactConfig{
			Ref:           ref,
			URL:           rawURL,
			SHA256:        sha,
			Format:        sharedartifacts.ArchiveFormat(format),
			Target:        target,
			Mode:          sharedartifacts.ExposureMode(mode),
			TierHint:      tierHint,
			RequiresAuth:  reqAuth,
			CredentialRef: credRef,
			Headers:       headers,
			AllowFullCopy: allowFullCopy,
			TrustClass:    trust,
			NeedsApproval: needsApproval,
		})
	}
	return out, nil
}

// LoadValidatedSharedArtifacts reads workspace's current merged config from disk and returns its
// artifact declarations, or an error when the config does not load or either key does not validate.
// It is what a long-running host reader asks on each request: a config `yolo` would refuse to launch
// with declares nothing to it.
func LoadValidatedSharedArtifacts(workspace string) ([]ArtifactCatalogConfig, []ArtifactConfig, error) {
	cfg, err := LoadConfig(workspace, true, func(string) {})
	if err != nil {
		return nil, nil, err
	}
	var errs []string
	validateArtifactCatalogs(cfg, workspace, &errs)
	validateArtifacts(cfg, workspace, &errs)
	if len(errs) > 0 {
		return nil, nil, fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	cats, err := LoadArtifactCatalogs(cfg)
	if err != nil {
		return nil, nil, err
	}
	arts, err := LoadArtifacts(cfg)
	if err != nil {
		return nil, nil, err
	}
	return cats, arts, nil
}

func readOptionalStringField(m *jsonx.OrderedMap, key, path string, errs *[]string) string {
	raw, ok := m.Get(key)
	if !ok || raw == nil {
		return ""
	}
	s, ok := raw.(string)
	if !ok {
		add(errs, path+": expected a string")
		return ""
	}
	return s
}

func readOptionalBoolField(m *jsonx.OrderedMap, key, path string, errs *[]string) bool {
	raw, ok := m.Get(key)
	if !ok || raw == nil {
		return false
	}
	b, ok := raw.(bool)
	if !ok {
		add(errs, path+": expected a boolean")
		return false
	}
	return b
}

func readOptionalStringMapField(m *jsonx.OrderedMap, key, path string, errs *[]string) map[string]string {
	raw, ok := m.Get(key)
	if !ok || raw == nil {
		return nil
	}
	hm, ok := asMap(raw)
	if !ok {
		add(errs, path+": expected an object")
		return nil
	}
	out := make(map[string]string, len(hm.Keys()))
	for _, k := range hm.Keys() {
		v, _ := hm.Get(k)
		vs, ok := v.(string)
		if !ok {
			add(errs, fmt.Sprintf("%s.%s: expected a string", path, k))
			continue
		}
		out[k] = vs
	}
	return out
}

func stringField(m *jsonx.OrderedMap, key string) (string, bool) {
	raw, ok := m.Get(key)
	if !ok || raw == nil {
		return "", false
	}
	s, ok := raw.(string)
	return s, ok
}

func boolField(m *jsonx.OrderedMap, key string) (bool, bool) {
	raw, ok := m.Get(key)
	if !ok || raw == nil {
		return false, false
	}
	b, ok := raw.(bool)
	return b, ok
}

func stringMapField(m *jsonx.OrderedMap, key string) map[string]string {
	raw, ok := m.Get(key)
	if !ok || raw == nil {
		return nil
	}
	hm, ok := asMap(raw)
	if !ok {
		return nil
	}
	out := make(map[string]string, len(hm.Keys()))
	for _, k := range hm.Keys() {
		v, _ := hm.Get(k)
		if vs, ok := v.(string); ok {
			out[k] = vs
		}
	}
	return out
}
