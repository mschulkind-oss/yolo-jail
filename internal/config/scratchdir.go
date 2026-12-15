package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// ScratchDirKey is the user-scope-only config key selecting a dedicated host
// directory mounted read-write at /scratch and exported as $YOLO_SCRATCH_DIR
// inside container jails (Tier-2 local scratch surviving jail restarts).
const ScratchDirKey = "scratch_dir"

// ScratchDirSetting is the validated user-scope scratch_dir configuration.
type ScratchDirSetting struct {
	// Set is true when scratch_dir is explicitly configured in user scope.
	Set bool
	// Raw is the raw configured value from user config.
	Raw string
	// Canonical is the EvalSymlinks-resolved canonical real directory path.
	Canonical string
}

// HasExplicitScratchDir reports whether scratch_dir is explicitly present in user
// scope without stat'ing the configured path. Always returns (nil, false, nil)
// inside a jail.
func HasExplicitScratchDir() (any, bool, error) {
	if inJail() {
		return nil, false, nil
	}
	path := paths.UserConfigPath()
	userCfg, err := loadUserScopeConfig(path, path, true, func(string) {})
	if err != nil {
		return nil, false, err
	}
	v, present := userCfg.Get(ScratchDirKey)
	return v, present, nil
}

// LoadScratchDir reads scratch_dir directly from the USER config ONLY
// ($HOME/.config/yolo-jail/config.toml or legacy JSONC, plus its include_if_found
// files). It never consults workspace, workspace-local, per-workspace, pack, or
// assembled config.
//
// Inside a jail (inJail() == true), LoadScratchDir is inert and returns the zero
// ScratchDirSetting with nil error: a nested jail must never inherit a host rw
// scratch mount.
//
// On the host, any unreadable/malformed user config or invalid scratch_dir value
// returns an error rather than silently falling back.
func LoadScratchDir(warn Warn) (ScratchDirSetting, error) {
	if inJail() {
		return ScratchDirSetting{}, nil
	}
	if warn == nil {
		warn = func(string) {}
	}
	path := paths.UserConfigPath()
	userCfg, err := loadUserScopeConfig(path, path, true, warn)
	if err != nil {
		return ScratchDirSetting{}, err
	}
	v, present := userCfg.Get(ScratchDirKey)
	if !present {
		return ScratchDirSetting{}, nil
	}
	canonical, err := ValidateScratchDirValue(v, "", true)
	if err != nil {
		return ScratchDirSetting{}, err
	}
	raw, _ := asStr(v)
	return ScratchDirSetting{
		Set:       true,
		Raw:       raw,
		Canonical: canonical,
	}, nil
}

// ValidateScratchDirValue validates a scratch_dir config value.
// When checkFS is true (host-side), it resolves symlinks once via filepath.EvalSymlinks
// and verifies the target exists and is a directory; when checkFS is false (in-jail
// config check), it checks syntax, path shape, and boundary containment without stat'ing
// host paths.
func ValidateScratchDirValue(v any, workspace string, checkFS bool) (string, error) {
	raw, ok := asStr(v)
	if !ok {
		return "", fmt.Errorf("config.%s: expected a non-empty absolute folder path on the host, as a string. "+
			"To unset it, run `yolo config unset --user %s`", ScratchDirKey, ScratchDirKey)
	}
	if strings.TrimSpace(raw) == "" {
		return "", fmt.Errorf("config.%s: must not be empty. "+
			"To unset it, run `yolo config unset --user %s`", ScratchDirKey, ScratchDirKey)
	}
	cleaned := filepath.Clean(expandUser(raw))
	if !filepath.IsAbs(cleaned) {
		return "", fmt.Errorf("config.%s: must be an absolute host path (got %s). yolo expands a leading ~ first. "+
			"Set an absolute path with `yolo config set --user %s /path/to/dir`, or run "+
			"`yolo config unset --user %s`", ScratchDirKey, quoteValue(raw), ScratchDirKey, ScratchDirKey)
	}
	if strings.ContainsRune(cleaned, ':') {
		return "", fmt.Errorf("config.%s: the path must not contain ':' (%s), because podman reads ':' as a "+
			"mount option separator. Choose a path without ':', or run `yolo config unset --user %s`",
			ScratchDirKey, quoteValue(cleaned), ScratchDirKey)
	}

	resolved := cleaned
	if checkFS {
		var err error
		resolved, err = filepath.EvalSymlinks(cleaned)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return "", fmt.Errorf("config.%s: the folder %s does not exist (or is a link to nothing). "+
					"Create it (`mkdir -p %s`), or run "+
					"`yolo config unset --user %s`", ScratchDirKey, cleaned, cleaned, ScratchDirKey)
			}
			return "", fmt.Errorf("config.%s: yolo cannot resolve %s: %w. Fix the path, or run "+
				"`yolo config unset --user %s`", ScratchDirKey, cleaned, err, ScratchDirKey)
		}
		fi, err := os.Stat(resolved)
		if err != nil {
			return "", fmt.Errorf("config.%s: yolo cannot read %s: %w. Fix the path, or run "+
				"`yolo config unset --user %s`", ScratchDirKey, resolved, err, ScratchDirKey)
		}
		if !fi.IsDir() {
			return "", fmt.Errorf("config.%s: %s is not a directory. Point %s at an existing "+
				"folder, or run `yolo config unset --user %s`", ScratchDirKey, resolved, ScratchDirKey, ScratchDirKey)
		}
		resolved = filepath.Clean(resolved)
	}

	if err := CheckScratchDirBoundaries(resolved, workspace); err != nil {
		return "", err
	}
	return resolved, nil
}

// CheckScratchDirBoundaries checks that a cleaned/resolved scratch_dir path does not
// breach credential/yolo boundaries and (when workspace != "") does not overlap the
// workspace in either direction.
func CheckScratchDirBoundaries(resolved, workspace string) error {
	if b := paths.WritableSourceScopeBreach(resolved); b != nil {
		msg := b.WhatFor(ScratchDirKey)
		if why := rwBoundaryConsequence[b.Kind]; why != "" {
			msg += ": " + why
		}
		return fmt.Errorf("config.%s: %s. Choose a folder outside %s, or run "+
			"`yolo config unset --user %s`", ScratchDirKey, msg, b.Kind.Name(), ScratchDirKey)
	}

	res := resolveOrCleanPath(resolved)
	if msg := CheckScratchDirWorkspaceOverlap(res, workspace); msg != "" {
		return fmt.Errorf("config.%s: %s", ScratchDirKey, msg)
	}
	return nil
}

// CheckScratchDirWorkspaceOverlap returns a refusal message when the resolved
// scratch_dir path overlaps workspace in either direction, or "" when disjoint
// (or workspace is empty).
func CheckScratchDirWorkspaceOverlap(resolved, workspace string) string {
	if workspace == "" {
		return ""
	}
	res := resolveOrCleanPath(resolved)
	ws := resolveOrCleanPath(workspace)
	switch {
	case pathUnderOrEqual(res, ws):
		return fmt.Sprintf("%s is inside the workspace %s, and the local scratch mount must be outside "+
			"the workspace. Choose another folder, or run `yolo config unset --user %s`.",
			res, ws, ScratchDirKey)
	case pathUnderOrEqual(ws, res):
		return fmt.Sprintf("%s contains the workspace %s, and a local scratch mount may not contain "+
			"a workspace. Choose another folder, or run `yolo config unset --user %s`.",
			res, ws, ScratchDirKey)
	}
	return ""
}
