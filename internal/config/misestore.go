package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// MiseStoreKey is the user-scope-only config key selecting the jail's shared
// mise data tree on Linux rootless Podman (docs/design/shared-tool-store-relocation.md).
const MiseStoreKey = "mise_store"

// MiseStoreSetting is the validated user-scope mise_store configuration.
type MiseStoreSetting struct {
	// Set is true when mise_store is explicitly configured in user scope.
	Set bool
	// Raw is the raw configured value from user config.
	Raw string
	// Canonical is the EvalSymlinks-resolved canonical real directory path.
	Canonical string
}

// HasExplicitMiseStore reports whether mise_store is explicitly present in user
// scope without stat'ing the configured path. Used by STR-D4 setup-eligibility
// gates so unsupported setups refuse explicit mise_store even when the path does
// not exist on that host. Always returns (nil, false, nil) inside a jail.
func HasExplicitMiseStore() (any, bool, error) {
	if inJail() {
		return nil, false, nil
	}
	path := paths.UserConfigPath()
	userCfg, err := loadUserScopeConfig(path, path, true, func(string) {})
	if err != nil {
		return nil, false, err
	}
	v, present := userCfg.Get(MiseStoreKey)
	return v, present, nil
}

// LoadMiseStore reads mise_store directly from the USER config ONLY
// ($HOME/.config/yolo-jail/config.toml or legacy JSONC, plus its include_if_found
// files). It never consults workspace, workspace-local, per-workspace, pack, or
// assembled config (STR-D1).
//
// Inside a jail (inJail() == true), LoadMiseStore is inert and returns the zero
// MiseStoreSetting with nil error: a nested jail always uses its outer jail's /mise.
//
// On the host, any unreadable/malformed user config or invalid mise_store value
// returns an error — never a silent fallback to paths.GlobalMise().
func LoadMiseStore(warn Warn) (MiseStoreSetting, error) {
	if inJail() {
		return MiseStoreSetting{}, nil
	}
	if warn == nil {
		warn = func(string) {}
	}
	path := paths.UserConfigPath()
	userCfg, err := loadUserScopeConfig(path, path, true, warn)
	if err != nil {
		return MiseStoreSetting{}, err
	}
	v, present := userCfg.Get(MiseStoreKey)
	if !present {
		return MiseStoreSetting{}, nil
	}
	canonical, err := ValidateMiseStoreValue(v, "", true)
	if err != nil {
		return MiseStoreSetting{}, err
	}
	raw, _ := asStr(v)
	return MiseStoreSetting{
		Set:       true,
		Raw:       raw,
		Canonical: canonical,
	}, nil
}

// ValidateMiseStoreValue validates a mise_store config value (STR-D1, STR-D3).
// When checkFS is true (host-side), it resolves symlinks once via filepath.EvalSymlinks
// and verifies the target exists and is a directory; when checkFS is false (in-jail
// config check), it checks syntax, path shape, and boundary containment without stat'ing
// host paths.
func ValidateMiseStoreValue(v any, workspace string, checkFS bool) (string, error) {
	raw, ok := asStr(v)
	if !ok {
		return "", fmt.Errorf("config.%s: expected a non-empty absolute folder path on the host, as a string. "+
			"To use the default, run `yolo config unset --user %s`.", MiseStoreKey, MiseStoreKey)
	}
	if strings.TrimSpace(raw) == "" {
		return "", fmt.Errorf("config.%s: must not be empty. "+
			"To use the default, run `yolo config unset --user %s`.", MiseStoreKey, MiseStoreKey)
	}
	cleaned := filepath.Clean(expandUser(raw))
	if !filepath.IsAbs(cleaned) {
		return "", fmt.Errorf("config.%s: must be an absolute host path (got %s). yolo expands a leading ~ first. "+
			"Set an absolute path with `yolo config set --user %s /path/to/dir`, or run "+
			"`yolo config unset --user %s`.", MiseStoreKey, quoteValue(raw), MiseStoreKey, MiseStoreKey)
	}
	if strings.ContainsRune(cleaned, ':') {
		return "", fmt.Errorf("config.%s: the path must not contain ':' (%s), because podman reads ':' as a "+
			"mount option separator. Choose a path without ':', or run `yolo config unset --user %s`.",
			MiseStoreKey, quoteValue(cleaned), MiseStoreKey)
	}

	resolved := cleaned
	if checkFS {
		var err error
		resolved, err = filepath.EvalSymlinks(cleaned)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return "", fmt.Errorf("config.%s: the folder %s does not exist (or is a link to nothing). "+
					"Mount its volume and create it (`mkdir -p %s`), or run "+
					"`yolo config unset --user %s`.", MiseStoreKey, cleaned, cleaned, MiseStoreKey)
			}
			return "", fmt.Errorf("config.%s: yolo cannot resolve %s: %w. Fix the path, or run "+
				"`yolo config unset --user %s`.", MiseStoreKey, cleaned, err, MiseStoreKey)
		}
		fi, err := os.Stat(resolved)
		if err != nil {
			return "", fmt.Errorf("config.%s: yolo cannot read %s: %w. Fix the path, or run "+
				"`yolo config unset --user %s`.", MiseStoreKey, resolved, err, MiseStoreKey)
		}
		if !fi.IsDir() {
			return "", fmt.Errorf("config.%s: %s is not a directory. Point %s at an existing "+
				"folder, or run `yolo config unset --user %s`.", MiseStoreKey, resolved, MiseStoreKey, MiseStoreKey)
		}
		resolved = filepath.Clean(resolved)
	}

	if err := CheckMiseStoreBoundaries(resolved, workspace); err != nil {
		return "", err
	}
	return resolved, nil
}

// CheckMiseStoreBoundaries checks that a cleaned/resolved mise_store path does not
// breach credential/yolo boundaries (including explicit GlobalMise()), does not overlap
// the host's own mise data directory (~/.local/share/mise), and (when workspace != "")
// does not overlap the workspace in either direction.
func CheckMiseStoreBoundaries(resolved, workspace string) error {
	if b := paths.WritableSourceScopeBreach(resolved); b != nil {
		globalMise := resolveOrCleanPath(paths.GlobalMise())
		if resolved == globalMise || pathUnderOrEqual(resolved, globalMise) {
			return fmt.Errorf("config.%s: %s is inside yolo's own default mise store (%s). "+
				"To use the default store, run `yolo config unset --user %s`.",
				MiseStoreKey, resolved, globalMise, MiseStoreKey)
		}
		msg := b.WhatFor("mise_store")
		if why := rwBoundaryConsequence[b.Kind]; why != "" {
			msg += ": " + why
		}
		return fmt.Errorf("config.%s: %s. Choose a folder outside %s, or run "+
			"`yolo config unset --user %s`.", MiseStoreKey, msg, b.Kind.Name(), MiseStoreKey)
	}

	hostMise := resolveOrCleanPath(expandUser("~/.local/share/mise"))
	res := resolveOrCleanPath(resolved)
	if pathUnderOrEqual(res, hostMise) || pathUnderOrEqual(hostMise, res) {
		return fmt.Errorf("config.%s: %s overlaps the host's own mise data directory (%s). "+
			"The jail's tool store must stay separate from host mise. Choose another folder, or run "+
			"`yolo config unset --user %s`.", MiseStoreKey, res, hostMise, MiseStoreKey)
	}

	if msg := CheckMiseStoreWorkspaceOverlap(res, workspace); msg != "" {
		return fmt.Errorf("config.%s: %s", MiseStoreKey, msg)
	}
	return nil
}

// CheckMiseStoreWorkspaceOverlap returns a refusal message when the resolved
// mise_store path overlaps workspace in either direction, or "" when disjoint
// (or workspace is empty).
func CheckMiseStoreWorkspaceOverlap(resolved, workspace string) string {
	if workspace == "" {
		return ""
	}
	res := resolveOrCleanPath(resolved)
	ws := resolveOrCleanPath(workspace)
	switch {
	case pathUnderOrEqual(res, ws):
		return fmt.Sprintf("%s is inside the workspace %s, and the jail's tool store must be outside "+
			"the workspace. Choose another folder, or run `yolo config unset --user %s`.",
			res, ws, MiseStoreKey)
	case pathUnderOrEqual(ws, res):
		return fmt.Sprintf("%s contains the workspace %s, and a shared tool store may not contain "+
			"a workspace. Choose another folder, or run `yolo config unset --user %s`.",
			res, ws, MiseStoreKey)
	}
	return ""
}

func resolveOrCleanPath(p string) string {
	cleaned := filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		return filepath.Clean(resolved)
	}
	return cleaned
}
