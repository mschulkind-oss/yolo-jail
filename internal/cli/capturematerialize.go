package cli

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/capturerecords"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
)

// capturematerialize.go is `yolo internal capture-materialize` — the IN-JAIL half of
// install-capture's second verb (docs/reference/install-capture.md, amended): put an
// already-captured install into this home instead of downloading it.
//
// # Who calls it, and from where
//
// The generated native launcher, from the top of its `_do_install`, before the download it
// otherwise performs (entrypoint's nativeLauncherTemplate). NOT a boot genStep, and that is
// a design constraint rather than an implementation convenience: §5.2 names *"you pay
// nothing for a tool you never invoke"* as the virtue any replacement for lazy install must
// keep, and a boot step would materialize every declared program into every jail whether or
// not anyone ran it. From the launcher, a workspace that never types `claude` never pays for
// claude's 1.2 GB.
//
// It is a SUBCOMMAND rather than shell in the template because the mechanism is a reflink
// ioctl. See capture.Materialize for why reflink and not the hardlink §6.3 originally named.
//
// # Hidden, like capture-run
//
// Same reason: nothing but the generated launcher should emit this argv. It writes a vendor's
// files into the home it is pointed at, which is correct from a launcher and is a way to
// clobber a home from anywhere else.
//
// # A miss is not an error, it is the fallback
//
// Every "no" — no store, no entry for this bin on this platform, a torn entry — exits
// non-zero after ONE line, and the launcher then downloads. install-capture.md's Blockers are
// explicit that making a capture mandatory for the installer class is a behaviour change
// nobody has ruled on: a first run on a machine with no capture must still work.

const captureMaterializeUsage = "usage: yolo internal capture-materialize --store=DIR --bin=NAME " +
	"[--key=KEY] [--verify-installed --program=PATH] [--produces=PATH] [--compatibility=IDENTITY] " +
	"[--home=DIR] [--declared=URL] [--receipts=PATH]"

// runCaptureMaterialize is the `yolo internal capture-materialize` entry.
func runCaptureMaterialize(args []string) int {
	// On the macos-user backend this runs as the sandbox account, whose ~/.local links into the
	// workspace's own sidecar (<ws>/.yolo/home/local). Judged by the process HOME, that link put
	// "yolo's own state directory" inside the workspace and refused every materialize receipt.
	// Judge by the account's boundary, as `yolo internal log-append` does (logsink.go).
	if darwinBootstrapIdentityRefusal() == nil {
		defer paths.GuardScopeUnder(darwinBootstrapBoundaryHome())()
	}
	var opts materializeArgs
	opts.home = os.Getenv("HOME")
	for _, a := range args {
		switch {
		case a == "--validate-only":
			opts.validateOnly = true
		case strings.HasPrefix(a, "--store="):
			opts.store = strings.TrimPrefix(a, "--store=")
		case strings.HasPrefix(a, "--bin="):
			opts.bin = strings.TrimPrefix(a, "--bin=")
		case strings.HasPrefix(a, "--program="):
			opts.programPath = strings.TrimPrefix(a, "--program=")
		case strings.HasPrefix(a, "--home="):
			opts.home = strings.TrimPrefix(a, "--home=")
		case strings.HasPrefix(a, "--declared="):
			opts.declared = strings.TrimPrefix(a, "--declared=")
		case strings.HasPrefix(a, "--receipts="):
			opts.receipts = strings.TrimPrefix(a, "--receipts=")
		case strings.HasPrefix(a, "--compatibility="):
			opts.compatibility = strings.TrimPrefix(a, "--compatibility=")
			if digest, err := hex.DecodeString(opts.compatibility); err != nil || len(digest) != 32 {
				fmt.Fprintln(os.Stderr, "capture-materialize: --compatibility must be a 64-character SHA-256 hex digest. Run the install again so yolo computes it.")
				return 2
			}
		case strings.HasPrefix(a, "--runtime="):
			opts.programRuntime = strings.TrimPrefix(a, "--runtime=")
		case strings.HasPrefix(a, "--node-path="):
			opts.nodePath = strings.TrimPrefix(a, "--node-path=")
		case strings.HasPrefix(a, "--node-floor="):
			opts.nodeFloor = strings.TrimPrefix(a, "--node-floor=")
		case a == "--verify-installed":
			opts.verifyInstalled = true
		case strings.HasPrefix(a, "--produces="):
			opts.produces = append(opts.produces, strings.TrimPrefix(a, "--produces="))
		case strings.HasPrefix(a, "--key="):
			opts.key = strings.TrimPrefix(a, "--key=")
		default:
			fmt.Fprintf(os.Stderr, "capture-materialize: unexpected argument %q\n%s\n",
				a, captureMaterializeUsage)
			return 2
		}
	}
	if opts.store == "" || opts.bin == "" || opts.home == "" || (opts.key != "" && opts.compatibility != "") {
		fmt.Fprintln(os.Stderr, captureMaterializeUsage)
		return 2
	}
	if opts.verifyInstalled && (opts.key == "" || opts.programPath == "") {
		fmt.Fprintln(os.Stderr, "capture-materialize: --verify-installed requires --key and --program")
		return 2
	}
	return materializeCapture(opts, os.Stderr)
}

// materializeArgs is one materialize request, parsed.
type materializeArgs struct {
	programRuntime, nodeFloor, nodePath, programPath string
	validateOnly, verifyInstalled                    bool
	produces                                         []string
	// compatibility, when set, requires the exact resolved ordinary input identity.
	compatibility string
	// store is the store root AS THIS PROCESS SEES IT — the in-jail mount point, not the
	// host path. Passed rather than derived: paths.CapturesDir() inside a jail names the
	// jail's own per-workspace home, which is not the machine store.
	store string
	// bin is the program the launcher is about to install.
	bin string
	// home is the destination HOME, always the launcher's own $HOME.
	home string
	// declared is the installer URL, copied into the receipt so the workspace log says
	// which declaration these bytes satisfy — the same field the installer receipt
	// carries, so the two are comparable.
	declared string
	// receipts is the workspace receipt log to append to. Empty writes none.
	receipts string
	// key, when set, is the ENTRY to materialize — a fork's build, decided on the host
	// (docs/reference/forked-programs-as-packs.md FP-D8) — instead of the one selection names for
	// bin. The entry must record a build of bin for this platform, or it is refused.
	key string
}

// materializeCapture is runCaptureMaterialize with its writer injected.
//
// Returns 0 only when the entry is fully in the home. Everything else is 1, after one line
// naming what happened — never a stack of diagnostics, because the caller's next act is to
// download and its own output is what the user is reading.
func materializeCapture(a materializeArgs, errw io.Writer) int {
	store := &capture.Store{Dir: a.store}
	platform := capture.Platform()
	if a.verifyInstalled {
		return verifyForkBuild(store, a, platform)
	}
	if a.key != "" {
		return materializeForkBuild(store, a, platform, errw)
	}
	entry, rec, err := resolveProgramCaptureFor(store, a.bin, platform, a.compatibility)
	if err != nil {
		fmt.Fprintf(errw, "  yolo: no saved copy of %s for %s (%v). Installing it the normal way.\n", a.bin, platform, err)
		return 1
	}
	ob, oerr := store.BeginRead(context.Background(), entry.Key, "materialize")
	if oerr != nil {
		fmt.Fprintf(errw, "  yolo: no saved copy of %s for %s (%v). Installing it the normal way.\n", a.bin, platform, oerr)
		return 1
	}
	defer func() { _ = ob.Release() }()
	if a.programRuntime != "" {
		var expected npmCaptureRuntime
		if err := json.Unmarshal([]byte(a.programRuntime), &expected); err != nil {
			fmt.Fprintln(errw, "prepared runtime is unreadable — retry a fresh launch")
			return 1
		}
		node, err := exec.LookPath("node")
		if a.nodePath != "" {
			node, err = a.nodePath, nil
		} else if a.nodeFloor != "" {
			node = entrypoint.ResolveNodeForFloor(a.nodeFloor)
			if node == "" {
				err = fmt.Errorf("the Node version a pack asks for is not installed")
			}
		}
		if err != nil {
			fmt.Fprintln(errw, "prepared runtime is unavailable — retry a fresh launch:", err)
			return 1
		}
		if a.nodeFloor == "" && a.nodePath != "" && !preparedNodeHasSameFilePATHBinding(node) {
			fmt.Fprintln(errw, "prepared Node cannot be bound to PATH — select a canonical absolute Node path in a directory without ':' whose node is the same executable, then retry a fresh launch")
			return 1
		}
		actual, err := observeNPMCaptureRuntime(context.Background(), a.home, node)
		if err != nil {
			fmt.Fprintf(errw, "prepared runtime observation failed (node=%q): %s — retry a fresh launch\n", node, termsafe.Visible(err.Error()))
			return 1
		}
		if actual != expected {
			fmt.Fprintf(errw, "prepared runtime differs from this consumer (fields: %s) — use the supported installer route or retry a fresh launch\n", strings.Join(npmCaptureRuntimeDifferences(expected, actual), ", "))
			return 1
		}
	}
	if a.validateOnly {
		if a.programRuntime == "" {
			fmt.Fprintln(errw, "prepared runtime is absent — retry a fresh launch")
			return 1
		}
		return 0
	}
	res, err := capture.Materialize(capture.MaterializeOptions{
		Entry:  entry,
		Home:   a.home,
		Stderr: errw,
		// Selection chose this entry by its record for this platform; the manifest may name the
		// platform the same bytes were captured for first (PlatformRecords).
		PlatformRecords: capturerecords.Read,
	})
	if err != nil {
		// LOUD, unlike a miss. A miss means the store had nothing to offer; this means it
		// had something and putting it in place went wrong, possibly halfway — the home
		// may now hold part of a program. The installer that runs next overwrites its own
		// paths, which is the recovery, but a human should see that it happened.
		fmt.Fprintf(errw, "  yolo: could not unpack saved copy %[1]s of %[2]s (%[3]v), so yolo is installing it the normal way.\n"+
			"  %[4]s may hold a half-unpacked copy, and the install replaces it.\n",
			entry.Key, a.bin, err, a.home)
		return 1
	}
	if a.receipts != "" {
		line := entrypoint.CaptureReceipt{
			Compatibility: rec.Compatibility,
			Bin:           a.bin,
			Declared:      a.declared,
			Key:           entry.Key,
			// From the RECORD receipt, not re-derived: the digest is of the canonical
			// manifest, and recomputing it here would mean walking the tree we just
			// spent the whole design avoiding walking.
			Digest: rec.Digest,
			Bytes:  res.Bytes,
			// THE ENTRY AS THIS PROCESS SEES IT — a jail path (/ctx/captures/entries/<key>),
			// where the `record` receipt beside the entry carries the host path. That is not
			// a discrepancy to fix: the two lines live in different files with different
			// scopes, and every path in <ws>/.yolo/receipts.jsonl is written by an in-jail
			// process and is a jail path (the launcher funnels write $HOME/.local/bin/<bin>).
			// A host path here would be the one string in that file a reader inside the jail
			// could not resolve. `resolved` — the store key — is the identity that crosses
			// both coordinate systems, which is why a reader keys on it and not on this.
			Path:     entry.Root,
			Platform: platform,
			Act:      entrypoint.ReceiptActMaterialize,
			Time:     time.Now(),
		}.Line()
		if err := entrypoint.AppendReceiptLine(a.receipts, line); err != nil {
			// A receipt RECORDS; it never gates (program-delivery.md §9 R1). The bytes
			// are in the home either way, and failing the materialize over its log
			// would send the launcher off to download what is already there.
			fmt.Fprintf(errw, "  yolo: (the record of this unpack could not be written: %v)\n", err)
		}
	}
	_ = store.RecordVerifiedUse(context.Background(), entry.Key)
	// A RELOCATED materialize says so, and names both homes. The files it rewrote are this
	// home's own bytes rather than the store's, and a program that misbehaves after a move
	// is one whose first suspect is the rewrite, so the line that would send a reader there
	// has to exist.
	if res.RelocatedFrom != "" {
		fmt.Fprintf(errw, "  (captured under %s: rewrote %d links and %d files to name %s)\n",
			res.RelocatedFrom, res.RewrittenLinks, res.Rewritten, a.home)
	}
	return 0
}

// preparedNodeHasSameFilePATHBinding checks the no-floor launcher's PATH binding.
// A renamed interpreter is valid when its directory's executable node is the
// same file, including symlinks and hardlinks; matching path strings is not enough.
// Reject lexical changes: filepath.Dir must not erase symlink/.. components
// that the launcher's parent substring would retain.
func preparedNodeHasSameFilePATHBinding(node string) bool {
	if !filepath.IsAbs(node) || filepath.Clean(node) != node || strings.ContainsRune(filepath.Dir(node), os.PathListSeparator) {
		return false
	}
	selected, err := os.Stat(node)
	if err != nil || !selected.Mode().IsRegular() || selected.Mode().Perm()&0o111 == 0 {
		return false
	}
	pathNode, err := os.Stat(filepath.Join(filepath.Dir(node), "node"))
	return err == nil && pathNode.Mode().IsRegular() && pathNode.Mode().Perm()&0o111 != 0 && os.SameFile(selected, pathNode)
}

// verifyForkBuild is the source launcher's warm-hit check. It deliberately writes nothing and
// says nothing: a mismatch makes the launcher rematerialize from the admitted artifact.
func verifyForkBuild(store *capture.Store, a materializeArgs, platform string) int {
	ob, err := store.BeginRead(context.Background(), a.key, "verify-fork")
	if err != nil {
		return 1
	}
	defer func() { _ = ob.Release() }()
	entry, err := store.Resolve(a.key)
	if err != nil {
		return 1
	}
	recs, err := capturerecords.Read(entry.Root)
	if err != nil {
		return 1
	}
	warmKeyStamp := readForkKeyStamp(a.home, a.bin) == a.key
	for _, rec := range recs {
		if rec.Source != "" && rec.Bin == a.bin && rec.Platform == platform {
			if capture.VerifyMaterializedWithOptions(capture.VerifyOptions{
				Entry:             entry,
				Home:              a.home,
				ProgramPath:       a.programPath,
				Produces:          a.produces,
				WarmKeyStampMatch: warmKeyStamp,
			}) == nil {
				_ = store.RecordVerifiedUse(context.Background(), entry.Key)
				return 0
			}
			return 1
		}
	}
	return 1
}

// materializeForkBuild is the --key mode: put the fork build the HOST decided on into this home
// (FP-D8 — the fork lock is in the user config directory, which no jail can read, so the host
// hands the key over). The key is checked against the entry's own `build` record: an entry that
// records another bin or another platform is refused, because a key the launcher was handed by
// mistake must not put some other program's bytes under this bin's name.
func materializeForkBuild(store *capture.Store, a materializeArgs, platform string, errw io.Writer) int {
	ob, err := store.BeginRead(context.Background(), a.key, "materialize-fork")
	if err != nil {
		fmt.Fprintf(errw, "  yolo: fork build %s for %s is not in the store: %v\n", a.key, a.bin, err)
		return 1
	}
	defer func() { _ = ob.Release() }()
	entry, err := store.Resolve(a.key)
	if err != nil {
		fmt.Fprintf(errw, "  yolo: fork build %s for %s is not in the store: %v\n", a.key, a.bin, err)
		return 1
	}
	var rec *capture.Record
	recs, _ := capturerecords.Read(entry.Root)
	for i := range recs {
		if recs[i].Source != "" && recs[i].Bin == a.bin && recs[i].Platform == platform {
			rec = &recs[i]
		}
	}
	if rec == nil {
		fmt.Fprintf(errw, "  yolo: store entry %s records no build of %s for %s — refusing to put it "+
			"in place of %s\n  %s\n", a.key, a.bin, platform, a.bin, forkBuildPlatformStep(a.bin, a.declared, platform))
		return 1
	}
	// PLATFORM IS A RECORD'S, not the entry's (capture.MaterializeOptions.PlatformRecords): the
	// record just found licenses this platform even when the manifest names the platform the same
	// bytes were admitted for first.
	res, err := capture.Materialize(capture.MaterializeOptions{Entry: entry, Home: a.home, Stderr: errw,
		Platform: platform, PlatformRecords: capturerecords.Read})
	if err != nil {
		fmt.Fprintf(errw, "  yolo: could not unpack fork build %s of %s (%v).\n  %s may hold a "+
			"half-unpacked copy.\n", entry.Key, a.bin, err, a.home)
		if errors.Is(err, capture.ErrWrongPlatform) {
			fmt.Fprintf(errw, "  %s\n", forkBuildPlatformStep(a.bin, a.declared, platform))
		}
		return 1
	}
	if a.receipts != "" {
		line := entrypoint.BuildReceipt{
			Bin: a.bin, Source: a.declared, Key: entry.Key, Digest: rec.Digest, Bytes: res.Bytes,
			Path: entry.Root, Platform: platform, Revision: rec.Revision, Recipe: rec.Recipe,
			Series: rec.Series, PatchBranch: rec.PatchBranch,
			Act: entrypoint.ReceiptActMaterialize, Time: time.Now(),
		}.Line()
		if err := entrypoint.AppendReceiptLine(a.receipts, line); err != nil {
			fmt.Fprintf(errw, "  yolo: (the record of this unpack could not be written: %v)\n", err)
		}
	}
	_ = store.RecordVerifiedUse(context.Background(), entry.Key)
	if err := writeForkKeyStamp(a.home, a.bin, entry.Key); err != nil {
		fmt.Fprintf(errw, "  yolo: (the fork key stamp could not be written: %v)\n", err)
	}
	return 0
}

func writeForkKeyStamp(home, bin, key string) error {
	dir := entrypoint.ForkKeyDir(home)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, bin), []byte(key+"\n"), 0o644)
}

func readForkKeyStamp(home, bin string) string {
	b, err := os.ReadFile(filepath.Join(entrypoint.ForkKeyDir(home), bin))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// forkBuildPlatformStep is the next step when the store holds no build of bin this platform may
// run: the host's build act records one — a new build, or, for bytes that are the same on every
// platform, a record for this platform beside the entry that already holds them. A pack-tree
// program (declared as packdecl.PackTreeBuildSource, "pack:<pack>/<from>") is `yolo pack build
// <pack> --force`; a fork's explicit rebuild is `yolo capture <bin>`, as packbuild.go says.
func forkBuildPlatformStep(bin, declared, platform string) string {
	cmd := "yolo capture " + shquote.Quote(bin)
	if rest, ok := strings.CutPrefix(declared, "pack:"); ok {
		// No pack named ("pack:/<from>"): the bare build, which builds every pack-tree program.
		cmd = "yolo pack build --force"
		if pack, _, _ := strings.Cut(rest, "/"); pack != "" {
			cmd = "yolo pack build " + shquote.Quote(pack) + " --force"
		}
	}
	return fmt.Sprintf("run `%s` on the host, in this workspace, to build %s for %s, then relaunch", cmd, bin, platform)
}

// resolveCaptureFor answers the one question the content-addressed store cannot: WHICH ENTRY
// holds <bin> for <platform>?
//
// THE RULE ITSELF IS capture.Select — newest `record` receipt per (bin, platform), by a scan
// of the entries' own receipts with deliberately no index. It lives in internal/capture rather
// than here because it has a second caller whose whole definition is this one's complement:
// capture.PruneSupersededCaptures reaps every entry Select would not name (program-delivery.md
// OQ-PD17). Derived rather than agreed with, the reader and the reaper cannot drift.
//
// What stays here is what is local to the materialize path: turning "no entry for this
// program" into a MISS whose message names the act that fixes it.
func resolveCaptureFor(store *capture.Store, bin, platform string) (*capture.Entry, *capture.Record, error) {
	return resolveProgramCaptureFor(store, bin, platform, "")
}

func resolveProgramCaptureFor(store *capture.Store, bin, platform, compatibility string) (*capture.Entry, *capture.Record, error) {
	selected, err := capture.Select(store, capturerecords.Read)
	if err != nil {
		return nil, nil, err
	}
	best, ok := selected[capture.Program{Bin: bin, Platform: platform, Compatibility: compatibility}]
	if !ok {
		return nil, nil, fmt.Errorf("nothing in %s records one (run `yolo capture %s` to make it)",
			store.Dir, bin)
	}
	// Through Resolve, so "listed" and "usable" are one answer: the completion marker is
	// the only thing that says an entry exists, and a receipt beside a torn tree would
	// otherwise be enough to select it.
	entry, err := store.Resolve(best.Key)
	if err != nil {
		return nil, nil, err
	}
	_ = store.RecordVerifiedUse(context.Background(), entry.Key)
	return entry, &best.Record, nil
}

// macosUserCaptures is run.Options.MacosUserCaptures: the entries a macos-user launch stages for
// its launchers (docs/reference/install-capture.md hand-off H4), picked HERE, by the resolver the
// launcher's own `capture-materialize` asks (resolveCaptureFor) and the receipt adapter beside it,
// so the host's pick and the sandbox's lookup over the staged copy are one answer.
//
// stage is, for each of bins the store holds an entry for at platform, that entry; a bin with
// none is simply absent (its launcher downloads, and the launch's auto-capture has already had
// its turn). Only an INSTALLER capture answers: resolveCaptureFor's query carries no source and no
// fork, so a fork's build of the same bin is never picked (capture.Program). kept is every other
// installer program's current entry at platform, the keys whose staged copies the launch leaves in
// place. An unreadable store stages nothing, the materialize path's own answer to it.
//
// forks is each forked program and the store key the launch's fork-build slot hands the sandbox for
// it (docs/reference/patched-forks.md PF-D97): staged by that KEY, never resolved by bin, since the
// key is what the program's launcher materializes, and the entry is copied whole, its receipts
// being what that materialize checks the build's platform against. A key the store cannot resolve
// is not staged: its launcher then says it found no build. Staged in bin order, after the installer
// entries.
func macosUserCaptures(dir string, bins []string, platform string, forks map[string]string) (stage []macosuser.CaptureEntry, kept []string) {
	store := &capture.Store{Dir: dir}
	picked := map[string]bool{}
	for _, bin := range bins {
		entry, _, err := resolveCaptureFor(store, bin, platform)
		if err != nil || picked[entry.Key] {
			continue
		}
		picked[entry.Key] = true
		stage = append(stage, macosuser.CaptureEntry{Bin: bin, Key: entry.Key, Source: entry.Root})
	}
	forkBins := make([]string, 0, len(forks))
	for bin := range forks {
		forkBins = append(forkBins, bin)
	}
	sort.Strings(forkBins)
	for _, bin := range forkBins {
		entry, err := store.Resolve(forks[bin])
		if err != nil || picked[entry.Key] {
			continue
		}
		_ = store.RecordVerifiedUse(context.Background(), entry.Key)
		picked[entry.Key] = true
		stage = append(stage, macosuser.CaptureEntry{Bin: bin, Key: entry.Key, Source: entry.Root})
	}
	if len(stage) == 0 {
		return nil, nil
	}
	selected, err := capture.Select(store, capturerecords.Read)
	if err != nil {
		return stage, nil
	}
	for p, s := range selected {
		if p.Platform != platform || p.Source != "" || p.Fork != "" || picked[s.Key] {
			continue
		}
		picked[s.Key] = true
		kept = append(kept, s.Key)
	}
	sort.Strings(kept)
	return stage, kept
}

// hostOriginMark is what a HOST capture (host-agent-environment.md HP-D18) adds to the platform its
// record receipt names: "linux/amd64+host". It is the capture's RECORDED ORIGIN, and it is in the
// platform because the platform is what selection and its complement, the reap, key on
// (capture.Program): a jail asks for its own platform (resolveCaptureFor, with capture.Platform()),
// which no host capture's record can match, so a build the installer chose for THIS host — a musl
// build on a musl system, one linked against this host's libraries — never runs in a jail's image;
// and the reap keeps the newest capture of each origin, so neither origin's capture is ever reaped
// as superseded by the other's. The manifest beside the entry still records the driver's own
// platform, which materialize checks against the machine it runs on.
const hostOriginMark = capturerecords.HostOriginMark

// hostCapturePlatform is the platform a host capture's record receipt names for a capture whose
// driver observed platform.
func hostCapturePlatform(platform string) string { return platform + hostOriginMark }

// resolveFloorCapture is the HOST FLOOR's question of the store: the newest capture of bin for
// platform, of either origin — a capture jail's, or this host's own (hostCapturePlatform). A jail
// never asks it: its launcher's materialize asks resolveCaptureFor, which a host capture cannot
// answer.
func resolveFloorCapture(store *capture.Store, bin, platform string) (*capture.Entry, *capture.Record, error) {
	selected, err := capture.Select(store, capturerecords.Read)
	if err != nil {
		return nil, nil, err
	}
	jail, inJail := selected[capture.Program{Bin: bin, Platform: platform}]
	host, onHost := selected[capture.Program{Bin: bin, Platform: hostCapturePlatform(platform)}]
	switch {
	case !inJail && !onHost:
		return nil, nil, fmt.Errorf("nothing in %s records one (run `yolo capture %s` to make it)",
			store.Dir, bin)
	case !inJail || (onHost && newerSelection(host, jail)):
		jail = host
	}
	entry, err := store.Resolve(jail.Key)
	if err != nil {
		return nil, nil, err
	}
	_ = store.RecordVerifiedUse(context.Background(), entry.Key)
	return entry, &jail.Record, nil
}

// newerSelection is selection's own order between two winners: the later record, the greater key on
// a tie (capture.Select's tie-break).
func newerSelection(a, b capture.Selected) bool {
	if !a.Record.Time.Equal(b.Record.Time) {
		return a.Record.Time.After(b.Record.Time)
	}
	return a.Key > b.Key
}

// resolveForkBuild answers a FORK's query of the store (FP-D8): the entry selection names for
// (bin, platform, source) — newest wins, as for every program — and a HIT only when that entry was
// built at the revision and from the recipe asked for. A newer entry of another revision is a miss,
// forkBuildScanFunc is a package-level seam for tests pinning how many store scans a launch runs.
var forkBuildScanFunc = capture.Scan

type forkBuildExactKey struct {
	bin      string
	platform string
	source   string
	revision string
	recipe   string
}

type forkBuildExactMatch struct {
	key string
	rec capture.Record
}

type forkBuildScanCache struct {
	loaded   bool
	err      error
	exact    map[forkBuildExactKey]forkBuildExactMatch
	selected map[capture.Program]capture.Selected
}

func (c *forkBuildScanCache) load(store *capture.Store) error {
	if c.loaded {
		return c.err
	}
	c.loaded = true
	scan, err := forkBuildScanFunc(store, capturerecords.Read)
	if err != nil {
		c.err = err
		return err
	}
	c.exact = make(map[forkBuildExactKey]forkBuildExactMatch)
	for _, e := range scan {
		for i := range e.Records {
			r := e.Records[i]
			k := forkBuildExactKey{
				bin:      r.Bin,
				platform: r.Platform,
				source:   packsrc.BuildSource(r.Source),
				revision: r.Revision,
				recipe:   r.Recipe,
			}
			cur, ok := c.exact[k]
			if !ok || r.Time.After(cur.rec.Time) || (r.Time.Equal(cur.rec.Time) && e.Key > cur.key) {
				c.exact[k] = forkBuildExactMatch{key: e.Key, rec: r}
			}
		}
	}
	c.selected = capture.SelectFrom(scan)
	return nil
}

// resolveForkBuild is the host's exact lookup for a plain fork at a launch: by its inputs, never
// newest-then-compare, and never a fallback. A miss returns a forkBuildMissError explaining why
// (nothing built yet, built at another revision, or built with a changed recipe) so a subsequent
// launch failure can show a human why. A prebuilt or patched fork does NOT fall back to an older
// commit: exact means exact.
//
// not a substitution (§9: never serve a near-miss), and the error says which revision is there.
func resolveForkBuild(store *capture.Store, bin, platform, source, revision, recipe string) (*capture.Entry, *capture.Record, error) {
	return resolveForkBuildWithCache(store, nil, bin, platform, source, revision, recipe)
}

func resolveForkBuildWithCache(store *capture.Store, cache *forkBuildScanCache, bin, platform, source, revision, recipe string) (*capture.Entry, *capture.Record, error) {
	entry, rec, ob, err := resolveForkBuildGuardedWithCache(store, cache, bin, platform, source, revision, recipe)
	if ob != nil {
		_ = ob.Release()
	}
	return entry, rec, err
}

// resolveForkBuildMarked is resolveForkBuild for a PLAIN fork at a launch. It answers from the exact
// mark a full scan left for these inputs (capture.ExactMark), without the store scan, when that mark
// still names a complete entry; cached reports that. Otherwise it runs the full scan and marks its
// answer. Only a plain fork's build is marked: a patched build keeps its own exact lookup.
func resolveForkBuildMarked(store *capture.Store, bin, platform, source, revision, recipe string) (*capture.Entry, *capture.Record, bool, error) {
	return resolveForkBuildMarkedWithCache(store, nil, bin, platform, source, revision, recipe)
}

func entryUsableForPlatform(entryRoot, platform string) bool {
	if strings.HasPrefix(platform, "darwin/") {
		return true
	}
	m, err := capture.ReadManifest(entryRoot)
	if err != nil {
		return true
	}
	return containerHomeProblem(m) == ""
}

func resolveForkBuildMarkedWithCache(store *capture.Store, cache *forkBuildScanCache, bin, platform, source, revision, recipe string) (*capture.Entry, *capture.Record, bool, error) {
	markID := capture.ExactMarkID(bin, platform, packsrc.BuildSource(source), revision, recipe)
	if m, ok := store.ReadExactMark(markID); ok && exactMarkMatches(m.Record, bin, platform, source, revision, recipe) {
		if ob, err := store.BeginRead(context.Background(), m.Key, "resolve-fork-build"); err == nil {
			entry, rerr := store.Resolve(m.Key)
			usable := rerr == nil && entryUsableForPlatform(entry.Root, platform)
			if usable {
				_ = store.RecordVerifiedUse(context.Background(), entry.Key)
			}
			_ = ob.Release()
			if usable {
				rec := m.Record
				return entry, &rec, true, nil
			}
		}
		// A mark whose entry no longer resolves or cannot relocate into the container home is no
		// answer: the full scan below decides.
	}
	entry, rec, err := resolveForkBuildWithCache(store, cache, bin, platform, source, revision, recipe)
	if err == nil && rec != nil && rec.Fork == "" {
		// A failed write leaves no mark, which only costs the next launch its scan.
		_ = store.WriteExactMark(markID, capture.ExactMark{Key: entry.Key, Record: *rec})
	}
	return entry, rec, false, err
}

// exactMarkMatches is true when a marked record is the exact lookup for these inputs.
func exactMarkMatches(r capture.Record, bin, platform, source, revision, recipe string) bool {
	return r.Bin == bin && r.Platform == platform && r.Revision == revision && r.Recipe == recipe &&
		r.Fork == "" && packsrc.BuildSource(r.Source) == packsrc.BuildSource(source)
}

type forkBuildMissKind int

const (
	forkBuildMissNoPrior forkBuildMissKind = iota + 1
	forkBuildMissRevision
	forkBuildMissRecipe
)

type forkBuildMissError struct {
	kind        forkBuildMissKind
	storeDir    string
	bin         string
	platform    string
	source      string
	oldRevision string
	newRevision string
	oldRecipe   string
	newRecipe   string
}

func (e *forkBuildMissError) Error() string {
	switch e.kind {
	case forkBuildMissNoPrior:
		return fmt.Sprintf("nothing in %s records a build of %s for %s from %s", e.storeDir, e.bin, e.platform, e.source)
	case forkBuildMissRevision:
		return fmt.Sprintf("the newest build of %s from %s is of revision %s, not %s",
			e.bin, e.source, shortSHA(e.oldRevision), shortSHA(e.newRevision))
	case forkBuildMissRecipe:
		oldRecipe := shortSHA(e.oldRecipe)
		if oldRecipe == "" {
			oldRecipe = "none"
		}
		return fmt.Sprintf("the newest build of %s at %s used build recipe %s, not %s",
			e.bin, shortSHA(e.newRevision), oldRecipe, shortSHA(e.newRecipe))
	default:
		return "no matching build in capture store"
	}
}

func resolveForkBuildGuarded(store *capture.Store, bin, platform, source, revision, recipe string) (*capture.Entry, *capture.Record, *capture.Obligation, error) {
	return resolveForkBuildGuardedWithCache(store, nil, bin, platform, source, revision, recipe)
}

func resolveForkBuildGuardedWithCache(store *capture.Store, cache *forkBuildScanCache, bin, platform, source, revision, recipe string) (*capture.Entry, *capture.Record, *capture.Obligation, error) {
	if recipe == "" {
		// NO RECIPE IS NO BUILD: a patched fork's recipe until step 2 gives it one (forkBuild.recipe),
		// never a wildcard over a receipt that recorded none.
		return nil, nil, nil, fmt.Errorf("no build of %s from %s is asked for by a recipe this yolo reads", bin, source)
	}
	if cache == nil {
		cache = &forkBuildScanCache{}
	}
	if err := cache.load(store); err != nil {
		return nil, nil, nil, err
	}
	key := forkBuildExactKey{
		bin:      bin,
		platform: platform,
		source:   packsrc.BuildSource(source),
		revision: revision,
		recipe:   recipe,
	}
	match, ok := cache.exact[key]
	if !ok {
		best, ok := cache.selected[capture.Program{Bin: bin, Platform: platform, Source: source}]
		if !ok {
			return nil, nil, nil, &forkBuildMissError{kind: forkBuildMissNoPrior, storeDir: store.Dir, bin: bin, platform: platform, source: source}
		}
		if best.Record.Revision != revision {
			return nil, nil, nil, &forkBuildMissError{kind: forkBuildMissRevision, storeDir: store.Dir, bin: bin, platform: platform, source: source,
				oldRevision: best.Record.Revision, newRevision: revision}
		}
		return nil, nil, nil, &forkBuildMissError{kind: forkBuildMissRecipe, storeDir: store.Dir, bin: bin, platform: platform, source: source,
			newRevision: revision, oldRecipe: best.Record.Recipe, newRecipe: recipe}
	}
	ob, err := store.BeginRead(context.Background(), match.key, "resolve-fork-build")
	if err != nil {
		return nil, nil, nil, err
	}
	entry, err := store.Resolve(match.key)
	if err != nil {
		_ = ob.Release()
		return nil, nil, nil, err
	}
	if !entryUsableForPlatform(entry.Root, platform) {
		_ = ob.Release()
		return nil, nil, nil, &forkBuildMissError{kind: forkBuildMissNoPrior, storeDir: store.Dir, bin: bin, platform: platform, source: source}
	}
	_ = store.RecordVerifiedUse(context.Background(), entry.Key)
	rec := match.rec
	return entry, &rec, ob, nil
}

// exactLookupOutcome names how a plain fork's exact lookup answered, for its launch.fork_builds span:
// cached from an exact mark, scanned from the store, or missed (no exact build).
func exactLookupOutcome(cached bool, err error) string {
	switch {
	case cached:
		return "cached"
	case err == nil:
		return "scanned"
	default:
		return "missed"
	}
}
