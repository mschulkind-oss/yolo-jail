package cli

// packupgrade.go implements `yolo pack upgrade <pack>...` (docs/reference/program-delivery/live-pack-program-upgrade.md,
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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strconv"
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

// packUpgradeHelp is what `yolo pack upgrade --help` prints. The verb answers its own help here
// rather than the generic `yolo pack` text, which packMain prints for every other verb's --help.
const packUpgradeHelp = `usage: yolo pack upgrade <pack>... [--force]
       yolo pack upgrade --all <pack> [--force]

Install or upgrade a pack's [[program]] binaries in a running jail, without a relaunch.
Each <pack> is a shipped pack, a host-configured pack name, or a git pack reference
(git+https:// or git+ssh://). A raw host path or a file:// URL is refused.

Where to run it:
  in-jail           the normal case. Run it from a shell in the running jail; the host builds
                    the binaries and swaps them in through the jail's pack-upgrade doorway.
  on the host       from the workspace, targets that workspace's running jail. Refused on
                    Apple Container and on the 'host' setup, which need a relaunch instead.

Flags:
  --force           rebuild even when the binary is already current
  --all             host only: upgrade <pack> in every running jail that selects it (podman
                    and macos-user), building once per runtime and locking one jail at a time
                    in cname order. Apple Container and legacy jails are reported as needing
                    'yolo stop && yolo'. Refused inside a jail (exit 2); refuses when any
                    runtime did not answer, so run 'yolo ps' first.
  --help, -h        this text

What swaps live and what needs a relaunch:
  live              the pack's [[program]] binaries, and its companion read-only files
                    where the jail has the live-files doorway (Podman)
  relaunch          skills, extensions, config, and the other non-binary surfaces. On the
                    host run 'yolo stop', then 'yolo' from the workspace.`

// packUpgradeRequest is the wire/host request for upgrading one or more packs' [[program]]
// binaries in a running jail.
type packUpgradeRequest struct {
	Packs     []string `json:"packs"`
	Force     bool     `json:"force,omitempty"`
	Workspace string   `json:"workspace,omitempty"`
	Runtime   string   `json:"runtime,omitempty"`
	Platform  string   `json:"platform,omitempty"`
	// All asks for the host-side fan-out (`--all`); a doorway request never carries it (OQ-LPU2).
	All bool `json:"all,omitempty"`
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
	all   bool
}

func parsePackUpgradeArgs(args []string) (packUpgradeOptions, error) {
	var o packUpgradeOptions
	for _, a := range args {
		switch {
		case a == "--force":
			o.force = true
		case a == "--all":
			o.all = true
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
	capturesDir  string
	packsDir     string
	workspace    string
	rt           string
	platform     string
	liveDir      string
	liveFilesDir string
	packTreeDir  string
	force        bool
	out          io.Writer
	errw         io.Writer
	color        bool

	// Optional test hooks; nil uses production implementations.
	resolvePack   func(ref, workspace, destDir string) (*packload.Pack, error)
	buildForkFn   func(b forkBuild, mode buildMode, out, errw io.Writer, color bool) (*capture.Entry, error)
	captureNative func(ctx context.Context, store *capture.Store, p *packload.Pack, inst packdecl.Install, platform, rt string, out, errw io.Writer, color bool) (*capture.Entry, error)

	// sharedStore, when set, is the capture store a fan-out shares across jails of one runtime
	// (`--all`), so the pack is built once and later jails reuse the capture.
	sharedStore *capture.Store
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
		if err := fetchRemotePackRefForUpgrade(packsDir, packsrc.RefreshPack{Name: name, Source: ref, AllowDefaultRef: true}); err != nil {
			return nil, err
		}
		res, err := resolveRemotePackForUpgrade(packsDir, addr, name)
		if err != nil {
			return nil, err
		}
		entry, resolved := remoteUpgradeResolution(name, ref, res)
		return resolvedOrProblems(entry, resolved)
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

// Seams for the explicit remote-reference branch of resolvePackForUpgrade: the fetch and the store
// resolve it makes. Tests replace them with a controlled resolver to pin the branch's own call site.
var (
	fetchRemotePackRefForUpgrade = fetchRemotePackRef
	resolveRemotePackForUpgrade  = func(packsDir string, addr packsrc.Addr, name string) (*packsrc.Resolved, error) {
		return (&packsrc.Store{Dir: packsDir}).Resolve(addr, name)
	}
)

// remoteUpgradeResolution is the configured-entry shape of an explicit remote reference the upgrade
// resolved: the fetched commit is recorded on both the resolved pack and the loaded pack, so a
// pack-tree build sees the same YOLO_PACK_COMMIT provenance a launch does (PKC-D2).
func remoteUpgradeResolution(name, ref string, res *packsrc.Resolved) (config.PackEntry, config.ResolvedPack) {
	entry := config.PackEntry{Name: name, Source: ref, AllowDefaultRef: true}
	return entry, config.ResolvedPack{
		Commit: res.Commit,
		Pack:   &packload.Pack{Name: name, Root: res.Root, Commit: res.Commit},
	}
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
	if info, err := os.Stat(r.liveDir); err != nil || !info.IsDir() {
		resp.Error = fmt.Sprintf("live-programs directory %s is unavailable — run `yolo stop && yolo`", r.liveDir)
		resp.ExitCode = 1
		return resp
	}

	store := r.sharedStore
	if store == nil {
		store = &capture.Store{Dir: r.effectiveCapturesDir()}
	}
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
		var p *packload.Pack
		var err error
		longOp(r.errw, "Fetching "+ref, func(io.Writer) bool {
			p, err = resolveFn(ref, r.workspace, dest)
			return err == nil
		})
		if err != nil {
			resp.Results = append(resp.Results, packUpgradeProgramResult{
				Pack:   ref,
				Action: "failed",
				Detail: err.Error(),
			})
			resp.ExitCode = 1
			continue
		}

		var results []packUpgradeProgramResult
		var failed, filesSwapped bool
		longOp(r.errw, "Upgrading pack "+p.Name, func(io.Writer) bool {
			results, failed, filesSwapped = r.upgradeOnePack(ctx, store, p, rt, platform, overrides, prebuiltOptIn, buildFn, captureNativeFn)
			return !failed
		})
		surfaces := nonBinaryPackSurfaces(p)
		if filesSwapped {
			surfaces = slices.DeleteFunc(surfaces, func(kind string) bool { return kind == "files" })
		}
		if len(surfaces) > 0 {
			resp.NonBinaryNotices = append(resp.NonBinaryNotices,
				fmt.Sprintf("pack %s declares non-binary surfaces (%s) that are not activated live — relaunch the jail (`yolo stop && yolo`) to apply them", p.Name, strings.Join(surfaces, ", ")))
		}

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
) ([]packUpgradeProgramResult, bool, bool) {
	files, err := r.planCompanionFiles(p)
	if err != nil {
		return []packUpgradeProgramResult{{Pack: p.Name, Action: "failed", Detail: err.Error()}}, true, false
	}
	type programCapture struct {
		entry    *capture.Entry
		bin      string
		produces []string
	}
	var captures []programCapture
	var results []packUpgradeProgramResult
	failed := false
	handledBins := map[string]bool{}

	// 1. Pack-tree (`via: "pack"`) and source/fork (`via: "source"`) programs.
	packTreeProgs := packload.PackTreePrograms([]*packload.Pack{p})
	forkProgs := packload.Forks([]*packload.Pack{p})
	allSourceProgs := append(packTreeProgs, forkProgs...)
	sourceResults := make([]*packUpgradeProgramResult, len(allSourceProgs))
	var planItems []forkBuildPlanItem
	for idx, f := range allSourceProgs {
		handledBins[f.Bin] = true
		goos, arch, _ := strings.Cut(platform, "/")
		if why := (packdecl.Install{Platforms: f.Platforms}).UnpublishedReason(goos, arch); why != "" {
			sourceResults[idx] = &packUpgradeProgramResult{
				Pack: p.Name, Bin: f.Bin, Action: "skipped", Detail: why,
			}
			continue
		}

		var commit string
		if f.IsPackTree() {
			pin := run.ResolvePackTreeProgram(f, platform, prebuiltOptIn[f.Bin], overrides)
			if pin.Reason != "" {
				sourceResults[idx] = &packUpgradeProgramResult{
					Pack: p.Name, Bin: f.Bin, Action: "failed", Detail: pin.Reason,
				}
				failed = true
				continue
			}
			f, commit = pin.Fork, pin.Commit
		} else {
			lockPath := packsrc.ForkLockPath(paths.UserConfigPath())
			pins := packload.RepinForks([]packload.Fork{f}, lockPath, &packsrc.Store{Dir: r.effectivePacksDir()}, nil)
			if len(pins) > 0 && pins[0].Reason != "" {
				sourceResults[idx] = &packUpgradeProgramResult{
					Pack: p.Name, Bin: f.Bin, Action: "failed", Detail: pins[0].Reason,
				}
				failed = true
				continue
			}
			if len(pins) > 0 {
				commit = pins[0].Commit
			}
		}

		b := forkBuild{Fork: f, Commit: commit, Platform: platform}.withInputTreeSHA()
		planItems = append(planItems, forkBuildPlanItem{Index: idx, Build: b, Eligible: true})
	}

	if len(planItems) > 0 {
		mode := buildMode{
			force:          r.force,
			lock:           pidlock.Mode{Wait: true, Bound: forkBuildWaitBound, Cancel: ctx.Done()},
			runtime:        rt,
			keepJailOutput: true,
			jailStdout:     r.errw,
		}
		// Keep test-injected buildForkFn hooks on the singleton path; production (r.buildForkFn == nil)
		// routes through executeForkBuildSet with singletonFn=nil so compatible Go builds batch.
		setResults := executeForkBuildSet(planItems, rt, store, mode, r.buildForkFn,
			richtext.Printer{W: r.errw, Color: r.color}, r.errw, r.errw, r.color)
		for _, res := range setResults {
			f := res.Build.Fork
			if res.Err != nil {
				sourceResults[res.Index] = &packUpgradeProgramResult{
					Pack: p.Name, Bin: f.Bin, Action: "failed", Detail: res.Err.Error(),
				}
				failed = true
				continue
			}
			if res.Entry == nil {
				sourceResults[res.Index] = &packUpgradeProgramResult{
					Pack: p.Name, Bin: f.Bin, Action: "failed", Detail: "no capture entry was produced",
				}
				failed = true
				continue
			}
			captures = append(captures, programCapture{res.Entry, f.Bin, f.Produces})
			detail := "built sealed"
			if res.Reused {
				detail = "capture cache hit"
			}
			sourceResults[res.Index] = &packUpgradeProgramResult{
				Pack: p.Name, Bin: f.Bin, Action: "upgraded", Key: res.Entry.Key, Detail: detail,
			}
		}
	}
	for _, res := range sourceResults {
		if res != nil {
			results = append(results, *res)
		}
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

		captures = append(captures, programCapture{entry, inst.Bin, nil})

		detail := "captured sealed"
		if hit {
			detail = "capture cache hit"
		}
		results = append(results, packUpgradeProgramResult{
			Pack: p.Name, Bin: inst.Bin, Action: "upgraded", Key: entry.Key, Detail: detail,
		})
	}

	abort := func(err error) ([]packUpgradeProgramResult, bool, bool) {
		for i := range results {
			if results[i].Action == "upgraded" {
				results[i].Action = "skipped"
				results[i].Detail = "pack upgrade aborted before activation"
			}
		}
		if err != nil {
			results = append(results, packUpgradeProgramResult{Pack: p.Name, Action: "failed", Detail: err.Error()})
		}
		return results, true, false
	}
	if failed {
		return abort(nil)
	}
	// All fetches, pins and sealed builds must succeed before staging any live output.
	var prepared []*preparedLiveProgram
	defer func() {
		for _, program := range prepared {
			program.cleanup()
		}
	}()
	var generation *preparedCompanionFiles
	if files != nil {
		generation, err = files.stage(ctx)
		if err != nil {
			return abort(err)
		}
		defer generation.cleanup()
	}
	for _, c := range captures {
		program, err := prepareLiveProgram(c.entry, c.bin, c.produces, r.liveDir)
		if err != nil {
			return abort(err)
		}
		prepared = append(prepared, program)
	}
	if generation != nil {
		if err := generation.flip(); err != nil {
			return abort(err)
		}
	}
	for _, program := range prepared {
		if err := program.publish(); err != nil {
			return abort(err)
		}
	}
	if generation != nil {
		generation.prune()
	}
	if len(results) == 0 {
		action, detail := "skipped", "pack declares no installable [[program]] binary"
		if generation != nil {
			action, detail = "upgraded", "companion files activated live"
		}
		results = append(results, packUpgradeProgramResult{Pack: p.Name, Action: action, Detail: detail})
	}
	return results, false, generation != nil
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

type liveProgramMove struct{ tmp, dst string }

// preparedLiveProgram owns hidden sibling outputs until publication. A failed pack build or
// staging pass discards them without replacing any executable a running jail can see.
type preparedLiveProgram struct {
	moves                          []liveProgramMove
	generation, treesDir, previous string
	published                      bool
}

func (p *preparedLiveProgram) cleanup() {
	for _, move := range p.moves {
		_ = os.Remove(move.tmp)
	}
	if !p.published && p.generation != "" {
		_ = os.RemoveAll(p.generation)
		_ = os.Remove(p.treesDir)
		_ = os.Remove(filepath.Dir(p.treesDir))
	}
}

func (p *preparedLiveProgram) publish() error {
	for _, move := range p.moves {
		if err := os.Rename(move.tmp, move.dst); err != nil {
			return fmt.Errorf("swapping live executable %s: %w", move.dst, err)
		}
		// Once one executable points into the generation it must survive even if a later rename fails.
		p.published = true
	}
	if p.generation != "" {
		pruneGenerations(p.treesDir, filepath.Base(p.generation), p.previous)
	}
	return nil
}

// atomicSwapProgramBinary prepares hidden sibling outputs, then replaces each executable via
// os.Rename on the same filesystem, preserving running processes' open inodes (LPU-D4).
func atomicSwapProgramBinary(entry *capture.Entry, bin string, produces []string, liveDir string) error {
	prepared, err := prepareLiveProgram(entry, bin, produces, liveDir)
	if err != nil {
		return err
	}
	defer prepared.cleanup()
	return prepared.publish()
}

func prepareLiveProgram(entry *capture.Entry, bin string, produces []string, liveDir string) (*preparedLiveProgram, error) {
	if entry == nil || entry.Tree == "" {
		return nil, fmt.Errorf("capture entry for %s has no tree", bin)
	}
	if len(produces) > 0 {
		if err := validateLiveProduces(bin, produces); err != nil {
			return nil, err
		}
	}
	if multiFileProduces(bin, produces) {
		return prepareLiveGeneration(entry, bin, produces, liveDir)
	}
	src, err := findCapturedBinary(entry.Tree, bin, produces)
	if err != nil {
		return nil, err
	}

	tmp, err := os.CreateTemp(liveDir, ".upgrade-"+bin+"-*")
	if err != nil {
		return nil, fmt.Errorf("staging live binary for %s in %s: %w", bin, liveDir, err)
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
		return nil, fmt.Errorf("reading captured binary %s: %w", src, err)
	}
	defer in.Close()

	if _, err := io.Copy(tmp, in); err != nil {
		return nil, fmt.Errorf("copying captured binary %s: %w", bin, err)
	}
	if err := tmp.Chmod(0o755); err != nil {
		return nil, fmt.Errorf("chmod live binary %s: %w", bin, err)
	}
	if err := tmp.Close(); err != nil {
		return nil, fmt.Errorf("closing staged live binary %s: %w", bin, err)
	}
	cleanup = false
	return &preparedLiveProgram{moves: []liveProgramMove{{tmpPath, filepath.Join(liveDir, bin)}}}, nil
}

// liveBinDirs are the tree-relative directories whose direct children a live swap publishes as
// liveDir/<name>. They match findCapturedBinary's candidates.
var liveBinDirs = []string{".local/bin/", ".npm-global/bin/", "go/bin/", "bin/"}

// liveGenerationsKept is how many multi-file generations of one program stay on disk: the one just
// published and the one it replaced, which a still-running process may be executing from (LPUC-D3).
const liveGenerationsKept = 2

// liveBinName reports the executable name a produces path publishes: a direct child of a bin
// directory.
func liveBinName(produce string) (string, bool) {
	for _, dir := range liveBinDirs {
		if name, ok := strings.CutPrefix(produce, dir); ok && name != "" && !strings.Contains(name, "/") {
			return name, true
		}
	}
	return "", false
}

// multiFileProduces reports whether a program's outputs need a generation directory: it declares
// its program directory, or more than one executable.
func multiFileProduces(bin string, produces []string) bool {
	bins := 0
	for _, p := range produces {
		if p == packdecl.PackTreeProgramDir(bin) {
			return true
		}
		if _, ok := liveBinName(p); ok {
			bins++
		}
	}
	return bins > 1
}

// validateLiveProduces refuses a produces path a live swap cannot publish (LPUC-D3): only bin-directory
// executables and the program directory can move live. Anything else would be dropped silently.
func validateLiveProduces(bin string, produces []string) error {
	for _, p := range produces {
		if p == packdecl.PackTreeProgramDir(bin) {
			continue
		}
		if _, ok := liveBinName(p); ok {
			continue
		}
		return fmt.Errorf("%s declares produces %q, which a live upgrade cannot publish (it moves only bin-directory executables and %s) — run `yolo stop && yolo` to relaunch",
			bin, p, packdecl.PackTreeProgramDir(bin))
	}
	return nil
}

// prepareLiveGeneration refuses unsafe absolute references before touching liveDir (LPUC-D3),
// then materializes the declared outputs in a fresh generation and prepares hidden sibling links.
// Publication and pruning wait until the whole pack has staged successfully.
func prepareLiveGeneration(entry *capture.Entry, bin string, produces []string, liveDir string) (*preparedLiveProgram, error) {
	if err := checkMovedOutputRefs(entry, bin, produces); err != nil {
		return nil, err
	}
	type liveOutput struct{ name, produce string }
	var outputs []liveOutput
	for _, p := range produces {
		if name, ok := liveBinName(p); ok {
			outputs = append(outputs, liveOutput{name: name, produce: p})
		}
	}
	if !slices.ContainsFunc(outputs, func(o liveOutput) bool { return o.name == bin }) {
		return nil, fmt.Errorf("captured outputs of %s declare no executable %q — run `yolo stop && yolo` to relaunch", bin, bin)
	}

	treesDir := filepath.Join(liveDir, ".trees", bin)
	if err := mkdirSharedUnder(liveDir, treesDir); err != nil {
		return nil, fmt.Errorf("preparing live generations for %s in %s: %w", bin, treesDir, err)
	}
	gen, err := os.MkdirTemp(treesDir, entry.Key+"-")
	if err != nil {
		return nil, fmt.Errorf("creating live generation for %s in %s: %w", bin, treesDir, err)
	}
	// MkdirTemp makes a 0700 directory the sandbox account cannot traverse on macos-user (macosuser
	// keeps the live overlay host-owned 0755), so widen it before anything is linked into it.
	if err := os.Chmod(gen, 0o755); err != nil {
		_ = os.RemoveAll(gen)
		_ = os.Remove(treesDir)
		_ = os.Remove(filepath.Dir(treesDir))
		return nil, fmt.Errorf("making live generation for %s readable: %w", bin, err)
	}
	if err := copyDeclaredOutputs(entry.Tree, gen, produces); err != nil {
		// Leave liveDir as it was: drop this generation and the directories made only for it.
		_ = os.RemoveAll(gen)
		_ = os.Remove(treesDir)
		_ = os.Remove(filepath.Dir(treesDir))
		return nil, fmt.Errorf("materializing %s: %w — run `yolo stop && yolo` to relaunch", bin, err)
	}
	genName := filepath.Base(gen)

	// The generation the bin's link named before this publication is the one still in use: keep it.
	previous := ""
	for _, o := range outputs {
		if previous = liveGenerationOf(liveDir, bin, o.name); previous != "" {
			break
		}
	}

	prepared := &preparedLiveProgram{generation: gen, treesDir: treesDir, previous: previous}
	for _, o := range outputs {
		tmp := filepath.Join(liveDir, ".upgrade-"+o.name+"-"+genName)
		target := filepath.ToSlash(filepath.Join(".trees", bin, genName, filepath.FromSlash(o.produce)))
		if err := os.Symlink(target, tmp); err != nil {
			prepared.cleanup()
			return nil, fmt.Errorf("staging live link %s: %w", o.name, err)
		}
		prepared.moves = append(prepared.moves, liveProgramMove{tmp, filepath.Join(liveDir, o.name)})
	}
	return prepared, nil
}

// liveGenerationOf returns the generation directory name that liveDir/<name> currently links into
// for bin, or "" when it links nowhere under .trees/<bin>/.
func liveGenerationOf(liveDir, bin, name string) string {
	target, err := os.Readlink(filepath.Join(liveDir, name))
	if err != nil {
		return ""
	}
	rest, ok := strings.CutPrefix(filepath.ToSlash(target), ".trees/"+bin+"/")
	if !ok {
		return ""
	}
	gen, _, _ := strings.Cut(rest, "/")
	return gen
}

// pruneGenerations removes every generation directory except current and keep. Best effort: a
// generation that cannot be removed now is retried on the next publication.
func pruneGenerations(treesDir, current, keep string) {
	entries, err := os.ReadDir(treesDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || e.Name() == current || e.Name() == keep {
			continue
		}
		_ = os.RemoveAll(filepath.Join(treesDir, e.Name()))
	}
}

// checkMovedOutputRefs refuses a multi-file publication before liveDir is touched when the outputs
// would move and strand an absolute reference (LPUC-D3, c4). It refuses when the capture did not scan
// file contents, when a recorded symlink target lies in a moved output, or when a recorded file's
// bytes name one. A file that names only the home directory passes.
func checkMovedOutputRefs(entry *capture.Entry, bin string, produces []string) error {
	m, err := capture.ReadManifest(entry.Root)
	if err != nil {
		return fmt.Errorf("reading the capture manifest of %s: %w — run `yolo stop && yolo` to relaunch", bin, err)
	}
	if m.RefScan != capture.RefScanFull {
		return fmt.Errorf("%s's capture scanned absolute references as %q, not %q, so a live move cannot prove it safe — run `yolo stop && yolo` to relaunch",
			bin, m.RefScan, capture.RefScanFull)
	}
	if m.Home == "" {
		return fmt.Errorf("%s's capture manifest records no home, so its references cannot be checked — run `yolo stop && yolo` to relaunch", bin)
	}
	home := filepath.ToSlash(filepath.Clean(m.Home))
	moved := make([]string, 0, len(produces))
	for _, p := range produces {
		moved = append(moved, home+"/"+p)
	}
	for _, ref := range m.AbsoluteRefs {
		switch ref.Kind {
		case capture.RefSymlinkTarget:
			for _, mv := range moved {
				if ref.Value == mv || strings.HasPrefix(ref.Value, mv+"/") {
					return movedOutputRefusal(bin, "symlink "+ref.Path+" targets "+ref.Value, mv)
				}
			}
		case capture.RefFileContent:
			body, err := readCapturedFile(entry.Tree, ref.Path)
			if err != nil {
				return fmt.Errorf("reading %s of %s: %w — run `yolo stop && yolo` to relaunch", ref.Path, bin, err)
			}
			for _, mv := range moved {
				if containsPathRef(body, mv) {
					return movedOutputRefusal(bin, "file "+ref.Path+" names", mv)
				}
			}
		}
	}
	return nil
}

func movedOutputRefusal(bin, what, moved string) error {
	return fmt.Errorf("%s's capture has %s, which a live move would strand — run `yolo stop && yolo` to relaunch (moved output %s)", bin, what, moved)
}

// containsPathRef reports whether body names the absolute path ref as a whole path. A match followed
// by a letter, digit, '_' or '-' continues a longer name, so it does not count; every other match
// does, which errs toward refusing.
func containsPathRef(body []byte, ref string) bool {
	rest := body
	for {
		i := bytes.Index(rest, []byte(ref))
		if i < 0 {
			return false
		}
		end := i + len(ref)
		if end == len(rest) || !isRefNameByte(rest[end]) {
			return true
		}
		rest = rest[end:]
	}
}

func isRefNameByte(b byte) bool {
	return b == '_' || b == '-' || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

// readCapturedFile reads a regular file that the capture recorded inside tree.
func readCapturedFile(tree, rel string) ([]byte, error) {
	if _, ok := withinTree(tree, filepath.Join(tree, filepath.FromSlash(rel))); !ok {
		return nil, fmt.Errorf("%s lies outside the captured tree", rel)
	}
	p := filepath.Join(tree, filepath.FromSlash(rel))
	info, err := os.Lstat(p)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", rel)
	}
	return os.ReadFile(p)
}

// withinTree returns p relative to tree, and whether p is tree itself or lies beneath it.
func withinTree(tree, p string) (string, bool) {
	rel, err := filepath.Rel(tree, filepath.Clean(p))
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return rel, true
}

// copyDeclaredOutputs copies each declared output of tree into gen at its tree-relative path. A symlink
// is copied as its relative target, and its target must stay inside the tree and inside a declared
// output: a link that reaches a sibling no output declares would otherwise be dropped silently (LPUC-D3).
func copyDeclaredOutputs(tree, gen string, produces []string) error {
	for _, p := range produces {
		root := filepath.Join(tree, filepath.FromSlash(p))
		if _, err := os.Lstat(root); err != nil {
			return fmt.Errorf("captured tree lacks declared output %s: %w", p, err)
		}
		err := filepath.WalkDir(root, func(walked string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, ok := withinTree(tree, walked)
			if !ok {
				return fmt.Errorf("%s lies outside the captured tree", walked)
			}
			dst := filepath.Join(gen, rel)
			info, err := d.Info()
			if err != nil {
				return err
			}
			mode := info.Mode()
			if mode.IsDir() {
				return mkdirSharedUnder(gen, dst)
			}
			if err := mkdirSharedUnder(gen, filepath.Dir(dst)); err != nil {
				return err
			}
			switch {
			case mode.IsRegular():
				return copyRegularFile(walked, dst, mode.Perm())
			case mode&os.ModeSymlink != 0:
				target, err := os.Readlink(walked)
				if err != nil {
					return err
				}
				if err := checkLinkStaysInOutputs(tree, rel, target, produces); err != nil {
					return err
				}
				return os.Symlink(target, dst)
			default:
				return fmt.Errorf("%s is neither a regular file, a directory, nor a symlink", rel)
			}
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// checkLinkStaysInOutputs refuses a symlink whose target leaves the tree or reaches a path no declared
// output covers.
func checkLinkStaysInOutputs(tree, rel, target string, produces []string) error {
	resolved := target
	if !filepath.IsAbs(target) {
		resolved = filepath.Join(tree, filepath.Dir(rel), target)
	}
	inTree, ok := withinTree(tree, resolved)
	if !ok {
		return fmt.Errorf("symlink %s points outside the captured tree (%s) — run `yolo stop && yolo` to relaunch", rel, target)
	}
	for _, p := range produces {
		want := filepath.FromSlash(p)
		if inTree == want || strings.HasPrefix(inTree, want+string(filepath.Separator)) {
			return nil
		}
	}
	return fmt.Errorf("symlink %s points at %s, which no declared output covers — run `yolo stop && yolo` to relaunch", rel, inTree)
}

// mkdirSharedUnder creates dir and each missing parent strictly below root, and sets every one of them
// to 0755. Mkdir's mode is filtered by the host umask, so a 077 umask would leave a directory the
// macos-user sandbox account cannot traverse; root itself is left as the caller made it.
func mkdirSharedUnder(root, dir string) error {
	rel, err := filepath.Rel(root, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%s lies outside %s", dir, root)
	}
	cur := root
	if rel == "." {
		return nil
	}
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		cur = filepath.Join(cur, part)
		if err := os.Mkdir(cur, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		if err := os.Chmod(cur, 0o755); err != nil {
			return err
		}
	}
	return nil
}

// copyRegularFile copies src to a new dst with 0755 when src is executable and 0644 otherwise, so a
// read-only source still yields a tree the pruner can remove.
func copyRegularFile(src, dst string, perm fs.FileMode) error {
	mode := fs.FileMode(0o644)
	if perm&0o111 != 0 {
		mode = 0o755
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Chmod(mode); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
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
	if packHelpAsked(args) {
		fmt.Fprintln(out, packUpgradeHelp)
		return 0
	}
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
		if opts.all {
			fmt.Fprintln(errw, "yolo pack upgrade --all: refused inside a jail — a jail may not reach sibling jails; run `yolo pack upgrade --all <pack>` on the host")
			return 2
		}
		return upgradePacksViaDoorway(opts, out, errw, color)
	}
	if opts.all {
		return upgradePacksAllOnHost(opts, out, errw, color)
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
	liveFilesDir := paths.LiveFilesDir(cname, launchID)
	packTreeDir := paths.LivePackTreeRecord(cname)
	if s.Backend() == "macos-user" {
		liveDir = macosuser.StagedLiveProgramsDir(cname, launchID, "")
		liveFilesDir = macosuser.StagedLiveFilesDir(cname, launchID, "")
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
		workspace:    ws,
		rt:           s.Backend(),
		liveDir:      liveDir,
		liveFilesDir: liveFilesDir,
		packTreeDir:  packTreeDir,
		force:        opts.force,
		out:          out,
		errw:         errw,
		color:        color,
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

// upgradeBootedPacks reads only the host-owned launch snapshot. .live is a record containing
// a sibling tree name, not a symlink and never a path supplied by the jail's upgrade request.
func upgradeBootedPacks(tree string) ([]*packload.Pack, error) {
	info, err := os.Stat(tree)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		body, err := os.ReadFile(tree)
		if err != nil {
			return nil, err
		}
		name := strings.TrimSpace(string(body))
		if !filepath.IsLocal(name) || filepath.Base(name) != name || name == "." {
			return nil, fmt.Errorf("invalid booted pack-tree record %q", name)
		}
		tree = filepath.Join(filepath.Dir(tree), name)
	}
	entries, recorded, err := packload.ReadPackTreeRecord(tree)
	if err != nil {
		return nil, err
	}
	if !recorded {
		return nil, errors.New("booted pack tree has no pack record")
	}
	var packs []*packload.Pack
	for _, entry := range entries {
		var p *packload.Pack
		if entry.Projection != nil {
			p, err = entry.LoadRecordedScopedPack(tree)
		} else {
			dir := filepath.Join(tree, filepath.FromSlash(entry.Dir))
			if err = packload.RefuseUnrecordedScopedPack(dir); err != nil {
				return nil, err
			}
			var problems []string
			p, problems = packload.LoadDirStagedForUse(dir, entry.Name)
			if p == nil || len(problems) > 0 {
				return nil, fmt.Errorf("loading booted pack %s: %v", entry.Name, problems)
			}
		}
		if err != nil {
			return nil, err
		}
		entry.ApplyNaming(p)
		packs = append(packs, p)
	}
	return packs, nil
}

type companionFileSource struct {
	route     run.LiveFilesRoute
	src, root string
}
type companionFilesPlan struct {
	dir, pack string
	sources   []companionFileSource
}

func packHasCompanionFiles(p *packload.Pack) bool {
	return p != nil && p.Decl != nil && slices.ContainsFunc(p.Decl.Contributions(), func(c packdecl.Contribution) bool { return c.Kind == packdecl.KindFiles })
}

func (r *packUpgradeRunner) planCompanionFiles(p *packload.Pack) (*companionFilesPlan, error) {
	refuse := func(detail string) (*companionFilesPlan, error) {
		return nil, fmt.Errorf("pack %s companion files: %s — run `yolo stop && yolo` to relaunch", p.Name, detail)
	}
	if r.packTreeDir == "" {
		if packHasCompanionFiles(p) {
			return refuse("booted pack tree unavailable (legacy launch)")
		}
		return nil, nil
	}
	booted, err := upgradeBootedPacks(r.packTreeDir)
	if err != nil {
		return refuse("cannot read booted pack tree: " + err.Error())
	}
	scratch := slices.Clone(booted)
	found := false
	for i, b := range booted {
		if b.Name == p.Name {
			found = true
			// Resolving a pack anew must not change its booted landing/namespacing live.
			next := *p
			next.Namespace, next.NamespaceOwner, next.Landing = b.Namespace, b.NamespaceOwner, b.Landing
			scratch[i] = &next
		}
	}
	if !found {
		// A pack the jail never booted cannot be swapped live when it declares any surface beyond
		// binaries: its files, built trees, and other contributions would appear without a relaunch.
		if packHasCompanionFiles(p) || slices.ContainsFunc(p.Decl.Contributions(), func(c packdecl.Contribution) bool { return c.Kind != packdecl.KindProgram }) {
			return refuse("pack was not present in the booted pack tree")
		}
		return nil, nil
	}
	// Every booted pack is classified, including packs without ordinary `files`: a changed built
	// extension tree or non-files surface must refuse activation even when no `files` slot exists.
	diff := run.ClassifyCompanionFiles(booted, scratch, nil, nil)
	switch diff.Class {
	case run.CompanionFilesUnchanged:
		return nil, nil
	case run.CompanionFilesTopologyChanged:
		return refuse(strings.Join(diff.Reasons, "; "))
	case run.CompanionFilesExistingTargetsChanged:
	default:
		return refuse("unknown companion-files classification")
	}
	dests := strings.Join(diff.ChangedDests, ", ")
	if info, err := os.Stat(r.liveFilesDir); r.liveFilesDir == "" || err != nil || !info.IsDir() {
		return refuse("no live-files anchor for " + dests)
	}
	routes, err := run.ReadLiveFilesRoutes(r.liveFilesDir)
	if err != nil {
		return refuse("cannot verify live routing for " + dests + ": " + err.Error())
	}
	for _, dest := range diff.ChangedDests {
		if _, ok := routes.RouteFor(p.Name, dest); !ok {
			return refuse("destination " + dest + " is not live-routed (retained direct bind)")
		}
	}
	resolved, _ := packload.ResolveDestinations(scratch)
	sources := map[string]companionFileSource{}
	for _, pack := range resolved {
		if pack.Name != p.Name {
			continue
		}
		for _, c := range pack.Decl.Contributions() {
			if c.Kind != packdecl.KindFiles || c.HostOnly || c.Agent != "" || c.Into == "" || c.IsBuiltTree() {
				continue
			}
			route, ok := routes.RouteFor(p.Name, c.Into)
			if !ok {
				continue
			}
			if _, exists := sources[c.Into]; exists {
				return refuse("ambiguous live-routed destination " + c.Into)
			}
			sources[c.Into] = companionFileSource{route: route, root: pack.Root, src: filepath.Join(pack.Root, filepath.FromSlash(packdecl.StagedSourcePath(c.From)))}
		}
	}
	plan := &companionFilesPlan{dir: r.liveFilesDir, pack: p.Name}
	for _, route := range routes.Routes {
		if route.Pack != p.Name {
			continue
		}
		source, ok := sources[route.Dest]
		if !ok {
			return refuse("no ordinary files source for live-routed destination " + route.Dest)
		}
		plan.sources = append(plan.sources, source)
	}
	return plan, nil
}

type preparedCompanionFiles struct {
	dir, generation, tmpLink string
	flipped                  bool
}

func companionGenerationNumber(name string) (int, bool) {
	rest, ok := strings.CutPrefix(name, "gen-")
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(rest)
	return n, err == nil && n >= 0 && strconv.Itoa(n) == rest
}

func (p *companionFilesPlan) stage(ctx context.Context) (*preparedCompanionFiles, error) {
	dir := filepath.Join(p.dir, run.LiveFilesPackDir(p.pack))
	current, err := os.Readlink(filepath.Join(dir, "current"))
	if err != nil {
		return nil, fmt.Errorf("reading companion current: %w", err)
	}
	if _, ok := companionGenerationNumber(current); !ok {
		return nil, fmt.Errorf("invalid companion current generation %q", current)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	next := 0
	for _, entry := range entries {
		if n, ok := companionGenerationNumber(entry.Name()); ok && n >= next {
			next = n + 1
			if next <= n {
				return nil, errors.New("companion generation counter exhausted — run `yolo stop && yolo`")
			}
		}
	}
	name := fmt.Sprintf("gen-%d", next)
	gen := filepath.Join(dir, name)
	if err := os.Mkdir(gen, 0755); err != nil {
		return nil, err
	}
	staged := &preparedCompanionFiles{dir: dir, generation: gen}
	success := false
	defer func() {
		if !success {
			staged.cleanup()
		}
	}()
	for _, source := range p.sources {
		info, err := os.Lstat(source.src)
		if err != nil {
			return nil, fmt.Errorf("staging companion destination %s: %w", source.route.Dest, err)
		}
		if info.IsDir() != source.route.IsDir {
			return nil, fmt.Errorf("companion destination %s changed kind — run `yolo stop && yolo`", source.route.Dest)
		}
		target := filepath.Join(gen, filepath.FromSlash(source.route.Dest))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return nil, fmt.Errorf("staging companion destination %s: %w", source.route.Dest, err)
		}
		if err := copySourceTreeSkipping(ctx, source.src, target, nil, source.root); err != nil {
			return nil, fmt.Errorf("staging companion destination %s: %w", source.route.Dest, err)
		}
		// Match launch-side stagedFileMode: shared directories and normalized executable bits.
		if err := filepath.WalkDir(target, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.Type()&fs.ModeSymlink != 0 {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			mode := fs.FileMode(0644)
			if d.IsDir() || info.Mode()&0111 != 0 {
				mode = 0755
			}
			return os.Chmod(path, mode)
		}); err != nil {
			return nil, err
		}
	}
	tmpLink := filepath.Join(dir, ".current-"+name)
	if err := os.Symlink(name, tmpLink); err != nil {
		return nil, err
	}
	staged.tmpLink = tmpLink
	success = true
	return staged, nil
}

func (p *preparedCompanionFiles) cleanup() {
	_ = os.Remove(p.tmpLink)
	if !p.flipped {
		_ = os.RemoveAll(p.generation)
	}
}
func (p *preparedCompanionFiles) flip() error {
	if err := os.Rename(p.tmpLink, filepath.Join(p.dir, "current")); err != nil {
		return fmt.Errorf("activating companion files: %w", err)
	}
	p.flipped = true
	return nil
}
func (p *preparedCompanionFiles) prune() {
	entries, err := os.ReadDir(p.dir)
	if err != nil {
		return
	}
	var generations []int
	for _, entry := range entries {
		if n, ok := companionGenerationNumber(entry.Name()); ok && entry.IsDir() {
			generations = append(generations, n)
		}
	}
	slices.Sort(generations)
	for _, n := range generations[:max(0, len(generations)-liveGenerationsKept)] {
		_ = os.RemoveAll(filepath.Join(p.dir, fmt.Sprintf("gen-%d", n)))
	}
}
