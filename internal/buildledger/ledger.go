// Package buildledger is the machine-wide, bounded JSONL telemetry ledger of fork and pack
// builds: one line per build attempt, appended by whichever yolo process built, read back by
// `yolo check` and `yolo stores` to name the builds that ran more than once.
//
// It is evidence, not a cache. Nothing reads it to decide whether to build; a missing,
// corrupt or oversized ledger changes only what the reports can say.
package buildledger

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// maxBytes is the size past which Append trims the ledger. At one entry per line (a few
// hundred bytes), this is the thousands-of-entries bound that keeps the ledger from growing
// without limit on a machine that builds all day.
const maxBytes = 1 << 20

// keepLines is how many of the newest entries survive a trim.
const keepLines = 1000

// Entry is one build attempt. Hits are recorded too (CacheHit) so a reader can tell a build
// that ran from one that was served, and so a rate of hits is also visible.
type Entry struct {
	Timestamp    string `json:"timestamp"` // RFC3339Nano, UTC
	Bin          string `json:"bin"`
	Pack         string `json:"pack,omitempty"`
	Source       string `json:"source,omitempty"`
	CommitSHA    string `json:"commit_sha,omitempty"`
	InputTreeSHA string `json:"input_tree_sha,omitempty"`
	Recipe       string `json:"recipe,omitempty"`
	Platform     string `json:"platform,omitempty"`
	CGO          string `json:"cgo,omitempty"`
	Trimpath     bool   `json:"trimpath"`
	CacheHit     bool   `json:"cache_hit"`
	DurationMS   int64  `json:"duration_ms"`
	Workspace    string `json:"workspace,omitempty"`
}

// Append writes one entry as a JSON line to path, creating the parent directory if needed.
// When the file has grown past maxBytes it is rewritten to its newest keepLines entries
// through a temp file in the same directory, so a reader never sees a half-written ledger.
func Append(path string, e Entry) error {
	line, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("encode build ledger entry: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create build ledger dir: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("open build ledger: %w", err)
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		_ = f.Close()
		return fmt.Errorf("append build ledger: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close build ledger: %w", err)
	}
	return trimIfOver(path)
}

// trimIfOver rewrites path to its newest keepLines lines once it is past maxBytes.
func trimIfOver(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("stat build ledger: %w", err)
	}
	if info.Size() <= maxBytes {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read build ledger for trim: %w", err)
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) > keepLines {
		lines = lines[len(lines)-keepLines:]
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".build-ledger-*")
	if err != nil {
		return fmt.Errorf("create build ledger trim file: %w", err)
	}
	tmpName := tmp.Name()
	_, werr := tmp.WriteString(strings.Join(lines, "\n") + "\n")
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("write build ledger trim file: %w", err)
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("chmod build ledger trim file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("replace build ledger: %w", err)
	}
	return nil
}

// Read returns the ledger's entries oldest first. A missing ledger is an empty one, not an
// error. A line that does not decode is skipped: the ledger is telemetry, and one bad line must
// not hide the rest.
func Read(path string) ([]Entry, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read build ledger: %w", err)
	}
	var out []Entry
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var e Entry
		if json.Unmarshal([]byte(line), &e) != nil {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

// DuplicateGroup is one (bin, input, platform) that was actually built more than once. Key is
// the input tree SHA when the entry recorded one, else the commit SHA.
type DuplicateGroup struct {
	Bin             string   `json:"bin"`
	Key             string   `json:"key"`
	Platform        string   `json:"platform"`
	Builds          int      `json:"builds"`
	TotalDurationMS int64    `json:"total_duration_ms"`
	Workspaces      []string `json:"workspaces,omitempty"`
}

// SummarizeDuplicates returns the groups of non-hit builds that ran two or more times, most
// rebuilt first, then by bin, key and platform. Cache hits are not builds and are ignored;
// entries with neither a tree nor a commit SHA have nothing to group on and are ignored too.
func SummarizeDuplicates(entries []Entry) []DuplicateGroup {
	type groupKey struct{ bin, key, platform string }
	groups := map[groupKey]*DuplicateGroup{}
	workspaces := map[groupKey]map[string]bool{}
	for _, e := range entries {
		if e.CacheHit {
			continue
		}
		key := e.InputTreeSHA
		if key == "" {
			key = e.CommitSHA
		}
		if key == "" {
			continue
		}
		gk := groupKey{e.Bin, key, e.Platform}
		g := groups[gk]
		if g == nil {
			g = &DuplicateGroup{Bin: e.Bin, Key: key, Platform: e.Platform}
			groups[gk] = g
			workspaces[gk] = map[string]bool{}
		}
		g.Builds++
		g.TotalDurationMS += e.DurationMS
		if e.Workspace != "" {
			workspaces[gk][e.Workspace] = true
		}
	}
	var out []DuplicateGroup
	for gk, g := range groups {
		if g.Builds < 2 {
			continue
		}
		for ws := range workspaces[gk] {
			g.Workspaces = append(g.Workspaces, ws)
		}
		sort.Strings(g.Workspaces)
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Builds != out[j].Builds {
			return out[i].Builds > out[j].Builds
		}
		if out[i].Bin != out[j].Bin {
			return out[i].Bin < out[j].Bin
		}
		if out[i].Key != out[j].Key {
			return out[i].Key < out[j].Key
		}
		return out[i].Platform < out[j].Platform
	})
	return out
}
