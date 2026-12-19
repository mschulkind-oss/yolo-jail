package homepath

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// SchemaVersion is the JSON output schema version for Resolve.
const SchemaVersion = 1

// ValidationError reports invalid caller arguments (mapped to exit 2 by the CLI).
type ValidationError struct {
	Msg string
}

func (e *ValidationError) Error() string { return e.Msg }

// Result is the point-in-time translation of one home-relative path for one workspace.
type Result struct {
	SchemaVersion int            `json:"schema_version"`
	Paths         []ResolvedPath `json:"paths"`
}

// ResolvedPath is one existing host path backing HomeRel for Workspace.
type ResolvedPath struct {
	Workspace string `json:"workspace"`
	HomeRel   string `json:"home_rel"`
	HostPath  string `json:"host_path"`
}

// ValidateHomeRel normalizes and validates a path relative to $HOME.
func ValidateHomeRel(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", &ValidationError{Msg: "home-relative path must not be empty; pass a path relative to $HOME such as .gemini/antigravity-cli"}
	}
	s := filepath.ToSlash(raw)
	if strings.HasPrefix(s, "/") || filepath.IsAbs(raw) {
		return "", &ValidationError{Msg: fmt.Sprintf("home-relative path %q must not be absolute; pass a path relative to $HOME such as .gemini/antigravity-cli", raw)}
	}
	if s == "~" || strings.HasPrefix(s, "~/") {
		return "", &ValidationError{Msg: fmt.Sprintf("home-relative path %q must not start with ~; pass a path relative to $HOME such as .gemini/antigravity-cli", raw)}
	}
	cleaned := path.Clean(s)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", &ValidationError{Msg: fmt.Sprintf("home-relative path %q must stay within $HOME; pass a path relative to $HOME", raw)}
	}
	return cleaned, nil
}

// Resolve translates one home-relative path for one workspace into every existing
// host path backing it at this point in time, deduplicated by canonical path.
func Resolve(workspace, homeRel string) (Result, error) {
	res := Result{
		SchemaVersion: SchemaVersion,
		Paths:         []ResolvedPath{},
	}
	rel, err := ValidateHomeRel(homeRel)
	if err != nil {
		return res, err
	}
	if strings.TrimSpace(workspace) == "" {
		return res, &ValidationError{Msg: "--workspace <dir> is required; pass the workspace directory on the host"}
	}
	ws, err := filepath.Abs(workspace)
	if err != nil {
		return res, err
	}
	fi, err := os.Stat(ws)
	if err != nil {
		return res, fmt.Errorf("workspace %q is not accessible: %w", workspace, err)
	}
	if !fi.IsDir() {
		return res, fmt.Errorf("workspace %q is not a directory", workspace)
	}
	if canonWS, err := filepath.EvalSymlinks(ws); err == nil {
		ws = canonWS
	}

	stateDir := paths.WorkspaceStateDir(ws)
	stateInfo, err := os.Lstat(stateDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return res, nil
		}
		return res, err
	}
	if stateInfo.Mode()&os.ModeSymlink != 0 {
		return res, fmt.Errorf("refusing to traverse symlink at %s", stateDir)
	}
	if !stateInfo.IsDir() {
		return res, nil
	}

	var candidates []string
	unified := paths.UnifiedHome(ws)
	if isRealDir(unified) {
		candidates = append(candidates, filepath.Join(unified, filepath.FromSlash(rel)))
	}

	setupsDir := filepath.Join(stateDir, "setups")
	if isRealDir(setupsDir) {
		entries, err := os.ReadDir(setupsDir)
		if err != nil {
			return res, err
		}
		for _, ent := range entries {
			setupDir := filepath.Join(setupsDir, ent.Name())
			homeDir := filepath.Join(setupDir, "home")
			if isRealDir(setupDir) && isRealDir(homeDir) {
				candidates = append(candidates, homeCandidates(homeDir, rel)...)
			}
		}
	}

	legacy := paths.LegacyHomeState(ws)
	if isRealDir(legacy) {
		candidates = append(candidates, homeCandidates(legacy, rel)...)
	}

	seen := map[string]bool{}
	for _, c := range candidates {
		if _, err := os.Stat(c); err != nil {
			continue
		}
		canon, err := filepath.EvalSymlinks(c)
		if err != nil {
			canon = filepath.Clean(c)
		}
		if seen[canon] {
			continue
		}
		seen[canon] = true
		res.Paths = append(res.Paths, ResolvedPath{
			Workspace: ws,
			HomeRel:   rel,
			HostPath:  canon,
		})
	}
	return res, nil
}

func homeCandidates(homeDir, rel string) []string {
	out := []string{
		filepath.Join(homeDir, filepath.FromSlash(rel)),
	}
	if rel == ".yolo/bin" || strings.HasPrefix(rel, ".yolo/bin/") {
		suffix := strings.TrimPrefix(strings.TrimPrefix(rel, ".yolo/bin"), "/")
		out = append(out, filepath.Join(homeDir, "yolo-bin", filepath.FromSlash(suffix)))
	} else if strings.HasPrefix(rel, ".") {
		out = append(out, filepath.Join(homeDir, filepath.FromSlash(strings.TrimPrefix(rel, "."))))
	}
	out = append(out, filepath.Join(homeDir, config.WritableHomeBackingSubdir, filepath.FromSlash(rel)))
	return out
}

func isRealDir(path string) bool {
	fi, err := os.Lstat(path)
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeSymlink == 0 && fi.IsDir()
}
