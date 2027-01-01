package cli

// forkbuild.go is the BUILD ACT of the fork route (docs/reference/forked-programs-as-packs.md,
// "The sealed build", FP-D1, FP-D8, FP-D9): build one fork's pinned revision in a sealed capture jail, check that
// it left what the fork declares, and admit the result into the capture store under a `build`
// receipt. It is `yolo capture <forked bin>` (the explicit rebuild) and, from step 6, a launch's
// build of a fork its jail needs.
//
// # The shape, and what is shared with `yolo capture`
//
//	the lock               per BUILD (source, revision, recipe, platform), not per bin: a build of
//	                       a fork of claude and an installer capture of claude never contend
//	a hit, after the lock  another process may have just built it (the launch path's wait, FP-D1)
//	Store.Stage            a scratch workspace inside the store, as a capture's
//	the checkout           the pinned commit, from the pack store's mirror, copied into it
//	the sealed jail        the ordinary run pipeline under the seal (run.Options.Sealed), its pack
//	                       selection narrowed to the fork and its configured base (FP-D9)
//	captureStaged          the capture act's middle, which `yolo capture` runs too: the manifest, an
//	                       empty delta refused, the admit
//	the produces check     before the admit: a build that exits 0 and leaves no program failed
//	the receipt            kind `build`, with the revision, the recipe and the toolchain
//
// THE BUILD NEVER RUNS ON THE HOST (§12): the jail is the ordinary capture jail with the seal on,
// and this file only stages its workspace and reads what it left. On macos-user that jail is the
// sandbox account under the sealed capture profile, in a staging tree of the build's own
// (macosuser.RunForkBuildAct, FP-D24): the Mac's host floor builds there, for darwin, and the act
// leaves its result where a container build jail does, so the admit and the receipt are one.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/buildcache"
	"github.com/mschulkind-oss/yolo-jail/internal/buildledger"
	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/nofollow"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/pidlock"
	"github.com/mschulkind-oss/yolo-jail/internal/progress"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
	"github.com/mschulkind-oss/yolo-jail/internal/treedigest"
)

// forkSourceLeaf and forkToolchainLeaf are the build workspace's source checkout and the file the
// build jail writes its image identity to — both siblings of out/, so neither is in the delta nor
// renamed away with the entry.
const (
	forkSourceLeaf    = "src"
	forkToolchainLeaf = "toolchain"
	// jailImageIdentityPath is where the image records its identity (flake.nix, imageIdentity).
	jailImageIdentityPath = "/etc/yolo-jail-image-identity"
)

// forkBuildWaitBound is how long a LAUNCH waits for another process's build of the same key before
// counting it as its own failed build (FP-D1). Longer than a source build of an agent CLI takes
// (dependencies fetched, bundled, installed), so the wait ends with the other build's result rather
// than a timeout, and bounded so a build that hangs cannot hold every later launch of its fork.
const forkBuildWaitBound = 20 * time.Minute

// forkBuildLockBound is the bound a patched advance's launch waits for another build's lock: always
// forkBuildWaitBound, a variable only so a test can run a lock wait that runs out.
var forkBuildLockBound = forkBuildWaitBound

const forkBuildProbeTimeout = 30 * time.Second

const forkBuildRuntimeRecordSuffix = ".fork-build-runtime"

// forkBuildRunReturnedSuffix is a host-side witness that sealed runCaptureJail returned normally;
// the jail cannot write this sibling path, and signal-arm os.Exit bypasses the write.
const forkBuildRunReturnedSuffix = ".fork-build-run-returned"

func forkBuildRuntimeRecordPath(staging string) string { return staging + forkBuildRuntimeRecordSuffix }
func forkBuildRunReturnedPath(staging string) string   { return staging + forkBuildRunReturnedSuffix }

func forkBuildRunReturned(staging string) bool {
	data, err := os.ReadFile(forkBuildRunReturnedPath(staging))
	return err == nil && strings.TrimSpace(string(data)) == "returned"
}

func writeForkBuildRunReturned(staging string) error {
	return os.WriteFile(forkBuildRunReturnedPath(staging), []byte("returned\n"), 0o600)
}

// readForkBuildRuntime is the runtime staging's capture jail resolved, the record's first line.
func readForkBuildRuntime(staging string) (string, error) {
	data, err := os.ReadFile(forkBuildRuntimeRecordPath(staging))
	if err != nil {
		return "", err
	}
	rt, _, _ := strings.Cut(string(data), "\n")
	rt = strings.TrimSpace(rt)
	if rt == "" || !slices.Contains(paths.AllRuntimes, rt) {
		return "", fmt.Errorf("invalid retained runtime %q", rt)
	}
	return rt, nil
}

// stagingJailName is the jail name staging's capture jail keyed its container, keeper and launch
// lock by, from the record's second line (writeForkBuildRuntime): the name its act's setup gave it
// (named-setups-plan.md SUP-D14), which a later process cannot re-derive, since the selection may
// have changed since. A record an older yolo wrote has one line, and its jail was keyed by the
// project key alone, which is the answer then; so is a staging tree with no record, whose jail
// never resolved a runtime and so never started.
func stagingJailName(staging string) string {
	return stagingJailNameOr(staging, runtime.FromWorkspace(staging))
}

// stagingJailNameOr is stagingJailName with absent named for a staging tree that holds no record:
// a build that just ran reads the name its jail recorded, and falls back to the one it predicted
// (actJailName) only when the jail recorded none.
func stagingJailNameOr(staging, absent string) string {
	data, err := os.ReadFile(forkBuildRuntimeRecordPath(staging))
	if err != nil {
		return absent
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) == 2 {
		if name, ok := strings.CutPrefix(strings.TrimSpace(lines[1]), runtime.FromWorkspace(staging)+"-"); ok && setup.ValidName(name) {
			return runtime.JailName(staging, name)
		}
	}
	return runtime.FromWorkspace(staging)
}

// writeForkBuildRuntime records, before its backend starts, the runtime staging's capture jail
// resolved and the jail name it keys by (stagingJailName).
func writeForkBuildRuntime(staging, rt, cname string) error {
	if rt == "" {
		return errors.New("the capture jail runtime was not resolved")
	}
	return os.WriteFile(forkBuildRuntimeRecordPath(staging), []byte(rt+"\n"+cname+"\n"), 0o600)
}

// errForkBuildWorkspaceRetained marks a build that did not run, or whose output was not admitted,
// because an earlier or the same build's jail is not yet known gone. It is not a failed build: a
// patched advance records nothing against the commit (settle) and the next launch tries again.
var errForkBuildWorkspaceRetained = errors.New("a fork build's workspace is retained until its jail is known gone")

// forkBuildRetained carries the user-facing refusal and matches errForkBuildWorkspaceRetained.
type forkBuildRetained struct{ msg string }

func (e forkBuildRetained) Error() string        { return e.msg }
func (e forkBuildRetained) Is(target error) bool { return target == errForkBuildWorkspaceRetained }

func cleanupForkBuildWorkspace(staging, cname string) {
	cleanupCaptureWorkspace(staging, cname)
	// The records are the only evidence of who owned what remains: drop them only once the
	// staging tree and the host-side jail state are actually gone, so a partial removal (a
	// rootless tree the host user cannot delete, say) keeps Stage's own remedy reachable.
	for _, path := range []string{staging, filepath.Join(paths.AgentsDir(), cname)} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return
		}
	}
	_ = os.Remove(forkBuildRuntimeRecordPath(staging))
	_ = os.Remove(forkBuildRunReturnedPath(staging))
}

// forkBuildWorkspaceReclaimable takes the final workspace launch lock and joins keeper completion
// with the capture's resolved original backend. The returned release closure stays held through
// admission and cleanup, so this one proof covers both without a status-code guess or second probe.
func forkBuildWorkspaceReclaimable(ctx context.Context, staging, cname string) (func(), bool) {
	if ctx == nil {
		ctx = context.Background()
	}
	release, locked := run.TryWorkspaceLaunchLockFor(cname)
	if !locked {
		return nil, false
	}
	fail := func() (func(), bool) {
		release()
		return nil, false
	}
	if run.KeeperAlive(cname) {
		return fail()
	}
	rt, err := readForkBuildRuntime(staging)
	if errors.Is(err, os.ErrNotExist) {
		return release, true // Run never resolved a backend, so it never dispatched a capture owner.
	}
	if err != nil || !forkBuildRunReturned(staging) {
		return fail()
	}
	if rt == "macos-user" {
		return release, true
	}
	if !awaitForkBuildContainerGone(ctx, cname, rt) {
		return fail()
	}
	return release, true
}

// forkBuildGoneWait bounds how long a finished build waits for its jail's container to leave the
// runtime: `--rm` removal can trail the keeper's exit (Apple Container removes asynchronously), and
// a good build must not fail for teardown that is merely late.
var forkBuildGoneWait = 30 * time.Second

// awaitForkBuildContainerGone polls the original backend until it answers "absent", or the bound
// passes or ctx is cancelled; only a known absence returns true.
func awaitForkBuildContainerGone(ctx context.Context, cname, rt string) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return false
	}
	deadline := time.Now().Add(forkBuildGoneWait)
	for {
		present, known := probeForkBuildContainer(ctx, cname, rt, forkBuildProbeTimeout)
		if known && !present {
			return true
		}
		if ctx.Err() != nil || !time.Now().Before(deadline) {
			return false
		}
		timer := time.NewTimer(250 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return false
		case <-timer.C:
		}
	}
}

// probeForkBuildContainer is the conservative runtime-presence probe used before a same-key
// retry can reuse its deterministic staging path. Tests replace it with a detached-keeper fixture;
// production uses run's tri-state probe. macos-user has no container listing or completion witness,
// so it must remain unknown rather than interpreting the absence of a container as proof of teardown.
var probeForkBuildContainer = runtimeForkBuildContainerProbe

func runtimeForkBuildContainerProbe(ctx context.Context, cname, rt string, timeout time.Duration) (bool, bool) {
	if ctx == nil {
		ctx = context.Background()
	}
	if rt == "macos-user" || ctx.Err() != nil {
		return false, false
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	probeTimeout := timeout
	if deadline, ok := probeCtx.Deadline(); ok {
		if remaining := time.Until(deadline); remaining < probeTimeout {
			probeTimeout = remaining
		}
		if probeTimeout <= 0 {
			return false, false
		}
	}
	type probeResult struct {
		present bool
		known   bool
	}
	ch := make(chan probeResult, 1)
	go func() {
		present, known := run.ProbeExistingContainer(cname, rt, probeTimeout)
		ch <- probeResult{present: present, known: known}
	}()
	select {
	case <-probeCtx.Done():
		return false, false
	case res := <-ch:
		return res.present, res.known
	}
}

func captureWorkspaceArtifactsExist(staging, cname string) bool {
	for _, path := range []string{
		staging,
		filepath.Join(paths.AgentsDir(), cname),
		filepath.Join(paths.ContainerDir(), cname),
		forkBuildRuntimeRecordPath(staging),
	} {
		if _, err := os.Lstat(path); err == nil || !errors.Is(err, os.ErrNotExist) {
			return true
		}
	}
	return false
}

func runtimeLabel(rt string) string {
	if rt == "" {
		return "the selected"
	}
	return rt
}

func forkBuildWorkspacePaths(staging, cname string) (string, string) {
	return staging, filepath.Join(paths.AgentsDir(), cname)
}

func forkBuildWorkspaceNotReusable(b forkBuild, staging, cname, rt string, present, known bool) error {
	return forkBuildRetained{forkBuildWorkspaceNotReusableMsg(b, staging, cname, rt, present, known).Error()}
}

func forkBuildWorkspaceNotReusableMsg(b forkBuild, staging, cname, rt string, present, known bool) error {
	stagePath, agentsPath := forkBuildWorkspacePaths(staging, cname)
	if !known {
		if rt == "macos-user" {
			return fmt.Errorf("cannot prove macos-user build %s (%s) has ended; retaining staging %s, its native build tree %s and jail state %s without same-ID reuse. A host operator or maintainer must verify this specific native capture has ended before clearing its retained state, then retry the launch", b.id(), b.Fork.Key(), stagePath, macosuser.ForkBuildStagingRoot("", b.id()), agentsPath)
		}
		return fmt.Errorf("could not confirm whether previous fork build jail %s for build %s is gone on %s; retaining staging %s and jail state %s. Restore runtime access, then retry the launch", cname, b.id(), runtimeLabel(rt), stagePath, agentsPath)
	}
	if present {
		return fmt.Errorf("previous fork build jail %s for build %s is still present on %s; retaining staging %s and jail state %s. Let that jail finish stopping, then retry the launch", cname, b.id(), runtimeLabel(rt), stagePath, agentsPath)
	}
	return fmt.Errorf("could not confirm whether previous fork build jail %s for build %s is gone on %s; retaining staging %s and jail state %s. Restore runtime access, then retry the launch", cname, b.id(), runtimeLabel(rt), stagePath, agentsPath)
}

func forkBuildWorkspaceOwnershipError(b forkBuild, staging, cname, detail, next string) error {
	stagePath, agentsPath := forkBuildWorkspacePaths(staging, cname)
	return forkBuildRetained{fmt.Sprintf("cannot safely reuse fork build jail %s for build %s: %s; yolo kept the build folder %s and the jail state %s. %s", cname, b.id(), detail, stagePath, agentsPath, next)}
}

// forkBuild is one build: the fork, the commit it is pinned to, and the platform it is built for.
type forkBuild struct {
	Fork   packload.Fork
	Commit string
	// InputTreeSHA is the tree hash of the fork's declared inputs at Commit (computeInputTreeSHA), set
	// when the fork declares inputs. It keys the build's cache and lock in place of Commit
	// (effectiveCacheRevision); Commit stays what the source is checked out at.
	InputTreeSHA string
	Platform     string
	// parentImagePackages is the launch's effective workspace packages, which the sealed build's
	// image asks for (SealedImagePackages). Nil means the launch did not carry them, so the build
	// keeps its own config's; an empty non-nil list means the launch has none.
	parentImagePackages []any
	// parentLaunch is what the launch that runs this build has proved (run.ForkBuildRequest.ParentLaunch),
	// asked only when its child is about to start; parentProof is that answer. nil proves nothing.
	parentLaunch func(context.Context) *run.ParentLaunch
	parentProof  *run.ParentLaunch
	// batchID overrides the ordinary single-build identity for one synthetic multi-program
	// Go build workspace. Every workspace/lifecycle decision then uses the same batch identity.
	batchID string
	// Series is a PATCHED fork's series as its act read it, once (docs/reference/patched-forks.md
	// §3.2): the bytes the build replays and whose digest its recipe carries. nil for a plain fork.
	Series *packsrc.Series
	// Entry is the walk's list entry a patched build is of (its commit, and the version tag its
	// receipt and the good build record); zero for a plain fork.
	Entry packsrc.ListEntry
}

// recipe is the build's recipe hash: its command, its outputs and the source subdirectory, and for
// a PATCHED fork the series digest too (packdecl.PatchedForkRecipe, PF-D7). A patched fork's is ""
// with no series read, as Install.SourceRecipe is (PF-D31): a plain fork of the same upstream,
// build and produces has ForkSourceRecipe's very hash, so the plain recipe here would serve that
// build — the unpatched upstream — as the patched program. "" matches no build
// (resolveForkBuild) and builds nothing (buildFork).
func (b forkBuild) recipe() string {
	if b.Fork.IsPackTree() {
		// A PACK-TREE program's recipe is tagged as one (packdecl.PackTreeRecipe, BG-D3), so it never
		// equals a fork's of the same strings.
		return b.Fork.PackTreeRecipe()
	}
	if b.Fork.IsTree() {
		// A PATCHED EXTENSION's recipe is tagged as a tree's (packdecl.TreeRecipe, PPX-D6), so it
		// never equals a program's of the same inputs.
		if b.Series == nil {
			return ""
		}
		return packdecl.TreeSourceRecipe(b.Fork.Source, b.Fork.Build, b.Fork.Produces, b.Series.Digest)
	}
	if b.Fork.Patched() {
		if b.Series == nil {
			return ""
		}
		return packdecl.ForkSourcePatchedRecipe(b.Fork.Source, b.Fork.Build, b.Fork.Produces, b.Series.Digest, b.Fork.Inputs)
	}
	return packdecl.ForkSourceRecipe(b.Fork.Source, b.Fork.Build, b.Fork.Produces, b.Fork.Inputs)
}

// buildSource is the source the build's receipt, lock and staging name: the source as written for
// a plain fork, whose selection keys on it; for a PATCHED fork its repository and subdirectory
// alone (patchedBuildSource), since the ref is not part of a patched build's identity (§6.3) — a
// hold moved from `?ref=main` to `?ref=v1.0.1` finds the build already there.
func (b forkBuild) buildSource() string {
	if b.Fork.IsPackTree() {
		// A PACK-TREE program's: "pack:<pack>/<from>", with its tree digest as the revision (Commit).
		return b.Fork.BuildSource()
	}
	if b.Fork.FollowsUpstream() {
		return patchedBuildSource(b.Fork.Source)
	}
	return b.Fork.Source
}

// selectSource is the source a plain build's hit check selects store entries by
// (resolveForkBuild): the source as written for a plain fork, "pack:<pack>/<from>" for a pack-tree
// program, the source its receipt records.
func (b forkBuild) selectSource() string {
	if b.Fork.IsPackTree() {
		return b.buildSource()
	}
	return b.Fork.Source
}

// patchedBuildSource is a patched fork's source with no ref: `git+<repository>`, then `//<subdir>`
// for a subdirectory source. It is a record, not an address (packsrc.Parse refuses it, as it
// refuses any git source with no `?ref=`), so no plain fork's query, which is the source as written
// and always carries a ref, can equal it.
func patchedBuildSource(source string) string { return packsrc.BuildSource(source) }

// id names the build: source, revision, recipe and platform, the key §6 names, and a patched
// fork's key besides, so two forks of one upstream stage apart. The lock and the staging workspace
// are keyed on it, so two builds of one key serialize and anything else does not.
func (b forkBuild) id() string {
	if b.batchID != "" {
		return b.batchID
	}
	if b.Fork.FollowsUpstream() {
		return patchedBuildID(b.Fork.Key(), b.buildSource(), b.effectiveCacheRevision(), b.recipe(), b.Platform)
	}
	return buildID(b.buildSource(), b.effectiveCacheRevision(), b.recipe(), b.Platform)
}

// effectiveCacheRevision is the revision a build is keyed on: its input tree hash when the fork
// declares inputs, else its commit. With no inputs this is Commit, so the key is unchanged.
func (b forkBuild) effectiveCacheRevision() string {
	if b.InputTreeSHA != "" {
		return b.InputTreeSHA
	}
	return b.Commit
}

// resolve is the single source of truth for looking up a forkBuild's capture entry in store.
// It normalizes InputTreeSHA first so every caller hashes and queries the exact same revision.
func (b forkBuild) resolve(store *capture.Store) (*capture.Entry, *capture.Record, error) {
	b = b.withInputTreeSHA()
	return resolveForkBuild(store, b.Fork.Bin, b.Platform, b.selectSource(), b.effectiveCacheRevision(), b.recipe())
}

// resolveMarkedWithCache is resolve's scan-cached variant used by launch pool pre-resolution.
func (b forkBuild) resolveMarkedWithCache(store *capture.Store, cache *forkBuildScanCache) (*capture.Entry, *capture.Record, bool, error) {
	b = b.withInputTreeSHA()
	return resolveForkBuildMarkedWithCache(store, cache, b.Fork.Bin, b.Platform, b.selectSource(), b.effectiveCacheRevision(), b.recipe())
}

// computeInputTreeSHA is the tree hash of a source fork's declared inputs at commit, so a commit that
// changes only undeclared files keeps the build. It reads the paths with git ls-tree over them, sorted,
// and fails closed: a declared path missing at commit, or an empty listing, is an error.
func computeInputTreeSHA(repoDir, commit string, inputs []string) (string, error) {
	if len(inputs) == 0 {
		return "", errors.New("no inputs declared")
	}
	sorted := slices.Clone(inputs)
	slices.Sort(sorted)
	args := append([]string{"-C", repoDir, "ls-tree", commit, "--"}, sorted...)
	out, err := exec.Command("git", args...).Output()
	if err != nil {
		return "", fmt.Errorf("reading inputs at %s: %w", shortSHA(commit), err)
	}
	listing := strings.TrimRight(string(out), "\n")
	if listing == "" {
		return "", fmt.Errorf("none of the inputs exist at %s", shortSHA(commit))
	}
	lines := strings.Split(listing, "\n")
	found := map[string]bool{}
	for _, l := range lines {
		// Each line is "<mode> <type> <sha>\t<path>".
		if _, p, ok := strings.Cut(l, "\t"); ok {
			found[p] = true
		}
	}
	for _, p := range sorted {
		if !found[p] {
			return "", fmt.Errorf("input %s is missing at %s", p, shortSHA(commit))
		}
	}
	sum := sha256.Sum256([]byte(listing))
	return "tree:" + hex.EncodeToString(sum[:]), nil
}

// computePackTreeInputSHA hashes only the declared input subpaths under srcDir without
// following symlinks. Missing paths are recorded as missing so adding or removing a declared
// path changes the digest; any symlink or unreadable entry fails closed so callers fall back
// to the full tree digest.
func computePackTreeInputSHA(srcDir string, inputs []string) (string, error) {
	if len(inputs) == 0 || srcDir == "" {
		return "", errors.New("no pack-tree inputs declared")
	}
	sorted := slices.Clone(inputs)
	slices.Sort(sorted)
	h := sha256.New()
	for _, raw := range sorted {
		rel := path.Clean(raw)
		fi, exists, ok := noFollowStat(srcDir, rel)
		if !ok {
			return "", fmt.Errorf("unsafe or unreadable input %q", rel)
		}
		if !exists {
			fmt.Fprintf(h, "missing %s\n", rel)
			continue
		}
		target := filepath.Join(srcDir, filepath.FromSlash(rel))
		switch {
		case fi.Mode().IsRegular():
			f, err := os.OpenFile(target, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
			if err != nil {
				return "", err
			}
			fh := sha256.New()
			_, copyErr := io.Copy(fh, f)
			closeErr := f.Close()
			if copyErr != nil {
				return "", copyErr
			}
			if closeErr != nil {
				return "", closeErr
			}
			fmt.Fprintf(h, "file %s %04o %x\n", rel, fi.Mode().Perm()&0o111, fh.Sum(nil))
		case fi.IsDir():
			dg, err := treedigest.OfBelow(srcDir, target, packload.PackTreeDigestSkip())
			if err != nil {
				return "", err
			}
			fmt.Fprintf(h, "dir %s %s\n", rel, dg)
		default:
			return "", fmt.Errorf("input %q has unsupported file mode %s", rel, fi.Mode())
		}
	}
	return "tree:" + hex.EncodeToString(h.Sum(nil)), nil
}

// withInputTreeSHA sets b's input tree hash when its fork declares inputs and the source mirror holds
// the commit (or for a pack-tree program, when its source directory is readable). Otherwise b keeps
// Commit as its cache revision.
func (b forkBuild) withInputTreeSHA() forkBuild {
	if len(b.Fork.Inputs) == 0 || b.Commit == "" {
		return b
	}
	if b.Fork.IsPackTree() {
		sha, err := computePackTreeInputSHA(b.Fork.SourceDir(), b.Fork.Inputs)
		if err != nil {
			return b
		}
		b.InputTreeSHA = sha
		return b
	}
	a, err := packsrc.Parse(b.Fork.Source)
	if err != nil || a.IsLocal() {
		return b
	}
	store := &packsrc.Store{Dir: paths.PacksDir()}
	sha, err := computeInputTreeSHA(store.MirrorDir(a.Repo), b.Commit, b.Fork.Inputs)
	if err != nil {
		return b
	}
	b.InputTreeSHA = sha
	return b
}

// buildLedgerFile is where build attempts are logged (buildledger); a var so a test can point it at its own file.
var buildLedgerFile = paths.BuildLedgerFile

// recordBuildLedger appends one attempt of b to the build ledger. It is best-effort: a failure is
// dropped, and never fails the build.
func recordBuildLedger(b forkBuild, cacheHit bool, started time.Time) {
	_ = buildledger.Append(buildLedgerFile(), buildledger.Entry{
		Timestamp: time.Now().UTC().Format(time.RFC3339Nano), Bin: b.Fork.Bin, Pack: b.Fork.Pack,
		Source: b.buildSource(), CommitSHA: b.Commit, InputTreeSHA: b.InputTreeSHA, Recipe: b.recipe(),
		Platform: b.Platform, CacheHit: cacheHit, DurationMS: time.Since(started).Milliseconds(),
	})
}

// buildLine is the command line b's build jail runs: the fork's `build`, or for a built tree the
// line its tree is built with (packload.Fork.Build) — for an npm tree, npm's own install of the
// version this build is of (packdecl.NpmTreeInstall), which the recipe leaves out so one recipe
// serves every version.
func (b forkBuild) buildLine() string {
	if b.Fork.IsPackTree() {
		// A PACK-TREE program's: its `build` run inside the placement script, which builds in the
		// program's own directory and links it (packTreePlacementScript, BG-D4).
		return packTreePlacementScript(b.Fork.Bin, b.Fork.Run, b.Fork.Build, b.Fork.PackCommit)
	}
	if b.Fork.IsTree() && b.Fork.Npm() {
		if n, err := packsrc.ParseNpm(b.Fork.Source); err == nil {
			return packdecl.NpmTreeInstall(n.Name, b.Commit)
		}
	}
	return b.Fork.Build
}

// buildLineFor is b's build line as the jail booted with rt runs it: buildLine, except that a
// PACK-TREE program's placement script copies its source from where that jail stages it
// (packTreeBuildSource) — on macos-user the darwin act's checkout, not a container's /workspace/src.
// Every caller that hands a line to a build jail uses this; buildLine stays the line a report shows.
func (b forkBuild) buildLineFor(rt string) string {
	if b.Fork.IsPackTree() && rt == "macos-user" {
		return packTreePlacementScriptFrom(packTreeBuildSource(rt, b.id()), b.Fork.Bin, b.Fork.Run, b.Fork.Build, b.Fork.PackCommit)
	}
	return b.buildLine()
}

// buildID is a build's id from its key's parts (forkBuild.id): source, revision, recipe, platform.
func buildID(source, commit, recipe, platform string) string {
	sum := sha256.Sum256([]byte(source + "\x00" + commit + "\x00" + recipe + "\x00" + platform))
	return hex.EncodeToString(sum[:])[:16]
}

// patchedBuildID is a PATCHED build's id, which carries its fork key besides: read back from an
// admitted build's receipt (its fork, source, revision, recipe and platform), it names the lock that
// build was made under, which a move's reap asks about (patchedadvance.go, reapOthers).
func patchedBuildID(fork, source, commit, recipe, platform string) string {
	return buildID(fork+"\x00"+source, commit, recipe, platform)
}

// lockPath is the build's lock, beside the capture locks.
func (b forkBuild) lockPath() string {
	return forkBuildLockPath(contentBuildID(b.Fork.Bin, b.buildSource(), b.effectiveCacheRevision(), b.recipe(), b.Platform))
}

// contentBuildID names a build by its content alone: bin, source with no ref, revision, recipe and
// platform, and no fork key, so two packs (or two ?ref= spellings) building one artifact share one
// lock (FBD-D1). It keys locks only; staging stays keyed on id.
func contentBuildID(bin, source, commit, recipe, platform string) string {
	return buildID(bin+"\x00"+packsrc.BuildSource(source), commit, recipe, platform)
}

// forkBuildLockPath is the lock of the build whose id is id.
func forkBuildLockPath(id string) string {
	return filepath.Join(paths.GlobalStorage(), "locks", "fork-build-"+id+".lock")
}

// buildMode is how buildFork behaves toward an existing entry and a build already running.
type buildMode struct {
	// force builds even when the store already holds this build: `yolo capture <forked bin>`, the
	// explicit rebuild (a toolchain moved, OQ-FP2).
	force bool
	// lock is how the build's lock is taken: `yolo capture` refuses on contention, a launch waits,
	// bounded (FP-D1).
	lock pidlock.Mode
	// afterLock, when non-nil, replaces the plain fork's hit check once the lock is held: a
	// PATCHED fork's waiter takes the result of the build it waited for (§6.6), a success as the
	// entry and a failure as the error, and done says to stop there.
	afterLock func() (entry *capture.Entry, err error, done bool)
	// runJail, when non-nil, runs the build jail in place of forkBuildRunJail: a jail launch's
	// builds run it as a child process (forkbuildchild.go), whose every stream the launch can then
	// keep off its terminal, and a serving advance's so a Ctrl-C ends the build and not the launch
	// (PF-D25). s is the jail's four writers, which the act tees to keep the last lines the jail
	// printed (jailTail).
	runJail func(staging string, b forkBuild, s captureStreams) int
	// run is a jail launch's report of this build (buildreport.go): the result line its admit
	// feeds, its log the act's phases go to, and the streams the build jail's output goes to — the
	// launch's log and the build's own, never the terminal. nil prints the act's lines and streams
	// the jail's output as `yolo capture` does.
	run *buildRun
	// jailStdout is where the build jail's own stdout goes, its boot's lines and its session's
	// (captureStreams.jailOut and sessionOut); nil is this process's. The host floor's build and
	// the host's advances name this process's stderr (hostJailStdout).
	jailStdout io.Writer
	// keepJailOutput tees the build jail's own output — its boot's lines, its session's, its stderr
	// — into the build's log under yolo's host log directory (buildJailOutput), beside the streams it
	// goes to, and says where once: a host build's, whose jail streams are this process's raw stderr,
	// which neither host-launch.log nor any other file keeps. Ignored with a report (run), whose
	// streams are the launch's log and the build's own already.
	keepJailOutput bool
	// runtime is the runtime the build jail boots with, handed to the run pipeline for this build
	// alone (captureAct.runtime); "" is the one a launch resolves. A Mac's host floor names
	// macos-user (FP-D24), whose build is the macos-user fork-build act and of darwin, and
	// `yolo capture <forked bin>` names the runtime a capture resolves, so the platform its build is
	// filed under is the one that jail makes (forkBuildPlatform).
	runtime string
	// admitCtx bounds the required-build admission query (appleRequiredBuildAdmission, 2s
	// inside): the launch's cancelable context where the caller has one, so a Ctrl-C ends the
	// query with the launch rather than waiting it out. Nil is context.Background(), which
	// `yolo capture` and the host floor leave — the query's own 2s bound still applies.
	admitCtx context.Context
	// retainWorkspace is set by the child runner when cancellation or incomplete stream drainage
	// means its detached keeper may still be stopping. Until a runtime probe confirms the old jail
	// is gone, the staging tree and its host-side jail state must not be removed or reused.
	retainWorkspace *bool
	// packs is the pack store a PATCHED build replays its series in (the launch's, under the
	// advance's context); nil reads the machine's with the store's default budget.
	packs *packsrc.Store
	// preRunErr is set by the launch's last-moment capability check when no child is safe to start.
	// That deferral is not a build failure and must not settle a candidate as failed.
	preRunErr *error
	// sourceCheckoutCtx/NoWait bind a plain timer preparation's source lookup to its task and make
	// both mirror-lock attempts tries. Foreground launch/host builds leave these at their normal policy.
	sourceCheckoutCtx    context.Context
	sourceCheckoutNoWait bool
	// replaySpent is what the advance's walks have already taken of the replay's bound, which the
	// build's own replay into src/ shares (packsrc.WalkOptions.Spent, PF-D44).
	replaySpent time.Duration
	// sourceReplay binds and records a patched source's second replay when an advance owns it.
	sourceReplay sourceReplayOptions
	// missWhy is the cache-miss clause surfaced when a no-build pack-tree copy runs at launch.
	missWhy string
	// settle, when non-nil, is run with the build's result — its entry, or the error that ended it
	// — while the build's lock is still held, and every return from the act after the lock was
	// taken goes through it: a PATCHED fork's advance records a failed build and moves the good
	// build there (§6.6, PF-D17), so a waiter that takes the lock next reads either, and a move's
	// reap sees this build's lock held until the build is in the record.
	settle func(entry *capture.Entry, err error)
	// admitGuard wraps only the final store publication for an ongoing preparation task. It uses
	// the subscription generation as a nonwaiting guard so a revoked or edited input cannot be
	// admitted after its worker is cancelled.
	admitGuard func(func() error) error
}

// errForkBuildLocked is a build refused because another holds its lock.
var errForkBuildLocked = errors.New("another build of this fork is running")

// errForkBuildNotStarted marks a build jail that exited before its build line ran (forkBuildNotStarted
// is the error itself). While a good build of a patched fork serves, the advance records it as the
// candidate's failed build with its cause, and the act stops (PD-NF1, superseding PF-D21's "not a
// failed build"); with nothing serving, nothing is recorded and the launch's refusal says the cause.
var errForkBuildNotStarted = errors.New("the build jail exited before its build line ran")

// forkBuildNotStarted is a build jail that exited before its build line ran, with what it said why.
// Which of three things stopped it — the launch's own refusal at a pre-flight, a runtime that would
// not start the container, or a boot that failed — only the jail knows, so the error relays what it
// said rather than guessing (PPX-D39: the first launch with patched extensions said "once the
// runtime starts jails again" of a config refusal). A boot that refused leaves its STRUCTURED CAUSE
// beside its boot.log (entrypoint.BootRefusal), each failed generator in plain words with its pack
// and its file, and that is what it said; any other stop is relayed by its last lines (PPX-D42). It
// is errForkBuildNotStarted to errors.Is, and its jail's exit to errors.As, so `yolo capture` exits
// with the jail's status, as for any jail that failed.
type forkBuildNotStarted struct {
	exit captureJailExit
	// said is the jail's last lines (jailTail.said), the hold offer left out; nil for none.
	said []string
	// boot is the record its refused boot left, nil when it left none.
	boot *entrypoint.BootRefusal
}

// Error is the headline alone, one line: what the jail said is its cause's Lines (buildCause), which
// its callers print each on a line of its own.
func (e forkBuildNotStarted) Error() string {
	if e.boot != nil {
		return "its build jail refused to start"
	}
	return fmt.Sprintf("its build jail exited %d before its build line ran", e.exit.rc)
}

// buildCause is what the jail said, as the launch's refusal, its warnings and the jail's gate say it
// (entrypoint.BuildCause): the boot's failed generators in plain words, or the jail's last lines.
// A YOLO BUG is a boot that refused to write a file a pack declares because the build jail mounts
// that place read-only, a place under a directory the jail's packs or core make writable
// (GenFailure.InWritableDir): the user's own jail writes it, so the seal is what refused a config
// the user's launch accepts (PPX-D42). A read-only place no pack makes writable is refused in the
// user's own jail too, which is the pack's to fix. seal is the packs the jail was
// sealed to (sealPacks).
func (e forkBuildNotStarted) buildCause(seal []string) *entrypoint.BuildCause {
	c := &entrypoint.BuildCause{Packs: seal}
	if e.boot != nil {
		for _, g := range e.boot.Failures {
			c.Lines = append(c.Lines, g.Lines()...)
			if g.ReadOnly && g.InWritableDir && g.Path != "" && g.Pack != "" {
				c.YoloBug = true
			}
		}
		return c
	}
	c.Lines = append([]string(nil), e.said...)
	return c
}

// configRefused reports whether the jail's own config was refused at its boot, for a reason that
// does not depend on what it built: a generator failed, and none at the tree's own directory. Every
// later build sealed to the same packs would meet the same refusal (buildReport.refusedSeal).
func (e forkBuildNotStarted) configRefused(f packload.Fork) bool {
	if e.boot == nil {
		return false
	}
	if f.IsTree() {
		into := "~/" + strings.TrimSuffix(f.Into, "/")
		for _, g := range e.boot.Failures {
			if g.Path == into || strings.HasPrefix(g.Path, into+"/") {
				return false
			}
		}
	}
	return true
}

func (e forkBuildNotStarted) Is(target error) bool { return target == errForkBuildNotStarted }
func (e forkBuildNotStarted) Unwrap() error        { return e.exit }

// forkBuildLineFailed is a build jail whose build line ran and failed: its script wrote the toolchain
// record, which it does first, and the jail exited non-zero. Apart from forkBuildNotStarted, whose
// jail never reached the line, because the two are told apart in every message: a build line's
// failure is the pack's or the build's to fix, and its own output, in its log, says why (PPX-D47).
// Its jail's exit to errors.As, so `yolo capture` exits with the jail's status.
//
// line is the build line's own exit status, as the capture driver recorded it
// (capture.InstallerStatusLeaf): the jail's exit is the driver's, 1 for every failure, so it says
// neither the line's status nor whether the line or the driver after it failed. 0 is a line that
// succeeded and a driver that failed afterwards; -1 is no record, so which of the two is unknown.
type forkBuildLineFailed struct {
	exit    captureJailExit
	line    int
	started bool // the pack-tree placement script reached its program's build block
	// oom is a build jail killed for running out of memory (buildKilledForMemory), and runtime is the
	// runtime it ran on, which says what to raise: a Podman machine's memory, or the container's.
	oom     bool
	runtime string
}

// newForkBuildLineFailed is the failure of a build jail that exited with exit, its line's status
// line, and said is the last output the jail printed.
func newForkBuildLineFailed(exit captureJailExit, line int, started bool, rt string, said []string) forkBuildLineFailed {
	e := forkBuildLineFailed{exit: exit, line: line, started: started}
	if buildKilledForMemory(exit.rc, said) {
		e.oom, e.runtime = true, rt
	}
	return e
}

// buildRuntimeOf is the runtime a build jail ran on: the launch's when it names one, else the one the
// build's staging recorded before its jail started.
func buildRuntimeOf(mode buildMode, staging string) string {
	if mode.runtime != "" {
		return mode.runtime
	}
	rt, _ := readForkBuildRuntime(staging)
	return rt
}

// buildKillLine matches the output of a build that was killed for running out of memory: the kernel's
// OOM killer, a runtime's OOMKilled, a SIGKILL a shell names, and a shell's own "Killed".
var buildKillLine = regexp.MustCompile(`(?i)out of memory|oom-?killer|oomkilled|sigkill|signal: killed|exit status 137|(?-i:\bKilled\b)`)

// buildKilledForMemory reports whether a build jail that exited rc was killed, which on a container
// runtime is the out-of-memory killer's doing: exit 137 (128 + SIGKILL), or the jail's last output says
// it was killed.
func buildKilledForMemory(rc int, said []string) bool {
	if rc == 137 {
		return true
	}
	for _, l := range said {
		if buildKillLine.MatchString(l) {
			return true
		}
	}
	return false
}

// Error says which failed and the status that says so, one line with no dash; for a build killed for
// running out of memory, what the Podman machine or the container needs, as the next step.
func (e forkBuildLineFailed) Error() string {
	var msg string
	switch {
	case e.line > 0:
		msg = fmt.Sprintf("the build line ran and failed with exit status %d", e.line)
	case e.line == 0:
		msg = fmt.Sprintf("the build line succeeded, then capturing its output failed; its build jail exited %d",
			e.exit.rc)
	default:
		msg = fmt.Sprintf("the build line started, and its build jail exited %d", e.exit.rc)
	}
	if !e.oom {
		return msg
	}
	if e.runtime == "podman" {
		return msg + "; the build was killed for running out of memory (OOM): the Podman machine is too small " +
			"for it, so run `podman machine stop && podman machine set --memory 8192 && podman machine start`, " +
			"then build again"
	}
	return msg + "; the build was killed for running out of memory (OOM): give the container runtime more " +
		"memory, then build again"
}

func (e forkBuildLineFailed) Unwrap() error { return e.exit }

// captureStreams are the writers a capture jail prints on: out and errw take the launch's own
// lines (run.Options.Stdout and Stderr), and jailOut and jailErr the JAIL'S OWN, what its runtime
// client and pid 1 print up to its ready, which the launch relays apart from its own
// (run.Options.JailStdout and JailStderr). A nil jail writer is the process's own stream, where any
// launch relays them. sessionOut and sessionErr are where the jail's first session's stdout and
// stderr go (run.Options.SessionStdout and SessionStderr), nil being this process's respective
// stream; a host verb's jails name this process's stderr for stdout (hostJailStdout). jailReady, when
// non-nil, is called once the jail's boot is done, after the last of its own lines (run.Options.OnJailReady).
type captureStreams struct {
	out, errw, jailOut, jailErr, sessionOut, sessionErr io.Writer
	jailReady                                           func()
	cleanupUnconfirmed                                  *bool
	lifetimeReturned                                    *bool
	// runtime is the runtime the build jail boots with (buildMode.runtime), "" for the one a launch
	// resolves: what a build run as a child names to it (forkBuildChildArgv's --runtime).
	runtime string
	// traceContext is the canonical W3C traceparent passed deliberately to fork-build-jail.
	traceContext string
	// perf and parentSpan are set for an in-process build jail reusing the parent's collector.
	perf       *perf.Log
	parentSpan *perf.Span
}

// notStartedLines are the lines that say why a build jail stopped before its build line, each
// indented by indent under the line naming the build: its cause, then who can fix it, retry being
// what builds it once fixed. nil for an err that is no such stop.
func notStartedLines(err error, seal []string, indent, retry string) []string {
	var ns forkBuildNotStarted
	if !errors.As(err, &ns) {
		return nil
	}
	c := ns.buildCause(seal)
	var lines []string
	for _, l := range c.Lines {
		lines = append(lines, indent+"  "+l)
	}
	if len(c.Lines) == 0 {
		return []string{indent + "Its output above says why: fix what it names, then " + retry + "."}
	}
	for _, l := range c.WhoFixes(retry) {
		lines = append(lines, indent+l)
	}
	return lines
}

// jailTail keeps the last lines a build jail prints on each of its four streams (writer,
// captureStreams), for forkBuildNotStarted to relay, each a line of its own, the hold offer
// (entrypoint.IsHoldOfferLine) left out: a step for a terminal at the refused boot, not what went
// wrong, which the first relay quoted in its place (PPX-D42). A jail the runtime refused, or whose boot
// failed, says why on its OWN two streams, and the launch's lines after that are only its keeper's
// account of the end ("keeper: done"); a launch that refused at a pre-flight started no container,
// so its own two streams are all it printed on. Either says so on ONE stream, and can take a few
// lines — the config gate's refusal is its verdict, the key and `yolo check` — while the stream it
// did not use carries what the launch printed before it, such as its flake source. So what it
// relays is the last jailTailLines lines of the stream that printed last, of the jail's own two
// when either printed (said).
//
// NOTHING, ONCE THE JAIL'S BOOT IS DONE (ready). pid 1 prints lines on a boot that succeeds too —
// a shared directory linked, no cgroup delegate — and a jail that stops after it says why in its
// session, whose lines reach the terminal and not this tail; what the launch prints then is its
// keeper's teardown. So a jail that stopped after its boot is relayed with nothing, and the next
// step points at the output above.
//
// Safe for the copy goroutines a child process's pipes run. Color is stripped and a carriage return
// starts a line again, so a styled or redrawn line is kept as a terminal shows it, and a line is cut
// at jailTailMaxLine bytes, since what it keeps ends up in a delivery reason the jail is handed.
type jailTail struct {
	mu      sync.Mutex
	seq     int
	streams [tailStreams]jailTailStream
	booted  bool
}

// The streams a jailTail keeps, one writer each.
const (
	tailLaunchOut = iota // the launch's own stdout (run.Options.Stdout)
	tailLaunchErr        // the launch's own stderr (run.Options.Stderr)
	tailJailOut          // the jail's own stdout: its runtime client's and pid 1's (run.Options.JailStdout)
	tailJailErr          // the jail's own stderr (run.Options.JailStderr)
	tailStreams
)

// jailTailStream is one stream's partial line and last lines, with the order its last line came in.
type jailTailStream struct {
	cur   []byte
	lines []string
	seq   int
}

const (
	// jailTailLines is how many of a stream's last lines jailTail relays.
	jailTailLines = 3
	// jailTailMaxLine bounds one line jailTail keeps.
	jailTailMaxLine = 1024
)

// jailTailANSI matches a CSI sequence, as run's launch log strips them.
var jailTailANSI = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]")

// writer is the writer for stream i, one of the tail* streams.
func (t *jailTail) writer(i int) io.Writer { return jailTailWriter{t: t, i: i} }

// tee is s with every writer teed into t, a nil jail writer standing for the process's own stream,
// and s's own jailReady still called: the writers the act hands the build jail.
func (t *jailTail) tee(s captureStreams) captureStreams {
	if s.jailOut == nil {
		s.jailOut = os.Stdout
	}
	if s.jailErr == nil {
		s.jailErr = progress.Guard(os.Stderr)
	}
	return captureStreams{
		out:        io.MultiWriter(s.out, t.writer(tailLaunchOut)),
		errw:       io.MultiWriter(s.errw, t.writer(tailLaunchErr)),
		jailOut:    io.MultiWriter(s.jailOut, t.writer(tailJailOut)),
		jailErr:    io.MultiWriter(s.jailErr, t.writer(tailJailErr)),
		sessionOut: s.sessionOut,
		jailReady: func() {
			t.ready()
			if s.jailReady != nil {
				s.jailReady()
			}
		},
		cleanupUnconfirmed: s.cleanupUnconfirmed,
		lifetimeReturned:   s.lifetimeReturned,
	}
}

// ready records that the jail's boot is done: from here said is "".
func (t *jailTail) ready() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.booted = true
}

type jailTailWriter struct {
	t *jailTail
	i int
}

func (w jailTailWriter) Write(p []byte) (int, error) {
	w.t.mu.Lock()
	defer w.t.mu.Unlock()
	s := &w.t.streams[w.i]
	for _, c := range p {
		switch c {
		case '\n':
			w.t.endLine(s)
		case '\r':
			s.cur = s.cur[:0]
		default:
			if len(s.cur) < jailTailMaxLine*2 {
				s.cur = append(s.cur, c)
			}
		}
	}
	return len(p), nil
}

// endLine keeps s's partial line as its newest when it holds anything but space.
func (t *jailTail) endLine(s *jailTailStream) {
	line := strings.TrimSpace(jailTailANSI.ReplaceAllString(string(s.cur), ""))
	s.cur = s.cur[:0]
	if line == "" || entrypoint.IsHoldOfferLine(line) {
		return
	}
	if len(line) > jailTailMaxLine {
		line = strings.ToValidUTF8(line[:jailTailMaxLine], "") + "…"
	}
	if s.lines = append(s.lines, line); len(s.lines) > jailTailLines {
		s.lines = s.lines[len(s.lines)-jailTailLines:]
	}
	t.seq++
	s.seq = t.seq
}

// recent is every line the tail kept, on all four streams, for a failure that reads the build's output
// once its jail has booted (said is only for a jail that stopped before).
func (t *jailTail) recent() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []string
	for i := range t.streams {
		out = append(out, t.streams[i].lines...)
	}
	return out
}

// said is the last lines of the stream that printed last, an unterminated line included: of the
// jail's own two streams when either printed, and of the launch's two otherwise; nil when none
// printed anything, or the jail's boot was done.
func (t *jailTail) said() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.booted {
		return nil
	}
	for i := range t.streams {
		if len(t.streams[i].cur) > 0 {
			t.endLine(&t.streams[i])
		}
	}
	for _, pair := range [][2]int{{tailJailOut, tailJailErr}, {tailLaunchOut, tailLaunchErr}} {
		last := &t.streams[pair[0]]
		if t.streams[pair[1]].seq > last.seq {
			last = &t.streams[pair[1]]
		}
		if last.seq > 0 {
			return append([]string(nil), last.lines...)
		}
	}
	return nil
}

// forkStagingError is a build whose pre-jail staging failed on the host (the capture store's stage or
// the previous run's witness), before its jail was started: infrastructure, not the build's verdict
// (packTreeInfraFailure).
type forkStagingError struct{ err error }

func (e forkStagingError) Error() string { return e.err.Error() }
func (e forkStagingError) Unwrap() error { return e.err }

// forkSourceError is a build that never reached its jail because its source could not be put in
// place: a checkout that failed, or for a patched fork a replay that failed. Nothing about the
// build line is known, so a patched fork records no outcome for it, but keeps it as the check's
// apply error (§5.2), which stops every act that would run the good build until the next check
// (PD-NF1).
type forkSourceError struct{ err error }

func (e forkSourceError) Error() string { return e.err.Error() }
func (e forkSourceError) Unwrap() error { return e.err }

// forkLockTimeout is a launch that waited forkBuildWaitBound for another build of the same key.
type forkLockTimeout struct{ msg string }

func (e forkLockTimeout) Error() string { return e.msg }
func (e forkLockTimeout) Unwrap() error { return pidlock.ErrTimedOut }

// buildFork builds b in a sealed capture jail and returns the admitted entry. A hit returns the
// existing entry and builds nothing, unless the mode forces a build. It says what it does on out,
// and every failure is returned, never fatal to the caller's process.
func buildFork(b forkBuild, mode buildMode, out, errw io.Writer, color bool) (*capture.Entry, error) {
	b = b.withInputTreeSHA()
	pr := richtext.Printer{W: out, Color: color}
	store := &capture.Store{Dir: paths.CapturesDir()}
	f := b.Fork
	if f.IsPackTree() && b.Commit == "" {
		// A PACK-TREE PROGRAM WITH NO DIGEST: its pack ships no source directory, so there is nothing
		// to stage and no revision to key a build on.
		return nil, fmt.Errorf("%s is built from pack %s's own tree, and the pack ships no %s", f.Bin, f.Pack, f.From)
	}
	if b.recipe() == "" {
		// A PATCHED FORK WITH NO SERIES READ, or anything else with no recipe: a build here would
		// be the upstream unpatched, admitted under a recipe no reader asks for.
		return nil, fmt.Errorf("fork %s is a patched fork, and its build was asked for with no series read", f.Key())
	}
	lockWait := advanceSpan(f, "build_lock_wait")
	waitStart, waited := time.Now(), false
	lk, err := pidlock.Acquire(b.lockPath(), mode.lock, func(pid int) {
		waited = true
		if mode.run != nil {
			mode.run.phase(fmt.Sprintf("waiting for pid %d's build of it, at most %s", pid, forkBuildWaitBound))
			return
		}
		pr.Printf("[dim]waiting for pid %d, which is building %s at %s (at most %s)[/dim]",
			pid, f.Bin, shortSHA(b.Commit), forkBuildWaitBound)
	})
	lockWait.End()
	switch {
	case errors.Is(err, pidlock.ErrHeld):
		return nil, fmt.Errorf("%w (%s at %s; lock: %s)", errForkBuildLocked, f.Key(), shortSHA(b.Commit), b.lockPath())
	case errors.Is(err, pidlock.ErrTimedOut):
		return nil, forkLockTimeout{fmt.Sprintf("waited %s for another build of %s at %s, and it has not finished "+
			"(pid %d holds its lock, %s)", forkBuildWaitBound, f.Key(), shortSHA(b.Commit), pidlock.Holder(b.lockPath()),
			b.lockPath())}
	case err != nil:
		return nil, err
	}
	defer lk.Release()
	if f.IsPackTree() && mode.afterLock == nil && !mode.force {
		// A WAITER TAKES THE WINNER'S RESULT (BG-D13): its entry, or its failure when this launch
		// waited for it, rather than repeating a failing build.
		mode.afterLock = func() (*capture.Entry, error, bool) { return packTreeAfterLock(b, store, waited, waitStart) }
	}
	entry, err := buildForkUnderLock(b, mode, store, pr, out, errw, color)
	if f.IsPackTree() {
		recordPackTreeOutcome(b, mode, err)
	}
	var deferred appleBuildDeferred
	if mode.settle != nil && !(mode.preRunErr != nil && errors.As(*mode.preRunErr, &deferred)) {
		sp := advanceSpan(f, "settle")
		mode.settle(entry, err)
		sp.End()
	}
	return entry, err
}

type preparedForkBuildWorkspace struct {
	staging, cname      string
	releaseWorkspace    func()
	workspaceLaunchHeld bool
	retainWorkspace     *bool
}

// prepareForkBuildWorkspace proves an old deterministic staging path is reclaimable, applies the
// Apple build admission gate, creates a fresh staging tree, and clears its old returned witness.
// Both single-build and batched builds use this exact ownership sequence before staging source.
func prepareForkBuildWorkspace(admitCtx context.Context, store *capture.Store, b forkBuild,
	mode buildMode, stagingID string) (*preparedForkBuildWorkspace, error) {
	if admitCtx == nil {
		admitCtx = context.Background()
	}
	staging := store.StagingDir(stagingID)
	cname := stagingJailName(staging)
	var releaseWorkspace func()
	workspaceLaunchHeld := false
	fail := func(err error) (*preparedForkBuildWorkspace, error) {
		if releaseWorkspace != nil {
			releaseWorkspace()
		}
		return nil, err
	}
	if captureWorkspaceArtifactsExist(staging, cname) {
		var locked bool
		releaseWorkspace, locked = run.TryWorkspaceLaunchLockFor(cname)
		workspaceLaunchHeld = locked
		if !locked {
			return fail(forkBuildWorkspaceOwnershipError(b, staging, cname,
				"workspace launch ownership is busy or could not be checked", "Wait for that workspace launch to finish, then retry the launch."))
		}
		if run.KeeperAlive(cname) {
			return fail(forkBuildWorkspaceOwnershipError(b, staging, cname,
				"the yolo process that closes the previous build jail is still running, or yolo could not check", "Wait for it to finish and make sure the container runtime is reachable, then run the launch again."))
		}
		oldRuntime, runtimeErr := readForkBuildRuntime(staging)
		if launchedRuntime, ok := run.LaunchedRuntime(cname); ok && slices.Contains(paths.AllRuntimes, launchedRuntime) {
			if runtimeErr == nil && oldRuntime != launchedRuntime {
				return fail(forkBuildWorkspaceOwnershipError(b, staging, cname,
					fmt.Sprintf("the saved runtime record %q disagrees with the runtime that started the build jail, %q", oldRuntime, launchedRuntime),
					"Ask the person who runs the host to confirm that build jail is gone and to delete only these two paths, then run the launch again."))
			}
			oldRuntime, runtimeErr = launchedRuntime, nil
		}
		if runtimeErr != nil || !slices.Contains(paths.AllRuntimes, oldRuntime) {
			return fail(forkBuildWorkspaceOwnershipError(b, staging, cname,
				"the original capture runtime cannot be established", "Have a host operator verify this specific capture has ended before clearing only these retained paths, then retry."))
		}
		if !(oldRuntime == "macos-user" && forkBuildRunReturned(staging)) {
			present, known := probeForkBuildContainer(admitCtx, cname, oldRuntime, forkBuildProbeTimeout)
			if !known || present {
				return fail(forkBuildWorkspaceNotReusable(b, staging, cname, oldRuntime, present, known))
			}
		}
		cleanupForkBuildWorkspace(staging, cname)
	}
	if err := appleRequiredBuildAdmission(admitCtx, mode.runtime, b.Fork.CaptureArg()); err != nil {
		return fail(err)
	}
	staging, err := store.Stage(stagingID)
	if err != nil {
		return fail(forkStagingError{err})
	}
	cname = actJailName(staging, mode.runtime)
	retained := false
	retainWorkspace := mode.retainWorkspace
	if retainWorkspace == nil {
		retainWorkspace = &retained
	}
	if err := os.Remove(forkBuildRunReturnedPath(staging)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fail(forkStagingError{fmt.Errorf("clearing the previous run's witness for build %s: %w", b.id(), err)})
	}
	return &preparedForkBuildWorkspace{staging: staging, cname: cname,
		releaseWorkspace: releaseWorkspace, workspaceLaunchHeld: workspaceLaunchHeld,
		retainWorkspace: retainWorkspace}, nil
}

// buildForkUnderLock is buildFork's act once the build's lock is held: the hit after the lock, the
// staged workspace and its source, the sealed jail, the admit and the receipt. The workspace is
// cleaned up when it returns, before the caller's settle.
func buildForkUnderLock(b forkBuild, mode buildMode, store *capture.Store, pr richtext.Printer, out, errw io.Writer,
	color bool) (*capture.Entry, error) {
	f := b.Fork
	started := time.Now()
	// A HIT AFTER THE LOCK: a launch that waited finds the entry the winner just admitted and uses
	// it, as the host floor re-checks after its wait, rather than building the same bytes twice. A
	// patched fork's waiter takes the winner's result, a failure included (afterLock, §6.6).
	switch {
	case mode.afterLock != nil:
		if entry, err, done := mode.afterLock(); done {
			if entry != nil && err == nil {
				recordBuildLedger(b, true, started)
				mode.run.markReused()
			}
			return entry, err
		}
	case !mode.force:
		if entry, _, err := b.resolve(store); err == nil {
			recordBuildLedger(b, true, started)
			mode.run.markReused()
			return entry, nil
		}
	}
	if f.IsPrebuilt() {
		// THE PREBUILT ARTIFACT (§7): fetched, verified and admitted by the host, under this lock.
		return admitPackTreePrebuiltUnderLock(b, mode, store)
	}
	if f.IsPackTree() && strings.TrimSpace(f.Build) == "" {
		// NO BUILD LINE, NO JAIL (BG-D5): the host lays out and admits the copy, under this lock.
		return admitPackTreeCopyUnderLock(b, mode, store, pr)
	}
	mode.run.startingJail()
	admitCtx := mode.admitCtx
	if admitCtx == nil {
		admitCtx = context.Background()
	}
	stagingID := "fork-" + b.id()
	prepared, err := prepareForkBuildWorkspace(admitCtx, store, b, mode, stagingID)
	if err != nil {
		return nil, err
	}
	staging, cname := prepared.staging, prepared.cname
	releaseWorkspaceLaunch := prepared.releaseWorkspace
	workspaceLaunchHeld := prepared.workspaceLaunchHeld
	mode.retainWorkspace = prepared.retainWorkspace
	defer func() {
		if releaseWorkspaceLaunch != nil {
			releaseWorkspaceLaunch()
		}
	}()
	defer func() {
		// TIMED: the wait for the jail to be known gone, its diagnostics kept, the workspace removed.
		defer advanceSpan(f, "cleanup").End()
		// The jail is the one the run recorded (stagingJailNameOr), not only the one predicted.
		cname := stagingJailNameOr(staging, cname)
		if !*mode.retainWorkspace {
			if !workspaceLaunchHeld {
				release, safe := forkBuildWorkspaceReclaimable(admitCtx, staging, cname)
				if safe {
					releaseWorkspaceLaunch = release
					workspaceLaunchHeld = true
				} else {
					*mode.retainWorkspace = true
				}
			}
			if !*mode.retainWorkspace {
				cleanupForkBuildWorkspace(staging, cname)
			}
		}
	}()
	if mode.runtime != "macos-user" {
		if err := prepareContainerForkBuildHome(staging, b.id()); err != nil {
			return nil, fmt.Errorf("fork build: %w", err)
		}
	}
	src := filepath.Join(staging, forkSourceLeaf)
	tree := ""
	sourceSp := advanceSpan(f, "source") // the series replayed into src/, or the source checked out
	if b.Series != nil {
		// A PATCHED FORK: the series replayed onto the commit on the host, in a scratch repository
		// outside this workspace, and the patched subdirectory copied into src/ (§5.1).
		switch {
		case b.Series.PatchBranch != nil:
			mode.run.phase("merging the patch branch")
		case b.Series.Len() == 0:
			mode.run.phase("checking out its upstream")
		default:
			mode.run.phase("replaying the series")
		}
		replayPacks := mode.packs
		if replayPacks == nil {
			replayPacks = packsrc.LaunchStore(paths.PacksDir())
		}
		if replayPacks.Ctx == nil {
			copied := *replayPacks
			copied.Ctx = admitCtx
			replayPacks = &copied
		}
		if tree, err = forkReplayIntoSource(replayPacks, b, src, mode.replaySpent, mode.sourceReplay); err != nil {
			what := "replaying the series onto"
			switch {
			case b.Series.PatchBranch != nil:
				what = "merging the patch branch into"
			case b.Series.Len() == 0:
				what = "checking out"
			}
			return nil, forkSourceError{fmt.Errorf("%s %s: %w", what, b.Entry.Label(), err)}
		}
		if mode.run == nil { // a launch's start line said it, before the build line ran
			if b.Series.PatchBranch != nil {
				pr.Printf("[bold]build[/bold] [cyan]%s[/cyan]  [dim]%s at %s + %s, in a build jail[/dim]",
					f.Key(), patchedBuildSource(f.Source), b.Entry.Label(), richtext.Escape(run.SeriesWhat(b.Series)))
			} else if b.Series.Len() == 0 {
				// AN UNMODIFIED EXTENSION: the upstream as it is, with nothing replayed.
				pr.Printf("[bold]build[/bold] [cyan]%s[/cyan]  [dim]%s at %s, in a build jail[/dim]",
					f.Key(), patchedBuildSource(f.Source), b.Entry.Label())
			} else {
				pr.Printf("[bold]build[/bold] [cyan]%s[/cyan]  [dim]%s at %s + %d %s (series %s), in a build jail[/dim]",
					f.Key(), patchedBuildSource(f.Source), b.Entry.Label(), b.Series.Len(),
					plural(b.Series.Len(), "patch", "patches"), b.Series.ShortDigest())
			}
			pr.Printf("[dim]  %s[/dim]", richtext.Escape(sealDisclosure(mode.runtime)+"; "+buildRuns(f, b.buildLine())))
		}
	} else if f.IsPackTree() {
		// A PACK-TREE PROGRAM: its pack's staged source directory, minus `.git`, in place of a
		// checkout (BG-D2), checked against the digest the build is keyed on.
		mode.run.phase("copying its pack's source")
		if err := stagePackTreeSource(admitCtx, f, b.Commit, src); err != nil {
			return nil, forkSourceError{err}
		}
		if mode.run == nil {
			pr.Printf("[bold]build[/bold] [cyan]%s[/cyan]  [dim]%s, in a build jail[/dim]", f.Label(), richtext.Escape(packTreeWhat(b)))
			pr.Printf("[dim]  %s[/dim]", richtext.Escape(sealDisclosure(mode.runtime)+"; "+buildRuns(f, f.Build)))
		}
	} else {
		mode.run.phase("checking out its source")
		var checkoutErr error
		if mode.sourceCheckoutCtx != nil || mode.sourceCheckoutNoWait {
			checkoutErr = checkOutForkSourceWithPolicy(f.Source, b.Commit, src, mode.sourceCheckoutCtx,
				mode.sourceCheckoutNoWait)
		} else {
			checkoutErr = checkOutForkSource(f.Source, b.Commit, src)
		}
		if checkoutErr != nil {
			return nil, forkSourceError{fmt.Errorf("checking out %s at %s: %w", f.Source, shortSHA(b.Commit), checkoutErr)}
		}
		if mode.run == nil {
			pr.Printf("[bold]build[/bold] [cyan]%s[/cyan]  [dim]%s at %s, in a build jail[/dim]", f.Key(), f.Source, b.Commit)
			pr.Printf("[dim]  %s[/dim]", richtext.Escape(sealDisclosure(mode.runtime)+"; "+buildRuns(f, b.buildLine())))
		}
	}
	sourceSp.End()
	var keyedCacheScope string
	var keyedCacheResults []buildcache.RestoreEntryResult
	if len(f.BuildCaches) > 0 {
		if mode.runtime == "macos-user" {
			noteKeyedCacheMsg(mode.run, pr, "keyed build caches skipped on macos-user (deferred to macOS follow-on)")
		} else if keyedRoot := paths.SealedKeyedCacheDir(); keyedRoot != "" {
			keyedCacheScope = forkKeyedCacheScope(f, b.Platform)
			evalCtx := forkKeyedCacheEvalContext(b, src, "")
			cacheStore := &buildcache.Store{Root: keyedRoot}
			var restoreErr error
			keyedCacheResults, restoreErr = cacheStore.RestoreAll(keyedCacheScope, evalCtx, buildCacheSpecs(f.BuildCaches))
			if restoreErr != nil {
				noteKeyedCacheWarn(mode.run, pr, errw, fmt.Sprintf("keyed build cache restore skipped: %v", restoreErr))
				keyedCacheResults = nil
			} else {
				for _, r := range keyedCacheResults {
					for _, w := range r.Warnings {
						noteKeyedCacheWarn(mode.run, pr, errw, w)
					}
					switch r.Hit {
					case "exact":
						noteKeyedCacheMsg(mode.run, pr, fmt.Sprintf("keyed build cache exact hit %q (%d paths)", r.Key, r.FilesRestored))
					case "prefix":
						noteKeyedCacheMsg(mode.run, pr, fmt.Sprintf("keyed build cache prefix hit %q (for %q, %d paths)", r.MatchedKey, r.Key, r.FilesRestored))
					default:
						noteKeyedCacheMsg(mode.run, pr, fmt.Sprintf("keyed build cache miss %q", r.Key))
					}
				}
			}
		}
	}
	runJail := mode.runJail
	if runJail == nil {
		runJail = func(staging string, b forkBuild, s captureStreams) int {
			return forkBuildRunJail(staging, b, s, color, captureAct{runtime: mode.runtime})
		}
	}
	// WHERE THE JAIL'S OUTPUT GOES: a jail launch's report sends it to the launch's log and the
	// build's own, never the terminal (buildreport.go); `yolo capture` streams it, the jail's own
	// lines where any launch relays them, the process's own streams.
	streams := captureStreams{out: out, errw: errw, jailOut: mode.jailStdout, sessionOut: mode.jailStdout,
		cleanupUnconfirmed: mode.retainWorkspace, lifetimeReturned: new(bool)}
	if mode.run != nil {
		streams = mode.run.streams()
		streams.cleanupUnconfirmed = mode.retainWorkspace
		streams.lifetimeReturned = new(bool)
	}
	if mode.run == nil && mode.keepJailOutput {
		if kept := openBuildJailOutput(staging, fmt.Sprintf("%s at %s", f.Key(), shortSHA(b.Commit))); kept != nil {
			defer kept.close()
			streams.jailOut = kept.tee(streams.jailOut, os.Stdout)
			streams.jailErr = kept.tee(streams.jailErr, progress.Guard(os.Stderr))
			streams.sessionOut = kept.tee(streams.sessionOut, os.Stdout)
			pr.Printf("[dim]  its build jail's output is in %s as it runs[/dim]", richtext.Escape(kept.path))
		}
	}
	mode.run.phase(buildJailPhase)
	// THE JAIL'S LAST LINES, kept as they stream past, the launch's and the jail's own apart: a jail
	// that stops before its build line ran is relayed with them (forkBuildNotStarted). Without a
	// report the jail's own go where the mode names (jailStdout), else where any launch relays them,
	// the process's own streams.
	tail := &jailTail{}
	streams = tail.tee(streams)
	streams.runtime = mode.runtime
	if mode.run != nil {
		if mode.run.r != nil && streams.perf == nil {
			streams.perf = mode.run.r.perf
		}
		if sp := mode.run.it.currentBuildSpan(); sp != nil {
			if streams.parentSpan == nil {
				streams.parentSpan = sp
			}
			if streams.traceContext == "" {
				if ctx, ok := sp.Context(); ok {
					streams.traceContext = ctx.String()
				}
			}
		}
	}
	// THE BUILD'S OWN WORKSPACE, as the build saw it: a link into it dangles once the build ends.
	workspace := forkBuildWorkspace(mode.runtime, b.id())
	ownershipUnproven := false
	packTreeCachesSaved := false
	saveKeyedCaches := func(cacheSrc string) {
		if len(keyedCacheResults) == 0 || keyedCacheScope == "" {
			return
		}
		keyedRoot := paths.SealedKeyedCacheDir()
		if keyedRoot == "" {
			return
		}
		cacheStore := &buildcache.Store{Root: keyedRoot}
		for _, r := range keyedCacheResults {
			if r.ExactExisted {
				continue
			}
			sr := cacheStore.SaveEntry(keyedCacheScope, cacheSrc, r.Key, r.Paths)
			switch sr.Status {
			case "saved":
				noteKeyedCacheMsg(mode.run, pr, fmt.Sprintf("keyed build cache saved %q (%d paths, %s)", sr.Key, sr.Files, humanBytes(sr.Bytes)))
			case "skipped-empty":
				noteKeyedCacheMsg(mode.run, pr, fmt.Sprintf("keyed build cache skipped empty %q", sr.Key))
			case "concurrent-exists":
				noteKeyedCacheMsg(mode.run, pr, fmt.Sprintf("keyed build cache %q already saved by concurrent build", sr.Key))
			case "failed":
				noteKeyedCacheWarn(mode.run, pr, errw, sr.Warning)
			}
		}
	}
	// TIMED, step by step: the build jail (with the wait for a build slot inside it, in a pool), the
	// wait for that jail to be known gone (reclaim), then the admission of its output into the store
	// (admit: the manifest read, the checks, the digest and the rename), and the receipt.
	var admitSp *perf.Span
	entry, m, err := captureStagedWithAdmission(admitCtx, store, staging,
		func() int {
			if releaseWorkspaceLaunch != nil {
				releaseWorkspaceLaunch()
				releaseWorkspaceLaunch = nil
				workspaceLaunchHeld = false
			}
			// THE HOST SLOT, held from just before the jail until reclaim has answered (FBD-D2).
			releaseHostSlot, slotOK := holdHostBuildSlot(f, mode, pr)
			defer releaseHostSlot()
			if !slotOK {
				return 130
			}
			jailSp := advanceSpan(f, "build_jail")
			rc := runJail(staging, b, streams)
			jailSp.End()
			*streams.lifetimeReturned = forkBuildRunReturned(staging)
			if !*streams.lifetimeReturned {
				if _, runtimeErr := readForkBuildRuntime(staging); runtimeErr == nil {
					*mode.retainWorkspace = true
				}
			}
			if rc != 0 {
				return rc
			}
			if !*streams.lifetimeReturned {
				fmt.Fprintln(errw, "yolo could not confirm the build finished cleanly, so it did not use the result. yolo kept the build folder for you to inspect.")
				return 1
			}
			if _, runtimeErr := readForkBuildRuntime(staging); runtimeErr != nil {
				fmt.Fprintln(errw, "yolo could not confirm which container runtime ran the build, so it did not use the result.")
				return 1
			}
			reclaimSp := advanceSpan(f, "reclaim")
			release, safe := forkBuildWorkspaceReclaimable(admitCtx, staging, stagingJailNameOr(staging, cname))
			reclaimSp.End()
			if !safe {
				*mode.retainWorkspace = true
				ownershipUnproven = true
				fmt.Fprintln(errw, "The build jail may still be running, so yolo did not use the result. yolo kept the build folder.")
				return 1
			}
			releaseWorkspaceLaunch = release
			workspaceLaunchHeld = true
			admitSp = advanceSpan(f, "admit")
			return 0
		},
		func(m *capture.Manifest) string {
			if f.IsTree() {
				return fmt.Sprintf("%s's build left no tree at ~/%s", f.Label(), packdecl.TreeReservedDir(f.Bin))
			}
			if f.IsPackTree() {
				return fmt.Sprintf("%s's build left nothing in the home (no ~/%s)", f.Label(), packdecl.PackTreeProgramDir(f.Bin))
			}
			return fmt.Sprintf("%s's build left nothing in the places yolo saves programs from (%s)", f.Key(),
				strings.Join(m.Surfaces, ", "))
		},
		func(m *capture.Manifest) string {
			if f.IsTree() {
				return treeAdmitProblem(m, f, workspace)
			}
			if f.IsPackTree() {
				// Save keyed build caches from the built program directory BEFORE prunePackTreeOutput
				// removes those build-cache paths from the capture tree (and before Admit moves out/).
				if len(keyedCacheResults) > 0 {
					progDir := filepath.Join(capture.TreeDir(filepath.Join(staging, captureOutLeaf)), filepath.FromSlash(packdecl.PackTreeProgramDir(f.Bin)))
					saveKeyedCaches(progDir)
					packTreeCachesSaved = true
				}
				// THE ENTRY HOLDS THE PROGRAM'S TWO PATHS AND NOTHING ELSE (BG-D4): anything else the build
				// wrote into the home is dropped here, and named in its log.
				dropped, err := prunePackTreeOutput(filepath.Join(staging, captureOutLeaf), m, f.Bin, buildCachePaths(f))
				if err != nil {
					return err.Error()
				}
				if len(dropped) > 0 {
					note := fmt.Sprintf("dropped %d %s the build wrote outside ~/%s and ~/%s, which the program's "+
						"entry does not carry: %s", len(dropped), plural(len(dropped), "path", "paths"),
						packdecl.PackTreeProgramDir(f.Bin), packdecl.PackTreeProgramLink(f.Bin), strings.Join(dropped, ", "))
					if mode.run != nil {
						mode.run.phase(note)
					} else {
						pr.Printf("[dim]  %s[/dim]", richtext.Escape(note))
					}
				}
				return packTreeAdmitProblem(m, f, workspace)
			}
			if why := missingProduces(m, f.Produces); why != "" {
				return why
			}
			if !strings.HasPrefix(b.Platform, "darwin/") {
				if why := containerHomeProblem(m); why != "" {
					return why
				}
			}
			return linksIntoTheBuild(m, workspace)
		}, mode.admitGuard)
	admitSp.End()
	if err != nil && mode.preRunErr != nil && *mode.preRunErr != nil {
		return nil, *mode.preRunErr
	}
	if err != nil && ownershipUnproven {
		// The build itself ran; what is unproven is that its jail is gone. That is no verdict on the
		// commit, so it is not reported as a failed build.
		recorded, _ := readForkBuildRuntime(staging)
		return nil, forkBuildRetained{fmt.Sprintf("the build of %s finished, but its capture jail %s is not yet known gone on %s; "+
			"yolo did not use its output and kept the build folder %s. Run the launch again once that jail has stopped.",
			f.Key(), stagingJailNameOr(staging, cname), runtimeLabel(recorded), staging)}
	}
	toolchain, terr := os.ReadFile(filepath.Join(staging, forkToolchainLeaf))
	var exit captureJailExit
	if err != nil && errors.As(err, &exit) && terr != nil {
		// THE BUILD LINE NEVER RAN: the jail's script writes the toolchain record first, so a jail
		// that exited without one stopped before it — a launch pre-flight that refused, a runtime
		// that would not start it, or a boot that failed — and never a build that failed, which a
		// PATCHED fork's record keeps apart (§8.1, PF-D21). Which it was, the jail said last.
		return nil, forkBuildNotStarted{exit: exit, said: tail.said(), boot: entrypoint.ReadBootRefusal(staging)}
	}
	if err != nil && errors.As(err, &exit) {
		// THE BUILD LINE RAN: the record says the script started (PPX-D47). Whether the line failed,
		// and with what status, or the driver after it, the driver's own record says.
		line := -1
		if st, ok := capture.ReadInstallerStatus(filepath.Join(staging, capture.InstallerStatusLeaf)); ok {
			line = st
		}
		return nil, newForkBuildLineFailed(exit, line, fileExists(filepath.Join(staging, capture.BuildStartedLeaf)),
			buildRuntimeOf(mode, staging), tail.recent())
	}
	if err != nil {
		return nil, err
	}
	if !packTreeCachesSaved {
		saveKeyedCaches(src)
	}
	defer advanceSpan(f, "receipt").End()
	receipt := entrypoint.BuildReceipt{
		Bin: f.Bin, Source: b.buildSource(), Key: entry.Key, Digest: capture.DigestHash(entry.Digest),
		Bytes: m.TotalBytes(), Path: entry.Root, Platform: m.Platform, Revision: b.effectiveCacheRevision(),
		Recipe: b.recipe(), Toolchain: strings.TrimSpace(string(toolchain)),
		Act: entrypoint.ReceiptActRecord, Time: time.Now(),
	}
	if b.Series != nil {
		receipt.Fork, receipt.Series, receipt.Tree = f.Key(), b.Series.Digest, tree
		receipt.Tag, receipt.Version = b.Entry.Tag, b.Entry.Version
		if b.Series.PatchBranch != nil {
			receipt.PatchBranch = b.Series.PatchBranch.Commit
		}
	}
	if err := entrypoint.AppendReceiptLine(capture.ReceiptsPath(entry.Root), receipt.Line()); err != nil {
		return nil, fmt.Errorf("saving the build record: %w", err)
	}
	recordBuildLedger(b, false, started)
	if mode.run != nil {
		// Folded into the build's result line, the move line for a patched build (PF-D8).
		mode.run.admitted(entry.Key, len(m.Entries), m.TotalBytes())
		return entry, nil
	}
	pr.Printf("[green]built[/green] %s  [cyan]%s[/cyan]  %d paths, %s  [dim]%s[/dim]",
		f.Key(), entry.Key, len(m.Entries), humanBytes(m.TotalBytes()), entry.Root)
	return entry, nil
}

// buildForksForLaunch is run.Options.BuildForks: the launch's builds (OQ-FP4). For each pinned fork
// it answers with the store key of its build at the pin — a hit when the store holds it, a build
// in a sealed jail when it does not — or with why there is none. It waits, bounded, for a build of
// the same key another launch is running, and then uses that build (FP-D1). It never fails the
// launch: a failed build is its fork's reason, printed by the fork's launcher in the jail (§9).
//
// A PATCHED fork gets its ADVANCE instead (patchedadvance.go; docs/reference/patched-forks.md §6,
// §7): its upstream checked, its series replayed and the newest fit built, the good build moved
// once that build is admitted, and the good build handed, which the request's Hand records.
//
// Every fork runs at once in the slot's pool (buildpool.go, XB-D10), which prints on errw; a
// launch with BuildSlot wired runs the forks there beside the patched extensions.
func buildForksForLaunch(req run.ForkBuildRequest, _, errw io.Writer, color bool) map[string]entrypoint.ForkDelivery {
	forks, _ := runBuildSlot(run.BuildSlotRequest{Forks: &req}, errw, color)
	return forks
}

// buildPlainForkForLaunch is one plain fork's build at a jail launch, the pool's key it: its start
// line, its build in the fork-build-jail child with its output kept off the terminal, and its result
// — the entry the jail materializes, or why there is none, with the build's last lines under the
// warning. After a Ctrl-C ended the launch's wait (PF-D57) it begins no build, since each would be a
// new wait the user had just declined, and one the Ctrl-C reached mid-build is stopped.
// buildCachePaths returns the build_caches path patterns a fork declares, for stripping from its capture.
func buildCachePaths(f packload.Fork) []string {
	var out []string
	for _, c := range f.BuildCaches {
		out = append(out, c.Paths...)
	}
	return out
}

// buildMissWhy formats resolveForkBuild's miss error as the clause appended to a build's start
// line and log (buildStart.why). Toolchain/image identity is not a cache key (BG-D3), so only
// no-prior, revision/tree-digest, and recipe-hash misses are reported.
func buildMissWhy(b forkBuild, err error) string {
	if err == nil {
		return ""
	}
	var miss *forkBuildMissError
	if !errors.As(err, &miss) {
		return ", " + err.Error()
	}
	switch miss.kind {
	case forkBuildMissNoPrior:
		return fmt.Sprintf(", no prior build exists in the capture store for (%s, %s, %s)",
			miss.bin, miss.platform, miss.source)
	case forkBuildMissRevision:
		what := "commit revision"
		if b.Fork.IsPackTree() {
			what = "tree digest"
		}
		return fmt.Sprintf(", %s changed (%s -> %s)",
			what, shortSHA(miss.oldRevision), shortSHA(miss.newRevision))
	case forkBuildMissRecipe:
		oldRecipe := shortSHA(miss.oldRecipe)
		if oldRecipe == "" {
			oldRecipe = "none"
		}
		return fmt.Sprintf(", build recipe changed at the same revision (%s -> %s)",
			oldRecipe, shortSHA(miss.newRecipe))
	default:
		return ", " + err.Error()
	}
}

// buildMissShortReason returns the closed-vocabulary short reason (BUI-D3) for a
// plain-fork or pack-tree cache miss.
func buildMissShortReason(b forkBuild, err error) string {
	if err == nil {
		return "reused"
	}
	var miss *forkBuildMissError
	if !errors.As(err, &miss) {
		return "rebuilding"
	}
	switch miss.kind {
	case forkBuildMissNoPrior:
		return "first build"
	case forkBuildMissRevision:
		if b.Fork.IsPackTree() {
			return "tree changed"
		}
		return "commit changed"
	case forkBuildMissRecipe:
		return "recipe changed"
	default:
		return "rebuilding"
	}
}

func buildPlainForkForLaunch(b forkBuild, rt string, report *buildReport, it *poolItem, color bool, missErr error) entrypoint.ForkDelivery {
	epr := richtext.Printer{W: it.stream(), Color: color}
	packTree := b.Fork.IsPackTree()
	stopped := func(what string) entrypoint.ForkDelivery {
		if packTree {
			epr.Printf("[yellow]%s[/yellow]", richtext.Escape(fmt.Sprintf("Warning: %s was not built from %s — a "+
				"Ctrl-C ended this launch's wait for its builds. The next launch builds it, or %s now.",
				b.Fork.Bin, packTreeWhat(b), packTreeRetry(b.Fork))))
			return entrypoint.ForkDelivery{Reason: buildOf(b) + " was " + what + ": a Ctrl-C ended the launch's " +
				"wait for its builds — the next launch builds it, or " + packTreeRetry(b.Fork) + " on the host"}
		}
		epr.Printf("[yellow]%s[/yellow]", richtext.Escape(fmt.Sprintf("Warning: %s was not built at %s — a Ctrl-C "+
			"ended this launch's wait for its fork builds, and this launch continues without %s. The next launch "+
			"builds it.", b.Fork.Key(), shortSHA(b.Commit), b.Fork.Bin)))
		return entrypoint.ForkDelivery{Reason: buildOf(b) +
			" was " + what + ": a Ctrl-C ended the launch's wait for its fork builds — the next launch builds it"}
	}
	// retry is what builds it once its cause is fixed: a pack-tree program's explicit build of its
	// pack (BG-D14), or a fork's capture.
	retry := "the next launch builds it, or `yolo capture " + b.Fork.Bin + "` now"
	if packTree {
		retry = "the next launch builds it, or " + packTreeRetry(b.Fork) + " now"
	}
	if it.stopped() {
		return stopped("not started")
	}
	release, ok := it.build()
	if !ok {
		if it.hostPinned() {
			return entrypoint.ForkDelivery{Reason: buildOf(b) + " was not started: " + hostPinSkipReason +
				" — the next launch builds it" + b.Fork.PrebuiltOptInClause(b.Platform)}
		}
		if it.refused() {
			// Not a Ctrl-C: another key's patch series does not apply and this launch refuses for it. The
			// refusal's ERROR block says so once, so no per-program warning repeats it.
			return entrypoint.ForkDelivery{Reason: buildOf(b) + " was not started: another fork's patch series " +
				"does not apply and the launch started no further builds"}
		}
		return stopped("not started")
	}
	defer release()
	if refused := report.refusedSeal(b.Fork); refused != nil {
		// ONE CAUSE, ONCE (buildcauses.go): sealed as a build jail of this launch that was refused,
		// which an earlier key's build, holding its slot before this one's, met.
		report.skipLine(b.Fork, refused, it.stream())
		return entrypoint.ForkDelivery{Reason: buildOf(b) +
			" was not started: its build jail would refuse to start on the host — the next launch builds it" +
			b.Fork.PrebuiltOptInClause(b.Platform), Cause: refused.cause}
	}
	ctx := it.context()
	start := buildStart{
		fork:        b.Fork,
		what:        b.Fork.Source + " at " + shortSHA(b.Commit),
		why:         buildMissWhy(b, missErr),
		shortReason: buildMissShortReason(b, missErr),
		line:        b.buildLine(),
	}
	if b.Fork.IsPackTree() {
		// Its subject is its pack's tree at its digest, and the line disclosed is the pack's own
		// `build`, which buildRuns says the placement around (BG-D4).
		start.what, start.line = packTreeWhat(b), b.Fork.Build
	}
	r := report.begin(start, it)
	bound := false
	entry, err := buildFork(b, buildMode{lock: pidlock.Mode{Wait: true, Bound: forkBuildWaitBound, Cancel: ctx.Done()},
		run: r, runJail: childJail(ctx, color, &bound), runtime: rt, admitCtx: ctx, sourceCheckoutCtx: ctx}, it.stream(), it.errStream(), color)
	switch {
	case err != nil && ctx.Err() != nil:
		r.fail("interrupted")
		return stopped("stopped")
	case err != nil:
		if bound {
			err = fmt.Errorf("it ran past the %s bound and was stopped: %w", forkBuildWaitBound, err)
		}
		var ns forkBuildNotStarted
		if errors.As(err, &ns) && !bound {
			// ITS JAIL STOPPED BEFORE ITS BUILD LINE: the cause on lines of its own, and who can fix it,
			// never the nested launch's last lines (PPX-D42).
			cause := ns.buildCause(sealPacks(b.Fork))
			r.failSaying(err.Error(), cause.Lines)
			cause.Log = r.logPath
			if ns.configRefused(b.Fork) {
				report.noteRefused(b.Fork, cause)
			}
			if packTree {
				// No "continues without": the readiness act stops the launch on a program it cannot
				// deliver (OQ-BG1's leaning, OQ-JR1), unless the missing-program hatch is set.
				epr.Printf("[yellow]%s[/yellow]", richtext.Escape(fmt.Sprintf("Warning: could not build %s from %s: "+
					"%v — nothing was stored", b.Fork.Bin, packTreeWhat(b), err)))
			} else {
				epr.Printf("[yellow]%s[/yellow]", richtext.Escape(fmt.Sprintf("Warning: could not build %s: %v — "+
					"nothing was stored, and this launch continues without %s", b.Fork.Key(), err, b.Fork.Bin)))
			}
			for _, l := range notStartedLines(err, sealPacks(b.Fork), "  ", retry) {
				epr.Print(richtext.Escape(l))
			}
			next := "the next launch builds it"
			if packTree {
				next += ", or " + packTreeRetry(b.Fork) + " on the host"
			}
			// Every pack-tree build refusal names the prebuilt opt-in where one is declared (BG-D21).
			return entrypoint.ForkDelivery{Reason: buildOf(b) +
				" was not started: " + err.Error() + " on the host — " + next + b.Fork.PrebuiltOptInClause(b.Platform),
				Cause: cause}
		}
		r.fail("failed")
		if packTree {
			// THE PROGRAM IS REFUSED, naming its log and its retry (BG-D14); the readiness act then stops
			// the launch on it, naming the hatch, unless the hatch is set (OQ-BG1's leaning).
			epr.Printf("[yellow]%s[/yellow]", richtext.Escape(fmt.Sprintf("Warning: could not build %s from %s (%v) — "+
				"nothing was stored. Retry: %s", b.Fork.Bin, packTreeWhat(b), err, packTreeRetry(b.Fork))))
		} else {
			epr.Printf("[yellow]%s[/yellow]", richtext.Escape(fmt.Sprintf("Warning: could not build %s (%v) — nothing "+
				"was stored, and this launch continues without %s. The next launch builds it again.", b.Fork.Key(), err,
				b.Fork.Bin)))
		}
		for _, l := range r.failureLines() {
			epr.Print(l)
		}
		if packTree {
			return entrypoint.ForkDelivery{Reason: buildOf(b) + " failed on the host (" + err.Error() +
				withBuildLog(failureLog(err, r.logPath)) + ") — retry: " + packTreeRetry(b.Fork) + " on the host" +
				b.Fork.PrebuiltOptInClause(b.Platform)}
		}
		return entrypoint.ForkDelivery{Reason: buildOf(b) + " failed on the host (" + err.Error() + withBuildLog(r.logPath) + ")"}
	}
	if packTree {
		// WHICH BYTES (§4): the result line names the source directory's tree digest in place of a commit.
		r.done("[green]built[/green] " + richtext.Escape(b.Fork.Label()+" at tree digest "+shortSHA(b.Commit)+
			"; this jail runs it"))
		return entrypoint.ForkDelivery{Key: entry.Key}
	}
	r.done("[green]built[/green] " + richtext.Escape(b.Fork.Label()+" at "+shortSHA(b.Commit)+"; this jail runs it"))
	return entrypoint.ForkDelivery{Key: entry.Key}
}

// withBuildLog is "; its log: <path>" for a build whose own log is at path, "" for none: what a failed
// build's reason carries, so the launch's refusal, which says the reason alone, names where the
// build's whole output is.
func withBuildLog(path string) string {
	if path == "" {
		return ""
	}
	return "; its log: " + path
}

// missingProduces names the `produces` paths the build's result lacks, or "" when it has them all.
// A build that exits 0 without its program is a FAILED build (§9), and admitting it would file an
// entry that materializes no program and satisfies every later lookup.
func missingProduces(m *capture.Manifest, produces []string) string {
	have := map[string]bool{}
	for _, e := range m.Entries {
		have[e.Path] = true
	}
	var missing []string
	for _, p := range produces {
		if !have[p] {
			missing = append(missing, p)
		}
	}
	if len(missing) == 0 {
		return ""
	}
	return "the build exited 0 but left none of " + strings.Join(missing, ", ") +
		" — the paths its pack declares under `produces`"
}

// linksIntoTheBuild names a link the build left pointing into its OWN WORKSPACE — the checkout it
// ran in, which is deleted when the build ends — or "" when there is none. Admitted, such a link is
// dangling in every jail that materializes the entry: the program is "there" and cannot start.
//
// `npm install -g .` is the common cause, and the reason this is a refusal rather than a lint:
// npm installs a FOLDER as a link to it, so the most natural build line for a Node fork produces
// exactly this, and the produces check alone passes it (the path exists — as a link). npm writes
// that link RELATIVE, so a relative target is resolved from where the link sat in the build jail's
// home (the manifest's Home) before it is compared.
//
// workspace is the build's workspace as the build saw it (forkBuildWorkspace): /workspace in a
// container build jail, the staging tree on macos-user, whose home is INSIDE it — so a link into the
// home, which the materialize carries and relocates, is not one into the workspace.
func linksIntoTheBuild(m *capture.Manifest, workspace string) string {
	under := func(p, dir string) bool { return dir != "" && (p == dir || strings.HasPrefix(p, dir+"/")) }
	for _, e := range m.Entries {
		if e.Kind != capture.KindSymlink {
			continue
		}
		resolved := e.Target
		if !path.IsAbs(resolved) {
			resolved = path.Join(m.Home, path.Dir(e.Path), resolved)
		}
		if under(resolved, workspace) && !under(resolved, m.Home) {
			return fmt.Sprintf("the build left %s as a link into its own workspace (%s), which is "+
				"deleted when the build ends — install a copy instead (for an npm package, "+
				"`npm install -g \"$(npm pack --silent)\"` rather than `npm install -g .`)", e.Path, e.Target)
		}
	}
	return ""
}

// captureStaged is THE CAPTURE ACT'S MIDDLE, shared by `yolo capture` of an installer and a fork's
// build: run the jail in the staged workspace, read the manifest it left beside the tree, refuse a
// failed jail, an empty delta and whatever check adds, and admit the entry. empty and check return
// the refusal's text, check "" for none.
func captureStaged(store *capture.Store, staging string, runJail func() int,
	empty func(*capture.Manifest) string, check func(*capture.Manifest) string) (*capture.Entry, *capture.Manifest, error) {
	return captureStagedWithAdmission(context.Background(), store, staging, runJail, empty, check, nil)
}

func captureStagedWithAdmission(admitCtx context.Context, store *capture.Store, staging string, runJail func() int,
	empty func(*capture.Manifest) string, check func(*capture.Manifest) string,
	admitGuard func(func() error) error) (*capture.Entry, *capture.Manifest, error) {
	if rc := runJail(); rc != 0 {
		return nil, nil, captureJailExit{rc: rc}
	}
	outDir := filepath.Join(staging, captureOutLeaf)
	m, err := capture.ReadManifest(outDir)
	if err != nil {
		return nil, nil, fmt.Errorf("reading the capture manifest: %w", err)
	}
	if len(m.Entries) == 0 {
		return nil, nil, fmt.Errorf("%s — nothing was stored", empty(m))
	}
	if check != nil {
		if why := check(m); why != "" {
			return nil, nil, fmt.Errorf("%s — nothing was stored", why)
		}
	}
	// The digest, the content-address lock wait and the freeze run before the guard: only the
	// short rename and completion run inside it, so no selection guard is held while waiting.
	entry, err := store.AdmitEntryGuarded(admitCtx, outDir, admitGuard)
	if err != nil {
		return nil, m, err
	}
	return entry, m, nil
}

// captureJailExit is a capture jail that exited non-zero, carrying its status so `yolo capture`
// exits with it, as it did before the act's middle was shared.
type captureJailExit struct{ rc int }

func (e captureJailExit) Error() string {
	return fmt.Sprintf("the capture jail exited %d — nothing was stored", e.rc)
}

// checkOutForkSource copies the pinned commit of source into dst: through the pack store, which
// checks the commit out once into a tree nothing edits again, then a copy, because that tree is
// shared and a build writes into its source directory.
//
// A COMMIT THIS MACHINE'S PACK STORE DOES NOT HOLD is fetched first, by the commit itself
// (forkFetchCommit; FP-D18): a fork lock that arrived with the config from the machine that pinned
// it names a commit this one never fetched, and before, every build here failed its checkout until a
// `yolo pack install`. The fetch moves no pin and no tag.
//
// THE COPY NEVER FOLLOWS A LINK: a symlink in the fork's repository is copied as a link, so it
// resolves inside the build jail, never on the host that copies it.
func checkOutForkSource(source, commit, dst string) error {
	checkoutStore := &packsrc.Store{Dir: paths.PacksDir()}
	fetchStore := packsrc.LaunchStore(paths.PacksDir())
	return checkOutForkSourceWithStores(source, commit, dst, checkoutStore, fetchStore)
}

// checkOutForkSourceWithPolicy is the plain preparation timer's source route: both store operations
// inherit task cancellation, and neither waits for another process's mirror lock.
func checkOutForkSourceWithPolicy(source, commit, dst string, ctx context.Context, noWait bool) error {
	checkoutStore := &packsrc.Store{Dir: paths.PacksDir(), Ctx: ctx, NoWait: noWait}
	fetchStore := packsrc.LaunchStore(paths.PacksDir())
	fetchStore.Ctx, fetchStore.NoWait = ctx, noWait
	return checkOutForkSourceWithStores(source, commit, dst, checkoutStore, fetchStore)
}

func checkOutForkSourceWithStores(source, commit, dst string, checkoutStore, fetchStore *packsrc.Store) error {
	a, err := packsrc.Parse(source)
	if err != nil {
		return err
	}
	res, err := forkCheckout(checkoutStore, a, commit)
	if err != nil {
		if checkoutStore != nil && checkoutStore.Ctx != nil && checkoutStore.Ctx.Err() != nil {
			return checkoutStore.Ctx.Err()
		}
		if ferr := forkFetchCommit(fetchStore, a, commit); ferr != nil {
			return fmt.Errorf("%w (fetching it: %w)", err, ferr)
		}
		if fetchStore != nil && fetchStore.Ctx != nil && fetchStore.Ctx.Err() != nil {
			return fetchStore.Ctx.Err()
		}
		if res, err = forkCheckout(checkoutStore, a, commit); err != nil {
			return err
		}
	}
	var checkoutCtx context.Context
	if checkoutStore != nil {
		checkoutCtx = checkoutStore.Ctx
	}
	return copySourceTree(checkoutCtx, res, dst)
}

// forkFetchCommit fetches commit of a's repository by its id, through the launch's store policy. A
// package var so a test can stand in for the network and inspect the timer's context/nonwaiting policy.
// forkReplayIntoSource is replayIntoSource, replaceable by a test that must not run git.
var forkReplayIntoSource = replayIntoSource

var forkFetchCommit = func(store *packsrc.Store, a packsrc.Addr, commit string) error {
	return store.FetchForkCommit(a, commit, nil)
}

// forkCheckout materializes a's commit and returns the directory to copy from. A package var so a
// test can stand a fixture tree in for the pack store's checkout.
var forkCheckout = func(store *packsrc.Store, a packsrc.Addr, commit string) (string, error) {
	r, err := store.Materialize(a, commit)
	if err != nil {
		return "", err
	}
	return r.Root, nil
}

// copySourceTree copies src to dst: directories, regular files with their permission bits, and
// symlinks as links. The pack store's completion marker and usage metadata sidecar at the tree's
// root are not the fork's.
func copySourceTree(ctx context.Context, src, dst string) error {
	abs, err := filepath.Abs(src)
	if err != nil {
		return err
	}
	return copySourceTreeSkipping(ctx, src, dst, map[string]bool{
		packsrc.TreeCompleteMarker: true,
		packsrc.TreeMetaFile:       true,
	}, filepath.Dir(abs))
}

// copySourceTreeSkipping copies src to dst leaving out skip, a set of slash-separated paths relative
// to src (and their subtrees) — packload.PackTreeDigestSkip for a pack-tree source, so the build is
// handed exactly the bytes its digest read. A directory is made, a regular file is copied with its
// permission bits, and a SYMLINK IS COPIED AS A LINK AND NEVER FOLLOWED. A device, socket or pipe is
// not source, and is left out.
//
// The read follows no link even under a race (internal/nofollow): a source tree may be a dev
// override's checkout an agent can write, and an entry swapped for a symlink to ~/.ssh between its
// listing and its read fails the copy instead of putting the host's bytes into a build.
//
// THE WRITES NEVER GO THROUGH A LINK EITHER: every entry is created fresh (Mkdir, Symlink, and a file
// opened O_EXCL|O_NOFOLLOW), so one that already exists fails the copy. On a case-insensitive staging
// volume a source holding both `Lib` (a link to /etc) and `lib/x` would otherwise write x through the
// link; here `lib` meets the link as an existing entry and the copy stops. Only the root may exist
// already, as a real directory.
//
// HOW src IS REACHED is base's (BG-D23): base and its ancestors are yolo's or the user's own (a
// pack's root, the pack store's checkout's parent), whose links, a user's included, are followed as
// the OS does, and nothing from base down to src and below is followed (nofollow.WalkBelow). An empty
// base is a dev override's checkout, any of whose ancestors an agent may write, reached from /
// following only root's links (nofollow.Walk, BG-D22); packload.Fork.SourceBase says which.
func copySourceTreeSkipping(ctx context.Context, src, dst string, skip map[string]bool, base string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	walk := func(visit func(nofollow.Entry) error) error {
		if base == "" {
			return nofollow.Walk(src, skip, visit)
		}
		return nofollow.WalkBelow(base, src, skip, visit)
	}
	return walk(func(e nofollow.Entry) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		target := filepath.Join(dst, e.Rel)
		switch e.Kind {
		case nofollow.Dir:
			if e.Rel == "." {
				if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
					return err
				}
				if err := os.Mkdir(target, e.Perm|0o700); err == nil || !errors.Is(err, fs.ErrExist) {
					return err
				}
				if fi, err := os.Lstat(target); err != nil || !fi.IsDir() {
					return fmt.Errorf("the build's staging %s exists and is not a directory", target)
				}
				return nil
			}
			return os.Mkdir(target, e.Perm|0o700)
		case nofollow.Symlink:
			return os.Symlink(e.Target, target)
		case nofollow.File:
			out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, e.Perm|0o600)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, e.File); err != nil {
				out.Close()
				return err
			}
			// The umask does not get a say: the exec bits are part of a tree's digest (treedigest),
			// and a pack-tree build checks its staged copy against the digest it was keyed on.
			if err := out.Chmod(e.Perm | 0o600); err != nil {
				out.Close()
				return err
			}
			return out.Close()
		}
		return nil
	})
}

// containerForkBuildHome is the HOME a container fork or tree build's jail captures: a directory of
// its own under /workspace, named for the build id — the container counterpart of macos-user's
// per-build staging home (macosuser.CaptureStagingHome). Because it is not /home/agent, a literal
// "/home/agent" in the build's sources is no reference to the capture home, and what the scanner
// reports is a reference the build itself made to its $HOME.
func containerForkBuildHome(id string) string {
	if id == "" {
		id = "build"
	}
	return path.Join(containerWorkspace, "home-"+id)
}

// prepareContainerForkBuildHome creates the build's home in the host workspace, which /workspace
// binds: capture.Run requires its home to exist before the build runs. id must be one path component.
func prepareContainerForkBuildHome(workspace, id string) error {
	if id == "" {
		id = "build"
	}
	if strings.ContainsAny(id, "/\x00") || id == "." || id == ".." {
		return fmt.Errorf("fork build id %q is not a single path component", id)
	}
	return os.MkdirAll(filepath.Join(workspace, "home-"+id), 0o755)
}

// forkBuildJailArgv is the build jail's command: capture-run around the fork's build command line,
// with capture's --out, its --home (containerForkBuildHome(id)) and full reference scan, as
// captureJailArgv has them. The home is under the workspace bind, so the capture's moves are renames
// without a --surface-root-of. The build is ONE command line (packdecl), run by bash in the checkout,
// after the image's identity is written beside out/ — the toolchain record (OQ-FP2), which never goes
// in the manifest.
func forkBuildJailArgv(build, id string) []string {
	script := "cat " + jailImageIdentityPath + " > " +
		shquote.Quote(path.Join(containerWorkspace, forkToolchainLeaf)) + " 2>/dev/null || true\n" +
		"cd " + shquote.Quote(path.Join(containerWorkspace, forkSourceLeaf)) + " && " + build
	return []string{
		"yolo", "internal", "capture-run",
		"--out=" + path.Join(containerWorkspace, captureOutLeaf),
		"--home=" + containerForkBuildHome(id),
		"--scan-content-refs",
		"--end-process-group",
		"--line-status=" + path.Join(containerWorkspace, capture.InstallerStatusLeaf),
		"--", "env", "YOLO_BYPASS_SHIMS=1", "TMPDIR=" + path.Join(containerWorkspace, "tmp"), "bash", "-c", script,
	}
}

// forkBuildRunJail runs b's build in the capture jail UNDER THE SEAL, with the pack selection
// narrowed to the fork and its base (FP-D9) — or, for a PATCHED EXTENSION, to the contributing pack
// alone (PPX-D5): its toolchain is the image's, so no agent pack has anything to add to it.
//
// on, at most one, is what its caller decided of the jail (captureAct), as runCaptureJail takes it.
func forkBuildRunJail(workspace string, b forkBuild, s captureStreams, color bool, on ...captureAct) int {
	// Every build carries its line and id for the macos-user arm (macosuser.RunForkBuildAct). A fork's,
	// plain or PATCHED (PF-D97): by now buildFork has replayed a patched fork's series into the
	// workspace's src/, so that arm building the checkout with the fork's line builds the patched
	// tree. A PATCHED EXTENSION's too: its line may be "" (PPX-D3), and that arm runs the tree's
	// script — the optional line, then the copy into seal.tree's reserved directory — as a container
	// build jail runs treeBuildJailArgv.
	//
	// A PACK-TREE program's line is its placement script, copying from where this jail stages the
	// source (buildLineFor): the darwin act's checkout on macos-user.
	rt := ""
	if len(on) > 0 {
		rt = on[0].runtime
	}
	line := b.buildLineFor(rt)
	id := b.id()
	seal := &captureSeal{only: sealPacks(b.Fork), tree: sealTree(b.Fork), build: line, id: id, nodeFloor: b.Fork.NodeFloor,
		parentImagePackages: b.parentImagePackages}
	argv := buildJailArgv(b.Fork, line, id)
	if rt != "macos-user" {
		if err := prepareContainerForkBuildHome(workspace, id); err != nil {
			fmt.Fprintf(s.errw, "fork build: %v\n", err)
			return 1
		}
	}
	if s.perf != nil {
		act := captureAct{runtime: rt, perf: s.perf, parentSpan: s.parentSpan}
		return runCaptureJail(workspace, b.Fork.Bin, argv, seal, s, color, act)
	}
	return runCaptureJail(workspace, b.Fork.Bin, argv, seal, s, color, on...)
}

// sealPacks are the packs a build jail's selection is narrowed to: a fork and its base, or a
// patched extension's contributing pack — and the base of every other fork that pack declares, and
// in turn every base those bases fork (Fork.PackBases), without which the narrowed selection is
// refused for a fork whose base it lacks (PPX-D39). Every other gate that asks whether another pack provides what one names is skipped for
// a narrowed selection (run's selectionNarrowed), so nothing more is carried for those.
func sealPacks(f packload.Fork) []string {
	out := []string{f.Pack}
	if !f.IsTree() && f.Base != "" { // a pack-tree program forks nothing: its own pack alone (BG-D2)
		out = append(out, f.Base)
	}
	for _, b := range f.PackBases {
		if !slices.Contains(out, b) {
			out = append(out, b)
		}
	}
	return out
}

// sealTree is the name a patched extension's build jail is told it builds, "" for a fork's.
func sealTree(f packload.Fork) string {
	if f.IsTree() {
		return f.Bin
	}
	return ""
}

// buildJailArgv is f's build jail command around build, its build line (forkBuild.buildLine): a
// fork's (forkBuildJailArgv) or a tree's (treeBuildJailArgv).
func buildJailArgv(f packload.Fork, build, id string) []string {
	if f.IsTree() {
		return treeBuildJailArgv(build, f.Bin, id)
	}
	return forkBuildJailArgv(build, id)
}

// treeBuildJailArgv is a PATCHED EXTENSION's build jail command (docs/reference/pi-extensions.md
// §7.1, PPX-D5): capture-run, as a fork's, around a script that writes the toolchain record first —
// the image's identity and the version of the image's own node and npm, which the build runs with
// (PF-D39 reads the record's absence as a jail that never ran its build line) — then runs the
// optional build line in the checkout with the image's /bin first on PATH, and ends in ONE FIXED
// STEP: the checkout, links kept as links, copied into the reserved directory under ~/.local
// (packdecl.TreeReservedDir), which the capture driver already walks.
//
// The build line runs in a subshell, so a `cd` inside it cannot move the copy's source, and on lines
// of its own inside it: a build line ending in a `# comment`, which a fork's build takes, would
// otherwise comment out the subshell's close and the final copy, and bash would refuse the script.
// A build line holds no newline (packdecl refuses one), so it cannot close the subshell early.
func treeBuildJailArgv(build, name, id string) []string {
	src := path.Join(containerWorkspace, forkSourceLeaf)
	toolchain := shquote.Quote(path.Join(containerWorkspace, forkToolchainLeaf))
	script := "{ cat " + jailImageIdentityPath + " 2>/dev/null; printf ' node %s npm %s' " +
		"\"$(/bin/node --version 2>/dev/null)\" \"$(/bin/npm --version 2>/dev/null)\"; } > " + toolchain + " || true\n" +
		"export PATH=/bin:/usr/bin:\"$PATH\"\n" +
		"cd " + shquote.Quote(src)
	if strings.TrimSpace(build) != "" {
		script += " && (\n" + build + "\n)"
	}
	script += " && mkdir -p \"$HOME\"/" + shquote.Quote(packdecl.TreeReservedRoot) +
		" && cp -a " + shquote.Quote(src) + " \"$HOME\"/" + shquote.Quote(packdecl.TreeReservedDir(name))
	return []string{
		"yolo", "internal", "capture-run",
		"--out=" + path.Join(containerWorkspace, captureOutLeaf),
		"--home=" + containerForkBuildHome(id),
		"--scan-content-refs",
		"--end-process-group",
		"--line-status=" + path.Join(containerWorkspace, capture.InstallerStatusLeaf),
		"--", "env", "YOLO_BYPASS_SHIMS=1", "TMPDIR=" + path.Join(containerWorkspace, "tmp"), "bash", "-c", script,
	}
}

// treeAdmitProblem is a PATCHED EXTENSION's admit (docs/reference/pi-extensions.md §7.1, PPX-D5),
// "" when the build may be admitted. Beside the empty-delta refusal captureStaged makes, and the link
// check every build gets (linksIntoTheBuild), three checks, each one a failed build:
//
//   - nothing in the delta lies outside the reserved directory: the tree would not carry it;
//   - every `produces` path exists in the tree, joined onto the reserved directory, since a tree's
//     produces are tree-relative where a program's are home-relative;
//   - the full content scan finds no reference to the build jail's home: the tree lands at another
//     path in every jail and at the host, so the relocation a program gets cannot rescue it (it
//     rewrites one home prefix into another, and a tree also moves within the home).
func treeAdmitProblem(m *capture.Manifest, f packload.Fork, workspace string) string {
	reserved := packdecl.TreeReservedDir(f.Bin)
	have := map[string]bool{}
	var strays []string
	for _, e := range m.Entries {
		have[e.Path] = true
		if e.Path == reserved || strings.HasPrefix(e.Path, reserved+"/") || strings.HasPrefix(reserved, e.Path+"/") {
			continue
		}
		strays = append(strays, e.Path)
	}
	if len(strays) > 0 {
		return fmt.Sprintf("the build left %d %s outside the tree it delivers (%s), which the tree would "+
			"not carry — point the build line's tools at the checkout (a cache or a store under ./), "+
			"so nothing of the build lands in the home", len(strays), plural(len(strays), "path", "paths"),
			strings.Join(sampleOf(strays, 3), ", "))
	}
	if !have[reserved] {
		return fmt.Sprintf("the build left no tree at ~/%s", reserved)
	}
	var missing []string
	for _, p := range f.Produces {
		if !have[reserved+"/"+p] {
			missing = append(missing, p)
		}
	}
	if len(missing) > 0 {
		return "the build exited 0 but its tree has none of " + strings.Join(missing, ", ") +
			" — the paths its pack declares under `produces`, relative to the tree"
	}
	var refs []string
	seen := map[string]bool{}
	for _, r := range m.AbsoluteRefs {
		rel := strings.TrimPrefix(strings.TrimPrefix(r.Path, reserved), "/")
		if !seen[rel] {
			seen[rel] = true
			refs = append(refs, rel)
		}
	}
	refs = append(refs, m.NotRelocatable...)
	if len(refs) > 0 || m.RefScan != capture.RefScanFull {
		if m.RefScan != capture.RefScanFull {
			refs = append(refs, "(the full content scan did not run)")
		}
		return fmt.Sprintf("the tree names the build jail's home %s in %s — the tree lands at another "+
			"path in every jail and at the host, where such a reference breaks; have the build leave "+
			"relative paths", m.Home, strings.Join(sampleOf(refs, 3), ", "))
	}
	// The workspace the build ran in, by its runtime (forkBuildWorkspace): /workspace in a container
	// build jail, the build's staging tree on macos-user.
	return linksIntoTheBuild(m, workspace)
}

// forkBuildWorkspace is the workspace of the build whose id is id, at the path the build itself ran
// in, by the runtime its jail boots with: /workspace in a container build jail, and on macos-user the
// build's staging tree (macosuser.ForkBuildStagingRoot), which its home and its checkout are both in.
func forkBuildWorkspace(rt, id string) string {
	if rt == "macos-user" {
		return macosuser.ForkBuildStagingRoot("", id)
	}
	return containerWorkspace
}

// forkBuildPlatform is the platform a build jail booted with rt makes a build for: darwin on this
// machine's architecture under macos-user (FP-D24), whose build runs as the sandbox account on the
// Mac itself, and the container jail's otherwise (captureJailPlatform). A build's lock, staging and
// hit check are keyed on it, and its receipt records the one the build reported.
func forkBuildPlatform(rt string) string {
	if rt == "macos-user" {
		return "darwin/" + goruntime.GOARCH
	}
	return captureJailPlatform()
}

// captureSeal is what makes a capture jail SEALED (run.Options.Sealed, run/seal.go): a fork
// build's, whose selection is narrowed to the packs entries in only — and, for a patched
// extension's build, to the extension's name (tree), which the jail is told
// (run.Options.SealedTree) — or an INSTALLER capture's (installer), which runs a vendor script
// fetched unpinned from the internet and so gets no credential, host service or host file either.
// An installer capture narrows to the target pack (only = []string{target.Pack}) and is no build:
// it has no build line, id or tree, and its macos-user arm is the installer act.
//
// build and id are a build's line and its build's id — a plain fork's (FP-D24), a patched fork's,
// whose series buildFork has replayed into the checkout first (PF-D97), or a patched extension's,
// whose line may be "" (PPX-D3) — which the macos-user arm runs itself (macosuser.RunForkBuildAct,
// with TreeDir for a tree), since it has no container to run buildJailArgv in.
type captureSeal struct {
	only      []string
	tree      string
	build, id string
	nodeFloor string
	installer bool
	// parentImagePackages is the launch's effective packages (forkBuild.parentImagePackages), nil when not carried.
	parentImagePackages []any
	// parentLaunch is what the launch that started this build proved (forkBuild.parentProof), nil for nothing.
	parentLaunch *run.ParentLaunch
}

// forkBuild reports whether s is a build's seal (a fork's or a patched extension's): not nil, and
// not an installer capture's. Those are the capture jails whose host act records the build's
// runtime and whose macos-user arm is the build act.
func (s *captureSeal) forkBuild() bool { return s != nil && !s.installer }

func forkKeyedCacheScope(f packload.Fork, platform string) string {
	kind, target := "program", f.Bin
	if f.IsTree() {
		kind, target = "files", f.Into
	}
	if platform == "" {
		platform = goruntime.GOOS + "/" + goruntime.GOARCH
	}
	return buildcache.ScopeID(f.Pack, kind, target, platform)
}

func forkKeyedCacheEvalContext(b forkBuild, src, imageIdentity string) buildcache.EvalContext {
	platform := b.Platform
	if platform == "" {
		platform = goruntime.GOOS + "/" + goruntime.GOARCH
	}
	osName, archName, _ := strings.Cut(platform, "/")
	branch := ""
	if b.Fork.Source != "" {
		if addr, err := packsrc.Parse(b.Fork.Source); err == nil {
			branch = addr.Ref
		}
	}
	if b.Entry.Tag != "" {
		branch = b.Entry.Tag
	}
	return buildcache.EvalContext{
		SrcDir:    src,
		Platform:  platform,
		OS:        osName,
		Arch:      archName,
		Branch:    branch,
		Toolchain: buildcache.ToolchainID(imageIdentity, b.Fork.NodeFloor),
	}
}

func buildCacheSpecs(in []packdecl.BuildCache) []buildcache.CacheSpec {
	out := make([]buildcache.CacheSpec, len(in))
	for i, c := range in {
		out[i] = buildcache.CacheSpec{
			Key:         c.Key,
			RestoreKeys: c.RestoreKeys,
			Paths:       c.Paths,
		}
	}
	return out
}

func noteKeyedCacheMsg(run *buildRun, pr richtext.Printer, msg string) {
	if run != nil {
		run.phase(msg)
		return
	}
	if pr.W != nil {
		pr.Printf("[dim]  %s[/dim]", richtext.Escape(msg))
	}
}

func noteKeyedCacheWarn(run *buildRun, pr richtext.Printer, errw io.Writer, msg string) {
	if run != nil {
		run.phase("Warning: " + msg)
	} else if pr.W != nil {
		pr.Printf("[yellow]  Warning: %s[/yellow]", richtext.Escape(msg))
	}
	if errw != nil {
		fmt.Fprintf(errw, "Warning: %s\n", msg)
	}
}
