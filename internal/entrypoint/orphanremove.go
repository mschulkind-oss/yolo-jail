package entrypoint

// orphanremove.go is OQ-PD4's REMOVAL half — the clause the catalog left unbuilt:
// "removal happens only on an explicit act; autoprune exists as an option, default off"
// (docs/reference/program-delivery/receipts-and-removal.md).
//
// THE CANDIDATE SET IS THE BYTES, NEVER A RECORD, and that is the one design decision this
// file exists to make. The system already had a removal loop keyed on a record — the LSP
// bootstrap's `~/.yolo-installed-lsps` sentinel, which uninstalled exactly the entries it
// wrote until it was deleted with the LSP recipe table
// (docs/reference/mcp-configuration.md#oq-lsp1) — and §10 step four measured what that costs: pyright, typescript and
// typescript-language-server were installed in this jail from a since-unconfigured
// `lsp_servers` with their sentinel record LOST, so the loop that exists to remove them
// could not see them and never will. MEASURED again 2026-09-04 from inside this jail: the
// sentinel is one byte (a newline), those three packages are still under the npm prefix, and
// $GOPATH/bin still holds gopls and mcp-language-server from the same vanished declaration.
// An act whose input is InstalledOrphans — everything installed, minus everything declared —
// removes all five without consulting any record at all. A record-less orphan is therefore
// not a special case here; it is the ordinary case, and a record would only ever have been
// able to hide one.
//
// IT IS TWO FUNCTIONS BECAUSE THE PLAN IS PART OF THE CONTRACT. PlanOrphanRemovals resolves
// every path the act would unlink and measures the bytes; ApplyOrphanRemovals unlinks
// exactly the paths in the plan and nothing else. A caller that prints the plan and stops is
// the dry run, and it is the DEFAULT on both surfaces (`yolo programs remove` without
// --apply, and a boot with the option off). Nothing here decides on its own to delete
// something the plan did not name.

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// OrphanAutopruneEnv turns the boot's catalog into a boot that also REMOVES. It is emitted
// by a host launcher only when the user's own config asks for it (config.ProgramsAutoprune):
// the container's on the podman argv (internal/cli/run's assembleRunCmd), and macos-user's on
// the bootstrap argv of a LAUNCH (macosuser.BuildRunPlanWithDaemons; a capture never carries
// it). So an absent variable — an older launcher, a config that never mentions it — means
// OFF, which is the ruled default and also the safe reading of every one of those cases. Neither
// boot takes it from a file composed from env_sources (launcherContractKey), so a dotenv file a
// workspace lists cannot turn it on.
const OrphanAutopruneEnv = "YOLO_PROGRAMS_AUTOPRUNE"

// orphanAutopruneEnv is OrphanAutopruneEnv under the spelling this package reads it by.
const orphanAutopruneEnv = OrphanAutopruneEnv

// autoprunePrefix heads the act's boot lines. It is deliberately NOT catalogPrefix: a line
// that says bytes were DELETED must not be skimmable as one of the informational lines
// above it.
const autoprunePrefix = "Note: yolo is "

// OrphanRemoval is one planned removal: the orphan, every path unlinking it takes, and the
// bytes that reclaims. Err is filled by ApplyOrphanRemovals and is nil in a plan.
type OrphanRemoval struct {
	// Orphan is what this removal is about.
	Orphan Orphan
	// Paths are the absolute paths to unlink, in order. More than one only for an npm
	// package: its directory, the global-bin symlinks that point into it, and the scope
	// directory it leaves empty behind it.
	Paths []string
	// Bytes is the disk this reclaims, measured before the act — a recursive sum for a
	// directory, st_size for a file, zero for a symlink. Best effort: an unreadable
	// subtree contributes what could be read rather than failing the plan, because a
	// number that is low by one unreadable directory is still the number a reader needs
	// to decide, and refusing to plan a removal because its size is uncertain would make
	// the act unusable on exactly the trees worth removing.
	Bytes int64
	// Err is the failure that stopped this removal, or nil. A failure is per-removal: one
	// unwritable orphan must not abandon the others.
	Err error
}

// PlanOrphanRemovals resolves what removing each orphan would unlink, and how much that
// reclaims. It reads the filesystem and changes nothing.
//
// THE PLAN IS THE ANNOUNCEMENT. A removal act must be able to say what it will remove before
// it removes it, and "the orphan's path" is not that sentence for the npm class: uninstalling
// pyright leaves `$NPM_CONFIG_PREFIX/bin/pyright` and `…/bin/pyright-langserver` dangling at
// the FRONT of the jail's PATH (BootPath puts the npm prefix second), where a broken symlink
// is a command that fails with a confusing error rather than one that is absent. So the
// symlinks are part of the plan, named in it, and removed by it.
func PlanOrphanRemovals(e *Env, orphans []Orphan) []OrphanRemoval {
	fsys := e.orphanFiles()
	out := make([]OrphanRemoval, 0, len(orphans))
	for _, o := range orphans {
		r := OrphanRemoval{Orphan: o, Paths: []string{o.Path}, Bytes: pathBytesIn(fsys, o.Path)}
		if o.Class == OrphanNpm {
			r.Paths = append(r.Paths, npmBinLinksInto(e, o.Path)...)
			if scope := emptiedScopeDir(fsys, o.Path); scope != "" {
				r.Paths = append(r.Paths, scope)
			}
		}
		out = append(out, r)
	}
	return out
}

// ApplyOrphanRemovals unlinks every path in the plan, in plan order, and returns the same
// removals with Err filled in. It unlinks on the plain filesystem: its caller is
// `yolo programs remove`, which runs as the agent, inside the sandbox on macos-user. The boot's
// own act (autopruneOrphans) unlinks through the Env's orphan filesystem instead.
//
// os.RemoveAll, and it is the right verb for all three classes: an npm package is a
// directory, a native installer's program is usually a file but `mcp-wrappers` proves a
// directory lands there too, and an already-absent path is not an error (RemoveAll's
// contract), which is what makes the act idempotent when two callers race or when a plan is
// applied twice.
//
// A FAILURE IS PER-REMOVAL, and the loop does not stop. The one thing that reliably makes
// this fail is a read-only mount, and on the boot path that is a whole CLASS of orphan (the
// `:ro` `/home/agent` base home) rather than a one-off: abandoning the remaining removals
// there would make the option's behaviour depend on the alphabetical position of the first
// unwritable entry.
func ApplyOrphanRemovals(plan []OrphanRemoval) []OrphanRemoval {
	return applyOrphanRemovals(hostOrphanFS{}, plan)
}

// applyOrphanRemovals is ApplyOrphanRemovals unlinking through fsys.
func applyOrphanRemovals(fsys orphanFS, plan []OrphanRemoval) []OrphanRemoval {
	for i := range plan {
		for _, p := range plan[i].Paths {
			if err := fsys.RemoveAll(p); err != nil {
				plan[i].Err = err
				break
			}
		}
	}
	return plan
}

// autopruneOrphans is the boot's caller for the act, and it is OFF unless the option says
// otherwise.
//
// IT ANNOUNCES BEFORE IT ACTS, on the terminal (e.warn) rather than the boot log: the
// option's whole risk is that it deletes something the user still wanted, and a record of
// that in a file nobody opens is not a record anyone can act on. The lines name the path and
// the bytes, so a user who turned this on and regrets it can see exactly what went.
//
// It is deliberately the SAME two functions the explicit act calls, with one ruled
// exclusion (OQ-PD20 in docs/reference/program-delivery/rulings.md): OrphanGoBin ($GOPATH/bin) stays
// in InstalledOrphans and explicit `yolo programs remove [--apply]`, and is filtered out
// here so programs.autoprune never deletes user-installed `go install` binaries at boot.
func autopruneOrphans(e *Env, orphans []Orphan) {
	if !autopruneEnabled(e) || len(orphans) == 0 {
		return
	}
	prunable := make([]Orphan, 0, len(orphans))
	for _, o := range orphans {
		if o.Class == OrphanGoBin {
			continue
		}
		prunable = append(prunable, o)
	}
	if len(prunable) == 0 {
		return
	}
	plan := PlanOrphanRemovals(e, prunable)
	e.warn(autoprunePrefix + "removing " +
		countWord(len(plan), "orphan") + " (" + RenderSize(planBytes(plan)) + ") because programs.autoprune is on.")
	for _, r := range plan {
		e.warn(autoprunePrefix + "removing " + r.Orphan.Display + " (" +
			RenderSize(r.Bytes) + "): " + strings.Join(r.Paths, " "))
	}
	for _, r := range applyOrphanRemovals(e.orphanFiles(), plan) {
		if r.Err != nil {
			e.warn("Warning: yolo could not remove " + r.Orphan.Display + ": " +
				r.Err.Error())
		}
	}
}

// autopruneEnabled reads the option.
//
// The vocabulary is wider than the "1" the launcher emits because this variable is also the
// only way to turn the act on by hand (a nested launch, a test, a user debugging), and a
// knob that silently ignores `true` is a knob that reads as broken. Everything else —
// absent, empty, "0", "false", a typo — is OFF: the default is the safe one in every case
// this cannot interpret.
func autopruneEnabled(e *Env) bool {
	switch strings.ToLower(strings.TrimSpace(e.Getenv(orphanAutopruneEnv))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// npmBinLinksInto returns every entry of $NPM_CONFIG_PREFIX/bin that is a SYMLINK resolving
// inside pkgDir.
//
// SYMLINKS ONLY, and the restriction is the safety property: npm links a package's bins into
// this directory, so a symlink pointing into the package is unambiguously that package's,
// while a regular file there was put there by something else and is nobody's to delete. The
// target is resolved against the bin directory rather than the process's cwd (npm writes
// them relative, `../lib/node_modules/…`), and an absolute target is used as-is.
func npmBinLinksInto(e *Env, pkgDir string) []string {
	fsys := e.orphanFiles()
	binDir := filepath.Join(e.NpmPrefix, "bin")
	entries, err := fsys.ReadDir(binDir)
	if err != nil {
		return nil
	}
	prefix := pkgDir + string(filepath.Separator)
	var out []string
	for _, ent := range entries {
		if ent.Type()&fs.ModeSymlink == 0 {
			continue
		}
		link := filepath.Join(binDir, ent.Name())
		target, err := fsys.Readlink(link)
		if err != nil {
			continue
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(binDir, target)
		}
		if target == pkgDir || strings.HasPrefix(filepath.Clean(target), prefix) {
			out = append(out, link)
		}
	}
	return out
}

// emptiedScopeDir returns the `@scope` directory that removing pkgDir would leave empty, or
// "" when there is none.
//
// A scope is a DIRECTORY, not a package (installedNpmPackages' rule, from the other side),
// so removing `@github/copilot` leaves `@github` behind holding nothing. The catalog cannot
// see it — a scope with no children yields no entries — so nothing would ever report it and
// nothing would ever remove it. It is named in the plan rather than swept afterwards,
// because the act unlinks what the plan says and nothing else.
func emptiedScopeDir(fsys orphanFS, pkgDir string) string {
	scope := filepath.Dir(pkgDir)
	if !strings.HasPrefix(filepath.Base(scope), "@") {
		return ""
	}
	entries, err := fsys.ReadDir(scope)
	if err != nil {
		return ""
	}
	for _, ent := range entries {
		if filepath.Join(scope, ent.Name()) != pkgDir {
			return ""
		}
	}
	return scope
}

// pathBytes sums the regular-file bytes under path: st_size for a file, a recursive walk for
// a directory, zero for a symlink or anything else.
//
// SYMLINKS ARE NOT FOLLOWED, in the walk or at the root. A global-bin symlink into a package
// would otherwise count that package's bytes a second time, and a link out of the home would
// count a file this act is not going to remove.
func pathBytes(path string) int64 { return pathBytesIn(hostOrphanFS{}, path) }

// pathBytesIn is pathBytes measured through fsys, which is how the plan measures.
func pathBytesIn(fsys orphanFS, path string) int64 {
	fi, err := fsys.Lstat(path)
	if err != nil {
		return 0
	}
	if fi.Mode().IsRegular() {
		return fi.Size()
	}
	if !fi.IsDir() {
		return 0
	}
	var total int64
	_ = fsys.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			// EVERY walk error is swallowed, permission and otherwise: an unreadable
			// subtree contributes nothing and does not abort the walk. See
			// OrphanRemoval.Bytes for why a low number beats no number — and note that
			// the act itself is about to try removing this tree anyway, so a measurement
			// that refused to finish would only withhold the number, never the removal.
			return nil
		}
		if d.Type().IsRegular() {
			if info, ierr := d.Info(); ierr == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}

// planBytes totals a plan.
func planBytes(plan []OrphanRemoval) int64 {
	var total int64
	for _, r := range plan {
		total += r.Bytes
	}
	return total
}

// countWord renders "1 orphan" / "3 orphans" so the announcement reads as a sentence.
func countWord(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return itoa(int64(n)) + " " + word + "s"
}

// orphanFS is the filesystem the orphan finders read and the removal act unlinks through, in
// the absolute paths an Orphan carries. Two implementations: hostOrphanFS, the plain
// filesystem, for every caller that runs as the agent (the container boot, `yolo programs`), and
// confinedOrphanFS (catalog.go), for the macos-user bootstrap, which runs OUTSIDE the sandbox.
type orphanFS interface {
	ReadDir(name string) ([]fs.DirEntry, error)
	Stat(name string) (fs.FileInfo, error)
	Lstat(name string) (fs.FileInfo, error)
	Readlink(name string) (string, error)
	RemoveAll(name string) error
	WalkDir(name string, fn fs.WalkDirFunc) error
}

// orphanFiles is this Env's orphan filesystem: the one a boot step installed, or the plain one.
func (e *Env) orphanFiles() orphanFS {
	if e.orphanFS != nil {
		return e.orphanFS
	}
	return hostOrphanFS{}
}

// hostOrphanFS is the plain filesystem, path for path.
type hostOrphanFS struct{}

func (hostOrphanFS) ReadDir(name string) ([]fs.DirEntry, error) { return os.ReadDir(name) }
func (hostOrphanFS) Stat(name string) (fs.FileInfo, error)      { return os.Stat(name) }
func (hostOrphanFS) Lstat(name string) (fs.FileInfo, error)     { return os.Lstat(name) }
func (hostOrphanFS) Readlink(name string) (string, error)       { return os.Readlink(name) }
func (hostOrphanFS) RemoveAll(name string) error                { return os.RemoveAll(name) }
func (hostOrphanFS) WalkDir(name string, fn fs.WalkDirFunc) error {
	return filepath.WalkDir(name, fn)
}
