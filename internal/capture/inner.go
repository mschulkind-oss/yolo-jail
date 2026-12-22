// inner.go is the CAPTURE DRIVER — the process that actually runs a vendor installer and
// turns what it left behind into a tree the store can admit. It is `yolo internal
// capture-run`, and it is the reason install-capture needs an inner half at all.
//
// # Why this runs INSIDE
//
// The obvious design is a host-side before/after diff of the per-workspace bind dirs, and it
// cannot work: the boot writes into those same surfaces before any installer does (bootstrap
// npm packages, the config-gated LSP servers, the generated `yolo-bin` scripts). A host that
// snapshotted before launch would file yolo's own output as the vendor's, and one that
// snapshotted after launch would have to know when the boot finished. So the baseline is
// walked HERE, after boot and immediately before the installer runs, which is the only moment
// at which "everything present is not the installer's" is true.
//
// That also makes the driver backend-neutral in the strongest sense: it is a process with a
// HOME, a scratch directory and an argv. It knows nothing about podman, Apple Container or
// Seatbelt, which matters most for Apple Container — that backend has no per-directory binds
// at all (`appleContainerBaseMounts` puts the whole workspace state at /home/agent in ONE rw
// bind), so there is no bind whose contents could BE the delta. The baseline walk is what
// makes that backend work, and it costs the other two nothing.
//
// # Why the out path is an argument
//
// It is passed in, never read from the environment, for the reason `entrypoint.receiptsFile`
// spells out: YOLO_WORKSPACE is a HOST-side launcher input that does not exist inside a live
// container, and macos-user execs under `env -i`. HOME is the deliberate exception — a
// process's own home is exactly the thing that IS set in all three places, and "a process
// with a HOME" is the whole contract.
package capture

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// Options configures one capture run.
type Options struct {
	// Context cancels artifact-owned descendants, or the explicit-context legacy
	// installer process group. Nil is background.
	Context context.Context
	// Artifacts narrows capture to selected program output paths. Nil retains the
	// established installer delta route. It never broadens the outer jail seal.
	Artifacts []string
	// Home is the HOME whose surfaces are captured, and the HOME the installer runs
	// under. On the container backends this is /home/agent; on macos-user it is the
	// throwaway staging home, which is why Manifest.Home records it.
	Home string
	// Out is the ENTRY-SHAPED scratch directory the capture is built in: this call fills
	// TreeDir(Out) and writes ManifestPath(Out). It is what Store.Stage returns, so the
	// admit that follows is a rename inside the store.
	Out string
	// Command is the installer argv, run verbatim. A non-zero exit is a failed capture:
	// half an install is worse than none, and the store must never be handed one.
	Command []string
	// Env is the installer's environment. Nil inherits this process's, with HOME forced
	// to Home — the common case, since the driver is already running in the jail whose
	// home it is capturing.
	Env []string
	// Surfaces are the home-relative roots to walk. Nil is paths.InstalledProgramSurfaces(), which is
	// what every caller wants; the field exists so a test can prove the surface set is
	// what makes the delta what it is.
	Surfaces []paths.HomeSurface
	// SurfaceRoot is a SECOND PATH TO THE SAME DIRECTORIES: a dir holding each surface
	// under its Subtree name (paths.HomeSurface.Subtree), which the driver walks and
	// moves through INSTEAD OF <Home>/<HomeRel>. Empty means "reach them through Home",
	// which is what macos-user and the unit tests want.
	//
	// IT EXISTS FOR ONE REASON: rename(2) compares the MOUNT. On podman each surface is
	// its own bind (`-v <ws>/.yolo/home/local:/home/agent/.local`), so a scratch dir
	// anywhere outside a surface is a different mount from every one of them and the
	// whole delta takes the copy path — 1.2 GB of copy for claude, which is the cost this
	// subsystem exists to delete. But the host side of those binds are ordinary sibling
	// directories inside the WORKSPACE, which is itself one bind: reached as
	// /workspace/.yolo/home/local, `.local` is on the same mount as /workspace/out, and
	// the move is a rename again. MEASURED in this jail 2026-09-04, both directions.
	//
	// It changes only the path the driver TOUCHES. Manifest paths stay home-relative and
	// Manifest.Home stays the real HOME, because the tree is materialized into a home and
	// the capture-time home is what an absolute reference would have to be rewritten
	// from. Nothing about what a capture MEANS depends on which door the driver used.
	//
	// IT IS CHECKED, NOT TRUSTED (surfaceDoor). A surface is reached through
	// <SurfaceRoot>/<Subtree> only when that is provably the directory <Home>/<HomeRel> is,
	// and through the home otherwise. The host passes the same root on every container
	// backend, and only podman's layout makes it true: Apple Container binds
	// <ws>/.yolo/home WHOLE at the home, so `.local` there is <root>/.local and <root>/local
	// is a directory nothing creates. Trusted, that root walked an absent `.local`, and
	// every capture on that backend came back empty (MEASURED on a Mac 2026-10-02,
	// docs/research/macos-backend-performance.md §8). Through the home, the walk sees what
	// the installer wrote and the move copies across the mount, which Result.Copied reports.
	SurfaceRoot string
	// Excludes are home-relative, slash-separated subtrees the delta never contains, no
	// matter what the installer did to them. Nil is DefaultExcludes(); an explicit empty
	// slice excludes nothing.
	Excludes []string
	// ScanContentRefs asks for the FULL absolute-reference scan: every regular file in the
	// captured tree is read looking for Home in its bytes, on top of the symlink targets
	// the manifest walk sees for free. It is what lets Manifest.Relocatable be true.
	//
	// OFF BY DEFAULT because it costs a read pass over the whole delta — 1.2 GB for claude,
	// measured 2026-09-03. Both host acts ask for it: macos-user's capture runs against a
	// throwaway staging home whose path is not the final home path (program-delivery.md
	// §6.3), and a container capture's entry is materialized by the host agent floor into the
	// floor's own prefix as well as into a jail's /home/agent (host-agent-environment.md
	// OQ-HP3). Without it an unrecorded reference materializes as a dead path, which is why
	// Materialize refuses a move without it.
	ScanContentRefs bool
	// Stdout and Stderr receive the installer's output. Nil discards it.
	Stdout io.Writer
	Stderr io.Writer
	// EndProcessGroup runs the installer in a process group of its own and ENDS THAT GROUP when the
	// installer exits, whatever its result: SIGTERM, up to processGroupGrace for it to go, then
	// SIGKILL. A child the installer left running — a package manager's helper, a node process of a
	// build line that failed — is then gone before the driver returns, rather than outliving the act
	// that started it. The sealed macos-user build act asks for it (pi-extensions.md PPX-D49), whose
	// guest pack tree is kept while any process of the sandbox account it started is alive. The
	// driver runs as that account, so the group is signalled as that account, through the one run-as
	// rule that started it. A child that put itself in a session of its own (setsid) is not in the
	// group, and is not ended.
	EndProcessGroup bool
	// StatusFile, when set, is where the installer's own exit status is written the moment it exits
	// (WriteInstallerStatus), before the delta is moved or described. A caller reading the driver's
	// exit alone cannot tell an installer that failed from a driver that failed after a successful
	// one, and sees 1 for every installer's failure; this record says which, and the installer's
	// real status (ReadInstallerStatus). Written whatever the installer's result; absent when the
	// driver failed before the installer ran.
	StatusFile string
}

// processGroupGrace is how long EndProcessGroup waits for the installer's group to go on SIGTERM
// before it sends SIGKILL; a variable so a test can shorten it.
var processGroupGrace = 2 * time.Second

// Result reports what one capture produced. Artifact mode copies each changed leaf
// from pinned descriptors into the private tree, leaving source cleanup to its
// throwaway runtime; legacy mode retains its rename/EXDEV optimization.
type Result struct {
	// Manifest is the delta manifest, already written to ManifestPath(Out).
	Manifest *Manifest
	// Tree is TreeDir(Out) — the argument Store.Admit takes.
	Tree string
	// Renamed and Copied count the TOP-LEVEL delta paths moved into the tree (a whole new
	// directory is one of them, not one per file inside it).
	//
	// Copied is the number that were not on the same MOUNT as the tree and had to be
	// duplicated instead. Artifact mode instead counts copied changed leaves and
	// performs no source rename. The legacy cost is reported rather than swallowed because a copy is the
	// exact cost this subsystem exists to delete — 1.2 GB of it for claude, measured
	// 2026-09-03 — and a caller that sees it can move its scratch dir instead of paying
	// it on every capture forever.
	Renamed int
	Copied  int
}

// Run performs one capture: walk a baseline of the surfaces, run the installer, move
// everything it added or changed into TreeDir(Out), and write the manifest beside it.
//
// Legacy delta is MOVED, not copied — the capture home is throwaway, and a copy of a
// gigabyte-scale install is the cost the store exists to avoid. See Result.Copied for the
// one case where it cannot be.
func Run(opts Options) (*Result, error) {
	d, err := newDriver(opts)
	if err != nil {
		return nil, err
	}
	if opts.Artifacts != nil {
		if err := d.pinArtifactHome(); err != nil {
			return nil, err
		}
		defer d.artifactHome.Close()
	}
	// A CAPTURE THAT FAILS STILL HANDS BACK WHAT IT LEFT. The delta move normally carries the
	// installer's files out of the surfaces and into the store's out tree, which the success path
	// below gives to the store's owner; a failure before or during it leaves them where the
	// installer wrote them — in a surface an archive owned by a subordinate uid, which the store's
	// owner cannot unlink and which would stop the next capture at Store.Stage (ownership.go).
	// Best-effort: the failure is already being reported, and the surfaces are the throwaway home.
	ok := false
	defer func() {
		if ok {
			return
		}
		_ = d.giveToStoreOwner(d.opts.Out)
		if opts.Artifacts != nil {
			return
		} // Artifact transfer copies from pinned descriptors; never chown source paths on failure.
		for _, s := range d.surfaces {
			_ = d.giveToStoreOwner(d.surfacePath(s))
		}
	}()
	baseline, err := d.walk()
	if err != nil {
		return nil, fmt.Errorf("capture baseline: %w", err)
	}
	ierr := d.install()
	if opts.StatusFile != "" {
		// Best-effort: a capture that succeeds needs no record, and a reader with none says only
		// that the driver failed.
		_ = WriteInstallerStatus(opts.StatusFile, InstallerExitStatus(ierr))
	}
	if ierr != nil {
		return nil, ierr
	}
	res := &Result{Tree: d.tree}
	if err := d.moveDelta(baseline, res); err != nil {
		return nil, fmt.Errorf("capture delta: %w", err)
	}
	// THE STORE OWNER'S TREE (ownership.go): what a root installer left owned by an archive's
	// uid is handed to whoever owns the store, or that user's admit cannot freeze it. Before
	// the manifest reads the tree's modes, which root's chown can change.
	if err := d.giveToStoreOwner(d.opts.Out); err != nil {
		return nil, err
	}
	entries, refs, err := describeTree(d.tree, d.home)
	if err != nil {
		return nil, fmt.Errorf("capture manifest: %w", err)
	}
	// THE RELOCATION RECORD. The symlink half above is free; this half is a read pass over
	// the delta, so it runs only when the caller says the tree will be materialized
	// somewhere other than the home it was captured in. Both halves feed one sorted list —
	// a rewrite reads AbsoluteRefs, not two lists it has to merge.
	scan := RefScanSymlinks
	var blockers []string
	if opts.ScanContentRefs {
		scan = RefScanFull
		contentRefs, found, serr := scanContentRefs(d.tree, d.home)
		if serr != nil {
			return nil, fmt.Errorf("capture absolute references: %w", serr)
		}
		refs = append(refs, contentRefs...)
		sort.Slice(refs, func(i, j int) bool {
			if refs[i].Path != refs[j].Path {
				return refs[i].Path < refs[j].Path
			}
			return refs[i].Kind < refs[j].Kind
		})
		blockers = found
	}
	relocatable, why := decideRelocatable(scan, blockers)
	m := &Manifest{
		Schema:         ManifestSchema,
		Home:           d.home,
		Platform:       Platform(),
		Surfaces:       d.surfaceRels(),
		Excluded:       d.excludes,
		Entries:        entries,
		AbsoluteRefs:   refs,
		RefScan:        scan,
		Relocatable:    relocatable,
		NotRelocatable: why,
	}
	if m.Excluded == nil {
		m.Excluded = []string{}
	}
	if m.Entries == nil {
		m.Entries = []ManifestEntry{}
	}
	if m.AbsoluteRefs == nil {
		m.AbsoluteRefs = []AbsoluteRef{}
	}
	if opts.Artifacts != nil {
		if err := ValidateArtifacts(m, opts.Artifacts); err != nil {
			return nil, err
		}
	}
	if err := WriteManifest(d.opts.Out, m); err != nil {
		return nil, err
	}
	res.Manifest = m
	if res.Copied > 0 && d.opts.Stderr != nil && opts.Artifacts == nil {
		fmt.Fprintf(d.opts.Stderr, "yolo capture: %d of %d delta paths had to be COPIED into %s "+
			"rather than renamed — the scratch dir is on a different MOUNT from the capture "+
			"surfaces, so every capture pays for the bytes twice\n",
			res.Copied, res.Copied+res.Renamed, d.tree)
	}
	ok = true
	return res, nil
}

// Platform is the capture platform: "<GOOS>/<GOARCH>" of the process doing the capturing.
//
// Read HERE and nowhere else, because here is inside the jail. A host-side yolo asking the
// same question on macOS would answer "darwin/arm64" for a capture that ran in a Linux
// container — the one wrong answer that looks right.
func Platform() string { return runtime.GOOS + "/" + runtime.GOARCH }

// DefaultExcludes is the home-relative subtree list a capture never contains:
// yolo's OWN state dir.
//
// `~/.local/share/yolo-jail` is inside the `.local` capture surface, so anything yolo
// writes there between the baseline walk and the end of the installer is a delta path by
// construction — the receipts file the installer's own launcher appends to is the obvious
// one, and a boot step that finishes late is the one nobody would predict. Filing it as the
// vendor's would put yolo's state into every workspace that materializes the entry, under a
// key that says the vendor put it there.
//
// It is an EXCLUSION rather than a narrower surface set because the surface set is shared
// with prune (paths.InstalledProgramSurfaces) and means "where installed programs live" — which
// `.local` is, state dir and all. Two subsystems reading one list, one of them subtracting
// a subtree it owns, is the honest shape.
//
// The jail daemons' log dir is excluded for the same reason: a capture jail boots like any
// jail, its supervised daemons log into `.local/state/yolo-jail-daemons` while the installer
// runs, and an entry carrying those logs hands every jail that materializes it the capture
// jail's log in place of its own (MEASURED 2026-10-01, docs/reference/install-capture.md).
func DefaultExcludes() []string {
	return []string{paths.GlobalStorageRel(), paths.JailDaemonLogsRel()}
}

// driver is one capture's resolved inputs.
type driver struct {
	artifactHome *os.File
	opts         Options
	home         string
	tree         string
	surfaces     []paths.HomeSurface
	excludes     []string
	// doors is the path each surface is walked and moved through, keyed by HomeRel, decided
	// once before the baseline (surfaceDoor) so the walk, the move and the parents' modes all
	// use the same one.
	doors map[string]string
	// owner is who the output is handed to when this driver runs as root (ownership.go): the
	// owner of the scratch dir the host act made, read before the driver creates anything in it.
	// hasOwner is false where the platform reports no owner, and nothing is handed over.
	owner    fileOwner
	hasOwner bool
}

func newDriver(opts Options) (*driver, error) {
	if opts.Home == "" {
		return nil, errors.New("capture: no HOME to capture (pass --home, or run with HOME set)")
	}
	if !filepath.IsAbs(opts.Home) {
		return nil, fmt.Errorf("capture: home %q must be an absolute path", opts.Home)
	}
	if fi, err := os.Stat(opts.Home); err != nil {
		return nil, fmt.Errorf("capture: home %s: %w", opts.Home, err)
	} else if !fi.IsDir() {
		return nil, fmt.Errorf("capture: home %s is not a directory", opts.Home)
	}
	if opts.Out == "" {
		return nil, errors.New("capture: no output directory (pass --out)")
	}
	if !filepath.IsAbs(opts.Out) {
		return nil, fmt.Errorf("capture: out %q must be an absolute path", opts.Out)
	}
	if len(opts.Command) == 0 {
		return nil, errors.New("capture: no installer command (pass it after `--`)")
	}
	d := &driver{
		opts:     opts,
		home:     filepath.Clean(opts.Home),
		tree:     TreeDir(opts.Out),
		surfaces: opts.Surfaces,
	}
	if opts.Artifacts != nil {
		if opts.Surfaces != nil {
			return nil, errors.New("yolo could not capture this program: output paths and folder overrides cannot be used together. Name only output paths, then run it again")
		}
		var err error
		d.surfaces, err = artifactSurfaces(opts.Artifacts)
		if err != nil {
			return nil, err
		}
	} else if d.surfaces == nil {
		d.surfaces = paths.InstalledProgramSurfaces()
	}
	d.excludes = opts.Excludes
	if d.excludes == nil {
		d.excludes = DefaultExcludes()
	}
	if opts.SurfaceRoot != "" && !filepath.IsAbs(opts.SurfaceRoot) {
		return nil, fmt.Errorf("capture: surface root %q must be an absolute path", opts.SurfaceRoot)
	}
	d.doors = make(map[string]string, len(d.surfaces))
	for _, s := range d.surfaces {
		d.doors[s.HomeRel] = surfaceDoor(d.home, opts.SurfaceRoot, s)
	}
	// The scratch dir inside a capture surface would capture ITSELF, growing without
	// bound and filing yolo's own scratch as the vendor's install. Refused rather than
	// filtered: an out dir elsewhere is always available, and a filter would be a rule a
	// reader of the manifest could not see.
	//
	// BOTH DOORS ARE CHECKED, whichever one surfaceDoor chose. With a SurfaceRoot the same
	// directory can have two paths, and an out dir under the second one is just as
	// self-capturing as one under the first — it simply would not have looked it.
	for _, s := range d.surfaces {
		candidates := []string{filepath.Join(d.home, filepath.FromSlash(s.HomeRel))}
		if opts.SurfaceRoot != "" {
			candidates = append([]string{filepath.Join(opts.SurfaceRoot, filepath.FromSlash(s.Subtree))}, candidates...)
		}
		for _, c := range candidates {
			if within(c, filepath.Clean(opts.Out)) {
				return nil, fmt.Errorf("capture: out dir %s is inside the capture surface %s — "+
					"it would capture itself", opts.Out, c)
			}
		}
	}
	d.owner, d.hasOwner = outOwner(opts.Out)
	if err := os.MkdirAll(opts.Out, 0o755); err != nil {
		return nil, err
	}
	if ents, err := os.ReadDir(d.tree); err == nil && len(ents) > 0 {
		return nil, fmt.Errorf("yolo could not start this capture: %s is not empty, and two captures would mix there. "+
			"Capture into a new, empty folder", d.tree)
	} else if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if err := os.MkdirAll(d.tree, 0o755); err != nil {
		return nil, err
	}
	return d, nil
}

// giveToStoreOwner is fileOwner.giveTo for this driver's owner, when the platform reported one.
func (d *driver) giveToStoreOwner(path string) error {
	if !d.hasOwner {
		return nil
	}
	if err := d.owner.giveTo(path); err != nil {
		return fmt.Errorf("capture ownership: %w", err)
	}
	return nil
}

// surfaceRels is the home-relative spelling of the walked surfaces, in walk order.
func (d *driver) surfaceRels() []string {
	out := make([]string, 0, len(d.surfaces))
	for _, s := range d.surfaces {
		out = append(out, s.HomeRel)
	}
	return out
}

// surfacePath is the path this driver reaches one surface through: the door surfaceDoor chose
// for it before the baseline.
func (d *driver) surfacePath(s paths.HomeSurface) string {
	if door, ok := d.doors[s.HomeRel]; ok {
		return door
	}
	return surfaceDoor(d.home, d.opts.SurfaceRoot, s)
}

// surfaceDoor decides the path one surface is walked and moved through: <root>/<Subtree> when
// that is PROVABLY the directory <home>/<HomeRel> is, and <home>/<HomeRel> in every other case.
//
// This is the ONE place in the driver where paths.HomeSurface's two spellings are both used,
// and using both is the point: the Subtree name is the host side of podman's bind and the
// HomeRel name is the jail side, so a capture that walks one and reports the other is walking
// and reporting the same directory only when the two really are one directory. That is a fact
// about the BACKEND's mounts, which the driver cannot be told reliably — the host passes the same
// root to every container backend — so it is checked here instead:
//
//   - podman binds `<ws>/.yolo/home/local` at `~/.local`, so `<root>/local` and `~/.local` are one
//     directory on one filesystem, same device and inode, and the root is used: the move is a
//     rename (Options.SurfaceRoot).
//   - Apple Container binds `<ws>/.yolo/home` whole at the home (appleContainerBaseMounts), so
//     `~/.local` is `<root>/.local` and `<root>/local` does not exist. Even where a name agrees
//     (`go`), the guest reaches the two through different virtiofs mounts, which a Linux guest
//     gives different devices (INFERRED: each mount is its own superblock; not measured on a
//     Mac). The home is used, and the move copies across the mount: correct, and paid once per
//     program per machine.
//
// The proof is taken at the DEEPEST level both spellings exist, because a surface is often
// absent until its installer runs (`.codex/packages/standalone` before codex's): the pair of
// top directories (`codex` and `.codex`) is compared instead, and the rest of the path must then
// be spelled the same on both sides, since one directory has one set of child names. A level
// where only ONE side exists is a disproof, as is a door that is itself a symlink (WalkDir would
// record the link and descend into nothing). Anything that cannot be proved takes the home, the
// door the installer writes through, which can only cost a copy; a wrong door costs the capture.
func surfaceDoor(home, root string, s paths.HomeSurface) string {
	homeDoor := filepath.Join(home, filepath.FromSlash(s.HomeRel))
	if root == "" {
		return homeDoor
	}
	rootDoor := filepath.Join(root, filepath.FromSlash(s.Subtree))
	hc := strings.Split(filepath.ToSlash(s.HomeRel), "/")
	rc := strings.Split(filepath.ToSlash(s.Subtree), "/")
	if len(hc) != len(rc) {
		return homeDoor
	}
	dirAt := func(p string) (fs.FileInfo, bool) {
		fi, err := os.Stat(p)
		return fi, err == nil && fi.IsDir()
	}
	for k := len(hc); k >= 1; k-- {
		hi, hok := dirAt(filepath.Join(append([]string{home}, hc[:k]...)...))
		ri, rok := dirAt(filepath.Join(append([]string{root}, rc[:k]...)...))
		switch {
		case !hok && !rok:
			continue
		case hok != rok:
			return homeDoor
		}
		if !os.SameFile(hi, ri) || strings.Join(hc[k:], "/") != strings.Join(rc[k:], "/") {
			return homeDoor
		}
		if fi, err := os.Lstat(rootDoor); err == nil && !fi.IsDir() {
			return homeDoor
		}
		return rootDoor
	}
	return homeDoor
}

// abs maps a home-relative path to the filesystem path this driver touches it through.
//
// Without a SurfaceRoot it is exactly <Home>/<rel>, which is also the fallback for a rel
// under no surface at all — nothing reaches this with one, and answering "the home's copy"
// keeps the two configurations identical wherever the surface root is irrelevant.
func (d *driver) abs(rel string) string {
	if d.opts.SurfaceRoot != "" {
		for _, s := range d.surfaces {
			if rel == s.HomeRel || strings.HasPrefix(rel, s.HomeRel+"/") {
				return filepath.Join(d.surfacePath(s), filepath.FromSlash(strings.TrimPrefix(rel, s.HomeRel)))
			}
		}
	}
	return filepath.Join(d.home, filepath.FromSlash(rel))
}

// excluded reports whether a home-relative path is inside an excluded subtree — the path
// itself, or anything beneath it.
func (d *driver) excluded(rel string) bool {
	for _, ex := range d.excludes {
		if rel == ex || strings.HasPrefix(rel, ex+"/") {
			return true
		}
	}
	return false
}

// containsExcluded reports whether an excluded subtree lies BENEATH rel.
//
// It is what stops the whole-directory move from swallowing an exclusion. A directory the
// baseline never saw is moved in ONE rename — the optimization that makes a 1.2 GB version
// dir cost a syscall instead of a walk — and `.local/share` is exactly such a directory on a
// booted home, with `.local/share/yolo-jail` inside it. Moved whole, yolo's own state goes
// along and the per-path exclusion never gets a chance to run: the guard has to be on the
// decision to move, not only on the paths a descent reaches.
func (d *driver) containsExcluded(rel string) bool {
	for _, ex := range d.excludes {
		if strings.HasPrefix(ex, rel+"/") {
			return true
		}
	}
	return false
}

// node is what the baseline remembers about one path: enough to say "the installer touched
// this" without reading a byte of it.
//
// Content is deliberately NOT hashed. The baseline is walked while a human waits, over a home
// the boot has already filled, and hashing it would make the capture pay for the bytes it is
// trying not to copy. The cost is one blind spot, stated rather than hidden: an installer that
// rewrites an existing file to the SAME size and the SAME mode within the filesystem's mtime
// granularity is invisible to the delta. Installers write new paths; that is what makes this
// trade sound rather than merely cheap.
type node struct {
	kind  string
	perm  fs.FileMode
	size  int64
	mtime int64
}

type snapshot map[string]node

// walk records the current state of every capture surface, keyed by home-relative
// slash-separated path (the surface root included, so a surface the installer CREATES is
// itself detectable).
func (d *driver) walk() (snapshot, error) {
	if d.opts.Artifacts != nil {
		return d.artifactSnapshot()
	}
	snap := snapshot{}
	for _, s := range d.surfaces {
		root := d.surfacePath(s)
		if _, err := os.Lstat(root); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		err := filepath.WalkDir(root, func(p string, de fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			sub, rerr := filepath.Rel(root, p)
			if rerr != nil {
				return rerr
			}
			// Home-relative, ALWAYS — whichever door the walk came through. The
			// baseline is compared against a home-relative delta and recorded in a
			// home-relative manifest, so a snapshot keyed by the surface-root
			// spelling would match nothing.
			rel := path.Join(s.HomeRel, filepath.ToSlash(sub))
			if d.excluded(rel) {
				if de.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			info, ierr := de.Info()
			if ierr != nil {
				return ierr
			}
			snap[rel] = node{
				kind:  kindOf(de.Type()),
				perm:  info.Mode().Perm(),
				size:  info.Size(),
				mtime: info.ModTime().UnixNano(),
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return snap, nil
}

// install runs the installer under the capture HOME.
func (d *driver) install() error {
	ctx := d.opts.Context
	if ctx == nil {
		ctx = context.Background()
	}
	if d.opts.Artifacts != nil {
		return d.installArtifacts(ctx)
	}
	cmd := exec.CommandContext(ctx, d.opts.Command[0], d.opts.Command[1:]...) //nolint:gosec // the argv IS the input
	if d.opts.Context != nil || d.opts.Artifacts != nil || d.opts.EndProcessGroup {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error {
			if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
				if errors.Is(err, syscall.ESRCH) {
					return os.ErrProcessDone
				}
				return err
			}
			return nil
		}
		cmd.WaitDelay = time.Second
	}
	cmd.Dir = d.home
	cmd.Stdout = d.opts.Stdout
	cmd.Stderr = d.opts.Stderr
	cmd.Env = d.opts.Env
	if cmd.Env == nil {
		cmd.Env = envWithHome(os.Environ(), d.home)
	}
	if d.opts.Artifacts != nil {
		cmd.Env = programEnvironment(cmd.Env, d.home)
	}
	err := cmd.Run()
	if d.opts.EndProcessGroup && cmd.Process != nil {
		endProcessGroup(cmd.Process.Pid)
		// The installer exited 0 and only a child it left behind held its stdio open past WaitDelay:
		// that child is ended just now, and the installer itself succeeded.
		if errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil && cmd.ProcessState.Success() {
			err = nil
		}
	}
	if err != nil {
		return fmt.Errorf("capture: installer %s failed, so nothing was captured: %w",
			d.opts.Command[0], err)
	}
	return nil
}

// endProcessGroup ends every process left in the group pgid: SIGTERM, then up to processGroupGrace
// for the group to empty, then SIGKILL and a moment more. A group that is already empty is done.
func endProcessGroup(pgid int) {
	gone := func() bool { return errors.Is(syscall.Kill(-pgid, 0), syscall.ESRCH) }
	if err := syscall.Kill(-pgid, syscall.SIGTERM); errors.Is(err, syscall.ESRCH) {
		return
	}
	for deadline := time.Now().Add(processGroupGrace); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if gone() {
			return
		}
	}
	_ = syscall.Kill(-pgid, syscall.SIGKILL)
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline) && !gone(); {
		time.Sleep(20 * time.Millisecond)
	}
}

// envWithHome replaces HOME in an environment slice, appending it if absent.
func envWithHome(env []string, home string) []string {
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if strings.HasPrefix(kv, "HOME=") {
			continue
		}
		out = append(out, kv)
	}
	return append(out, "HOME="+home)
}

// moveDelta moves everything the installer added or changed into the tree.
//
// TOP-DOWN, and a directory absent from the baseline is moved WHOLE rather than descended
// into: everything beneath a new directory is new by construction, so one rename moves a
// version directory of thousands of files. That is the difference between a capture that
// costs a syscall and one that costs a walk of 1.2 GB.
//
// A surface ROOT is never moved whole even when it is new. On the container backends those
// roots are bind MOUNTPOINTS and renaming one fails EBUSY; descending into it captures the
// same content and cannot fail that way.
func (d *driver) moveDelta(baseline snapshot, res *Result) error {
	if d.opts.Artifacts != nil {
		return d.transferArtifacts(baseline, res)
	}
	for _, s := range d.surfaces {
		if _, err := os.Lstat(d.surfacePath(s)); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}
		if err := d.visit(filepath.ToSlash(s.HomeRel), baseline, res, true); err != nil {
			return err
		}
	}
	return nil
}

// visit decides one path's fate: move it, descend into it, or leave it as the baseline's.
func (d *driver) visit(rel string, baseline snapshot, res *Result, isSurfaceRoot bool) error {
	// EXCLUDED SUBTREES ARE NOT DELTA, whatever happened in them. The walk skipped this
	// path too, so without the skip here every excluded file would read as new.
	if d.excluded(rel) {
		return nil
	}
	src := d.abs(rel)
	info, err := os.Lstat(src)
	if err != nil {
		if os.IsNotExist(err) {
			return nil // the installer removed it between the walk and now
		}
		return err
	}
	now := node{
		kind:  kindOf(info.Mode().Type()),
		perm:  info.Mode().Perm(),
		size:  info.Size(),
		mtime: info.ModTime().UnixNano(),
	}
	was, had := baseline[rel]
	if now.kind == KindDir {
		if (!had || was.kind != KindDir) && !isSurfaceRoot && !d.containsExcluded(rel) {
			return d.move(rel, res)
		}
		ents, rerr := os.ReadDir(src)
		if rerr != nil {
			return rerr
		}
		names := make([]string, 0, len(ents))
		for _, e := range ents {
			names = append(names, e.Name())
		}
		sort.Strings(names)
		for _, n := range names {
			if verr := d.visit(path.Join(rel, n), baseline, res, false); verr != nil {
				return verr
			}
		}
		return nil
	}
	if had && was == now {
		return nil
	}
	return d.move(rel, res)
}

// move relocates one delta path into the tree, creating the ancestor directories it needs.
func (d *driver) move(rel string, res *Result) error {
	if err := d.ensureParents(rel); err != nil {
		return err
	}
	src := d.abs(rel)
	dst := filepath.Join(d.tree, filepath.FromSlash(rel))
	err := os.Rename(src, dst)
	if err == nil {
		res.Renamed++
		return nil
	}
	if !isCrossDevice(err) {
		return err
	}
	// Not the same MOUNT. Measured 2026-09-04 in this jail: two bind mounts of ONE btrfs
	// (identical st_dev) still fail rename with EXDEV, because the kernel compares the
	// MOUNT, not the device — so "same filesystem" is not the predicate, and st_dev is not
	// a usable pre-check. Copying is the only way through; Result.Copied is how the caller
	// learns it happened.
	if cerr := copyTree(src, dst); cerr != nil {
		return cerr
	}
	if rerr := os.RemoveAll(src); rerr != nil {
		return rerr
	}
	res.Copied++
	return nil
}

// ensureParents creates rel's ancestor directories inside the tree, each with the mode of the
// directory it mirrors in the home, so the captured tree is the home's shape and not 0755
// everywhere.
func (d *driver) ensureParents(rel string) error {
	parts := strings.Split(path.Dir(rel), "/")
	cur := ""
	for _, p := range parts {
		if p == "" || p == "." {
			continue
		}
		cur = path.Join(cur, p)
		dst := filepath.Join(d.tree, filepath.FromSlash(cur))
		if _, err := os.Lstat(dst); err == nil {
			continue
		}
		perm := fs.FileMode(0o755)
		if info, err := os.Lstat(d.abs(cur)); err == nil {
			perm = info.Mode().Perm()
		}
		if err := os.Mkdir(dst, perm); err != nil && !os.IsExist(err) {
			return err
		}
		// Mkdir's mode is masked by umask; the tree records the home's shape, not the
		// capture process's umask.
		if err := os.Chmod(dst, perm); err != nil {
			return err
		}
	}
	return nil
}

// copyTree duplicates src at dst, preserving directories, permission bits and SYMLINKS AS
// SYMLINKS (readlink + symlink, never followed — a captured install's links point at its own
// paths, and resolving them would inline whatever else is on the machine).
func copyTree(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		target, rerr := os.Readlink(src)
		if rerr != nil {
			return rerr
		}
		return os.Symlink(target, dst)
	case info.IsDir():
		if err := os.Mkdir(dst, info.Mode().Perm()); err != nil && !os.IsExist(err) {
			return err
		}
		if err := os.Chmod(dst, info.Mode().Perm()); err != nil {
			return err
		}
		ents, rerr := os.ReadDir(src)
		if rerr != nil {
			return rerr
		}
		for _, e := range ents {
			if cerr := copyTree(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); cerr != nil {
				return cerr
			}
		}
		return nil
	case !info.Mode().IsRegular():
		// A socket or fifo an installer left behind is not part of a package. Skipping
		// it is honest; recreating it would be a guess about what it was for.
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chmod(dst, info.Mode().Perm())
}

// isCrossDevice reports whether a rename failed because source and destination are on
// different MOUNTS (EXDEV) — which, on Linux, includes two bind mounts of one filesystem.
func isCrossDevice(err error) bool {
	var le *os.LinkError
	if errors.As(err, &le) {
		return errors.Is(le.Err, syscall.EXDEV)
	}
	return errors.Is(err, syscall.EXDEV)
}

// kindOf maps a file mode's type bits to a manifest kind.
func kindOf(t fs.FileMode) string {
	switch {
	case t&fs.ModeSymlink != 0:
		return KindSymlink
	case t.IsDir():
		return KindDir
	default:
		return KindFile
	}
}
