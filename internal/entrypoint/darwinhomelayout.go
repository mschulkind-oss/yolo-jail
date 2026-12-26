package entrypoint

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// darwinhomelayout.go is the macos-user WORKSPACE TIER: the symlink layout that gives the
// one sandbox account a per-workspace home without moving HOME
// (docs/reference/macos-user-home-tiers.md, "The layout: what is a symlink, what is a mirror").
//
// WHAT IT IS. `HOME` stays /Users/_yolojail. Every directory the podman argv binds from
// <workspace>/.yolo/home becomes a symlink from the account home into that same sidecar, so
// a project's agent state lives at the location every other backend already uses — a
// symlink where podman has a bind. Everything the layout does NOT link stays in the account
// home, which is the machine tier: credentials, the mise store, ~/.cache.
//
// WHY NOT A PER-WORKSPACE HOME (alternative A, the recorded runner-up). Credential sharing
// is one mechanism on every backend — a pack declares a `scope: machine` dir and the
// `shared_credentials` hook writes a RELATIVE symlink into it — and a home that reached
// credentials some other way would make "where are my credentials" a per-backend question
// that every pack touching them would have to feature-detect (§5.0).
//
// THE TRAP, AND IT IS THE WHOLE REASON Mirrors EXISTS. That hook's symlink is relative BY
// DESIGN, so it resolves through whichever mount backs the agent's state dir. The kernel
// resolves `..` PHYSICALLY — measured on Linux and confirmed on macOS 26.5 — so through a
// bare ~/.claude → <ws>/.yolo/home/claude link, `../.claude-shared-credentials/…` lands in
// the SIDECAR, not the account home, and dangles. So every `sharedDirs` entry is mirrored
// back into the sidecar as a symlink to the account home's real directory, and the hook's
// output stays byte-identical on every backend.
//
// ⚠ WHO LOSES THE CREDENTIAL, corrected 2026-09-12. This comment used to say the loss
// happens IN THE HOOK — that linkThroughShared's "the shared file always wins" rule copies
// the local credential into the dangling location. It does not, and the correction matters
// because it is what the ordering constraint is actually about. The shared path is built
// ABSOLUTELY — filepath.Join(e.Home, h.SharedDir) in linkIntoSharedDir (packhooks.go),
// joined with the payload's own leaf by sharedFileNode.sharedPath (sharedlink.go) — and
// every write in linkThroughShared targets that path, never the relative one. (Attributed
// to `linkSharedCredential` until 2026-09-21; that is now a one-line delegation, and the
// hook family has two members.) The hook therefore lands its bytes correctly with no
// mirror at all. What
// dangles is the LINK IT LEAVES BEHIND, and the loss happens later, when the AGENT reads
// or writes through it. So the constraint is "the mirror exists before anything resolves
// through the link", i.e. before the agent — not "before RunPackHooks". It is applied with
// the Links anyway, which satisfies both readings and is why the overstatement was
// invisible.
//
// NO MIGRATION (OQ-HT2). A real directory where a link belongs is not migrated, copied or
// renamed — the launch refuses and names the path. `sudo rm -rf /Users/_yolojail` before
// the first launch IS the migration. A home-root host_files file (HostFileRedirects), which an
// older launch rendered into the shared home, has its own narrower remedy, as a sidecar mirror
// does (occupiedLayoutError): the refusal names `sudo rm` of that one file.

// DarwinHomeSidecarEnv names the workspace sidecar (<workspace>/.yolo/home) for the native
// bootstrap. ABSENCE MEANS "LAY NO LAYOUT", which is not a degraded mode: an install
// capture bootstraps a throwaway staging home whose whole contract is that everything an
// installer writes lands under it (capture walks paths.InstalledProgramSurfaces() to
// compute its delta — inner.go:268, which is HomeSurfaces plus the codex standalone
// payload — and WalkDir does not follow symlinks), so a capture must keep the flat home. The
// launcher sets it; the capture planner does not.
const DarwinHomeSidecarEnv = "YOLO_DARWIN_HOME_SIDECAR"

// DarwinLiveProgramsDirEnv names the host-owned live-programs directory (LPU-D4) the sandbox's
// ~/.yolo/bin/live links to. Empty lays no link.
const DarwinLiveProgramsDirEnv = "YOLO_DARWIN_LIVE_PROGRAMS_DIR"

// DarwinLiveFilesDirEnv names this launch's verified companion-files anchor.
const DarwinLiveFilesDirEnv = "YOLO_DARWIN_LIVE_FILES_DIR"

// DarwinLoginPathEnv carries the sandbox's real PATH (macosuser.SandboxPath). It is baked
// onto BOTH argvs the backend emits, by the same call: the bootstrap reads it to decide what
// the launch already provides (imageProbePath, agentPath), and the login rc files written by
// WriteLoginRC re-prepend it after macOS path_helper has reordered PATH.
//
// One name for one value, because the rc files live in a home every workspace shares: the
// moment the rc bakes a literal instead of reading this, it is one workspace's `packages:`
// store dirs in the next workspace's login shell.
const DarwinLoginPathEnv = "YOLO_DARWIN_LOGIN_PATH"

// DarwinHomeLink is one symlink in the layout: where it goes, and the target string
// written verbatim.
//
// The sidecar links use ABSOLUTE targets. That is not in tension with the relative link
// the shared_credentials hook writes: the hook's output is pack-facing and must be
// identical on every backend, while these are the launcher's own layout — the "make it
// appear at this path" half of a bind, done with a symlink.
type DarwinHomeLink struct {
	Path   string
	Target string
}

// DarwinHomeLayout is the whole layout for one launch, in the order it must be applied.
type DarwinHomeLayout struct {
	// Home is the account home the layout was derived for. Carried so a refusal can name
	// the reset without this package having to know what that account is called —
	// macosuser imports entrypoint, never the reverse.
	Home string
	// Sidecar is the workspace sidecar the Links point into (<workspace>/.yolo/home), or ""
	// for a layout derived with none. Carried because the sidecar is in the WORKSPACE, which
	// the agent can always write, so nothing may be laid through a symbolic link in it
	// (linkedSidecarPaths).
	Sidecar string
	// Dirs are created BEFORE any link. Two reasons, both load-bearing: a link to a
	// missing directory dangles, and MkdirAll THROUGH a dangling symlink fails (Stat
	// misses, Mkdir hits EEXIST, Lstat says "not a directory") — which is how the first
	// generator to write through ~/.yolo/bin would fail the boot.
	Dirs []string
	// Links are the workspace tier: an account-home path pointing into the sidecar.
	Links []DarwinHomeLink
	// Mirrors are the machine tier as the SIDECAR sees it: <sidecar>/<sharedDir> pointing
	// back at the account home's real directory, so the hook's relative link resolves.
	// They must exist before anything RESOLVES one — the agent, in practice — which is why
	// they are applied with the Links, above every generator. See the file header for the
	// correction: it is not the pack hook that loses the credential.
	Mirrors []DarwinHomeLink
	// FileRedirects are the home-root FILES the container keeps as symlinks into a
	// per-workspace directory (on podman, buildHomeSkeleton in internal/cli/run writes the
	// same three into each jail's home skeleton). Their targets are relative, spelled as the container spells them, and
	// they resolve through the Links above — so they are created after them.
	FileRedirects []DarwinHomeLink
	// HostFileRedirects are the user's HOME-ROOT `host_files` destinations (`~/.npmrc`), one
	// link each, with the relative target podman's skeleton lays for the same entry
	// (config.HostFileEntry.SymlinkTarget, `.config/yolo-home/<slug>`): it resolves through
	// the ~/.config link above, so each workspace's file is in its own sidecar. Added by
	// WithHostFileRedirects, never by the deriver, because the list is CONFIG and not core.
	//
	// Kept apart from FileRedirects for the refusal's sake, not the link's: a real file at
	// one of these paths is what an earlier launch rendered into the shared account home, so
	// its remedy is removing that one file, where an occupied core path's is the account
	// reset (occupiedLayoutError). And the directory the target names is NOT created here,
	// as a core redirect's is: the host_files step creates it through the path it checked
	// (DarwinHomeLayout.homeFileThroughLayout), so a link planted at
	// <sidecar>/config/yolo-home is refused there rather than followed by this unconfined
	// process.
	//
	// None is laid at a file the bootstrap writes itself (DarwinLoginRCFiles), where podman's
	// skeleton does lay one: that is the one home-root entry the two backends link differently.
	HostFileRedirects []DarwinHomeLink
	// HostFileDirLinks are the user's NEW top-level `host_files` folders (`~/.aws`, `~/mydir`)
	// on seatbelt-yolo-account (BP-D39): one link per deduplicated, sorted top-level segment
	// for entries with config.HostFileStagingWritableDir, pointing into
	// <sidecar>/writable-home/<top> (created in Dirs first and guarded by linkedSidecarPaths).
	// Kept apart from Links for the refusal's sake: an occupied real directory or file at
	// /Users/_yolojail/<top> from an earlier launch gets the narrow per-path remedy
	// (`sudo rm -rf /Users/_yolojail/<top>`) via occupiedLayoutError rather than a full account
	// reset. Empty on seatbelt-self (where HOME is already the sidecar) and install captures.
	HostFileDirLinks []DarwinHomeLink
	// HookLinks are NOT the layout's, and Apply never lays them: they are the links the
	// selected packs' hooks lay (RunPackHooks, in configure_pack_surfaces) below the layout's
	// own, each at the PHYSICAL path its hook's symlink lands at, with the target that hook
	// computes. Carried only for the host_files walk (homeFileThroughLayout), which runs after
	// the hooks and would otherwise refuse a destination at or below one as a link nobody laid,
	// while the hook lays it again on every launch. Added by withPackHookLinks.
	HookLinks []DarwinHomeLink
}

// DeriveDarwinHomeLayout is the pure deriver: home, the sidecar, and the two pack-declared
// tier lists in, the layout out.
//
// THE LIST IS THE CONTAINER'S, NOT A NEW ONE, and that is a design constraint rather than
// tidiness: a directory added to the podman mount table and not here (or the reverse) is
// exactly the drift A′ exists to end, so every entry below cites the mount it mirrors.
// `writableDirs` is packload.WritableDirs (scope: workspace) and `sharedDirs` is
// packload.SharedDirs (scope: machine) — the same two lists assemble.go consumes, which is
// what makes the tier of a path the PACK's declaration on this backend too (P2).
func DeriveDarwinHomeLayout(home, sidecar string, writableDirs, sharedDirs []string) DarwinHomeLayout {
	l := DarwinHomeLayout{Home: home, Sidecar: sidecar}
	// The home-relative directories THIS layout lays, which is what decides whether a
	// home-root file redirect has anywhere to point (see the FileRedirects loop below).
	laid := map[string]struct{}{}
	link := func(homeRel, subtree string) {
		target := filepath.Join(sidecar, subtree)
		l.Dirs = append(l.Dirs, target)
		l.Links = append(l.Links, DarwinHomeLink{Path: filepath.Join(home, homeRel), Target: target})
		laid[homeRel] = struct{}{}
	}
	// The three INSTALLED-PROGRAM surfaces, from the one list prune and capture also key
	// on (paths.HomeSurfaces; podman binds each at /home/agent/<HomeRel>).
	for _, s := range paths.HomeSurfaces() {
		link(s.HomeRel, s.Subtree)
	}
	// The generated-script anchor and the config dir (assemble_parts.go, podmanBaseMounts).
	// ~/.yolo/bin is FIRST among what the boot writes through — GenerateShims is genStep #1
	// and writes into it — which is why the layout is applied above every generator rather
	// than merely before the pack hooks.
	link(filepath.Join(".yolo", "bin"), "yolo-bin")
	link(".config", "config")
	// Pack-declared workspace state. The `.`-trim is the container's own spelling
	// (assemble.go: <wsState>/claude ⇒ /home/agent/.claude).
	for _, dir := range writableDirs {
		link(dir, strings.TrimPrefix(dir, "."))
	}
	// Pack-declared machine state, mirrored INTO the sidecar. The real directory is created
	// in the account home first so the mirror never dangles — and so the hook's MkdirAll of
	// it cannot be the thing that fails.
	for _, dir := range sharedDirs {
		real := filepath.Join(home, dir)
		l.Dirs = append(l.Dirs, real)
		l.Mirrors = append(l.Mirrors, DarwinHomeLink{Path: filepath.Join(sidecar, dir), Target: real})
	}
	// Home-root FILES, but ONLY the ones whose holding directory this layout actually lays.
	// The list is CORE (paths.HomeFileRedirects) while the directories it points into are
	// not: `.claude.json` targets `.claude/claude.json`, and `.claude` is a link only when a
	// PACK declares it. A launch that declares no packs therefore used to require ~/.claude
	// to exist as a directory anyway — and where a previous launch had left a link to a
	// workspace since DELETED, Apply's MkdirAll hit a dangling symlink and failed with
	// `mkdir …: file exists`, refusing the boot with no remedy named and no way out for any
	// later launch without that pack. Three of the six macos-user twins failed exactly this
	// way on their first hardware run (2026-09-12).
	//
	// P2's rule settles it: the layout manages what THIS launch declares. ~/.claude.json
	// means nothing without a ~/.claude to hold it, so it is not laid — and the stale link
	// itself is left ALONE rather than removed, because removing it would either break a live
	// sidecar's link or leave a real directory OQ-HT2 then refuses forever.
	for _, r := range paths.HomeFileRedirects() {
		holder := strings.SplitN(filepath.ToSlash(r.Target), "/", 2)[0]
		if _, ok := laid[holder]; !ok {
			continue
		}
		l.FileRedirects = append(l.FileRedirects,
			DarwinHomeLink{Path: filepath.Join(home, r.Name), Target: r.Target})
	}
	return l
}

// DarwinMachineHomeEnv names a run-as-you session's machine root (paths.MacosUserMachineRoot) to
// the native bootstrap, and DarwinSharedHomeEnv the shared credential store
// (paths.GlobalHome). Both are read only when HOME is the workspace sidecar itself
// (DeriveDarwinWorkspaceHome), and both ride the sandbox's closed env list
// (macosuser.sandboxEnvPairs), so no composed layer can aim a session's caches elsewhere.
const (
	DarwinMachineHomeEnv = "YOLO_DARWIN_MACHINE_HOME"
	DarwinSharedHomeEnv  = "YOLO_DARWIN_SHARED_HOME"
)

// DarwinHomes are the three homes of a run-as-you macos-user session (MMP-D5, MMP-D6 in
// docs/design/macos-user-model-plan.md):
//
//   - Home is HOME, <workspace>/.yolo/home itself, where agent state lives as real dot-named
//     directories — the layout Apple Container already binds at /home/agent;
//   - Machine is the darwin-only machine root, holding `.cache`, `Library/Caches` and
//     `.yolo/mise` for every workspace on the Mac;
//   - Shared is the store podman binds `scope: machine` pack dirs from, so one login serves
//     every backend on the machine, as it does today.
type DarwinHomes struct {
	Home    string
	Machine string
	Shared  string
}

// DeriveDarwinWorkspaceHome is the pure deriver for a session whose HOME is the workspace
// sidecar (MMP-D5), the run-as-you counterpart of DeriveDarwinHomeLayout. It takes the same two
// pack-declared tier lists.
//
// WHAT CHANGES FROM THE ACCOUNT LAYOUT. There is no account home to link FROM, so nothing links
// into the sidecar: the installed-program surfaces, ~/.yolo/bin, ~/.config and each
// `scope: workspace` dir are real directories in HOME, spelled as the agent sees them
// (`.claude`, not the container's `claude`). The links point OUT instead: ~/.cache and
// ~/Library/Caches to the machine root, and each `scope: machine` dir to the shared store.
//
// AND THERE ARE NO MIRRORS, because the trap they exist for is gone: the shared_credentials
// hook's relative `../.claude-shared-credentials` from ~/.claude resolves physically to
// HOME/.claude-shared-credentials, which is itself the link into the shared store.
//
// No link carries mise: MISE_DATA_DIR names <Machine>/.yolo/mise absolutely
// (macosuser.sandboxEnvPairs), so the store is made here as a directory and never reached
// through HOME. An empty Machine or Shared lays none of its links; InstallDarwinHomeLayout
// refuses such a launch before anything is laid (darwinWorkspaceHomeProblem).
//
// Existing undotted sidecar dirs (`claude/` and the rest, from the account layout or podman)
// are left in place and unused (OQ-MM4: nothing migrates).
func DeriveDarwinWorkspaceHome(h DarwinHomes, writableDirs, sharedDirs []string) DarwinHomeLayout {
	l := DarwinHomeLayout{Home: h.Home, Sidecar: h.Home}
	laid := map[string]struct{}{}
	dir := func(homeRel string) {
		l.Dirs = append(l.Dirs, filepath.Join(h.Home, homeRel))
		laid[homeRel] = struct{}{}
	}
	for _, s := range paths.HomeSurfaces() {
		dir(s.HomeRel)
	}
	dir(filepath.Join(".yolo", "bin"))
	dir(".config")
	for _, d := range writableDirs {
		dir(d)
	}
	linkOut := func(homeRel, root string) {
		target := filepath.Join(root, homeRel)
		l.Dirs = append(l.Dirs, target)
		l.Links = append(l.Links, DarwinHomeLink{Path: filepath.Join(h.Home, homeRel), Target: target})
	}
	if h.Machine != "" {
		linkOut(".cache", h.Machine)
		linkOut(filepath.Join("Library", "Caches"), h.Machine)
		l.Dirs = append(l.Dirs, filepath.Join(h.Machine, ".yolo", "mise"))
	}
	if h.Shared != "" {
		for _, d := range sharedDirs {
			linkOut(d, h.Shared)
		}
	}
	// Home-root files, by DeriveDarwinHomeLayout's rule: only where this layout lays the
	// directory holding the target. Their relative targets resolve inside HOME.
	for _, r := range paths.HomeFileRedirects() {
		holder := strings.SplitN(filepath.ToSlash(r.Target), "/", 2)[0]
		if _, ok := laid[holder]; !ok {
			continue
		}
		l.FileRedirects = append(l.FileRedirects,
			DarwinHomeLink{Path: filepath.Join(h.Home, r.Name), Target: r.Target})
	}
	return l
}

// darwinWorkspaceHomeProblem refuses a workspace-home launch (HOME is the sidecar) that did not
// name both the machine root and the shared store: laid without them, ~/.cache would hold
// darwin caches per workspace and every login would be per workspace, silently.
func darwinWorkspaceHomeProblem(e *Env) error {
	if !darwinHomeIsSidecar(e) {
		return nil
	}
	var missing []string
	for _, k := range []string{DarwinMachineHomeEnv, DarwinSharedHomeEnv} {
		if e.Getenv(k) == "" {
			missing = append(missing, k)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	_ = missing
	return fmt.Errorf("yolo cannot set up this workspace's home folder (%s), because this "+
		"start-up did not come from yolo's macOS launch (the launch did not pass %s). Run yolo in "+
		"the workspace again. If this repeats, report it with this message: %s",
		e.Home, strings.Join(missing, " or "), IssuesURL)
}

// darwinHomeIsSidecar reports whether this bootstrap's HOME is the workspace sidecar itself, the
// run-as-you layout (MMP-D5), rather than an account home linking into it.
func darwinHomeIsSidecar(e *Env) bool {
	sidecar := e.Getenv(DarwinHomeSidecarEnv)
	return sidecar != "" && filepath.Clean(sidecar) == filepath.Clean(e.Home)
}

// Apply lays the layout down, idempotently, in the order the fields are declared.
//
// Every occupied path is collected and reported TOGETHER. One at a time would make the
// first launch after this shipped a sequence of refusals, each naming one directory of an
// account the user is being told to wipe anyway.
//
// ⚠ AND IN TWO GROUPS, BECAUSE THEY HAVE TWO DIFFERENT REMEDIES — which is the whole
// reason this is not one list. A Link or a FileRedirect is a path in the ACCOUNT HOME, so
// `sudo rm -rf <home>` reaches it. A Mirror is a path in the WORKSPACE SIDECAR, which that
// command does not touch: prescribing it for a mirror sends the reader to destroy the
// machine tier the mirror exists to preserve AND get the identical refusal on the next
// launch, because the offending directory was never in the account. A refusal whose remedy
// cannot reach the path it names is worse than no remedy — it looks actionable.
//
// Recorded as one of the two defects a mutation pass found and this fixes:
// docs/reference/macos-user-home-tiers.md, "What is still shared, and what that costs", runbook item 10
// (docs/plans/runbooks/macos-user-manual-checks.md).
//
// ⚠ A SYMBOLIC LINK IN THE SIDECAR IS REFUSED FIRST, before anything is created, because
// MkdirAll follows one: the layout would be laid, and the skills and briefings delivered,
// wherever the link points (linkedSidecarPaths says who can put one there and what it breaks).
// That refusal is reported ALONE rather than with the occupied paths below: finding those
// means laying links, and laying them through a planted link is the harm.
func (l DarwinHomeLayout) Apply() error {
	if linked := l.linkedSidecarPaths(); len(linked) > 0 {
		return &LinkedSidecarError{Links: linked}
	}
	for _, dir := range l.Dirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	var inHome []string
	var inSidecar []DarwinHomeLink
	targets := map[string]string{} // an occupied inHome path's link target, for the refusal
	for _, ln := range l.Links {
		occupied, err := ensureLayoutSymlink(ln.Path, ln.Target)
		if err != nil {
			return err
		}
		if occupied {
			inHome = append(inHome, ln.Path)
			targets[ln.Path] = ln.Target
		}
	}
	for _, ln := range l.Mirrors {
		occupied, err := ensureLayoutSymlink(ln.Path, ln.Target)
		if err != nil {
			return err
		}
		if occupied {
			inSidecar = append(inSidecar, ln)
		}
	}
	for _, r := range l.FileRedirects {
		// The target's directory, resolved THROUGH the links above: ~/.gitconfig points at
		// .config/git/config, and `git config --global` writing through a symlink whose
		// parent does not exist is a failure the container never sees, because its
		// .config is a mount of a directory that does.
		dir := filepath.Join(filepath.Dir(r.Path), filepath.Dir(r.Target))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		occupied, err := ensureLayoutSymlink(r.Path, r.Target)
		if err != nil {
			return err
		}
		if occupied {
			inHome = append(inHome, r.Path)
			targets[r.Path] = r.Target
		}
	}
	// Left DANGLING, as podman's skeleton leaves the same link: `once` seeds only a file it
	// cannot stat, and the host_files step makes the directory when it writes the file.
	var inHostFiles []string
	for _, r := range l.HostFileRedirects {
		occupied, err := ensureLayoutSymlink(r.Path, r.Target)
		if err != nil {
			return err
		}
		if occupied {
			inHostFiles = append(inHostFiles, r.Path)
		}
	}
	for _, ln := range l.HostFileDirLinks {
		occupied, err := ensureLayoutSymlink(ln.Path, ln.Target)
		if err != nil {
			return err
		}
		if occupied {
			inHostFiles = append(inHostFiles, ln.Path)
		}
	}
	if len(inHome)+len(inSidecar)+len(inHostFiles) == 0 {
		return nil
	}
	if l.Sidecar != "" && l.Home == l.Sidecar && len(inSidecar) == 0 {
		return occupiedWorkspaceHomeError(inHome, targets, inHostFiles)
	}
	return occupiedLayoutError(l.Home, inHome, inSidecar, inHostFiles...)
}

// occupiedWorkspaceHomeError is the refusal for a layout whose HOME is the workspace's own
// `.yolo/home` (DeriveDarwinWorkspaceHome; MMP-D25). Every occupied path is in THAT home, where
// a link OUT to state shared by every workspace belongs, so the account reset occupiedLayoutError
// offers would be wrong twice: there is no account home here, and `rm -rf` of HOME deletes the
// workspace's whole home, its agents' transcripts included, to clear one directory (the Mac run
// of 2026-11-03, §3). Each path is named with where its link points and removed alone.
func occupiedWorkspaceHomeError(inHome []string, targets map[string]string, hostFiles []string) error {
	var b strings.Builder
	n := len(inHome) + len(hostFiles)
	fmt.Fprintf(&b, "yolo cannot set up this workspace's home folder: %d %s real files or folders "+
		"where yolo needs to put a link.\n", n, plural(n, "path is", "paths are"))
	b.WriteString("yolo does not move these for you.\n")
	remove := func(p string) {
		rm := "sudo rm"
		if fi, err := os.Lstat(p); err == nil && fi.IsDir() {
			rm = "sudo rm -rf"
		}
		fmt.Fprintf(&b, "  %s %s\n", rm, shquote.Quote(p))
	}
	if len(inHome) > 0 {
		b.WriteString("\nIn THIS WORKSPACE'S HOME, where a link to state shared by every " +
			"workspace on this Mac belongs:\n")
		for _, p := range inHome {
			fmt.Fprintf(&b, "  %s (links to %s)\n", p, targets[p])
		}
		b.WriteString("Move what you want to keep into the directory the link names, then remove " +
			"each one (nothing else in this home is touched):\n")
		for _, p := range inHome {
			remove(p)
		}
	}
	if len(hostFiles) > 0 {
		b.WriteString("\nIn THIS WORKSPACE'S HOME, where a `host_files` entry's link belongs; " +
			"yolo renders that file from your host_files entry:\n")
		for _, p := range hostFiles {
			fmt.Fprintf(&b, "  %s\n", p)
		}
		b.WriteString("Move what you want to keep, then remove each one:\n")
		for _, p := range hostFiles {
			remove(p)
		}
	}
	b.WriteString("Then run yolo again.\n")
	return fmt.Errorf("%s", strings.TrimRight(b.String(), "\n"))
}

// occupiedLayoutError is the refusal, split out so the two-remedy rule above is one
// function a test can read rather than a format string inside a loop.
//
// The paths are listed one per line and INDENTED. A comma-joined run of absolute paths is
// the form a reader cannot copy out of a CI log, and this refusal's whole job is to be
// acted on by somebody who has only the log.
//
// hostFiles is a THIRD group with a third remedy: account-home paths where a home-root
// `host_files` link belongs (HostFileRedirects). Each is a file an earlier launch rendered
// into the shared account home, before this backend kept those files per workspace, so the
// remedy removes that one path and the rest of the account is left alone. Variadic so the
// two-group callers read as they did.
func occupiedLayoutError(home string, inHome []string, inSidecar []DarwinHomeLink, hostFiles ...string) error {
	var b strings.Builder
	n := len(inHome) + len(inSidecar) + len(hostFiles)
	fmt.Fprintf(&b, "yolo cannot set up this workspace's home folder: %d %s a real file or folder "+
		"where yolo needs to put a link.\n", n, plural(n, "path is", "paths are"))
	b.WriteString("yolo does not move these for you.\n")
	if len(inHome) > 0 {
		b.WriteString("\nIn the SANDBOX ACCOUNT HOME, which predates this layout:\n")
		for _, p := range inHome {
			fmt.Fprintf(&b, "  %s\n", p)
		}
		fmt.Fprintf(&b, "Move what you want to keep, then reset the account:\n  sudo rm -rf %s\n",
			shquote.Quote(home))
	}
	if len(inSidecar) > 0 {
		b.WriteString("\nIn this workspace's own folder (resetting the sandbox account with `sudo rm -rf " +
			shquote.Quote(home) + "` does not remove these):\n")
		for _, ln := range inSidecar {
			fmt.Fprintf(&b, "  %s (mirrors %s)\n", ln.Path, ln.Target)
		}
		b.WriteString("Each is an old copy of a folder that every workspace on this Mac now shares. " +
			"The shared folder is the path in parentheses, and it is the one in use. Remove the " +
			"old copy:\n")
		for _, ln := range inSidecar {
			fmt.Fprintf(&b, "  sudo rm -rf %s\n", shquote.Quote(ln.Path))
		}
	}
	if len(hostFiles) > 0 {
		b.WriteString("\nIn the SANDBOX ACCOUNT HOME, where a `host_files` entry's link belongs. " +
			"Most likely each is the copy an older yolo rendered there, when every workspace on " +
			"this Mac shared one; each workspace now keeps its own, rendered from your " +
			"host_files entry, so the shared copy is no longer used:\n")
		for _, p := range hostFiles {
			fmt.Fprintf(&b, "  %s\n", p)
		}
		b.WriteString("Move what you want to keep, then remove each one (nothing else in the " +
			"account is touched):\n")
		for _, p := range hostFiles {
			rm := "sudo rm"
			if fi, err := os.Lstat(p); err == nil && fi.IsDir() {
				rm = "sudo rm -rf"
			}
			fmt.Fprintf(&b, "  %s %s\n", rm, shquote.Quote(p))
		}
	}
	b.WriteString("Then run yolo again.\n")
	return fmt.Errorf("%s", strings.TrimRight(b.String(), "\n"))
}

// linkedSidecarPaths returns every path from <workspace>/.yolo down to each Link's target that
// is a symbolic link, stopping each chain at the first one (what lies below it is the link's
// target, not the layout).
//
// WHY A LINK HERE IS NOT THE LAYOUT'S TO REPLACE. The layout creates these as real directories
// and never writes a link among them. The sidecar is inside the workspace, which the agent can
// always write, so a link there was left by an earlier session whose sandbox profile did not
// cover it — a `packs: []` launch, or one with another pack selection — or by the user. Laid
// through, it sends the agent's state, and the skills and briefings the overlay delivers, to a
// path of its author's choosing, and the session's content rules
// (macosuser.ResolveHomeReadonly) name the sidecar spelling the kernel then never reports. It
// is not replaced either, because the directory it points at may hold the agent's real
// history: the refusal names it and removes nothing, the rule OQ-HT2 gives a real directory in
// the account home.
//
// `<workspace>/.yolo` is checked as the sidecar's parent: the sidecar is always
// paths.LegacyHomeState, and `.yolo` is as writable as the rest of the workspace. The
// workspace itself is not: the launcher resolved it, and its parent is outside the writable set.
func (l DarwinHomeLayout) linkedSidecarPaths() []string {
	if l.Sidecar == "" {
		return nil
	}
	root := filepath.Dir(l.Sidecar)
	chains := [][]string{{root, l.Sidecar}}
	// Every directory the layout makes or links INTO under the sidecar: an account layout's
	// Link targets, and a workspace home's own Dirs and the parents of its outward Links
	// (DeriveDarwinWorkspaceHome), which MkdirAll would otherwise create through a planted link.
	// For an account layout the extra two add nothing: its in-sidecar Dirs ARE its Link
	// targets, and its Links sit in the account home.
	under := make([]string, 0, len(l.Links)+len(l.HostFileDirLinks)+len(l.Dirs))
	for _, ln := range l.Links {
		under = append(under, ln.Target, filepath.Dir(ln.Path))
	}
	for _, ln := range l.HostFileDirLinks {
		under = append(under, ln.Target, filepath.Dir(ln.Path))
	}
	under = append(under, l.Dirs...)
	for _, p := range under {
		rel, err := filepath.Rel(l.Sidecar, p)
		if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
			continue
		}
		chain := []string{root, l.Sidecar}
		cur := l.Sidecar
		for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
			cur = filepath.Join(cur, part)
			chain = append(chain, cur)
		}
		chains = append(chains, chain)
	}
	seen := map[string]bool{}
	var out []string
	for _, chain := range chains {
		for _, p := range chain {
			fi, err := os.Lstat(p)
			if err != nil {
				break // absent: nothing below it exists yet, so nothing below it is a link
			}
			if fi.Mode()&os.ModeSymlink == 0 {
				continue
			}
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
			break
		}
	}
	return out
}

// homeFileThroughLayout returns the physical path a write to ~/<rel> lands at when it follows
// only the links yolo lays — the layout's own, and the selected packs' hook links (HookLinks) —
// or an error naming the first link on the way that is not one of them.
//
// WHY A WRITE BY PATH NEEDS IT. The bootstrap runs outside Seatbelt as the sandbox account,
// which can write every workspace under the shared root. The overlay install writes through
// handles it opens beneath the home or the sidecar (openOverlayInstallRoots), but two writers
// take a path, and follow every link they meet, the last component included: another program —
// `git config --global`, whose lockfile resolves a symlinked config file before it locks it —
// and the host_files step, which renders each entry with the composition engine's own path
// writes (hostFileDestination). The sidecar is in the workspace, which the agent can write, so
// a link the agent planted anywhere below a layout link's target would aim that write at a
// directory the agent itself cannot reach, such as another workspace's .git. So the path is
// walked here first, one component at a time, and the writer is handed the PHYSICAL path the
// walk arrived at, with no link left in it to follow.
//
// THE RULE IS overlayLinks.route's, applied to a file rather than to a delivered tree:
//
//   - A LAYOUT LINK (a directory Link, a FileRedirect, a HostFileRedirect, or a sidecar Mirror)
//     is the one way through, and only while it is the link this launch laid, to the target it
//     laid. A layout path that is not yet that link — absent, a real file or directory the
//     layout step refused to replace (OQ-HT2), or a stale link to another workspace — is refused
//     rather than written: a real file written where the layout's link belongs is one the next
//     launch then refuses forever.
//   - A PACK HOOK'S LINK (HookLinks: claude's shared credential and per-workspace history, agy's
//     shared credential, pi's shared npm store) is followed too, but only while it points at the target its hook
//     computes, and its target is walked by these same rules — a relative one from the
//     directory holding the link, so its `..` reaches the sidecar's Mirror and through it the
//     account home's real shared directory, as the kernel resolves it. A destination at or
//     below one is written where the hook's link leads, as on podman. Anything else at that
//     path is not special: a real file is written, and a link to another target is refused.
//     Refusing the hook's own link instead named `sudo rm <link>`, which the hook undid on the
//     next launch, so the named step led to the same refusal forever (HT-D14).
//   - ANY OTHER LINK is refused, in the account home and in the sidecar alike, the file itself
//     included. yolo lays none there, so one is somebody else's.
//   - An absent component below everything the layout lays ends the walk: nothing below it
//     exists, so nothing below it is a link, and the writer creates what it needs.
//
// ⚠ WHAT A PATH CHECK CANNOT COVER is a component swapped for a link between this walk and the
// writer's own resolution of the path, and WHO can make that swap depends on where the
// destination is. One past a layout link into the sidecar (`~/.gitconfig`, a home-root
// host_files file, anything under `~/.config` or a pack's state dir) is in one workspace, so
// only a session whose sandbox can write that workspace — a session of the SAME workspace,
// running while this bootstrap does — can make it. One in the ACCOUNT HOME — a new top-level
// directory (`~/.aws/config`), `~/.cache`, a machine-scope shared dir, or the shared file a
// pack hook's link leads to — is writable by EVERY session's sandbox profile, so a session of
// ANY workspace on the Mac running at the time can make it, and this unconfined write would
// follow it into a directory that session cannot reach itself. Nothing here closes either,
// because the writer takes a path and not a handle; writing through a handle opened beneath the
// home or the sidecar, as the overlay install does, is the residual that would
// (macos-user-home-tiers.md, the host_files row of "Nothing is delivered through a link the
// layout did not lay").
func (l DarwinHomeLayout) homeFileThroughLayout(rel string) (string, error) {
	if linked := l.linkedSidecarPaths(); len(linked) > 0 {
		return "", &LinkedSidecarError{Links: linked}
	}
	laid := map[string]string{}
	for _, ln := range l.Links {
		laid[ln.Path] = ln.Target
	}
	for _, ln := range l.HostFileDirLinks {
		laid[ln.Path] = ln.Target
	}
	// The links whose target is walked rather than jumped to. Each is followed at most once — it
	// is deleted before the walk restarts — so no chain of them can loop.
	redirects := map[string]string{}
	for _, r := range slices.Concat(l.FileRedirects, l.HostFileRedirects) {
		redirects[r.Path] = r.Target
	}
	mirrors := map[string]string{}
	for _, m := range l.Mirrors {
		mirrors[m.Path] = m.Target
	}
	hooks := map[string]string{}
	for _, h := range l.HookLinks {
		hooks[h.Path] = h.Target
	}
	parts := splitLinkTarget(filepath.Clean(rel))
	cur := l.Home
	// restart continues the walk along target from the directory holding the link just
	// followed: a relative target from that directory, an absolute one (a Mirror's, or
	// per_jail_history's) from the account home it is spelled under.
	restart := func(target string, rest []string) error {
		if !filepath.IsAbs(target) {
			parts = append(splitLinkTarget(target), rest...)
			return nil
		}
		under, err := filepath.Rel(l.Home, target)
		if err != nil || under == ".." || strings.HasPrefix(under, ".."+string(filepath.Separator)) {
			return fmt.Errorf("yolo did not write ~/%s: one of yolo's own links on the way points at "+
				"%s, outside the sandbox home %s. This is a yolo bug. Report it with this message: %s",
				rel, target, l.Home, IssuesURL)
		}
		cur, parts = l.Home, rest
		if under != "." {
			parts = append(splitLinkTarget(under), rest...)
		}
		return nil
	}
	for i := 0; i < len(parts); i++ {
		next := filepath.Join(cur, parts[i])
		fi, err := os.Lstat(next)
		want, isLink := laid[next]
		redirect, isRedirect := redirects[next]
		mirror, isMirror := mirrors[next]
		if isLink || isRedirect || isMirror {
			switch {
			case isRedirect:
				want = redirect
			case isMirror:
				want = mirror
			}
			got, rerr := os.Readlink(next)
			if err != nil || rerr != nil || got != want {
				return "", fmt.Errorf("yolo did not write ~/%s: %s should be yolo's link to %s, and it "+
					"is not. The home folder error earlier in this output says why. Fix that first, "+
					"then run yolo again", rel, next, want)
			}
			switch {
			case isRedirect:
				delete(redirects, next)
			case isMirror:
				delete(mirrors, next)
			default:
				cur = want
				continue
			}
			if err := restart(want, parts[i+1:]); err != nil {
				return "", err
			}
			i = -1
			continue
		}
		if err != nil {
			if !os.IsNotExist(err) {
				return "", err
			}
			rest := parts[i+1:]
			if slices.Contains(rest, "..") {
				// Joining past an absent directory would resolve this `..` lexically, where the
				// kernel would fail; no target yolo lays has one there.
				return "", fmt.Errorf("yolo did not write ~/%s: the path goes through the missing "+
					"folder %s and then back up with \"..\" (%q). This is a yolo bug. Report it with "+
					"this message: %s", rel, next, filepath.Join(rest...), IssuesURL)
			}
			return filepath.Join(append([]string{next}, rest...)...), nil
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			target, _ := os.Readlink(next)
			if hookTarget, isHook := hooks[next]; isHook && target == hookTarget {
				delete(hooks, next)
				if err := restart(target, parts[i+1:]); err != nil {
					return "", err
				}
				i = -1
				continue
			}
			return "", fmt.Errorf("yolo did not write ~/%s: %s is a link yolo did not make (it "+
				"points to %s).\nWriting through it would put the file outside the sandbox's "+
				"protection.\nRemove the link (the place it points to is not touched), then run "+
				"yolo again:\n  sudo rm %s",
				rel, next, target, shquote.Quote(next))
		}
		cur = next
	}
	return cur, nil
}

// splitLinkTarget splits a relative path or link target into the components the walk takes one
// at a time, `..` included.
func splitLinkTarget(p string) []string {
	return strings.Split(filepath.ToSlash(p), "/")
}

// withPackHookLinks returns the layout with HookLinks: one for each link a selected pack's hook
// lays (packHookLinks), at the physical path that hook's symlink lands at. The hook spells the
// link under the account home (`~/.claude/.credentials.json`) and the kernel resolves its
// directory through the layout's own Links, so the path is mapped through them the same way
// (physicalHomePath): that is where the host_files walk meets it.
//
// Only the host_files step asks for these (hostFilesLayout): it runs after the hooks, and a
// destination at or below one is a valid config, because validation reserves none of those
// paths. Apply lays none of them, and the layout step and the overlay never see them.
func (l DarwinHomeLayout) withPackHookLinks(e *Env, packs []*packload.Pack) DarwinHomeLayout {
	l.HookLinks = nil
	for _, h := range packHookLinks(e, packs) {
		l.HookLinks = append(l.HookLinks, DarwinHomeLink{Path: l.physicalHomePath(h.Path), Target: h.Target})
	}
	return l
}

// physicalHomePath maps an account-home path through the layout's directory Links, the longest
// first: `<home>/.claude/x` is `<sidecar>/claude/x` while ~/.claude is the layout's link. A path
// under no Link is its own physical path.
func (l DarwinHomeLayout) physicalHomePath(p string) string {
	all := slices.Concat(l.Links, l.HostFileDirLinks)
	best := -1
	for i, ln := range all {
		if p != ln.Path && !strings.HasPrefix(p, ln.Path+string(filepath.Separator)) {
			continue
		}
		if best < 0 || len(ln.Path) > len(all[best].Path) {
			best = i
		}
	}
	if best < 0 {
		return p
	}
	return all[best].Target + strings.TrimPrefix(p, all[best].Path)
}

// packHookLinks is every symbolic link the selected packs' hooks lay on this launch, spelled as
// each hook spells it: Path is `<home>/<from>` and Target the string its os.Symlink writes.
//
// THE TARGETS ARE THE HOOKS' OWN COMPUTATIONS, restated, because packhooks.go is not this
// file's to change: shared_credentials and shared_directory link `from` to its pack's declared
// shared dir by a relative path (linkIntoSharedDir), and per_jail_history links it to an
// absolute per-workspace file beside it (isolateHistoryFile). A hook that lays no link here
// yields none: unshare_directory, a shared_credentials hook on a credential-view launch
// (skipsForCredentialView), a per_jail_history hook with no YOLO_HOST_DIR, and a declaration the
// hook itself refuses. TestPackHookLinksAreTheLinksTheHooksLay runs the real hooks and fails
// when the two disagree.
func packHookLinks(e *Env, packs []*packload.Pack) []DarwinHomeLink {
	var out []DarwinHomeLink
	for _, p := range packs {
		for _, h := range p.Decl.HookContributions() {
			if h.File == "" {
				continue
			}
			link := filepath.Join(e.Home, filepath.FromSlash(h.File))
			var target string
			switch h.Name {
			case HookSharedCredentials, HookSharedDirectory:
				if h.SharedDir == "" || !declaresSharedDir(p, h.SharedDir) {
					continue
				}
				n := sharedTreeNode
				if h.Name == HookSharedCredentials {
					if e.skipsForCredentialView(h) {
						continue
					}
					n = sharedFileNode
				}
				shared := n.sharedPath(filepath.Join(e.Home, filepath.FromSlash(h.SharedDir)), h.File)
				rel, err := filepath.Rel(filepath.Dir(link), shared)
				if err != nil {
					continue
				}
				target = rel
			case HookPerJailHistory:
				hostDir := e.Getenv("YOLO_HOST_DIR")
				if hostDir == "" {
					continue
				}
				target = filepath.Join("jail-history", sha256Hex(hostDir)[:12]+filepath.Ext(h.File))
			default:
				continue
			}
			out = append(out, DarwinHomeLink{Path: link, Target: target})
		}
	}
	return out
}

// LinkedSidecarError is the refusal of a symbolic link where the layout lays a directory of its
// own in the workspace (linkedSidecarPaths). Both the layout step and the overlay step return
// it, because every boot step runs after one fails, and the overlay must not deliver through
// the link the layout refused.
type LinkedSidecarError struct {
	// Links are the linked paths, in the order the layout walks them.
	Links []string
}

func (e *LinkedSidecarError) Error() string {
	var b strings.Builder
	n := len(e.Links)
	fmt.Fprintf(&b, "yolo cannot set up this workspace's home folder: %d %s in the workspace "+
		"%s a link, where yolo needs a real folder.\n", n,
		plural(n, "path", "paths"), plural(n, "is", "are"))
	b.WriteString("yolo does not write through a link it did not make. Writing there would put " +
		"the agent's files wherever the link points, outside the sandbox's protection.\n")
	for _, p := range e.Links {
		if target, err := os.Readlink(p); err == nil {
			fmt.Fprintf(&b, "  %s -> %s\n", p, target)
		} else {
			fmt.Fprintf(&b, "  %s\n", p)
		}
	}
	b.WriteString("Nothing here is removed for you. Move what you want to keep out of the " +
		"directory each link points at, then remove the LINK, which leaves that directory " +
		"alone; yolo recreates the directory on the next launch:\n")
	for _, p := range e.Links {
		fmt.Fprintf(&b, "  sudo rm %s\n", shquote.Quote(p))
	}
	return strings.TrimRight(b.String(), "\n")
}

// ensureLayoutSymlink makes path a symlink to target, and reports whether a real file or
// directory was sitting there instead.
//
// A real file or directory is NEVER removed: that is OQ-HT2's no-migration ruling as code.
// A symlink pointing somewhere else IS replaced — it is a layout yolo wrote, and the
// sidecar it names moved.
//
// It RETURNS the occupancy rather than appending to a caller's slice, because the caller
// is the only thing that knows which TIER the path is in, and that decides the remedy
// (see Apply).
func ensureLayoutSymlink(path, target string) (occupied bool, err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	if cur, err := os.Readlink(path); err == nil {
		if cur == target {
			return false, nil
		}
		if err := os.Remove(path); err != nil {
			return false, err
		}
	} else if _, lerr := os.Lstat(path); lerr == nil {
		return true, nil
	}
	return false, os.Symlink(target, path)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// InstallDarwinHomeLayout is the boot-path entry: derive from this Env and the staged packs,
// then apply. A launch that named no sidecar lays nothing (see DarwinHomeSidecarEnv).
//
// The cache relocations' links are laid in the same step (InstallDarwinCacheRelocations): they
// are the account home's own, machine tier, and like the layout's they must exist before
// anything writes through ~/.cache. Both halves run, and a refusal from either is reported with
// the other's, so one launch names everything to fix.
func InstallDarwinHomeLayout(e *Env, packs []*packload.Pack) error {
	if err := darwinWorkspaceHomeProblem(e); err != nil {
		return err
	}
	l, ok := darwinHomeLayoutFor(e, packs)
	if !ok {
		return nil
	}
	err := errors.Join(l.Apply(), InstallDarwinCacheRelocations(e))
	// The shared package caches' links, after the layout made the directories they sit in. Never
	// a refusal: an alias that cannot be laid leaves the sandbox its own copy (OQ-BF11).
	InstallDarwinCacheAliases(e)
	return err
}

// --- package-cache aliases in the run-as-you mode (MMP-D12, OQ-BF11) -------------------------

// DarwinCacheAliasesEnv names a run-as-you session's shared package caches to the native
// bootstrap: a JSON object of link path to resolved host cache (DarwinCacheAliasesWire), each of
// which the bootstrap lays as a link (InstallDarwinCacheAliases). The launcher decided each one
// (internal/hostcas) and the session profile opens each target (macosuser.CacheAliasAllow).
// ABSENT MEANS NONE: a launch that aliases nothing removes every alias link an earlier one laid.
const DarwinCacheAliasesEnv = "YOLO_DARWIN_CACHE_ALIASES"

// darwinCacheAliasManifest is the file in each root (HOME, the machine root) recording the alias
// links the bootstrap laid there, root-relative link to target.
const darwinCacheAliasManifest = ".yolo-cache-aliases.json"

// DarwinCacheAliasesWire is the variable's value for m, link to target: JSON, keys sorted.
func DarwinCacheAliasesWire(m map[string]string) string {
	b, _ := json.Marshal(m) // a map[string]string always marshals; encoding/json sorts the keys
	return string(b)
}

// InstallDarwinCacheAliases lays each alias DarwinCacheAliasesEnv names and removes each one an
// earlier launch laid that this one does not, in a run-as-you session only (HOME is the sidecar).
//
// A link may sit only under HOME or the machine root: a machine-tier store's copy is physically
// in the machine root, because ~/.cache and ~/Library/Caches link there (hostcas.Store's
// DarwinMachineTier). Every write is made beneath an os.Root on that root, so a link planted in
// the agent-writable tree is never followed out of it. An existing link is replaced, an EMPTY
// directory is replaced by the link, and anything else (a warm private copy that appeared after
// the launcher looked) is left alone and named.
//
// BEST EFFORT, never a refusal: each failure is a warning and leaves the sandbox its own copy,
// which is OQ-BF11's direction for every alias failure.
func InstallDarwinCacheAliases(e *Env) {
	if !darwinHomeIsSidecar(e) {
		return
	}
	want := map[string]string{}
	if wire := strings.TrimSpace(e.Getenv(DarwinCacheAliasesEnv)); wire != "" {
		if err := json.Unmarshal([]byte(wire), &want); err != nil {
			e.warn(fmt.Sprintf("Warning: yolo could not share your host's package caches with the "+
				"sandbox this launch (%v), so the sandbox uses its own copies. This is a yolo bug. "+
				"Report it with this message: %s", err, IssuesURL))
			return
		}
	}
	roots := []string{filepath.Clean(e.Home)}
	if machine := e.Getenv(DarwinMachineHomeEnv); machine != "" {
		roots = append(roots, filepath.Clean(machine))
	}
	byRoot := map[string]map[string]string{}
	for link, target := range want {
		root, rel := aliasRoot(roots, link)
		if root == "" || !filepath.IsAbs(target) || filepath.Clean(target) != target {
			e.warn(fmt.Sprintf("package caches: the alias %s -> %s is not a link under the sandbox's "+
				"HOME or machine root to an absolute target; it was not laid", link, target))
			continue
		}
		if byRoot[root] == nil {
			byRoot[root] = map[string]string{}
		}
		byRoot[root][rel] = target
	}
	for _, root := range roots {
		for _, w := range layCacheAliasesUnder(root, byRoot[root]) {
			e.warn("package caches: " + w + "; the sandbox keeps its own copy")
		}
	}
}

// aliasRoot is the root of roots that link is strictly under, and link relative to it.
func aliasRoot(roots []string, link string) (string, string) {
	if !filepath.IsAbs(link) || filepath.Clean(link) != link {
		return "", ""
	}
	for _, r := range roots {
		if rel, ok := strings.CutPrefix(link, r+string(filepath.Separator)); ok && rel != darwinCacheAliasManifest {
			return r, rel
		}
	}
	return "", ""
}

// layCacheAliasesUnder lays want (root-relative link to target) beneath root and sweeps what the
// root's manifest records and want lacks, returning one warning per alias it could not handle.
func layCacheAliasesUnder(root string, want map[string]string) []string {
	var warns []string
	fi, err := os.Lstat(root)
	if err != nil || !fi.IsDir() {
		if len(want) > 0 {
			warns = append(warns, fmt.Sprintf("%s is not a directory, so no alias was laid in it", root))
		}
		return warns
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return append(warns, fmt.Sprintf("opening %s: %v", root, err))
	}
	defer r.Close()
	for rel, target := range readAliasManifest(r) {
		if _, still := want[rel]; still {
			continue
		}
		if got, err := r.Readlink(rel); err == nil && got == target {
			if err := r.Remove(rel); err != nil {
				warns = append(warns, fmt.Sprintf("removing the alias %s: %v", filepath.Join(root, rel), err))
			}
		}
	}
	laid := map[string]string{}
	rels := make([]string, 0, len(want))
	for rel := range want {
		rels = append(rels, rel)
	}
	sort.Strings(rels)
	for _, rel := range rels {
		target := want[rel]
		p := filepath.Join(root, rel)
		if err := r.MkdirAll(filepath.Dir(rel), 0o755); err != nil {
			warns = append(warns, fmt.Sprintf("making the directory for %s: %v", p, err))
			continue
		}
		if got, err := r.Readlink(rel); err == nil {
			if got != target {
				if err := r.Remove(rel); err != nil {
					warns = append(warns, fmt.Sprintf("replacing the link %s: %v", p, err))
					continue
				}
				if err := r.Symlink(target, rel); err != nil {
					warns = append(warns, fmt.Sprintf("linking %s to %s: %v", p, target, err))
					continue
				}
			}
			laid[rel] = target
			continue
		}
		if st, err := r.Lstat(rel); err == nil {
			// An empty directory is the sandbox's own copy with nothing in it: the link replaces
			// it. Anything else holds bytes yolo does not move (OQ-HT2).
			if st.IsDir() && rel == npmCacheAliasRel && retireNpmCache(r, rel) {
				// npm's _cacache is content-addressed, disposable cache data: it moved
				// aside to a name prune reclaims by age, and the alias takes its place.
			} else if !st.IsDir() || r.Remove(rel) != nil {
				warns = append(warns, fmt.Sprintf("%s already holds the sandbox's own %s copy, so it was "+
					"not replaced by a link to %s; move what you want to keep and remove it to share the host's", p,
					filepath.Base(rel), target))
				continue
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			warns = append(warns, fmt.Sprintf("reading %s: %v", p, err))
			continue
		}
		if err := r.Symlink(target, rel); err != nil {
			warns = append(warns, fmt.Sprintf("linking %s to %s: %v", p, target, err))
			continue
		}
		laid[rel] = target
	}
	if err := writeAliasManifest(r, laid); err != nil {
		warns = append(warns, fmt.Sprintf("recording the aliases laid in %s: %v", root, err))
	}
	return warns
}

// npmCacheAliasRel is the one alias whose warm private copy a launch retires instead of keeping.
const npmCacheAliasRel = ".npm/_cacache"

// retireNpmCache moves the non-empty directory rel aside to a sibling named
// paths.RetiredNpmCachePrefix + unix seconds, which `yolo prune` reclaims by age. It reports
// whether rel is now free for the link.
func retireNpmCache(r *os.Root, rel string) bool {
	retired := filepath.Join(filepath.Dir(rel), paths.RetiredNpmCachePrefix+strconv.FormatInt(time.Now().Unix(), 10))
	if _, err := r.Lstat(retired); err == nil {
		retired += "-" + strconv.Itoa(os.Getpid())
	}
	return r.Rename(rel, retired) == nil
}

// readAliasManifest reads the alias links an earlier launch laid under r, or none, the way
// readCacheRelocationManifest reads its own: never through a link, size-capped.
func readAliasManifest(r *os.Root) map[string]string {
	f, err := r.OpenFile(darwinCacheAliasManifest, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() || fi.Size() > 1<<20 {
		return nil
	}
	var m map[string]string
	if err := json.NewDecoder(f).Decode(&m); err != nil {
		return nil
	}
	return m
}

// writeAliasManifest records laid by rename, or removes the manifest when nothing is laid.
func writeAliasManifest(r *os.Root, laid map[string]string) error {
	if len(laid) == 0 {
		if err := r.Remove(darwinCacheAliasManifest); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	tmp := darwinCacheAliasManifest + ".new"
	_ = r.Remove(tmp)
	if err := r.WriteFile(tmp, []byte(DarwinCacheAliasesWire(laid)+"\n"), 0o644); err != nil {
		return err
	}
	return r.Rename(tmp, darwinCacheAliasManifest)
}

// --- cache_relocations (docs/reference/cache-relocation.md) ------------------------------------

// DarwinCacheRelocationsEnv names the user's cache relocations to the native bootstrap: a JSON
// object of ~/.cache subdir to resolved target (DarwinCacheRelocationsWire), each of which the
// bootstrap lays as a link at <home>/.cache/<subdir>. ABSENT MEANS NONE, and is not "leave them
// alone": a launch that relocates nothing removes every link an earlier launch laid
// (InstallDarwinCacheRelocations), so a relocation dropped from the config stops on the next
// launch, as an unmounted bind would.
const DarwinCacheRelocationsEnv = "YOLO_DARWIN_CACHE_RELOCATIONS"

// darwinCacheRelocationManifest is the file in <home>/.cache recording the links the bootstrap
// laid, subdir to target, which is how the next launch knows which links are yolo's to remove.
const darwinCacheRelocationManifest = ".yolo-cache-relocations.json"

// DarwinCacheRelocationsWire is the variable's value for m, subdir to target: JSON, keys sorted.
func DarwinCacheRelocationsWire(m map[string]string) string {
	b, _ := json.Marshal(m) // a map[string]string always marshals; encoding/json sorts the keys
	return string(b)
}

// ParseDarwinCacheRelocations reads the variable's value back; "" is none.
func ParseDarwinCacheRelocations(wire string) (map[string]string, error) {
	out := map[string]string{}
	if strings.TrimSpace(wire) == "" {
		return out, nil
	}
	if err := json.Unmarshal([]byte(wire), &out); err != nil {
		return nil, fmt.Errorf("%s is not a JSON object of cache subdir to target: %w",
			DarwinCacheRelocationsEnv, err)
	}
	return out, nil
}

// cacheSubdirOK is the validator's rule for a relocation key (config.checkCacheRelocationSubdir),
// re-checked here because the key names a path this unconfined step writes: one path segment.
func cacheSubdirOK(sub string) bool {
	return sub != "" && sub != "." && sub != ".." && !strings.ContainsAny(sub, `/\`) &&
		sub != darwinCacheRelocationManifest
}

// InstallDarwinCacheRelocations lays <home>/.cache/<subdir> → target for every relocation this
// Env names (DarwinCacheRelocationsEnv), and removes each link the manifest says an earlier
// launch laid for a subdir no longer relocated, while it still points where that launch laid it.
//
// IT RUNS AS THE SANDBOX ACCOUNT, OUTSIDE SEATBELT, and ~/.cache is writable by every session's
// sandbox, so nothing here follows a link somebody else laid:
//
//   - ~/.cache must be a REAL directory (it is made when absent) on a launch that relocates
//     something. A link there is then refused, naming `sudo rm` of the link and nothing below
//     it: laid through, the relocations' links would land wherever it points. A launch that
//     relocates nothing ignores a ~/.cache that is not a real directory, and reads nothing
//     through it.
//   - Every write is made beneath an os.Root on ~/.cache, opened after the check and compared
//     with it, so a swap between the two is refused rather than followed.
//   - A link at a relocation's path is REPLACED (it is a name, and the profile names the target,
//     so whoever laid it gained nothing by it); a REAL directory or file there is never removed,
//     moved or merged (OQ-HT2's no-migration rule, as the layout applies it): the step refuses
//     and names the copy into the target and the removal, which the user runs.
//   - The manifest is read without following a link and written by rename; one that cannot be
//     read is treated as empty, which can only leave an old link in place, never remove one
//     yolo did not lay.
func InstallDarwinCacheRelocations(e *Env) error {
	want, err := ParseDarwinCacheRelocations(e.Getenv(DarwinCacheRelocationsEnv))
	if err != nil {
		return err
	}
	cache, self := darwinRelocationCacheDir(e)
	fi, err := os.Lstat(cache)
	// NOTHING TO LAY, NO OPINION ABOUT ~/.cache: a launch that relocates nothing is never refused
	// for what ~/.cache is, since any session's sandbox may make it a link or a file, and a
	// refusal here would stop every later launch of every workspace. Only a REAL directory can
	// hold links an earlier launch laid, so only one is swept; no manifest is read through a link.
	if len(want) == 0 && (err != nil || !fi.IsDir()) {
		return nil
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err := os.Mkdir(cache, 0o755); err != nil {
			return err
		}
	case err != nil:
		return err
	case fi.Mode()&os.ModeSymlink != 0:
		target, _ := os.Readlink(cache)
		return fmt.Errorf("cache_relocations: %s is a link yolo did not make (it points to %s). "+
			"yolo needs a real folder there, so it set up no cache relocation.\nRemove the link "+
			"(the place it points to is not touched), then run yolo again:\n  %s%s",
			cache, target, sudoUnless(self), shquote.Quote(cache))
	case !fi.IsDir():
		return fmt.Errorf("cache_relocations: %s is not a directory. Move what you want to keep, "+
			"then remove it:\n  %s%s", cache, sudoUnless(self), shquote.Quote(cache))
	}
	root, err := os.OpenRoot(cache)
	if err != nil {
		return err
	}
	defer root.Close()
	if opened, err := root.Stat("."); err != nil {
		return err
	} else if now, err := os.Lstat(cache); err != nil || !os.SameFile(opened, now) {
		return fmt.Errorf("cache_relocations: %s changed while yolo was opening it, so yolo set up no cache "+
			"relocation. Run yolo again", cache)
	}

	// Remove what an earlier launch laid and this one does not, while it is still that link.
	for sub, target := range readCacheRelocationManifest(root) {
		if _, still := want[sub]; still || !cacheSubdirOK(sub) {
			continue // a subdir still relocated is re-laid below, to whatever target it has now
		}
		if got, err := root.Readlink(sub); err == nil && got == target {
			if err := root.Remove(sub); err != nil {
				return fmt.Errorf("cache_relocations: removing the link ~/.cache/%s yolo laid: %w", sub, err)
			}
		}
	}

	var occupied []string
	keep := map[string]string{}
	subs := make([]string, 0, len(want))
	for sub := range want {
		subs = append(subs, sub)
	}
	sort.Strings(subs)
	for _, sub := range subs {
		target := want[sub]
		if !cacheSubdirOK(sub) || !filepath.IsAbs(target) {
			return fmt.Errorf("cache_relocations: the entry %q = %q is not valid. Its name must be one "+
				"folder under ~/.cache, and its target must be an absolute path. Fix it with `yolo "+
				"config set cache_relocations.%s <absolute path> --user`, or remove it with `yolo "+
				"config unset cache_relocations.%s --user`", sub, target, sub, sub)
		}
		got, rerr := root.Readlink(sub)
		switch {
		case rerr == nil && got == target:
		case rerr == nil:
			if err := root.Remove(sub); err != nil {
				return fmt.Errorf("cache_relocations: replacing the link ~/.cache/%s: %w", sub, err)
			}
			if err := root.Symlink(target, sub); err != nil {
				return fmt.Errorf("cache_relocations: linking ~/.cache/%s to %s: %w", sub, target, err)
			}
		default:
			if _, err := root.Lstat(sub); err == nil {
				occupied = append(occupied, sub)
				continue
			} else if !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			if err := root.Symlink(target, sub); err != nil {
				return fmt.Errorf("cache_relocations: linking ~/.cache/%s to %s: %w", sub, target, err)
			}
		}
		keep[sub] = target
	}
	if err := writeCacheRelocationManifest(root, keep); err != nil {
		return fmt.Errorf("cache_relocations: recording the links laid in ~/.cache: %w", err)
	}
	if len(occupied) > 0 {
		return occupiedCacheError(cache, want, occupied, self)
	}
	return nil
}

// darwinRelocationCacheDir is the REAL directory the relocations' links are laid in, and whether
// the session runs as you. The account layout's is the account home's own ~/.cache. The
// run-as-you layout's ~/.cache is itself a link into the machine root (DeriveDarwinWorkspaceHome),
// so its relocations are laid in the directory that link names, <machine root>/.cache: one per
// Mac, as the account home's is, and the place every workspace's ~/.cache resolves to. Laid
// through HOME instead, the step would refuse the layout's own link as one "yolo did not lay".
func darwinRelocationCacheDir(e *Env) (string, bool) {
	if darwinHomeIsSidecar(e) {
		if machine := e.Getenv(DarwinMachineHomeEnv); machine != "" {
			return filepath.Join(machine, ".cache"), true
		}
	}
	return filepath.Join(e.Home, ".cache"), false
}

// sudoUnless is the removal prefix a remedy names: "sudo rm " for a path the sandbox account
// owns, "rm " for one a run-as-you session made, which is yours.
func sudoUnless(self bool) string {
	if self {
		return "rm "
	}
	return "sudo rm "
}

// readCacheRelocationManifest reads the links an earlier launch laid, or none: a manifest that is
// absent, not a regular file, or not the JSON this step writes is read as empty.
func readCacheRelocationManifest(root *os.Root) map[string]string {
	f, err := root.OpenFile(darwinCacheRelocationManifest, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() || fi.Size() > 1<<20 {
		return nil
	}
	var m map[string]string
	if err := json.NewDecoder(f).Decode(&m); err != nil {
		return nil
	}
	return m
}

// writeCacheRelocationManifest records laid, by rename over the old manifest, or removes the
// manifest when nothing is laid.
func writeCacheRelocationManifest(root *os.Root, laid map[string]string) error {
	if len(laid) == 0 {
		if err := root.Remove(darwinCacheRelocationManifest); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	tmp := darwinCacheRelocationManifest + ".new"
	_ = root.Remove(tmp)
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write([]byte(DarwinCacheRelocationsWire(laid) + "\n")); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return root.Rename(tmp, darwinCacheRelocationManifest)
}

// occupiedCacheError is the refusal for a real directory or file where a relocation's link
// belongs: what an earlier launch's agent cached there before the relocation was configured.
// Nothing is moved for the user (OQ-HT2); the remedy copies what they want to keep into the
// target, as THEM, so every copy inherits the target's access entries, then removes the old
// directory, which only sudo can when it is the sandbox account's (a run-as-you session's is yours).
func occupiedCacheError(cache string, want map[string]string, occupied []string, self bool) error {
	var b strings.Builder
	n := len(occupied)
	fmt.Fprintf(&b, "cache_relocations: %d %s real %s where yolo needs to put a link. yolo does not "+
		"move %s for you. Each holds what the sandbox cached there before the relocation was "+
		"configured.\n", n, plural(n, "folder in the sandbox's cache is a", "folders in the sandbox's cache are"),
		plural(n, "folder", "folders"), plural(n, "it", "them"))
	for _, sub := range occupied {
		p := filepath.Join(cache, sub)
		fmt.Fprintf(&b, "  %s (relocated to %s)\n", p, want[sub])
	}
	b.WriteString("To keep what one holds, copy it into its target as yourself, so every copy " +
		"inherits the target's access, then remove it; to discard it, run the removal alone:\n")
	for _, sub := range occupied {
		p := filepath.Join(cache, sub)
		fmt.Fprintf(&b, "  cp -R %s %s\n", shquote.Quote(p+"/."), shquote.Quote(want[sub]+"/"))
		fmt.Fprintf(&b, "  %s-rf %s\n", sudoUnless(self), shquote.Quote(p))
	}
	b.WriteString("Then run yolo again.\n")
	return errors.New(strings.TrimRight(b.String(), "\n"))
}

// darwinHomeLayoutFor derives this Env's layout from the staged packs, and reports false when
// the launcher named no sidecar. The ONE derivation both boot steps use — the layout step lays
// it, and the overlay step follows only the links it names (InstallHomeOverlay) — so the two
// cannot disagree about which links are yolo's.
//
// The user's home-root host_files destinations come from YOLO_HOST_FILES, the wire the
// launcher already hands the bootstrap for the host_files step. An undecodable wire adds
// none: the host_files step reports that wire itself, fatally, and a layout guessing at it
// would lay links nothing then writes.
func darwinHomeLayoutFor(e *Env, packs []*packload.Pack) (DarwinHomeLayout, bool) {
	sidecar := e.Getenv(DarwinHomeSidecarEnv)
	if sidecar == "" {
		return DarwinHomeLayout{Home: e.Home}, false
	}
	var l DarwinHomeLayout
	if darwinHomeIsSidecar(e) {
		// Run as you (MMP-D5): HOME is the sidecar, state is real dirs in it, and the
		// machine root and shared store are named by the launcher.
		l = DeriveDarwinWorkspaceHome(DarwinHomes{
			Home:    e.Home,
			Machine: e.Getenv(DarwinMachineHomeEnv),
			Shared:  e.Getenv(DarwinSharedHomeEnv),
		}, packload.WritableDirs(packs), packload.SharedDirs(packs))
	} else {
		l = DeriveDarwinHomeLayout(e.Home, sidecar,
			packload.WritableDirs(packs), packload.SharedDirs(packs))
	}
	l = l.WithLiveProgramsLink(e.Getenv(DarwinLiveProgramsDirEnv))
	entries, _ := config.UnmarshalHostFiles(e.Getenv("YOLO_HOST_FILES"))
	return l.WithHostFileRedirects(entries, packs), true
}

// WithLiveProgramsLink returns the layout with ~/.yolo/bin/live linked to the host-owned
// live-programs dir (LPU-D4), so a `yolo pack upgrade` binary outranks the staged launchers on
// PATH. An empty dir adds nothing.
func (l DarwinHomeLayout) WithLiveProgramsLink(dir string) DarwinHomeLayout {
	if dir == "" {
		return l
	}
	l.Links = append(l.Links, DarwinHomeLink{Path: filepath.Join(l.Home, ".yolo", "bin", "live"), Target: dir})
	return l
}

// WithHostFileRedirects returns the layout with one HostFileRedirect for each entry podman's
// home skeleton gives a symlink (config.HostFileStagingSymlink: a home-root FILE outside
// every writable root of this pack selection), to the SAME relative target the skeleton lays
// (config.HostFileEntry.SymlinkTarget). One deciding call and one target for both backends,
// so `~/.npmrc` is per-workspace on both or on neither (paths.HomeFileRedirects states the
// same rule for core's three files). packs are the launch's selected packs, the ones the
// launcher's staging decision read.
//
// THE ONE EXCEPTION is a file this bootstrap itself writes by path on every launch,
// DarwinLoginRCFiles: it stays a real account-home file, as before this layout linked any
// host_files entry (HT-D12).
//
// A layout with no sidecar gains nothing: an install capture's staging home has no workspace
// tier for the link to resolve into (DarwinHomeSidecarEnv).
func (l DarwinHomeLayout) WithHostFileRedirects(entries []config.HostFileEntry, packs []*packload.Pack) DarwinHomeLayout {
	if l.Sidecar == "" {
		return l
	}
	l.HostFileRedirects = nil
	l.HostFileDirLinks = nil
	ownWrites := DarwinLoginRCFiles()
	accountHome := filepath.Clean(l.Home) != filepath.Clean(l.Sidecar)
	topSeen := map[string]bool{}
	var tops []string
	for _, entry := range entries {
		switch entry.StagingFor(packs) {
		case config.HostFileStagingSymlink:
			if slices.Contains(ownWrites, entry.Path) {
				continue
			}
			l.HostFileRedirects = append(l.HostFileRedirects, DarwinHomeLink{
				Path:   filepath.Join(l.Home, filepath.FromSlash(entry.Path)),
				Target: filepath.FromSlash(entry.SymlinkTarget()),
			})
		case config.HostFileStagingWritableDir:
			if !accountHome {
				continue
			}
			top, _, _ := strings.Cut(filepath.ToSlash(entry.Path), "/")
			if top == "" || top == "." || top == ".." || topSeen[top] {
				continue
			}
			topSeen[top] = true
			tops = append(tops, top)
		}
	}
	slices.Sort(tops)
	for _, top := range tops {
		target := filepath.Join(l.Sidecar, "writable-home", top)
		if !slices.Contains(l.Dirs, target) {
			l.Dirs = append(l.Dirs, target)
		}
		l.HostFileDirLinks = append(l.HostFileDirLinks, DarwinHomeLink{
			Path:   filepath.Join(l.Home, top),
			Target: target,
		})
	}
	return l
}

// DarwinLoginRCFiles are the home-root files the macos-user bootstrap writes BY PATH on every
// launch, WriteLoginRC's three login rc files, which config validation reserves for no
// backend. WithHostFileRedirects lays no host_files link at one of them, and that is what
// keeps every workspace bootable: a link laid there by the one workspace that declares the
// entry is left by every other launch (P2), and WriteLoginRC's write followed it into the
// sidecar of whichever workspace launched next, where `.config/yolo-home` need not exist —
// a fatal ENOENT in a workspace that declared nothing (macos-user-home-tiers.md HT-D12).
//
// The host_files step refuses an entry naming one of them (hostFileDestination, HT-D13): that
// write would replace it before any shell read it.
//
// ⚠ WriteLoginRC (darwin.go) still spells the three names itself;
// TestDarwinLoginRCFilesAreTheFilesWriteLoginRCWrites runs it and fails when the two differ.
func DarwinLoginRCFiles() []string { return []string{".zprofile", ".zshrc", ".bash_profile"} }

// DarwinSidecar returns this Env's workspace sidecar (<workspace>/.yolo/home), or "" when
// the launcher named none.
//
// "" is the honest answer to "which per-workspace directory backs this home", not a
// degraded one: the container's answer is a set of bind mounts rather than a path this
// process can name, and an install capture's throwaway staging home genuinely has no
// workspace tier. A generator that needs a per-workspace FILE asks this and falls back to
// the spelling its own backend already uses (the bootstrap script's own path is the worked
// example, DarwinBootstrapScriptPath).
func (e *Env) DarwinSidecar() string { return e.Getenv(DarwinHomeSidecarEnv) }
