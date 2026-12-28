package config

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/sharedartifacts"
)

// StorageKey is the user-scope-only [storage] table. Its artifact tier roots are the
// optional fast and cold homes for shared data artifacts (docs/design/shared-data-artifacts.md
// SDA-D5). Host paths never come from workspace config.
const StorageKey = "storage"

const (
	storageArtifactsFastRootKey = "artifacts_fast_root"
	storageArtifactsColdRootKey = "artifacts_cold_root"
)

var knownStorageKeys = set(storageArtifactsFastRootKey, storageArtifactsColdRootKey)

// validateStorage enforces the [storage] rules: user scope only, an object with only the
// known artifact tier keys, each a non-empty absolute (or ~-expanded) host path outside the
// :rw jail cache. Inside a jail, host paths are only shape-checked.
func validateStorage(config *jsonx.OrderedMap, workspace string, errs, warns *[]string, edit ...*editValidationContext) {
	raw, present := config.Get(StorageKey)
	if !present {
		return
	}
	if wsCfg, err := loadValidationWorkspaceConfig(workspace, edit...); err == nil && wsCfg != nil {
		if _, atWorkspace := wsCfg.Get(StorageKey); atWorkspace {
			add(errs, "config."+StorageKey+": "+userOnlyRefusal(StorageKey, "<path>"))
		}
	}
	if raw == nil {
		return
	}
	m, ok := asMap(raw)
	if !ok {
		add(errs, "config.storage: expected a table with artifacts_fast_root and/or artifacts_cold_root")
		return
	}
	reportUnknownKeys(m, knownStorageKeys, "config.storage", errs)
	for _, key := range []string{storageArtifactsFastRootKey, storageArtifactsColdRootKey} {
		v, ok := m.Get(key)
		if !ok {
			continue
		}
		if _, err := ValidateArtifactTierRoot(key, v); err != nil {
			add(errs, err.Error())
		}
	}
}

// ValidateArtifactTierRoot validates one [storage] artifact tier root value and returns its
// cleaned absolute host path. Host filesystem probes (symlink resolution) are not run here: the
// store creates the root on first use. Inside a jail the host path is inert, so the check is
// lexical only and never probes the jail's filesystem for a host path.
func ValidateArtifactTierRoot(key string, v any) (string, error) {
	raw, ok := asStr(v)
	if !ok {
		return "", fmt.Errorf("config.storage.%s: expected an absolute host folder path as a string. "+
			"To use the default, run `yolo config unset --user %s.%s`", key, StorageKey, key)
	}
	if strings.TrimSpace(raw) == "" {
		return "", fmt.Errorf("config.storage.%s: must not be empty. To use the default, run `yolo config unset --user %s.%s`",
			key, StorageKey, key)
	}
	cleaned := filepath.Clean(expandUser(strings.TrimSpace(raw)))
	if !filepath.IsAbs(cleaned) {
		return "", fmt.Errorf("config.storage.%s: must be an absolute host path (got %s). yolo expands a leading ~ first. "+
			"Set one with `yolo config set --user %s.%s /path/to/dir`", key, quoteValue(raw), StorageKey, key)
	}
	inside := pathUnderOrEqual(cleaned, filepath.Clean(paths.GlobalCache()))
	if !inJail() {
		inside = pathUnderOrEqual(resolveOrCleanPath(cleaned), resolveOrCleanPath(paths.GlobalCache()))
	}
	if inside {
		return "", fmt.Errorf("config.storage.%s: %s is inside yolo's global cache (%s), which is mounted read-write "+
			"into every jail. Choose a folder outside it, or run `yolo config unset --user %s.%s`",
			key, cleaned, paths.GlobalCache(), StorageKey, key)
	}
	return cleaned, nil
}

// LoadSharedArtifactTiers reads the artifact tier roots from the USER config only. The default
// root is paths.SharedArtifactsDir(). Inside a jail the host paths are inert, so only the
// default root is returned.
func LoadSharedArtifactTiers(warn Warn) (sharedartifacts.TierConfig, error) {
	tiers := sharedartifacts.TierConfig{DefaultRoot: paths.SharedArtifactsDir()}
	if inJail() {
		return tiers, nil
	}
	if warn == nil {
		warn = func(string) {}
	}
	path := paths.UserConfigPath()
	userCfg, err := loadUserScopeConfig(path, path, true, warn)
	if err != nil {
		return sharedartifacts.TierConfig{}, err
	}
	raw, present := userCfg.Get(StorageKey)
	if !present || raw == nil {
		return tiers, nil
	}
	m, ok := asMap(raw)
	if !ok {
		return sharedartifacts.TierConfig{}, fmt.Errorf("config.storage: expected a table")
	}
	if v, ok := m.Get(storageArtifactsFastRootKey); ok {
		p, err := ValidateArtifactTierRoot(storageArtifactsFastRootKey, v)
		if err != nil {
			return sharedartifacts.TierConfig{}, err
		}
		tiers.FastRoot = p
	}
	if v, ok := m.Get(storageArtifactsColdRootKey); ok {
		p, err := ValidateArtifactTierRoot(storageArtifactsColdRootKey, v)
		if err != nil {
			return sharedartifacts.TierConfig{}, err
		}
		tiers.ColdRoot = p
	}
	return tiers, nil
}
