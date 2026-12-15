package jailcontent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

const captureBuildsFile = "capture-builds.json"

// CaptureBuildStatus is the resolved build status of one configured fork or
// patched/captured extension, written by the host launch into the workspace's
// .yolo/capture-builds.json and read inside the jail by `yolo describe`,
// `yolo pack ls`, and `yolo programs ls`.
type CaptureBuildStatus struct {
	Key             string `json:"key"`
	Pack            string `json:"pack"`
	Name            string `json:"name"`
	Kind            string `json:"kind"`
	Source          string `json:"source"`
	ActiveSHA       string `json:"active_sha"`
	ActiveLabel     string `json:"active_label,omitempty"`
	RequestedSHA    string `json:"requested_sha"`
	RequestedLabel  string `json:"requested_label,omitempty"`
	Status          string `json:"status"`
	Hatch           string `json:"hatch,omitempty"`
	Fallback        string `json:"fallback,omitempty"`
	BuildLog        string `json:"build_log,omitempty"`
	BuildLogSummary string `json:"build_log_summary,omitempty"`
}

// CaptureBuildsPath returns <workspace>/.yolo/capture-builds.json.
func CaptureBuildsPath(workspace string) string {
	return filepath.Join(paths.WorkspaceStateDir(workspace), captureBuildsFile)
}

// WriteCaptureBuilds persists the launch's capture build statuses under
// <workspace>/.yolo/capture-builds.json, or removes any stale file when empty.
func WriteCaptureBuilds(workspace string, builds []CaptureBuildStatus) error {
	if workspace == "" || !paths.WorkspaceStateDirAllowed(workspace) {
		return nil
	}
	p := CaptureBuildsPath(workspace)
	if len(builds) == 0 {
		err := os.Remove(p)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	dir, err := paths.EnsureWorkspaceStateDir(workspace)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(builds, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dir, captureBuildsFile+".*.tmp")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), p); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

// ReadCaptureBuilds reads <workspace>/.yolo/capture-builds.json, returning nil
// when the file is absent.
func ReadCaptureBuilds(workspace string) ([]CaptureBuildStatus, error) {
	if workspace == "" {
		return nil, nil
	}
	data, err := os.ReadFile(CaptureBuildsPath(workspace))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []CaptureBuildStatus
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// captureBuildsAlertSection renders a concise 1-line notice in the YOLO
// Environment briefing when any fork or capture build is not current (e.g.
// cached-good, skipped, fallback, held, or failed). Routine all-current
// launches emit nothing.
func captureBuildsAlertSection(builds []CaptureBuildStatus) []string {
	var parts []string
	for _, b := range builds {
		if b.Status == "" || b.Status == "current" {
			continue
		}
		detail := b.Status
		if b.Hatch != "" {
			detail += " via `" + b.Hatch + "`"
		} else if b.Fallback != "" {
			detail += " `" + b.Fallback + "`"
		}
		var shas []string
		if b.ActiveSHA != "" {
			shas = append(shas, "running `"+shortCaptureSHA(b.ActiveSHA)+"`")
		}
		if b.RequestedSHA != "" && b.RequestedSHA != b.ActiveSHA {
			shas = append(shas, "requested `"+shortCaptureSHA(b.RequestedSHA)+"`")
		}
		if len(shas) > 0 {
			detail += ": " + strings.Join(shas, ", ")
		}
		parts = append(parts, fmt.Sprintf("`%s` (%s)", b.Key, detail))
	}
	if len(parts) == 0 {
		return nil
	}
	return []string{
		"⚠ **Fallback/skipped fork or capture builds:** " + strings.Join(parts, "; ") +
			". Run `yolo describe --json` or `yolo pack ls` for details.",
		"",
	}
}

func shortCaptureSHA(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}
