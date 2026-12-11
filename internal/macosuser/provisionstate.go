package macosuser

// provisionstate.go is the host-side no-op fast path for the confined provisioning stage
// (docs/design/macos-user-provision-perf.md §3, MPP-D4/MPP-D5). The host skips the stage only
// when a receipt it wrote itself after a clean stage proves that the declared inputs are
// unchanged and every selected program is still on disk as the receipt recorded it. Anything it
// cannot prove — no receipt, a corrupt one, a changed input, a missing or replaced binary, an
// explicit update — runs the stage, so a doubt costs time and never correctness.
//
// The host launcher is the receipt's only writer (the sandbox's script never touches it).

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
)

// ProvisionStateName is the receipt's file name, directly under the workspace's `.yolo`.
const ProvisionStateName = "provision-state.json"

const provisionStateVersion = 1

// ProvisionStatePath is the receipt for one workspace.
func ProvisionStatePath(workspace string) string {
	return filepath.Join(workspace, ".yolo", ProvisionStateName)
}

// workspaceMiseFiles are the workspace config files mise reads that the digest covers by content.
var workspaceMiseFiles = []string{
	"mise.toml", ".mise.toml", "mise.local.toml", ".mise.local.toml", ".tool-versions",
}

// ProvisionFastPath is the host's answer to "can the stage be skipped?", computed before the
// plan is built (provisionFastPathFor) and carried on the plan.
type ProvisionFastPath struct {
	// Hit is true only when the receipt proves the stage has nothing to do.
	Hit bool
	// Reason is why Hit is false ("" on a hit): a short stable word, an attribute of the
	// readiness_probe span.
	Reason string
	// Digest is the current declared-inputs digest, "" when it could not be computed (then no
	// receipt is written either).
	Digest string
	// MiseDataDir is the sandbox's MISE_DATA_DIR, recorded in the receipt.
	MiseDataDir string
	// Checked is false when no check ran (no inputs given), so no span is emitted.
	Checked bool
	// Dur is how long the whole check took; Programs is each program's own status and time.
	Dur      time.Duration
	Programs []ProgramProbeReport
}

// ProgramProbeReport is one program's host-side probe: Status is ready, missing, stale or unknown.
type ProgramProbeReport struct {
	Bin    string
	Status string
	Dur    time.Duration
}

// provisionInputs are what the digest and the receipt are computed from.
type provisionInputs struct {
	Workspace   string
	PackRoot    string
	MiseTools   *jsonx.OrderedMap
	Programs    []entrypoint.ProgramProbe
	NpmPrefix   string
	MiseDataDir string
	Home        string
	// PathIsDir answers whether MiseDataDir is still a directory; nil asks the filesystem.
	PathIsDir func(string) bool
}

type programSnapshot struct {
	Bin      string `json:"bin"`
	Kind     string `json:"kind"`
	Path     string `json:"path"`
	Snapshot string `json:"snapshot"`
}

type provisionState struct {
	Version      int               `json:"version"`
	InputsDigest string            `json:"inputs_digest"`
	MiseDataDir  string            `json:"mise_data_dir,omitempty"`
	Programs     []programSnapshot `json:"programs"`
}

// provisionInputsDigest is the deterministic SHA-256 over every declared input that changes what
// the stage would deliver: the merged mise_tools (sorted keys), the workspace mise files by
// content, every selected program's declaration (sorted by bin; the whole packdecl.Install, a
// superset of the delivery-affecting fields, so a doubt fails toward the stage), the declared
// Node floors, and the effective prefixes.
func provisionInputsDigest(in provisionInputs) (string, error) {
	var tools map[string]any
	if in.MiseTools != nil && in.MiseTools.Len() > 0 {
		if err := json.Unmarshal([]byte(jsonx.MustDumpsCompact(orderedMapToAny(in.MiseTools))), &tools); err != nil {
			return "", err
		}
	}
	files := map[string]string{}
	for _, name := range workspaceMiseFiles {
		b, err := os.ReadFile(filepath.Join(in.Workspace, name))
		switch {
		case err == nil:
			sum := sha256.Sum256(b)
			files[name] = hex.EncodeToString(sum[:])
		case os.IsNotExist(err):
			files[name] = "absent"
		default:
			return "", err
		}
	}
	progs := append([]entrypoint.ProgramProbe(nil), in.Programs...)
	sort.Slice(progs, func(i, j int) bool { return progs[i].Bin < progs[j].Bin })
	type decl struct {
		Bin     string `json:"bin"`
		Install any    `json:"install"`
	}
	decls := make([]decl, len(progs))
	for i, p := range progs {
		decls[i] = decl{Bin: p.Bin, Install: p.Install}
	}
	var floors []string
	if in.PackRoot != "" {
		f, err := entrypoint.DeclaredNodeFloorsAt(in.PackRoot)
		if err != nil {
			return "", err
		}
		floors = append(floors, f...)
		sort.Strings(floors)
	}
	body, err := json.Marshal(map[string]any{
		"version":       provisionStateVersion,
		"mise_tools":    tools,
		"mise_files":    files,
		"programs":      decls,
		"node_floors":   floors,
		"npm_prefix":    in.NpmPrefix,
		"mise_data_dir": in.MiseDataDir,
		"home":          in.Home,
	})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), nil
}

// snapshotProgram describes the installed program at p.Path so a replaced or removed binary is
// noticed: an npm program by the installed package.json version (found above the resolved bin)
// and the link target; any other kind by the resolved file's size and mtime and the link target.
// ok is false when it is not an executable regular file.
func snapshotProgram(p entrypoint.ProgramProbe) (string, bool) {
	fi, err := os.Stat(p.Path)
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o111 == 0 {
		return "", false
	}
	link := ""
	if l, err := os.Lstat(p.Path); err == nil && l.Mode()&os.ModeSymlink != 0 {
		link, _ = os.Readlink(p.Path)
	}
	snap := "stat:" + strconv.FormatInt(fi.Size(), 10) + ":" + strconv.FormatInt(fi.ModTime().UnixNano(), 10)
	if p.Install.Kind == "npm" {
		if real, err := filepath.EvalSymlinks(p.Path); err == nil {
			dir := filepath.Dir(real)
			for i := 0; i < 8; i++ {
				if b, err := os.ReadFile(filepath.Join(dir, "package.json")); err == nil {
					var pj struct {
						Version string `json:"version"`
					}
					if json.Unmarshal(b, &pj) == nil && pj.Version != "" {
						snap = "npm:" + pj.Version
					}
					break
				}
				dir = filepath.Dir(dir)
			}
		}
	}
	return snap + "|link:" + link, true
}

// provisionFastPathFor decides the fast path. Every branch that is not a proven hit returns a
// reason; it never reports a hit it did not prove.
func provisionFastPathFor(in provisionInputs, update bool, floors FloorStage, programs ProgramReadinessStage) (fp ProvisionFastPath) {
	start := time.Now()
	fp = ProvisionFastPath{Checked: true, MiseDataDir: in.MiseDataDir}
	defer func() { fp.Dur = time.Since(start) }()
	in.Programs = programs.Probes
	digest, err := provisionInputsDigest(in)
	if err != nil {
		fp.Reason = "digest_unavailable"
		return fp
	}
	fp.Digest = digest
	switch {
	case programs.Unknown != "":
		// Probing failed, so Probes is empty: a receipt written now would record no programs.
		fp.Digest = ""
		fp.Reason = "program_unknown"
		return fp
	case update:
		fp.Reason = "launch_update"
		return fp
	case floors.Needed():
		fp.Reason = "floor_unmet"
		return fp
	case programs.Needed():
		fp.Reason = "program_missing"
		return fp
	}
	st, reason := readProvisionState(in.Workspace)
	if reason != "" {
		fp.Reason = reason
		return fp
	}
	if st.InputsDigest != digest {
		fp.Reason = "inputs_changed"
		return fp
	}
	if in.MiseTools != nil && in.MiseTools.Len() > 0 {
		isDir := in.PathIsDir
		if isDir == nil {
			isDir = func(p string) bool { fi, err := os.Stat(p); return err == nil && fi.IsDir() }
		}
		if !isDir(in.MiseDataDir) {
			fp.Reason = "mise_data_missing"
			return fp
		}
	}
	if len(st.Programs) != len(in.Programs) {
		fp.Reason = "programs_changed"
		return fp
	}
	recorded := map[string]programSnapshot{}
	for _, s := range st.Programs {
		recorded[s.Bin] = s
	}
	ok := true
	for _, p := range in.Programs {
		t0 := time.Now()
		status := "ready"
		snap, present := snapshotProgram(p)
		rec, known := recorded[p.Bin]
		switch {
		case !present:
			status, ok = "missing", false
		case !known || rec.Path != p.Path || rec.Kind != p.Install.Kind || rec.Snapshot != snap:
			status, ok = "stale", false
		}
		fp.Programs = append(fp.Programs, ProgramProbeReport{Bin: p.Bin, Status: status, Dur: time.Since(t0)})
	}
	if !ok {
		fp.Reason = "program_changed"
		return fp
	}
	fp.Hit = true
	return fp
}

// readProvisionState reads the receipt, refusing a link, a non-regular file and a corrupt or
// foreign-version body, each with its reason.
func readProvisionState(workspace string) (provisionState, string) {
	var st provisionState
	p := ProvisionStatePath(workspace)
	fi, err := os.Lstat(p)
	if err != nil {
		if os.IsNotExist(err) {
			return st, "no_stamp"
		}
		return st, "unreadable_stamp"
	}
	if !fi.Mode().IsRegular() {
		return st, "unreadable_stamp"
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return st, "unreadable_stamp"
	}
	if json.Unmarshal(b, &st) != nil || st.Version != provisionStateVersion || st.InputsDigest == "" {
		return provisionState{}, "corrupt_stamp"
	}
	return st, ""
}

// writeProvisionState records the receipt after a clean stage: the plan's digest and each
// program's snapshot taken NOW (the stage just installed them). Best effort and fail-closed: any
// failure, a program not yet present, a `.yolo` that is not a plain directory — writes nothing,
// and the next launch runs the stage. The file is written whole beside the receipt and renamed
// over it, so a reader never sees a partial one.
func writeProvisionState(workspace string, fp ProvisionFastPath, programs []entrypoint.ProgramProbe) bool {
	if fp.Digest == "" || workspace == "" {
		return false
	}
	st := provisionState{Version: provisionStateVersion, InputsDigest: fp.Digest, MiseDataDir: fp.MiseDataDir, Programs: []programSnapshot{}}
	for _, p := range programs {
		snap, ok := snapshotProgram(p)
		if !ok {
			return false
		}
		st.Programs = append(st.Programs, programSnapshot{Bin: p.Bin, Kind: p.Install.Kind, Path: p.Path, Snapshot: snap})
	}
	dir := filepath.Join(workspace, ".yolo")
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return false
	}
	body, err := json.Marshal(st)
	if err != nil {
		return false
	}
	f, err := os.CreateTemp(dir, ".provision-state-*.tmp")
	if err != nil {
		return false
	}
	tmp := f.Name()
	_, werr := f.Write(body)
	cerr := f.Close()
	if werr != nil || cerr != nil || os.Chmod(tmp, 0o600) != nil || os.Rename(tmp, ProvisionStatePath(workspace)) != nil {
		os.Remove(tmp)
		return false
	}
	return true
}

// recordProvisionProbes records the host-side probe spans under the macos_user.provision span:
// one readiness_probe (attributes fast_path and reason) and one program_probe per program. A nil
// span or an unchecked fast path records nothing.
func recordProvisionProbes(parent *perf.Span, fp ProvisionFastPath) {
	if parent == nil || !fp.Checked {
		return
	}
	hit := "false"
	if fp.Hit {
		hit = "true"
	}
	attrs := []perf.Attr{{Key: "fast_path", Value: hit}}
	if fp.Reason != "" {
		attrs = append(attrs, perf.Attr{Key: "reason", Value: fp.Reason})
	}
	parent.RecordChild("macos_user.provision.readiness_probe", fp.Dur, attrs...)
	for _, p := range fp.Programs {
		parent.RecordChild("macos_user.provision.program_probe", p.Dur,
			perf.Attr{Key: "program", Value: p.Bin}, perf.Attr{Key: "status", Value: p.Status})
	}
}
