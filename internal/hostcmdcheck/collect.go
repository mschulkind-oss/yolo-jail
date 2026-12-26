package hostcmdcheck

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholegrant"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
	"github.com/mschulkind-oss/yolo-jail/packs"
)

// ProbeTimeout bounds the one live broker evaluate probe (HCH-D2, HCH-D5).
const ProbeTimeout = 2 * time.Second

// Environment names the collector reads. Each is spelled in internal/paths or here, once.
const (
	envVersion     = "YOLO_VERSION"
	envHostDir     = "YOLO_HOST_DIR"
	envWorkspace   = "YOLO_WORKSPACE"
	envPackRoot    = "YOLO_PACK_ROOT"
	backendMacUser = "macos-user"
	backendContain = "container"
)

// CollectInput is everything CollectSnapshot needs from the process. Every field but Argv has a
// default: nil Getenv reads the process environment, a nil Shipped reads packs.FS, a nil Stat
// reads the disk, and a nil ReadSnapshot reads the launch snapshot through loopholegrant.
// GOOS "" is runtime.GOOS.
type CollectInput struct {
	// Argv is the command being checked, after any sudo strip the caller already did or not;
	// CollectSnapshot normalizes it the same way Evaluate does.
	Argv []string
	// Getenv reads one environment variable.
	Getenv func(string) string
	// GOOS is the process's runtime.GOOS, for HostOSFor's fallback.
	GOOS string
	// Shipped is the embedded pack tree; nil means packs.FS.
	Shipped fs.FS
	// Stat reports whether the cgroup delegate socket exists.
	Stat func(string) (fs.FileInfo, error)
	// ReadSnapshot reads the per-launch grant snapshot.
	ReadSnapshot func(workspace, launchID, expectedWorkspace string) (*loopholegrant.Snapshot, error)
	// AppleAdmitted reports whether Apple Container runs host services for a loophole. Nil means
	// every loophole is admitted. It is consulted only under the container backend.
	AppleAdmitted func(loophole string) bool
	// Probe runs one read-only broker evaluate for loophole against argv and returns "allow",
	// "ask" or "deny". Nil disables the probe.
	Probe func(ctx context.Context, loophole string, argv []string) (string, error)
}

// CollectSnapshot reads the checker's inputs and returns the snapshot the pure core consumes plus
// the at-most-one broker prediction. It writes nothing: no file, no cache, no packload.Embedded
// call. Degraded input becomes a warning on the snapshot and never fabricated standing.
func CollectSnapshot(ctx context.Context, in CollectInput) (CheckSnapshot, *BrokerPrediction) {
	in = withDefaults(in)
	snap := CheckSnapshot{
		HostOS:          HostOSFor(in.Getenv, in.GOOS),
		InJail:          in.Getenv(envVersion) != "",
		HostDir:         in.Getenv(envHostDir),
		HostDirSet:      in.Getenv(envHostDir) != "",
		Selected:        map[string]bool{},
		Live:            map[string]bool{},
		Inert:           map[string]bool{},
		NoGrant:         map[string]bool{},
		AppleUnadmitted: map[string]bool{},
		Grants:          map[string]map[string]string{},
	}

	catalog, warnings := collectCatalog(in)
	snap.Catalog = catalog
	snap.Warnings = append(snap.Warnings, warnings...)

	liveMarkers(in, catalog, &snap)

	snap.SnapshotState = readGrants(in, &snap)

	if in.Getenv(paths.JailBackendEnv) == backendContain && in.AppleAdmitted != nil {
		for _, e := range catalog {
			if snap.Selected[e.Loophole] && !in.AppleAdmitted(e.Loophole) {
				snap.AppleUnadmitted[e.Loophole] = true
			}
		}
	}

	pred := probeBroker(ctx, in, &snap)
	return snap, pred
}

func withDefaults(in CollectInput) CollectInput {
	if in.Getenv == nil {
		in.Getenv = os.Getenv
	}
	if in.GOOS == "" {
		in.GOOS = runtime.GOOS
	}
	if in.Shipped == nil {
		in.Shipped = packs.FS
	}
	if in.Stat == nil {
		in.Stat = os.Stat
	}
	if in.ReadSnapshot == nil {
		in.ReadSnapshot = loopholegrant.ReadSnapshot
	}
	return in
}

// HostOSFor resolves the host operating system with the HCH-D5 fallback: YOLO_HOST_OS when set;
// otherwise darwin when goos is darwin, the backend is macos-user or container, or YOLO_HOST_DIR
// starts with /Users/; otherwise linux.
func HostOSFor(getenv func(string) string, goos string) string {
	if v := getenv(paths.HostOSEnv); v != "" {
		return v
	}
	backend := getenv(paths.JailBackendEnv)
	hostDir := getenv(envHostDir)
	if goos == "darwin" || backend == backendMacUser || backend == backendContain || strings.HasPrefix(hostDir, "/Users/") {
		return "darwin"
	}
	return "linux"
}

// MatchCatalog returns the catalog entries whose hints match argv on hostOS, in catalog order. It
// is read-only and pure; CLI callers use it to name the loopholes a command reaches without
// running a check.
func MatchCatalog(catalog []CatalogEntry, hostOS string, argv []string) []CatalogEntry {
	norm, _ := normalizeArgv(argv)
	var out []CatalogEntry
	for _, e := range catalog {
		if !platformOK(e.Platforms, hostOS) {
			continue
		}
		if _, ok := matchingHint(e, norm); ok {
			out = append(out, e)
		}
	}
	return out
}

// liveMarkers sets Live, Inert, NoGrant and Selected from the process environment and the
// cgroup delegate socket. A loophole is selected when any of its markers is present.
func liveMarkers(in CollectInput, catalog []CatalogEntry, snap *CheckSnapshot) {
	names := map[string]bool{}
	for _, e := range catalog {
		names[e.Loophole] = true
	}
	names[paths.BuiltinCgroupLoopholeName] = true
	for lp := range names {
		if v := svcendpoint.ResolveEndpoint(lp, in.Getenv(serviceEndpointEnv(lp))); v != "" {
			snap.Live[lp] = true
			snap.Selected[lp] = true
		}
		if in.Getenv(paths.LoopholeInertEnv(lp)) != "" {
			snap.Inert[lp] = true
			snap.Selected[lp] = true
		}
		if in.Getenv(paths.LoopholeNoGrantEnv(lp)) != "" {
			snap.NoGrant[lp] = true
			snap.Selected[lp] = true
		}
	}
	if _, err := in.Stat(filepath.Join(paths.JailHostServicesDir, paths.CgdSocketName)); err == nil {
		snap.Live[paths.BuiltinCgroupLoopholeName] = true
		snap.Selected[paths.BuiltinCgroupLoopholeName] = true
	}
}

// serviceEndpointEnv is YOLO_SERVICE_<SLUG>_ENDPOINT for a loophole name.
func serviceEndpointEnv(loophole string) string {
	slug := paths.ServiceEnvSlug(loophole)
	if slug == "" {
		return ""
	}
	return paths.ServiceEnvVarPrefix + slug + paths.ServiceEnvVarSuffix
}

// readGrants reads the launch snapshot and fills Selected and Grants from it. It returns the
// SnapshotState: "present", "absent" or "unreadable". A missing or corrupt snapshot adds a warning
// and leaves Grants empty, so no standing is fabricated.
func readGrants(in CollectInput, snap *CheckSnapshot) string {
	ws := in.Getenv(envWorkspace)
	launch := in.Getenv(paths.LaunchIDEnv)
	if ws == "" || launch == "" {
		return "absent"
	}
	s, err := in.ReadSnapshot(ws, launch, ws)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			snap.Warnings = append(snap.Warnings, "no launch grant snapshot for this launch; grant standing is unknown")
			return "absent"
		}
		snap.Warnings = append(snap.Warnings, fmt.Sprintf("launch grant snapshot is unreadable (%v); grant standing is unknown", err))
		return "unreadable"
	}
	for _, l := range s.Loopholes {
		snap.Selected[l.Loophole] = true
		g := map[string]string{}
		for kind, k := range l.Kinds {
			g[kind] = string(k.Standing)
		}
		snap.Grants[l.Loophole] = g
	}
	return "present"
}

// probeBroker runs the single live evaluate probe. It picks the first selected, live, executable
// match in catalog order. A timeout leaves Timeout set; an error or a malformed answer becomes a
// warning and a nil prediction, so the static state stands.
func probeBroker(ctx context.Context, in CollectInput, snap *CheckSnapshot) *BrokerPrediction {
	if in.Probe == nil || len(in.Argv) == 0 {
		return nil
	}
	argv, _ := normalizeArgv(in.Argv)
	var target *CatalogEntry
	for i := range snap.Catalog {
		e := snap.Catalog[i]
		if !platformOK(e.Platforms, snap.HostOS) || !snap.Selected[e.Loophole] || !snap.Live[e.Loophole] {
			continue
		}
		h, ok := matchingHint(e, argv)
		if !ok || h.Rewrite == RewriteAdvisory {
			continue
		}
		target = &snap.Catalog[i]
		break
	}
	if target == nil {
		return nil
	}
	lp := target.Loophole
	pctx, cancel := context.WithTimeout(ctx, ProbeTimeout)
	defer cancel()
	type answer struct {
		decision string
		err      error
	}
	ch := make(chan answer, 1)
	go func() {
		d, err := in.Probe(pctx, lp, argv)
		ch <- answer{d, err}
	}()
	select {
	case <-pctx.Done():
		return &BrokerPrediction{Loophole: lp, Timeout: true}
	case a := <-ch:
		if a.err != nil {
			snap.Warnings = append(snap.Warnings, fmt.Sprintf("the live %s broker's evaluate probe failed (%v); its state is from the static catalog", lp, a.err))
			return nil
		}
		switch a.decision {
		case "allow", "ask", "deny":
			return &BrokerPrediction{Loophole: lp, Decision: a.decision}
		}
		snap.Warnings = append(snap.Warnings, fmt.Sprintf("the live %s broker answered the evaluate probe with a malformed decision; its state is from the static catalog", lp))
		return nil
	}
}

// collectCatalog decodes the shipped packs from packs.FS and overlays any readable third-party
// packs under YOLO_PACK_ROOT. Third-party packs replace a shipped pack of the same name. Every
// read is through io/fs and nothing is written.
func collectCatalog(in CollectInput) ([]CatalogEntry, []string) {
	var warnings []string
	byPack := map[string][]CatalogEntry{}
	order := []string{}
	add := func(name string, entries []CatalogEntry) {
		if _, seen := byPack[name]; !seen {
			order = append(order, name)
		}
		byPack[name] = entries
	}

	shipped, w := catalogFromFS(in.Shipped, ".", "packs")
	warnings = append(warnings, w...)
	for name, entries := range shipped {
		add(name, entries)
	}

	if root := in.Getenv(envPackRoot); root != "" {
		third, w := catalogFromFS(os.DirFS(root), ".", root)
		warnings = append(warnings, w...)
		for name, entries := range third {
			add(name, entries)
		}
	}

	sort.Strings(order)
	var out []CatalogEntry
	for _, name := range order {
		out = append(out, byPack[name]...)
	}
	return out, warnings
}

// catalogFromFS walks each top-level directory of fsys that holds a pack.toml and returns its
// loophole entries keyed by pack name. A directory with no pack.toml is not a pack and is skipped
// silently. A pack or loophole that fails to decode adds a warning naming the path under display.
func catalogFromFS(fsys fs.FS, root, display string) (map[string][]CatalogEntry, []string) {
	var warnings []string
	out := map[string][]CatalogEntry{}
	dirs, err := fs.ReadDir(fsys, root)
	if err != nil {
		return out, []string{fmt.Sprintf("cannot read packs under %s: %v", display, err)}
	}
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		packDir := d.Name()
		tomlPath := path.Join(packDir, packdecl.ManifestTOMLName)
		data, err := fs.ReadFile(fsys, tomlPath)
		if err != nil {
			continue
		}
		pm, problems, _ := packdecl.DecodeTOMLTolerant(data)
		if pm == nil {
			warnings = append(warnings, fmt.Sprintf("skipping pack %s/%s: %s", display, packDir, strings.Join(problems, "; ")))
			continue
		}
		intercepts := map[string]bool{}
		for _, c := range pm.Contributions() {
			if c.Kind == packdecl.KindIntercept && c.Bin != "" {
				intercepts[c.Bin] = true
			}
		}
		for _, from := range pm.LoopholeSources() {
			ldir := path.Join(packDir, from)
			lm, _, err := loopholedecl.LoadDirTolerantFS(fsys, ldir, filepath.Join(display, ldir))
			if err != nil || lm == nil {
				warnings = append(warnings, fmt.Sprintf("skipping loophole %s/%s: %v", display, ldir, err))
				continue
			}
			out[packDir] = append(out[packDir], entryFromManifest(packDir, lm, intercepts))
		}
	}
	return out, warnings
}

// entryFromManifest turns a decoded loophole into its catalog entry. The grant standings a catalog
// entry carries are "requestable": the standing an unselected loophole is offered at, until a
// launch snapshot says otherwise.
func entryFromManifest(pack string, m *loopholedecl.Manifest, intercepts map[string]bool) CatalogEntry {
	e := CatalogEntry{
		Pack:      pack,
		Loophole:  m.Name,
		Access:    m.Access,
		ClientBin: m.ClientBin,
		Platforms: append([]string(nil), m.Platforms...),
	}
	if m.CallBroker != nil {
		e.CallProgram = m.CallBroker.Program
	}
	for _, h := range m.HostCommandHints {
		e.Hints = append(e.Hints, Hint{
			Commands: h.Commands, Subcommands: h.Subcommands, ArgGlobs: h.ArgGlobs,
			Rewrite: h.Rewrite, Example: h.Example, NarrowedNote: h.NarrowedNote,
		})
	}
	for bin := range intercepts {
		if !explicitlyNames(e.Hints, bin) {
			e.Hints = append(e.Hints, Hint{Commands: []string{bin}, Rewrite: RewriteKeepArgv})
		}
	}
	e = WithDerivedHints(e)
	if len(m.Grants) > 0 {
		e.Grants = map[string]string{}
		for _, g := range m.Grants {
			e.Grants[g.Kind] = string(loopholegrant.Requestable)
		}
	}
	return e
}
