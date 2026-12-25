package cli

// packupgrade.go implements `yolo pack upgrade <pack>...` (docs/design/live-pack-program-upgrade.md,
// LPU-D1..LPU-D6): live installation and upgrade of in-jail `[[program]]` binaries into a running
// jail's `:ro` live-programs PATH anchor without restarting the container or sandbox.
//
// Trust equivalence (LPU-D1): any shipped pack, fetched remote pack reference, or host-configured
// local pack (by configured name) can have its in-jail `[[program]]` binaries upgraded live with
// zero opt-in flags.
//
// Three real host-side invariants (LPU-D2):
//  1. Sealed build: every build or installer capture runs sealed via buildFork / prepareProgramCapture
//     / runCaptureJail, never unsandboxed on the host.
//  2. Host-filesystem read fence: raw host paths and path-traversal references are refused before
//     resolution.
//  3. Binary-only live surface: only in-jail `[[program]]` binaries are swapped via same-filesystem
//     atomic os.Rename into the jail's live-programs dir; non-binary surfaces report clearly that a
//     jail relaunch is required.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/capturerecords"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/pidlock"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
)

const packUpgradeUsage = "usage: yolo pack upgrade <pack>... [--force]"

// packUpgradeRequest is the wire/host request for upgrading one or more packs' [[program]]
// binaries in a running jail.
type packUpgradeRequest struct {
	Packs     []string `json:"packs"`
	Force     bool     `json:"force,omitempty"`
	Workspace string   `json:"workspace,omitempty"`
	Runtime   string   `json:"runtime,omitempty"`
	Platform  string   `json:"platform,omitempty"`
}

// packUpgradeProgramResult records the outcome for one [[program]] binary.
type packUpgradeProgramResult struct {
	Pack   string `json:"pack"`
	Bin    string `json:"bin"`
	Action string `json:"action"` // "upgraded", "up to date", "skipped", "failed"
	Key    string `json:"key,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// packUpgradeResponse is the structured response returned by the host upgrade runner and
// streamed over the loopback-TLS doorway.
type packUpgradeResponse struct {
	Results          []packUpgradeProgramResult `json:"results,omitempty"`
	NonBinaryNotices []string                   `json:"non_binary_notices,omitempty"`
	Error            string                     `json:"error,omitempty"`
	ExitCode         int                        `json:"exit_code"`
}

type packUpgradeStreamEvent struct {
	Progress string               `json:"progress,omitempty"`
	Final    *packUpgradeResponse `json:"final,omitempty"`
}

// packUpgradeOptions are the parsed CLI flags for `yolo pack upgrade`.
type packUpgradeOptions struct {
	packs []string
	force bool
}

func parsePackUpgradeArgs(args []string) (packUpgradeOptions, error) {
	var o packUpgradeOptions
	for _, a := range args {
		switch {
		case a == "--force":
			o.force = true
		case strings.HasPrefix(a, "-"):
			return o, fmt.Errorf("unknown flag %q", a)
		default:
			o.packs = append(o.packs, a)
		}
	}
	if len(o.packs) == 0 {
		return o, errors.New("at least one pack name or remote pack reference is required")
	}
	return o, nil
}

// validatePackUpgradeRef enforces the host-filesystem read fence (LPU-D2): a request may name a
// shipped pack, a host-configured pack name, or a public/remote git pack reference, but may NEVER
// supply a raw host filesystem path or path-traversal reference.
func validatePackUpgradeRef(ref string) error {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return errors.New("pack reference cannot be empty")
	}
	if strings.ContainsRune(trimmed, '\x00') {
		return fmt.Errorf("pack reference %q contains a null byte", ref)
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "file://") || strings.HasPrefix(lower, "git+file://") {
		return fmt.Errorf("pack upgrade refuses local filesystem URL %q — configure the pack in host config and reference it by name", ref)
	}
	if strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "./") || strings.HasPrefix(trimmed, "../") ||
		trimmed == "." || trimmed == ".." || strings.HasPrefix(trimmed, "~") || strings.HasPrefix(trimmed, `\`) {
		return fmt.Errorf("pack upgrade refuses raw host path %q — reference a shipped pack, remote git URL, or host-configured pack by name", ref)
	}
	if len(trimmed) >= 2 && ((trimmed[0] >= 'a' && trimmed[0] <= 'z') || (trimmed[0] >= 'A' && trimmed[0] <= 'Z')) && trimmed[1] == ':' {
		return fmt.Errorf("pack upgrade refuses raw host path %q — reference a shipped pack, remote git URL, or host-configured pack by name", ref)
	}
	if strings.Contains(trimmed, "..") {
		return fmt.Errorf("pack upgrade refuses path traversal in %q", ref)
	}
	if strings.Contains(trimmed, "://") {
		u, err := url.Parse(trimmed)
		if err != nil {
			return fmt.Errorf("invalid pack URL %q: %w", ref, err)
		}
		switch strings.ToLower(u.Scheme) {
		case "git+https", "git+ssh", "https", "ssh":
		default:
			return fmt.Errorf("pack upgrade refuses URL scheme %q in %q — use git+https:// or git+ssh://, or configure the pack by name on the host", u.Scheme, ref)
		}
	}
	return nil
}

// packUpgradeRunner holds injectable seams for testing host-side pack upgrade without needing
// a container runtime or network.
type packUpgradeRunner struct {
	capturesDir string
	packsDir    string
	workspace   string
	rt          string
	platform    string
	liveDir     string
	force       bool
	out         io.Writer
	errw        io.Writer
	color       bool

	// Optional test hooks; nil uses production implementations.
	resolvePack   func(ref, workspace, destDir string) (*packload.Pack, error)
	buildForkFn   func(b forkBuild, mode buildMode, out, errw io.Writer, color bool) (*capture.Entry, error)
	captureNative func(ctx context.Context, store *capture.Store, p *packload.Pack, inst packdecl.Install, platform, rt string, out, errw io.Writer, color bool) (*capture.Entry, error)
}

func (r *packUpgradeRunner) effectiveCapturesDir() string {
	if r.capturesDir != "" {
		return r.capturesDir
	}
	return paths.CapturesDir()
}

func (r *packUpgradeRunner) effectivePacksDir() string {
	if r.packsDir != "" {
		return r.packsDir
	}
	return paths.PacksDir()
}

func (r *packUpgradeRunner) effectiveRuntime() string {
	if r.rt != "" {
		return r.rt
	}
	return captureRuntime()
}

func (r *packUpgradeRunner) effectivePlatform() string {
	if r.platform != "" {
		return r.platform
	}
	return forkBuildPlatform(r.effectiveRuntime())
}

// resolvePackForUpgrade resolves ref across host-configured packs, shipped embedded packs, and
// fetched remote git pack references (LPU-D1, LPU-D3). Raw host paths are refused before
// resolution (LPU-D2).
func resolvePackForUpgrade(ref, workspace, packsDir, destDir string) (*packload.Pack, error) {
	if err := validatePackUpgradeRef(ref); err != nil {
		return nil, err
	}

	// 1. Check host-configured packs (includes local file:// packs configured on host, shipped
	//    names in config, and [pack_sources] handles).
	var entries []config.PackEntry
	var err error
	if workspace != "" {
		entries, err = config.LoadPacksForWorkspace(workspace, nil)
	} else {
		entries, err = config.LoadPacks(nil)
	}
	if err != nil {
		return nil, fmt.Errorf("loading host packs: %w", err)
	}
	for _, e := range entries {
		if e.Name == ref || (e.Embedded() && e.EmbeddedName == ref) {
			return resolveConfiguredPackForUpgrade(e, packsDir, destDir)
		}
	}

	// 2. Check shipped embedded packs by bare name (even when not yet in user config, LPU-D1).
	if slices.Contains(packload.EmbeddedNames(), ref) {
		e := config.EmbeddedPackEntry(ref)
		res, err := config.ResolvePack(e, config.ResolvePackSpec{
			Dest:     destDir,
			StoreDir: packsDir,
		})
		if err != nil {
			return nil, err
		}
		return resolvedOrProblems(e, res)
	}

	// 2b. A bare short name for a configured remote pack (the final path segment of its name,
	//     e.g. `tillr` for `mschulkind-oss/tillr`) resolves when exactly one configured remote pack
	//     carries it; several matches refuse, naming each full ref.
	matches := shortNameRemotePackMatches(entries, ref)
	switch {
	case len(matches) == 1:
		return resolveConfiguredPackForUpgrade(matches[0], packsDir, destDir)
	case len(matches) > 1:
		return nil, fmt.Errorf("pack name %q is ambiguous: it matches configured remote packs %s — name the full ref, e.g. `yolo pack upgrade %s`",
			ref, strings.Join(entryFullRefs(matches), ", "), entryFullRefs(matches)[0])
	}

	// 3. Check public/remote pack reference (git+https://, git+ssh://, https://).
	if strings.Contains(ref, "://") {
		addr, err := packsrc.ParsePackAddress(ref)
		if err != nil {
			return nil, err
		}
		if addr.IsLocal() {
			return nil, fmt.Errorf("pack upgrade refuses local pack address %q", ref)
		}
		name := remotePackDisplayName(addr)
		// Fetch before resolving, every time: a cached mirror holds the commit it had at its last
		// fetch, which is stale once the remote ref has moved (LPU-D3).
		if err := fetchRemotePackRef(packsDir, packsrc.RefreshPack{Name: name, Source: ref, AllowDefaultRef: true}); err != nil {
			return nil, err
		}
		store := &packsrc.Store{Dir: packsDir}
		res, err := store.Resolve(addr, name)
		if err != nil {
			return nil, err
		}
		entry := config.PackEntry{Name: name, Source: ref, AllowDefaultRef: true}
		return resolvedOrProblems(entry, config.ResolvedPack{
			Pack: &packload.Pack{Name: name, Root: res.Root},
		})
	}

	return nil, fmt.Errorf("no shipped pack, host-configured pack, or remote pack reference named %q — run `yolo pack ls` to list configured packs", ref)
}

// resolveConfiguredPackForUpgrade resolves a host-configured pack. A remote entry is fetched
// first, every time: resolving from the store's cache would hand back the commit it held when
// last fetched, so a remote ref that has moved since would never be picked up (LPU-D3).
func resolveConfiguredPackForUpgrade(e config.PackEntry, packsDir, destDir string) (*packload.Pack, error) {
	if !e.IsLocal() && !e.Embedded() {
		if err := fetchRemotePackRef(packsDir, e.RefreshSpec(true)); err != nil {
			return nil, err
		}
	}
	res, err := config.ResolvePack(e, config.ResolvePackSpec{
		Dest:     destDir,
		StoreDir: packsDir,
	})
	if err != nil {
		return nil, err
	}
	return resolvedOrProblems(e, res)
}

// shortNameRemotePackMatches returns the configured remote packs whose full ref's final path
// segment is ref: `tillr` for a configured `mschulkind-oss/tillr`. In a format-2 config the entry's
// Name is that full handle; a legacy name with no `/` is read from the source instead. Shipped and
// local packs never match: a short name only names a remote pack.
func shortNameRemotePackMatches(entries []config.PackEntry, ref string) []config.PackEntry {
	if strings.Contains(ref, "/") {
		return nil
	}
	var out []config.PackEntry
	for _, e := range entries {
		if e.IsLocal() || e.Embedded() {
			continue
		}
		var last string
		if i := strings.LastIndex(e.Name, "/"); i >= 0 {
			last = e.Name[i+1:]
		} else {
			addr, err := packsrc.ParsePackAddress(e.Source)
			if err != nil || addr.IsLocal() {
				continue
			}
			last = remotePackDisplayName(addr)
		}
		if last == ref {
			out = append(out, e)
		}
	}
	return out
}

// entryFullRefs names each entry the way the user would type it: its `<source>/<pack>` handle when
// the name carries one, else its source address.
func entryFullRefs(entries []config.PackEntry) []string {
	refs := make([]string, 0, len(entries))
	for _, e := range entries {
		if strings.Contains(e.Name, "/") {
			refs = append(refs, e.Name)
		} else {
			refs = append(refs, e.Source)
		}
	}
	return refs
}

func remotePackDisplayName(addr packsrc.Addr) string {
	base := filepath.Base(strings.TrimSuffix(addr.Repo, ".git"))
	if addr.Path != "" {
		base = filepath.Base(addr.Path)
	}
	if base == "" || base == "." || base == "/" {
		return "remote-pack"
	}
	return base
}

// fetchRemotePackRef fetches pack's remote ref into the store now, recording the commit it lands
// on in the lockfile, so the RepinForks and ResolvePack that follow read the moved ref rather than
// the commit cached last time. A failed fetch or an unusable pack is an error, never a silent
// fall-back to the stale cache.
func fetchRemotePackRef(packsDir string, pack packsrc.RefreshPack) error {
	store := &packsrc.Store{Dir: packsDir}
	outcomes, err := store.Refresh([]packsrc.RefreshPack{pack}, packsrc.RefreshOptions{
		Force:    true,
		LockPath: packsrc.LockPath(paths.UserConfigPath()),
	})
	if err != nil {
		return err
	}
	for _, o := range outcomes {
		if o.FetchErr != nil {
			return fmt.Errorf("fetching remote pack %s: %w", pack.Source, o.FetchErr)
		}
		if o.Err != nil {
			return fmt.Errorf("remote pack %s: %w", pack.Source, o.Err)
		}
	}
	return nil
}

// nonBinaryPackSurfaces returns distinct non-program contribution kinds (plus host-shared binaries)
// declared by p, which are not activated live by `yolo pack upgrade` (LPU-D2).
func nonBinaryPackSurfaces(p *packload.Pack) []string {
	if p == nil || p.Decl == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	add := func(k string) {
		if k != "" && !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	for _, c := range p.Decl.Contributes {
		if c.Kind != "program" {
			add(string(c.Kind))
		}
	}
	slices.Sort(out)
	return out
}

// upgrade executes the upgrade for req.Packs into r.liveDir.
func (r *packUpgradeRunner) upgrade(ctx context.Context, req packUpgradeRequest) packUpgradeResponse {
	var resp packUpgradeResponse
	if r.liveDir == "" {
		resp.Error = "no live-programs directory is available for the target jail"
		resp.ExitCode = 1
		return resp
	}
	if err := os.MkdirAll(r.liveDir, 0o755); err != nil {
		resp.Error = fmt.Sprintf("cannot prepare live-programs directory %s: %v", r.liveDir, err)
		resp.ExitCode = 1
		return resp
	}

	store := &capture.Store{Dir: r.effectiveCapturesDir()}
	rt := r.effectiveRuntime()
	platform := r.effectivePlatform()
	overrides := config.ProgramOverrides(nil)
	prebuiltOptIn := config.ProgramPrebuiltOptIns(nil)

	stageRoot, err := paths.MkdirTemp("yolo-pack-upgrade-resolve-*")
	if err != nil {
		resp.Error = fmt.Sprintf("creating pack resolution scratch dir: %v", err)
		resp.ExitCode = 1
		return resp
	}
	defer func() { _ = os.RemoveAll(stageRoot) }()

	resolveFn := r.resolvePack
	if resolveFn == nil {
		packsDir := r.effectivePacksDir()
		resolveFn = func(ref, workspace, destDir string) (*packload.Pack, error) {
			return resolvePackForUpgrade(ref, workspace, packsDir, destDir)
		}
	}

	buildFn := r.buildForkFn
	if buildFn == nil {
		buildFn = buildFork
	}

	captureNativeFn := r.captureNative
	if captureNativeFn == nil {
		captureNativeFn = captureNativeProgramSealed
	}

	for i, ref := range req.Packs {
		if err := validatePackUpgradeRef(ref); err != nil {
			resp.Error = err.Error()
			resp.ExitCode = 2
			return resp
		}
		dest := filepath.Join(stageRoot, fmt.Sprintf("pack-%d", i))
		p, err := resolveFn(ref, r.workspace, dest)
		if err != nil {
			resp.Results = append(resp.Results, packUpgradeProgramResult{
				Pack:   ref,
				Action: "failed",
				Detail: err.Error(),
			})
			resp.ExitCode = 1
			continue
		}

		if surfaces := nonBinaryPackSurfaces(p); len(surfaces) > 0 {
			resp.NonBinaryNotices = append(resp.NonBinaryNotices,
				fmt.Sprintf("pack %s declares non-binary surfaces (%s) that are not activated live — relaunch the jail (`yolo stop && yolo`) to apply them",
					p.Name, strings.Join(surfaces, ", ")))
		}

		results, failed := r.upgradeOnePack(ctx, store, p, rt, platform, overrides, prebuiltOptIn, buildFn, captureNativeFn)
		resp.Results = append(resp.Results, results...)
		if failed {
			resp.ExitCode = 1
		}
	}
	return resp
}

func (r *packUpgradeRunner) upgradeOnePack(
	ctx context.Context,
	store *capture.Store,
	p *packload.Pack,
	rt, platform string,
	overrides map[string]config.ProgramOverride,
	prebuiltOptIn map[string]bool,
	buildFn func(forkBuild, buildMode, io.Writer, io.Writer, bool) (*capture.Entry, error),
	captureNativeFn func(context.Context, *capture.Store, *packload.Pack, packdecl.Install, string, string, io.Writer, io.Writer, bool) (*capture.Entry, error),
) ([]packUpgradeProgramResult, bool) {
	var results []packUpgradeProgramResult
	failed := false
	handledBins := map[string]bool{}

	// 1. Pack-tree (`via: "pack"`) and source/fork (`via: "source"`) programs.
	packTreeProgs := packload.PackTreePrograms([]*packload.Pack{p})
	forkProgs := packload.Forks([]*packload.Pack{p})
	allSourceProgs := append(packTreeProgs, forkProgs...)
	for _, f := range allSourceProgs {
		handledBins[f.Bin] = true
		goos, arch, _ := strings.Cut(platform, "/")
		if why := (packdecl.Install{Platforms: f.Platforms}).UnpublishedReason(goos, arch); why != "" {
			results = append(results, packUpgradeProgramResult{
				Pack: p.Name, Bin: f.Bin, Action: "skipped", Detail: why,
			})
			continue
		}

		var commit string
		if f.IsPackTree() {
			pin := run.ResolvePackTreeProgram(f, platform, prebuiltOptIn[f.Bin], overrides)
			if pin.Reason != "" {
				results = append(results, packUpgradeProgramResult{
					Pack: p.Name, Bin: f.Bin, Action: "failed", Detail: pin.Reason,
				})
				failed = true
				continue
			}
			f, commit = pin.Fork, pin.Commit
		} else {
			lockPath := packsrc.ForkLockPath(paths.UserConfigPath())
			pins := packload.RepinForks([]packload.Fork{f}, lockPath, &packsrc.Store{Dir: r.effectivePacksDir()}, nil)
			if len(pins) > 0 && pins[0].Reason != "" {
				results = append(results, packUpgradeProgramResult{
					Pack: p.Name, Bin: f.Bin, Action: "failed", Detail: pins[0].Reason,
				})
				failed = true
				continue
			}
			if len(pins) > 0 {
				commit = pins[0].Commit
			}
		}

		b := forkBuild{Fork: f, Commit: commit, Platform: platform}
		var entry *capture.Entry
		var hit bool
		if !r.force {
			if e, _, err := resolveForkBuild(store, f.Bin, b.Platform, b.selectSource(), b.Commit, b.recipe()); err == nil {
				entry = e
				hit = true
			}
		}
		if entry == nil {
			mode := buildMode{
				force:          r.force,
				lock:           pidlock.Mode{Wait: true, Bound: forkBuildWaitBound, Cancel: ctx.Done()},
				runtime:        rt,
				keepJailOutput: true,
				jailStdout:     r.errw,
			}
			var err error
			entry, err = buildFn(b, mode, r.errw, r.errw, r.color)
			if err != nil {
				results = append(results, packUpgradeProgramResult{
					Pack: p.Name, Bin: f.Bin, Action: "failed", Detail: err.Error(),
				})
				failed = true
				continue
			}
		}

		if err := atomicSwapProgramBinary(entry, f.Bin, f.Produces, r.liveDir); err != nil {
			results = append(results, packUpgradeProgramResult{
				Pack: p.Name, Bin: f.Bin, Action: "failed", Detail: err.Error(),
			})
			failed = true
			continue
		}
		detail := "built sealed"
		if hit {
			detail = "capture cache hit"
		}
		results = append(results, packUpgradeProgramResult{
			Pack: p.Name, Bin: f.Bin, Action: "upgraded", Key: entry.Key, Detail: detail,
		})
	}

	// 2. Native installer (`via: "installer"`) and npm (`via: "npm"`) programs.
	for _, inst := range p.Decl.InstallContributions() {
		if handledBins[inst.Bin] {
			continue
		}
		if inst.Kind == "" {
			// A program with no "via" is a need provided by another pack, not an installable binary.
			continue
		}
		if len(inst.Platforms) > 0 {
			goos, arch, _ := strings.Cut(platform, "/")
			if why := inst.UnpublishedReason(goos, arch); why != "" {
				results = append(results, packUpgradeProgramResult{
					Pack: p.Name, Bin: inst.Bin, Action: "skipped", Detail: why,
				})
				continue
			}
		}

		var entry *capture.Entry
		var hit bool
		if !r.force {
			if e, ok := lookupCaptureHit(store, inst.Bin, platform); ok {
				entry = e
				hit = true
			}
		}
		if entry == nil {
			var err error
			entry, err = captureNativeFn(ctx, store, p, inst, platform, rt, r.out, r.errw, r.color)
			if err != nil {
				results = append(results, packUpgradeProgramResult{
					Pack: p.Name, Bin: inst.Bin, Action: "failed", Detail: err.Error(),
				})
				failed = true
				continue
			}
		}

		if err := atomicSwapProgramBinary(entry, inst.Bin, nil, r.liveDir); err != nil {
			results = append(results, packUpgradeProgramResult{
				Pack: p.Name, Bin: inst.Bin, Action: "failed", Detail: err.Error(),
			})
			failed = true
			continue
		}
		detail := "captured sealed"
		if hit {
			detail = "capture cache hit"
		}
		results = append(results, packUpgradeProgramResult{
			Pack: p.Name, Bin: inst.Bin, Action: "upgraded", Key: entry.Key, Detail: detail,
		})
	}

	if len(results) == 0 {
		results = append(results, packUpgradeProgramResult{
			Pack:   p.Name,
			Action: "skipped",
			Detail: "pack declares no installable [[program]] binary",
		})
	}
	return results, failed
}

func lookupCaptureHit(store *capture.Store, bin, platform string) (*capture.Entry, bool) {
	selected, err := capture.Select(store, capturerecords.Read)
	if err != nil {
		return nil, false
	}
	for prog, best := range selected {
		if prog.Bin == bin && prog.Platform == platform {
			entry, err := store.Resolve(best.Key)
			if err == nil {
				return entry, true
			}
		}
	}
	return nil, false
}

func captureNativeProgramSealed(ctx context.Context, store *capture.Store, p *packload.Pack, inst packdecl.Install,
	platform, rt string, out, errw io.Writer, color bool) (*capture.Entry, error) {
	if inst.Kind == packdecl.InstallKindBrew {
		return nil, fmt.Errorf("brew-delivered program %s is upgraded via Homebrew tap sync on relaunch", inst.Bin)
	}
	lock := tryFlockAt(captureLockPath(inst.Bin))
	if lock == nil {
		return nil, fmt.Errorf("another capture of %s is already running — retry once it finishes", inst.Bin)
	}
	defer lock.Close()

	staging, err := store.Stage(inst.Bin)
	if err != nil {
		return nil, err
	}
	cname := actJailName(staging, rt)
	defer cleanupCaptureWorkspace(staging, cname)

	runJail := func() int {
		return runCaptureJail(staging, inst.Bin, captureJailArgv(inst.Bin),
			&captureSeal{installer: true, only: []string{p.Name}},
			captureStreams{out: out, errw: errw}, color,
			captureAct{runtime: rt})
	}
	entry, _, err := captureStaged(store, staging, runJail, func(m *capture.Manifest) string {
		return fmt.Sprintf("%s's installer left nothing in the capture surfaces (%s)", inst.Bin, strings.Join(m.Surfaces, ", "))
	}, nil)
	if err != nil {
		return nil, err
	}
	return entry, nil
}

// atomicSwapProgramBinary finds the built/captured binary inside entry.Tree, copies it into a
// hidden sibling temp file inside liveDir (same filesystem), chmods 0755, and atomically swaps
// it into filepath.Join(liveDir, bin) via os.Rename (LPU-D4).
func atomicSwapProgramBinary(entry *capture.Entry, bin string, produces []string, liveDir string) error {
	if entry == nil || entry.Tree == "" {
		return fmt.Errorf("capture entry for %s has no tree", bin)
	}
	src, err := findCapturedBinary(entry.Tree, bin, produces)
	if err != nil {
		return err
	}

	tmp, err := os.CreateTemp(liveDir, ".upgrade-"+bin+"-*")
	if err != nil {
		return fmt.Errorf("staging live binary for %s in %s: %w", bin, liveDir, err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		_ = tmp.Close()
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("reading captured binary %s: %w", src, err)
	}
	defer in.Close()

	if _, err := io.Copy(tmp, in); err != nil {
		return fmt.Errorf("copying captured binary %s: %w", bin, err)
	}
	if err := tmp.Chmod(0o755); err != nil {
		return fmt.Errorf("chmod live binary %s: %w", bin, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing staged live binary %s: %w", bin, err)
	}
	dst := filepath.Join(liveDir, bin)
	if err := os.Rename(tmpPath, dst); err != nil {
		return fmt.Errorf("swapping live binary %s: %w", dst, err)
	}
	cleanup = false
	return nil
}

func findCapturedBinary(tree, bin string, produces []string) (string, error) {
	candidates := make([]string, 0, len(produces)+5)
	for _, p := range produces {
		if filepath.Base(p) == bin {
			candidates = append(candidates, filepath.Join(tree, filepath.FromSlash(p)))
		}
	}
	candidates = append(candidates,
		filepath.Join(tree, ".local", "bin", bin),
		filepath.Join(tree, ".npm-global", "bin", bin),
		filepath.Join(tree, "go", "bin", bin),
		filepath.Join(tree, "bin", bin),
		filepath.Join(tree, bin),
	)
	for _, c := range candidates {
		resolved, ok := resolveRegularUnder(tree, c)
		if ok {
			return resolved, nil
		}
	}
	return "", fmt.Errorf("captured tree %s does not contain executable binary %q", tree, bin)
}

func resolveRegularUnder(root, candidate string) (string, bool) {
	info, err := os.Lstat(candidate)
	if err != nil {
		return "", false
	}
	if info.Mode().IsRegular() {
		return candidate, true
	}
	if info.Mode()&os.ModeSymlink != 0 {
		resolved, err := filepath.EvalSymlinks(candidate)
		if err != nil {
			return "", false
		}
		absRoot, err1 := filepath.Abs(root)
		absRes, err2 := filepath.Abs(resolved)
		if err1 != nil || err2 != nil {
			return "", false
		}
		if realRoot, err := filepath.EvalSymlinks(absRoot); err == nil {
			absRoot = realRoot
		}
		rel, err := filepath.Rel(absRoot, absRes)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return "", false
		}
		if rinfo, err := os.Stat(absRes); err == nil && rinfo.Mode().IsRegular() {
			return absRes, true
		}
	}
	return "", false
}

// packUpgrade is `yolo pack upgrade <pack>... [--force]`.
// Inside a jail, it dials YOLO_SERVICE_PACK_UPGRADE_ENDPOINT (LPU-D5).
// On the host, it locates the workspace's running jail and applies the live swap, or refuses
// honestly on setups without live swap (apple-container-self, yolo host) (LPU-D6).
func packUpgrade(args []string, out, errw io.Writer, color bool) int {
	opts, err := parsePackUpgradeArgs(args)
	if err != nil {
		fmt.Fprintf(errw, "yolo pack upgrade: %v\n  %s (see `yolo pack --help`)\n", err, packUpgradeUsage)
		return 2
	}
	for _, ref := range opts.packs {
		if err := validatePackUpgradeRef(ref); err != nil {
			fmt.Fprintf(errw, "yolo pack upgrade: %v\n", err)
			return 2
		}
	}

	writeVersionHeader(errw)
	if config.InJail() || os.Getenv(paths.PackUpgradeEndpointEnv) != "" {
		return upgradePacksViaDoorway(opts, out, errw, color)
	}
	return upgradePacksOnHost(opts, out, errw, color)
}

func upgradePacksViaDoorway(opts packUpgradeOptions, out, errw io.Writer, color bool) int {
	epPath := os.Getenv(paths.PackUpgradeEndpointEnv)
	if epPath == "" {
		fmt.Fprintln(errw, "yolo pack upgrade: this jail has no pack-upgrade doorway ("+paths.PackUpgradeEndpointEnv+" is unset) — run `yolo pack upgrade` on the host or relaunch the jail")
		return 1
	}
	conn, err := svcendpoint.Dial(epPath, 10*time.Second)
	if err != nil {
		fmt.Fprintf(errw, "yolo pack upgrade: cannot reach host pack-upgrade doorway at %s: %v\n  Check that the host doorway is running or run `yolo pack upgrade` on the host.\n", epPath, err)
		return 1
	}
	defer conn.Close()

	req := packUpgradeRequest{
		Packs: opts.packs,
		Force: opts.force,
	}
	payload, err := json.Marshal(req)
	if err != nil {
		fmt.Fprintf(errw, "yolo pack upgrade: encoding request: %v\n", err)
		return 1
	}
	if _, err := conn.Write(append(payload, '\n')); err != nil {
		fmt.Fprintf(errw, "yolo pack upgrade: sending request: %v\n", err)
		return 1
	}

	pr := richtext.Printer{W: out, Color: color}
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var ev packUpgradeStreamEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		if ev.Progress != "" {
			fmt.Fprintln(errw, ev.Progress)
		}
		if ev.Final != nil {
			return printPackUpgradeResponse(pr, errw, *ev.Final)
		}
	}
	if err := scanner.Err(); err != nil {
		fmt.Fprintf(errw, "yolo pack upgrade: reading response from host doorway: %v\n", err)
		return 1
	}
	fmt.Fprintln(errw, "yolo pack upgrade: host doorway closed without a response")
	return 1
}

func upgradePacksOnHost(opts packUpgradeOptions, out, errw io.Writer, color bool) int {
	s, err := resolveHostPackUpgradeSetup()
	if err != nil {
		fmt.Fprintf(errw, "yolo pack upgrade: %v\n", err)
		return 2
	}
	if s.Kind() == setup.KindHost {
		fmt.Fprintln(errw, "yolo pack upgrade: `yolo host` runs binaries directly on the host rather than inside a jail — run `yolo host apply` to stage host programs")
		return 2
	}
	if s.Backend() == "container" {
		fmt.Fprintf(errw, "yolo pack upgrade: setup %q (Apple Container) copies home state at fresh launch and has no live host binary bind — run `yolo stop && yolo` to relaunch with updated binaries\n", s.Name)
		return 2
	}

	ws, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(errw, "yolo pack upgrade: cannot determine workspace directory: %v\n", err)
		return 1
	}
	cname := runtime.JailName(ws, s.Name)
	launchID := readLiveLaunchIDFile(cname)
	if launchID == "" {
		// Fall back to legacy unsuffixed cname in case the jail was started without setup suffix.
		alt := runtime.FromWorkspace(ws)
		if id := readLiveLaunchIDFile(alt); id != "" {
			cname = alt
			launchID = id
		}
	}
	if launchID == "" {
		fmt.Fprintf(errw, "yolo pack upgrade: no running jail found for workspace %s — launch one with `yolo` first\n", ws)
		return 1
	}

	liveDir := paths.LiveProgramsDir(cname, launchID)
	if s.Backend() == "macos-user" {
		liveDir = macosuser.StagedLiveProgramsDir(cname, launchID, "")
	}
	if info, err := os.Stat(liveDir); err != nil || !info.IsDir() {
		fmt.Fprintf(errw, "yolo pack upgrade: running jail %s has no live-programs directory at %s — relaunch with `yolo stop && yolo`\n", cname, liveDir)
		return 1
	}

	lock, err := pidlock.Acquire(filepath.Join(paths.AgentsDir(), cname, "pack-upgrade.lock"), pidlock.Mode{Wait: true, Bound: 20 * time.Minute}, nil)
	if err != nil {
		fmt.Fprintf(errw, "yolo pack upgrade: acquiring workspace lock: %v\n", err)
		return 1
	}
	defer lock.Release()

	r := &packUpgradeRunner{
		workspace: ws,
		rt:        s.Backend(),
		liveDir:   liveDir,
		force:     opts.force,
		out:       out,
		errw:      errw,
		color:     color,
	}
	resp := r.upgrade(context.Background(), packUpgradeRequest{
		Packs:     opts.packs,
		Force:     opts.force,
		Workspace: ws,
		Runtime:   s.Backend(),
	})
	pr := richtext.Printer{W: out, Color: color}
	return printPackUpgradeResponse(pr, errw, resp)
}

func resolveHostPackUpgradeSetup() (setup.Setup, error) {
	cfgName, user, _ := config.SelectedSetupFromConfig()
	name := strings.TrimSpace(os.Getenv(setup.EnvVar))
	if name == "" {
		name = strings.TrimSpace(cfgName)
	}
	if name == "" {
		return setup.Default(goruntime.GOOS), nil
	}
	return setup.Lookup(name, user)
}

func readLiveLaunchIDFile(cname string) string {
	raw, err := os.ReadFile(paths.LiveLaunchIDRecord(cname))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func printPackUpgradeResponse(pr richtext.Printer, errw io.Writer, resp packUpgradeResponse) int {
	if resp.Error != "" {
		fmt.Fprintf(errw, "yolo pack upgrade: %s\n", resp.Error)
	}
	for _, res := range resp.Results {
		label := res.Pack
		if res.Bin != "" {
			label = res.Pack + "/" + res.Bin
		}
		switch res.Action {
		case "upgraded":
			pr.Printf("[green]upgraded[/green]   %s  [dim]%s[/dim]  [cyan]%s[/cyan]",
				richtext.Escape(label), richtext.Escape(res.Detail), richtext.Escape(res.Key))
		case "up to date":
			pr.Printf("[green]up to date[/green] %s  [dim]%s[/dim]  [cyan]%s[/cyan]",
				richtext.Escape(label), richtext.Escape(res.Detail), richtext.Escape(res.Key))
		case "skipped":
			pr.Printf("[dim]skipped[/dim]    %s  [dim]%s[/dim]",
				richtext.Escape(label), richtext.Escape(res.Detail))
		default:
			pr.Printf("[red]failed[/red]     %s  [dim]%s[/dim]",
				richtext.Escape(label), richtext.Escape(res.Detail))
		}
	}
	for _, notice := range resp.NonBinaryNotices {
		pr.Printf("[yellow]relaunch[/yellow]   %s", richtext.Escape(notice))
	}
	return resp.ExitCode
}
