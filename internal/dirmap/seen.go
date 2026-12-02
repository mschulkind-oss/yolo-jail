package dirmap

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// MaxUnexplainedPerRoot is the per-root cap on itemized new unexplained entries in
// `yolo host apply` and the `yolo host --` preflight (§4.2, §8).
const MaxUnexplainedPerRoot = 5

// SeenRecordPath returns the path of the host print-when-new record, beside
// host-reserved-trees.json (§4.5).
func SeenRecordPath() string {
	return filepath.Join(paths.GlobalStorage(), "host-dirmap-seen.json")
}

// SeenKey identifies one finding in the seen record: (root, relPath, findingKind).
type SeenKey struct {
	Root    string      `json:"root"`
	RelPath string      `json:"rel_path"`
	Kind    FindingKind `json:"kind"`
}

// SeenRecord tracks unexplained findings already printed by `yolo host apply` or the
// `yolo host --` preflight on this home (§4.5).
type SeenRecord struct {
	path     string
	FirstRun bool
	Entries  map[SeenKey]bool
}

type seenRecordFile struct {
	Entries []SeenKey `json:"entries"`
}

// LoadSeenRecord reads the seen record at recordPath. If the file does not exist, FirstRun is
// true. If the file is unreadable or corrupt, every entry is treated as new and no error is
// returned (§4.5, §8).
func LoadSeenRecord(recordPath string) *SeenRecord {
	sr := &SeenRecord{
		path:    recordPath,
		Entries: map[SeenKey]bool{},
	}
	data, err := os.ReadFile(recordPath)
	if os.IsNotExist(err) {
		sr.FirstRun = true
		return sr
	}
	if err != nil {
		return sr
	}
	var f seenRecordFile
	if err := json.Unmarshal(data, &f); err != nil {
		return sr
	}
	for _, k := range f.Entries {
		sr.Entries[k] = true
	}
	return sr
}

// Save writes the updated seen record. Errors are ignored by callers (§4.5: last writer wins,
// unreadable/unwritable record never fails a verb).
func (sr *SeenRecord) Save() error {
	if sr == nil || sr.path == "" {
		return nil
	}
	keys := make([]SeenKey, 0, len(sr.Entries))
	for k := range sr.Entries {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].Root != keys[j].Root {
			return keys[i].Root < keys[j].Root
		}
		if keys[i].RelPath != keys[j].RelPath {
			return keys[i].RelPath < keys[j].RelPath
		}
		return keys[i].Kind < keys[j].Kind
	})
	data, err := json.MarshalIndent(seenRecordFile{Entries: keys}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(sr.path), 0o755); err != nil {
		return err
	}
	tmp := sr.path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, sr.path)
}

// VisibleFindings filters rep's findings through the print-when-new policy (§4.5) and marks
// newly-observed unexplained entries as seen in sr (caller calls sr.Save()).
//
// Structural findings (dangling link, wrong type, shadow, relocated, unreadable) ALWAYS repeat.
// Unexplained entries print only when new; on the first run of a home (sr.FirstRun), unexplained
// entries are collapsed into one summary line per root and all marked seen.
type VisibleRoot struct {
	Root               string
	Pack               string
	Structural         []Finding // always itemized in full
	NewUnexplained     []Finding // up to MaxUnexplainedPerRoot
	ExtraUnexplained   int       // count beyond MaxUnexplainedPerRoot
	FirstRunUnexpCount int       // non-zero on first run when unexplained entries were summarized
}

// FilterWithSeen applies the print-when-new rule to rep using sr, mutating sr in place with
// newly seen unexplained entries.
func FilterWithSeen(rep Report, sr *SeenRecord) []VisibleRoot {
	var out []VisibleRoot
	for _, rr := range rep.Roots {
		var vr VisibleRoot
		vr.Root = displayRoot(rr)
		vr.Pack = rr.Pack
		var newUnexp []Finding
		for _, f := range rr.Findings {
			if f.Kind == FindingUnexplained {
				key := SeenKey{Root: rr.At, RelPath: f.RelPath, Kind: f.Kind}
				if sr == nil || !sr.Entries[key] {
					newUnexp = append(newUnexp, f)
					if sr != nil {
						sr.Entries[key] = true
					}
				}
				continue
			}
			// Structural findings (dangling, wrong type, shadow, relocated, unreadable, retired)
			// always repeat (P5).
			vr.Structural = append(vr.Structural, f)
		}
		if sr != nil && sr.FirstRun && len(newUnexp) > 0 {
			vr.FirstRunUnexpCount = len(newUnexp)
		} else if len(newUnexp) > MaxUnexplainedPerRoot {
			vr.NewUnexplained = newUnexp[:MaxUnexplainedPerRoot]
			vr.ExtraUnexplained = len(newUnexp) - MaxUnexplainedPerRoot
		} else {
			vr.NewUnexplained = newUnexp
		}
		if len(vr.Structural) > 0 || len(vr.NewUnexplained) > 0 || vr.FirstRunUnexpCount > 0 {
			out = append(out, vr)
		}
	}
	return out
}

// FormatVisibleLines formats VisibleRoot findings into plain lines suitable for stderr,
// the launch log, or the `yolo host apply` "In your agent directories" group.
func FormatVisibleLines(roots []VisibleRoot) []string {
	var lines []string
	for _, vr := range roots {
		for _, f := range vr.Structural {
			lines = append(lines, f.Message)
		}
		if vr.FirstRunUnexpCount > 0 {
			lines = append(lines, fmt.Sprintf("%s: %d unexplained entries — run `yolo check` or `yolo pack map %s` to inspect",
				vr.Root, vr.FirstRunUnexpCount, vr.Pack))
			continue
		}
		for _, f := range vr.NewUnexplained {
			lines = append(lines, f.Message)
		}
		if vr.ExtraUnexplained > 0 {
			lines = append(lines, fmt.Sprintf("%s: and %d more unexplained — run `yolo check`", vr.Root, vr.ExtraUnexplained))
		}
	}
	return lines
}
