package run

import (
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/broker"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/prune"
	"github.com/mschulkind-oss/yolo-jail/internal/setupcensus"
)

// appleContainerBaseMounts builds the Apple Container base mounts: single
// writable /home/agent (device-limit workaround), this workspace's tool disk at
// /mise, and bare --tmpfs scratch dirs.
//
// THE TOOL DISK IS THIS WORKSPACE'S OWN (OQ-MB1, actooldisk.go): a named volume, so an
// ext4 disk image with case-sensitive names, and one per workspace, because a disk
// attaches to one VM at a time and a shared one let only one workspace's jail run.
//
// cache_relocations are skipped here (one warning for the whole set, not one per
// entry). Not because the backend cannot nest a bind mount — this very function
// mounts GlobalCache() at /home/agent/.cache inside the wsState → /home/agent
// mount, which is the same nesting depth a relocation needs — but because it is
// a separate mount path built around the single-writable-/home/agent device
// limit and nobody has verified relocation on real Apple Container hardware.
// Skipping loudly beats half-applying: a relocation that silently did not take
// leaves the jail writing the very bytes the user moved back onto the filesystem
// they moved them off.
//
// PACK-DECLARED HOME DIRS COME IN TWO TIERS AND THE SINGLE BIND ANSWERS ONLY ONE.
// Getting this wrong shipped a real bug (#39), so both are stated here:
//
//   - WritableDirs (per-workspace) needs no handling. Apple Container mounts the
//     whole wsState at /home/agent read-write in one bind, so every declared home
//     path is already writable and its writes already land in wsState — the same
//     per-workspace tier podman gives it with an explicit -v. A silent SUCCESS.
//   - SharedDirs (machine-wide) DOES need handling, and is mounted below. These
//     come from GlobalHome precisely so a credential outlives the workspace, and
//     the single bind puts them in wsState instead. Left to the bind it is a
//     silent DEGRADATION: ~/.claude-shared-credentials keeps working, so nothing
//     errors, but it is per-workspace forever and every new workspace demands a
//     fresh /login.
//
// The tell that separates them: ask which SIDE of the mount the podman argv reads
// from. wsState → the bind already covers it. paths.GlobalHome() → it does not,
// because that is a different directory on the host and no bind here reaches it.
func appleContainerBaseMounts(rt string, runFlags []string, workspace string, in *assembleInput, out printer) []string {
	wsState := in.wsState
	// The line is the setup census's notice for this cell (internal/setupcensus), docs/reference/backend-parity.md
	// §4's second call site beside the macos-user notice block.
	if len(in.cacheRelocations) > 0 {
		out.print(setupcensus.Warning(setupcensus.AppleContainer, "cache_relocations").
			Line(cacheRelocationSubdirs(in.cacheRelocations)))
	}
	runCmd := append([]string{rt, "run"}, runFlags...)
	runCmd = append(runCmd,
		"-v", workspace+":/workspace",
		"-v", wsState+":/home/agent",
		"-v", in.cacheSource()+":/home/agent/.cache",
		"-v", in.miseSource(prune.MiseVolumeName(in.cname))+":/mise",
	)
	// Every scratch dir is a bare tmpfs here: the four scratch slots podman backs with named
	// volumes, then /run and /dev/shm. The same two lists the persistence map reads.
	for _, s := range prune.ScratchSlots {
		runCmd = append(runCmd, "--tmpfs", s.Dest)
	}
	for _, d := range alwaysTmpfsDirs {
		runCmd = append(runCmd, "--tmpfs", d)
	}
	// The machine-wide tier, nested inside the /home/agent bind exactly as
	// GlobalCache is above. This costs ONE mount per declared shared dir — two
	// today across every shipped pack (claude's and agy's) — not one per file in
	// them, so the mount-count pressure that forced the single-writable-home shape
	// in the first place is not meaningfully changed by it. (The issue reporting
	// this named a specific limit of 22; that number appears nowhere in this repo,
	// so it is deliberately not repeated here. What the repo knows is that there IS
	// a limit and that the single-home bind exists to respect it.)
	//
	// storage.EnsureGlobalStorage MkdirAlls every EmbeddedSharedDirs() under GlobalHome
	// on every backend, and runContainer's ensureSharedDirSources the selected packs' own (a
	// configured pack's included) on both container backends, so the host side exists
	// before this argv runs.
	//
	// NO MOUNTPOINT IS PRE-CREATED under wsState, and that is checked rather than
	// assumed: nothing creates <wsState>/.cache either, yet the GlobalCache mount
	// above lands at /home/agent/.cache on this backend today. The mountpoint is
	// auto-created inside the READ-WRITE parent bind. (podman needs the mountpoint
	// pre-created only because ITS /home/agent base is `:ro`, where crun's mkdirat
	// fails EROFS — see podmanBaseMounts. The two backends differ here for a reason
	// that is about the parent mount's mode, not about the nested dir.)
	//
	// None under the seal (seal.go): a fork build is handed no machine-scope directory.
	if !in.sealed {
		for _, dir := range packload.SharedDirs(in.packs) {
			runCmd = append(runCmd, "-v",
				filepath.Join(paths.GlobalHome(), dir)+":/home/agent/"+dir)
		}
	}
	if in.sealed && in.sealedBuildCache != "" {
		runCmd = append(runCmd, "-v", in.sealedBuildCache+":"+sealedBuildCacheContainerDir)
	}
	if !in.sealed && in.scratchDir != "" {
		runCmd = append(runCmd, "-v", in.scratchDir+":"+paths.ContainerScratchDir)
	}
	return runCmd
}

// cacheSource is the host side of the jail's ~/.cache: the machine's shared cache, or a sealed
// build's own (assembleInput.cacheDir, seal.go).
func (in *assembleInput) cacheSource() string {
	if in.cacheDir != "" {
		return in.cacheDir
	}
	return paths.GlobalCache()
}

// miseSource is the source of the jail's /mise: the named volume given (podman's machine-wide
// one on macOS, Apple Container's per-workspace tool disk), else the machine's bind dir in
// in.miseStore, or — under the seal — the build's own directory, whatever the backend, since a
// fork's build is handed no store another launch writes (seal.go).
func (in *assembleInput) miseSource(volume string) string {
	if in.sealed || volume == "" {
		return in.miseStore
	}
	return volume
}

// podmanBaseMounts builds the podman base mounts: this jail's :ro home skeleton +
// the per-workspace writable overlays (dirs, files) + the mise store mount
// (named volume on macOS, bind dir otherwise).
// isMacOS comes from the Options seam, never paths.IsMacOS, so the golden argv
// is the same on every host.
//
// THE HOME ROOT IS PER JAIL. It was paths.GlobalHome(), one machine-wide base every podman
// jail shared, which is how one workspace's pack dirs, host_files links and old bytes — and
// a claude-less jail's view of the machine's Claude credential file — reached every jail.
// It is now in.homeSkeleton, built from THIS launch's selected packs and config
// (buildHomeSkeleton, docs/reference/jail-home.md#why-the-home-root-is-a-read-only-skeleton-with-symlink-hatches).
// Still bound :ro, so writing an undeclared home path fails with EROFS as before.
func podmanBaseMounts(rt string, runFlags []string, workspace string, in *assembleInput, isMacOS bool) []string {
	ws := in.wsState
	runCmd := append([]string{rt, "run"}, runFlags...)
	runCmd = append(runCmd,
		"-v", workspace+":/workspace",
		"-v", in.homeSkeleton+":/home/agent:ro",
	)
	// The per-workspace home binds up to ~/.config: npm-global, local, go, then ONE anchor
	// for BOTH generated-script dirs (yolo-bin). The entrypoint writes
	// ~/.yolo/bin/{block,launch} every boot and /home/agent is :ro, so without a rw bind the
	// boot fails EROFS — but they need only ONE, because they are subdirs of a common
	// parent. They stay separate DIRECTORIES because blockers must precede the real tool on
	// PATH and lazy installers must not (see entrypoint.Env.LaunchDir); gathering them in
	// the filesystem is not gathering them on PATH, and nothing may ever put this parent on
	// PATH.
	//
	// From a list rather than literals because the briefing's persistence map reads the
	// same one (persistencemap.go), so the section cannot name a dir this argv does not bind.
	for _, b := range podmanEarlyHomeBinds() {
		runCmd = append(runCmd, "-v", filepath.Join(ws, b.Subtree)+":/home/agent/"+b.HomeRel)
	}
	if in.liveFilesDir != "" {
		runCmd = append(runCmd, "-v", in.liveFilesDir+":/run/yolo/live-files:ro")
	}
	if in.liveProgramsDir != "" {
		runCmd = append(runCmd, "-v", in.liveProgramsDir+":/home/agent/.yolo/bin/live:ro")
	}
	runCmd = append(runCmd, "-v", in.cacheSource()+":/home/agent/.cache")
	// Cache relocations: a rw bind nested INSIDE the .cache mount above, so
	// ~/.cache/<subdir> in the jail is an ordinary writable dir backed by other
	// storage. Emitted here purely for readability — podman sorts mounts by
	// destination depth, so being adjacent to (or after) the parent .cache mount
	// is not what makes it work; reversing the two args behaves identically.
	// Sorted so the argv is deterministic whatever order the caller collected
	// them in (config.LoadCacheRelocations already sorts; this keeps the argv's
	// guarantee local to the emitter).
	for _, rel := range sortedCacheRelocations(in.cacheRelocations) {
		runCmd = append(runCmd, "-v", rel.Target+":/home/agent/.cache/"+rel.Subdir)
	}
	// L9's host-cache aliases (OQ-BF10, OQ-BF11): the same shape as the relocations
	// above — a rw bind nested inside a jail bind (.cache here; ~/.local, ~/go and
	// /mise for the module cache, pnpm store, cargo and mise stores) — with two
	// differences that are the whole feature. The SOURCE is the host user's own cache rather than storage
	// the user nominated, and the DESTINATION is the path the jail's copy of the
	// tool already uses, so the mount lands on top of the private copy instead of
	// beside it. Emitted here purely for readability, exactly as above: podman
	// sorts mounts by destination depth.
	//
	// It is deliberately AFTER the relocations, for readability only: the two can
	// never both target one subtree, because hostcas DECLINES a store whose cache
	// segment the user relocated (CodeRelocated). That gate is not tidiness — both
	// mounts would otherwise apply, the deeper alias winning for its own subtree,
	// and a user who moved `pants` to get 40 G off their home disk would silently
	// get 27 G of it back.
	runCmd = append(runCmd, hostCASAliasArgs(in.hostCASAlias)...)
	// yolo's single-file binds, then ~/.ssh — the same list the persistence map reads.
	for _, b := range podmanLateHomeBinds() {
		runCmd = append(runCmd, "-v", filepath.Join(ws, b.Subtree)+":/home/agent/"+b.HomeRel)
	}
	// Writable home dirs: extra $HOME subpaths (config writable_home_dirs) made
	// read-write by nesting a bind INSIDE the :ro home skeleton. The OCI
	// runtime does NOT auto-create mountpoints inside a :ro bind mount (crun
	// mkdirat fails with EROFS) — existing mounts (.npm-global etc.) work only
	// because those dirs already exist in the skeleton. buildHomeSkeleton creates
	// the mountpoint there for each declared entry. Sorted for a
	// deterministic argv (the deriver already sorts; this keeps the guarantee
	// local to the emitter, matching the cache-relocation block above).
	for _, rel := range sortedWritableHomeDirs(in.writableHomeDirs) {
		runCmd = append(runCmd, "-v",
			filepath.Join(ws, config.WritableHomeBackingSubdir, rel)+":/home/agent/"+rel)
	}
	// mise store: named volume on macOS, bind dir otherwise — and a sealed build's own dir on
	// either (miseSource).
	if isMacOS {
		runCmd = append(runCmd, "-v", in.miseSource(miseStoreVolume)+":/mise")
	} else {
		runCmd = append(runCmd, "-v", in.miseSource("")+":/mise")
	}
	if in.sealed && in.sealedBuildCache != "" {
		runCmd = append(runCmd, "-v", in.sealedBuildCache+":"+sealedBuildCacheContainerDir)
	}
	if !in.sealed && in.scratchDir != "" {
		runCmd = append(runCmd, "-v", in.scratchDir+":"+paths.ContainerScratchDir)
	}
	return runCmd
}

// sortedWritableHomeDirs returns the paths sorted, without mutating the
// caller's slice (assembleRunCmd is a pure function of its input).
func sortedWritableHomeDirs(dirs []string) []string {
	out := append([]string(nil), dirs...)
	sort.Strings(out)
	return out
}

// sortedCacheRelocations returns the relocations ordered by subdir, without
// mutating the caller's slice (assembleRunCmd is a pure function of its input).
func sortedCacheRelocations(rels []config.CacheRelocation) []config.CacheRelocation {
	out := append([]config.CacheRelocation(nil), rels...)
	sort.Slice(out, func(i, j int) bool { return out[i].Subdir < out[j].Subdir })
	return out
}

// cacheRelocationSubdirs renders the relocated subdir names for a warning line.
func cacheRelocationSubdirs(rels []config.CacheRelocation) string {
	names := make([]string, 0, len(rels))
	for _, rel := range sortedCacheRelocations(rels) {
		names = append(names, rel.Subdir)
	}
	return strings.Join(names, ", ")
}

// podmanNestingArgs builds the podman nesting/GPU/device+cap block. One of three
// branches: in-container (share parent userns),
// GPU-nvidia (runc + identity uidmap), or the normal host branch (fuse + uidmap
// + caps).
//
// THE NESTING BRANCH IS FIRST AND MUST STAY FIRST — a doubly-nested user namespace
// fails mounting /proc, so `--userns host` is not optional — which means a nested
// launch can never reach the NVIDIA branch below. That used to leave the two halves of
// NVIDIA passthrough split across the argv (`--runtime runc` dropped here, the CDI
// device flags still emitted by gpuArgs); the caller now declines nested NVIDIA before
// the probe answers, so gpuEnabled is false by the time this is reached and the split
// is unrepresentable rather than merely unlikely.
//
// EVERY BRANCH ADDS SYS_PTRACE AND DAC_READ_SEARCH (security-shim.md#jail-capabilities):
//   - SYS_PTRACE (owner 2026-11-13): crun, as the jail's root, must open /proc/<pid>/ns/* to
//     `podman exec` into a nested container running as a non-root uid.
//   - DAC_READ_SEARCH (YOLO-JAIL-183): Podman 6.2+ pkg/pidhandle calls open_by_handle_at on
//     pidfs during nested `podman stop`, which Podman's default seccomp profile gates on
//     CAP_DAC_READ_SEARCH.
//
// Both grants are safe ONLY because the capabilities are held in a non-initial user namespace
// (the --uidmap pair below, rootful included; the nesting branch shares a jail's own) and no
// --pid flag is assembled anywhere, so the jail sees no host process and open_by_handle_at
// against host filesystems remains blocked by init_user_ns CAP_DAC_READ_SEARCH. Never add
// `--pid=host` or drop the --uidmap pair while these stay; ptracecap_test.go fails if either
// happens.
func (o *Options) podmanNestingArgs(inContainer, gpuEnabled bool, gpuVendor string) []string {
	if inContainer {
		args := []string{
			"--security-opt", "label=disable",
			"--userns", "host",
			"--cap-add", "SYS_ADMIN",
			"--cap-add", "MKNOD",
			"--cap-add", "NET_ADMIN",
			"--cap-add", "NET_RAW",
			// A cap-add outside the launcher's bounding set is dropped by podman, not
			// refused (measured 2026-11-13), so these are safe to add unconditionally.
			"--cap-add", "SYS_PTRACE",
			"--cap-add", "DAC_READ_SEARCH",
		}
		for _, dev := range []string{"/dev/fuse", "/dev/net/tun"} {
			if o.PathExists(dev) {
				args = append(args, "--device", dev)
			}
		}
		return args
	}
	if gpuEnabled && gpuVendor == "nvidia" {
		return []string{
			"--security-opt", "label=disable",
			"--uidmap", "0:0:1",
			"--uidmap", "1:1:65536",
			"--gidmap", "0:0:1",
			"--gidmap", "1:1:65536",
			"--runtime", "runc",
			"--cap-add", "SYS_ADMIN",
			"--cap-add", "NET_ADMIN",
			"--cap-add", "NET_RAW",
			"--cap-add", "SYS_PTRACE",
			"--cap-add", "DAC_READ_SEARCH",
		}
	}
	args := []string{
		"--security-opt", "label=disable",
		"--device", "/dev/fuse",
		"--uidmap", "0:0:1",
		"--uidmap", "1:1:65536",
		"--gidmap", "0:0:1",
		"--gidmap", "1:1:65536",
		"--cap-add", "SYS_ADMIN",
		"--cap-add", "MKNOD",
		"--cap-add", "NET_ADMIN",
		"--cap-add", "NET_RAW",
		"--cap-add", "SYS_PTRACE",
		"--cap-add", "DAC_READ_SEARCH",
	}
	if o.PathExists("/dev/net/tun") {
		args = append(args, "--device", "/dev/net/tun")
	}
	return args
}

// gitIdentityMountArgs composes the jail's global git config from the host's
// identity and mounts it read-only, plus mounts the global gitignore. This
// REPLACES the old env-forward (`-e YOLO_GIT_*`) + in-jail `git config --global`
// replay: the whole config file is regenerated every run, so a host identity
// that is CHANGED or CLEARED is reflected on the next boot — the old add-only
// setter could never remove a key. Mirrors the gitignore mechanism: a :ro bind
// for podman, acMaterialize (copy) for Apple Container (which has no mount
// namespace for a nested :ro bind).
//
// The gitignore (:ro) is mounted when core.excludesFile (or ~/.config/git/ignore)
// resolves to a real file, and the composed config's core.excludesFile points at
// that in-jail path. With no identity AND no gitignore, nothing is emitted (a
// bare, identity-less jail — preserving the golden argv).
func (o *Options) gitIdentityMountArgs(rt, wsState string, mountTargets map[string]struct{}) ([]string, error) {
	// Identity uses `--get` (effective config for the host CWD, i.e. repo-local
	// wins) to match the old collectIdentityEnv; the gitignore path stays
	// `--global --get` as before.
	// Two `git config` execs, spanned together: one for the identity (both keys in a
	// single --get-regexp call) and one for the global gitignore. The other half of what
	// made argv assembly cost seconds on a real host.
	gsp := o.Perf.Span("assemble.host_git_identity")
	defer gsp.End()
	name, email := o.hostGitIdentity()

	excludesPath := o.hostGlobalGitignore()
	haveIgnore := excludesPath != ""

	// The git-broker rewrites (gitBrokerServed) are a config file's too: a child git that
	// strips GIT_CONFIG_* from its environment (pi-subagents' `git rev-parse --local-env-vars`)
	// still routes remotes through yolo:: only from here.
	gitBroker := o.gitBrokerServed()
	if name == "" && email == "" && !haveIgnore && !gitBroker {
		return nil, nil
	}

	const jailIgnore = "/home/agent/.config/git/ignore"
	var args []string
	if haveIgnore {
		if rt == "container" {
			acMaterialize(excludesPath, ".config/git/ignore", wsState)
		} else {
			args = append(args, ROFileMountArg(
				excludesPath, jailIgnore, wsState, ".config/git/ignore", mountTargets, nil)...)
		}
	}

	excludesInJail := ""
	if haveIgnore {
		excludesInJail = jailIgnore
	}
	content := composeGitconfig(name, email, excludesInJail, gitBroker)
	// Both writes are BENEATH wsState (writeFileBeneath, wsstatebeneath.go), never a plain path
	// write: the jail can leave a link at either file, or above the Apple Container one, for this
	// write to follow onto a host file, and podman would then bind the link's target.
	if rt == "container" {
		// Apple Container mounts the whole wsState at /home/agent, so write the
		// composed file straight into the materialize location (parallels
		// acMaterialize, which copies into <wsState>/<rel>).
		rel := filepath.Join(".config", "git", "config")
		if err := writeFileBeneath(wsState, rel, []byte(content), 0o644); err != nil {
			return nil, gitIdentityStageError(filepath.Join(wsState, rel), err)
		}
	} else {
		staged := filepath.Join(wsState, "yolo-gitconfig")
		if err := writeFileBeneath(wsState, "yolo-gitconfig", []byte(content), 0o644); err != nil {
			return nil, gitIdentityStageError(staged, err)
		}
		args = append(args, "-v", staged+":/home/agent/.config/git/config:ro")
	}
	return args, nil
}

func gitIdentityStageError(path string, err error) error {
	return fmt.Errorf(
		"cannot stage host Git identity at %s: %w. Make the path writable and ensure it is not a directory, then rerun `yolo`",
		path, err,
	)
}

// hostGlobalGitignore is the host's global gitignore when this launch delivers one, or "": git's
// `core.excludesFile` from the GLOBAL config (`--global`, so a repository's own setting does not
// pick it), `~`-expanded, falling back to git's own default, ~/.config/git/ignore, and only when
// that resolves to a regular file. ONE ANSWER FOR EVERY BACKEND: the container launch binds it
// (gitIdentityMountArgs) and macos-user copies it into its context tree (buildMacosCtxTree), so
// the two cannot read the host's setting differently.
//
// NOT UNDER THE SEAL (seal.go, FP-D11): the git identity a fork build keeps is a name and an
// address, and the global gitignore is a file of the user's home, as a host briefing is.
//
// No Exec seam (a bare Options in a unit test) reads as a git that answered nothing, which
// leaves the default path to decide.
func (o *Options) hostGlobalGitignore() string {
	excludesPath := ""
	if o.Exec != nil {
		excludesPath = o.hostGitConfigGet([]string{"git", "config", "--global", "--get", "core.excludesFile"})
	}
	if excludesPath != "" {
		excludesPath = expandUser(excludesPath)
	} else {
		excludesPath = filepath.Join(homeDir(), ".config", "git", "ignore")
	}
	if !isFile(excludesPath) || o.Sealed {
		return ""
	}
	return excludesPath
}

// parseGitIdentityRecords reads the `--null --get-regexp` output of the identity probe: each
// record is "key\nvalue\0", so a value containing a newline stays whole. A repeated key keeps
// its last value (as `--get` does), each value is trimmed, and a missing key is "".
func parseGitIdentityRecords(stdout string) (name, email string) {
	for _, rec := range strings.Split(stdout, "\x00") {
		key, val, _ := strings.Cut(rec, "\n")
		switch key {
		case "user.name":
			name = strings.TrimSpace(val)
		case "user.email":
			email = strings.TrimSpace(val)
		}
	}
	return name, email
}

// hostGitIdentity reads user.name and user.email with ONE `git config` call. A missing git, a
// timeout, or any failure (git exits 1 when nothing matches) yields two empty values.
func (o *Options) hostGitIdentity() (name, email string) {
	res := o.Exec([]string{"git", "config", "--null", "--get-regexp", `^user\.(name|email)$`}, "", nil, 30*time.Second)
	if !res.Ran || res.Timeout || res.RC != 0 {
		return "", ""
	}
	return parseGitIdentityRecords(res.Stdout)
}

// hostGitConfigGet runs the given `git config … --get <key>` argv on the host,
// returning the trimmed value or "" on any missing-tool / timeout / empty /
// error.
func (o *Options) hostGitConfigGet(argv []string) string {
	res := o.Exec(argv, "", nil, 30*time.Second)
	if !res.Ran || res.Timeout || res.RC != 0 {
		return ""
	}
	return strings.TrimSpace(res.Stdout)
}

// gitBrokerRewriteBases are the remote forms the git-broker reaches: each is rewritten to
// `yolo::<form>`, which git-remote-yolo forwards to the broker. The same set the git pack's
// GIT_CONFIG_KEY_<n>/GIT_CONFIG_VALUE_<n> env pairs carry (packs/git/pack.toml); the test
// TestComposedGitconfigMatchesTheGitPackRewrites pins the two together.
var gitBrokerRewriteBases = []string{"ssh://", "https://", "git@", "git+ssh://", "ssh+git://"}

// gitBrokerServed reports whether this launch's git-broker is served into the jail, the same
// answer that decides the git pack's env rewrite (loopholes.Set.FrontedHostNames,
// docs/reference/git-broker.md ID-6). Apple Container runs no host services, so it is false there.
func (o *Options) gitBrokerServed() bool {
	return slices.Contains(o.frontedHost, "git-broker")
}

// composeGitconfig renders the yolo-owned global git config: a [user] section
// (name/email, each omitted when empty), a [core] excludesFile when the gitignore is present,
// and, when gitBroker is set, one [url "yolo::<form>"] insteadOf section per remote form the
// broker reaches. Empty inputs yield a header-only file.
func composeGitconfig(name, email, excludesInJail string, gitBroker bool) string {
	var b strings.Builder
	b.WriteString("# Auto-generated by yolo-jail from the host git identity.\n")
	b.WriteString("# Regenerated read-only every run — edits here do not persist.\n")
	b.WriteString("# `git config --global` writes to the included file below instead;\n")
	b.WriteString("# this file always wins for the keys it sets.\n")
	if name != "" || email != "" {
		b.WriteString("[user]\n")
		if name != "" {
			b.WriteString("\tname = " + gitConfigValue(name) + "\n")
		}
		if email != "" {
			b.WriteString("\temail = " + gitConfigValue(email) + "\n")
		}
	}
	if excludesInJail != "" {
		b.WriteString("[core]\n")
		b.WriteString("\texcludesFile = " + gitConfigValue(excludesInJail) + "\n")
	}
	if gitBroker {
		for _, base := range gitBrokerRewriteBases {
			b.WriteString("[url \"yolo::" + base + "\"]\n")
			b.WriteString("\tinsteadOf = " + gitConfigValue(base) + "\n")
		}
	}
	// A5: include a WRITABLE sibling so `git config --global` works.
	//
	// Before this, ~/.gitconfig was a DECOY: the symlink resolves to
	// ~/.config/git/config, which is a :ro bind, so `git config --global user.email
	// x` failed with a bare "could not write config file /home/agent/.gitconfig:
	// Device or resource busy" — an error that names a path that looks writable and
	// explains nothing. The composed file already said "edits do not persist", but a
	// user never reaches it: they hit the error through the alias.
	//
	// git applies includes in order and LAST-WINS per key, so placing the include
	// FIRST keeps yolo's identity authoritative for the keys it sets while letting
	// anything else (aliases, pull.rebase, a per-user override) persist in the
	// writable file.
	//
	// Deliberately NOT paired with a GIT_CONFIG_GLOBAL export: that would only be
	// set for shells that source .bashrc, so a git invoked from an agent subprocess
	// or a script with a sanitized env would miss it and fail exactly as before. The
	// include needs no env var — `git config --global` still targets ~/.gitconfig and
	// still fails, but the file it fails on now TELLS the user where to write, which
	// is the legibility this item is about. Making --global itself succeed would mean
	// making ~/.gitconfig writable, which reopens the identity-composition hole that
	// the :ro mount exists to close.
	return gitIncludeHeader() + b.String()
}

// gitLocalConfigInJail is the writable global-config overlay git writes to. It sits
// beside the :ro composed config in ~/.config/git/, which is a writable overlay dir.
const gitLocalConfigInJail = "/home/agent/.config/git/config.local"

// gitIncludeHeader renders the [include] block pulling in the writable sibling.
// Emitted BEFORE the yolo-owned sections so yolo's keys win (git includes are
// applied in file order, last definition wins).
func gitIncludeHeader() string {
	return "[include]\n\tpath = " + gitLocalConfigInJail + "\n"
}

// gitConfigValue renders v as a git-config INI value, quoting only when needed
// (INI-special chars or edge whitespace) so ordinary names/emails stay unquoted,
// matching what `git config` itself writes.
func gitConfigValue(v string) string {
	needQuote := v != strings.TrimSpace(v)
	for i := 0; i < len(v) && !needQuote; i++ {
		switch v[i] {
		case '"', '#', ';', '\\', '\n':
			needQuote = true
		}
	}
	if !needQuote {
		return v
	}
	esc := strings.ReplaceAll(v, `\`, `\\`)
	esc = strings.ReplaceAll(esc, `"`, `\"`)
	esc = strings.ReplaceAll(esc, "\n", `\n`)
	return `"` + esc + `"`
}

// forwardHostPortsArgs emits the host-port-forwarding flags:
// the YOLO_FORWARD_HOST_PORTS env + the platform-specific socket wiring
// (--publish-socket for AC, TCP gateway env for macOS podman, -v socket dir for
// Linux). The socat lifecycle itself is separate (network.go).
func (o *Options) forwardHostPortsArgs(rt, cname string, forwardHostPorts []any) []string {
	if len(forwardHostPorts) == 0 {
		return nil
	}
	args := []string{"-e", "YOLO_FORWARD_HOST_PORTS=" + jsonDumps(forwardHostPorts)}
	socketDir := o.fwdSocketDir(cname)
	switch {
	case rt == "container":
		for _, ps := range forwardHostPorts {
			port := strings.SplitN(pyStrCoerce(ps), ":", 2)[0]
			hostSock := filepath.Join(socketDir, "port-"+port+".sock")
			args = append(args, "--publish-socket", hostSock+":/tmp/yolo-fwd/port-"+port+".sock")
		}
	case o.IsMacOS:
		args = append(args, "-e", "YOLO_FWD_HOST_GATEWAY=host.containers.internal")
	default:
		args = append(args, "-v", socketDir+":/tmp/yolo-fwd:rw")
	}
	return args
}

// fwdSocketDir returns /tmp/yolo-fwd-<hash> (resolving /tmp on macOS), keyed by the jail name's
// short hash (paths.JailShortHash), not the name itself: a setup-qualified name can run to 87
// bytes, and a socket path beneath it would pass the AF_UNIX limit (104 bytes on macOS, 108 on
// Linux), so port forwarding would fail at launch (review m1).
func (o *Options) fwdSocketDir(cname string) string {
	base := "/tmp"
	if o.IsMacOS {
		base = resolvePath("/tmp")
	}
	return filepath.Join(base, "yolo-fwd-"+paths.JailShortHash(cname))
}

// hostServicesMountArgs builds the host-services dir mount and the endpoint env of
// every loophole whose endpoint this launch promises (promisedEndpoints). The spawns that
// publish into the directory are the lifecycle phase's; here we emit the -v and the env vars.
//
// THE SET IS DERIVED, NEVER LISTED. It used to be two `if`s naming
// `claude-oauth-broker` and `openai-auth-broker`, and the third host-scoped loophole
// ever shipped — `aws-auth` — therefore got NO variable at all, so its in-jail adapter
// answered `ServiceUnreachable` for every request while the launch reported a healthy
// jail: the reachability witness walks YOLO_SERVICE_*_ENDPOINT, and the fault was that
// no such variable existed for it to walk. A third name would have been the same defect
// with a longer fuse. What the two branches actually computed — ACTIVE and MAY-RUN-HOST-
// CODE — is a predicate, and promisedEndpoints applies it to every loopback-tls record
// declaring `host_daemon.detach: true` (endpointPromisedAtAssembly says why that key, since
// HD-R1 retired `scope: "host"`, and why loopback-tls). `rg -n '^detach = true' packs/*/loopholes/*/loophole.toml` is
// the whole census; nothing here counts it or spells it.
//
// THE ENV IS GATED ON THE LOOPHOLE BEING ACTIVE, not on a daemon's socket existing at
// this instant. The container's environment is frozen at `podman run` time, so a jail
// that launched while the host-wide daemon an older yolo shared was restarting used
// to get NO broker address for its entire life: the in-jail terminator then exits
// 2 and Claude Code will not start, and nothing later can repair it. Loophole
// activity is the same predicate that decides whether the terminator is started at
// all (RuntimeArgsFor's YOLO_JAIL_DAEMONS payload), so the two can no longer
// disagree — and a relay that is late is now a clear "relay unreachable" from the
// terminator rather than a missing variable.
//
// THE ONE SHAPE THAT IS EXCEPTED is Apple Container, where two independent halves of
// the pipeline decline to publish at all — promisedEndpointIsUnpublishable's, and note
// that it is not the socket gate this deliberately replaced.
//
// THE EARLY RETURN IS DERIVED TOO, and it was the same defect wearing a different hat:
// it read `rt == "container" && !openAIAuthLoopholeActive(cfg)`, one hardcoded name
// standing in for the question "will anything publish into this directory on this
// backend?". Asked directly — is the publishable set empty? — it answers the same for
// the AC launches that produced the old spelling (that backend's allow list admits the
// OpenAI service alone, so an AC launch without it publishes nothing anywhere) and it
// stops being a name. It stays scoped to `rt == "container"`: on every other backend
// the directory also carries JAIL-scoped daemons' endpoint files, whose variables are
// emitted elsewhere, so the mount is owed there even when this set is empty.
func (o *Options) hostServicesMountArgs(rt, cname string, cfg *jsonx.OrderedMap) []string {
	names := o.promisedEndpointsFor(rt, cfg)
	if rt == "container" && len(names) == 0 {
		return nil
	}
	socketsDir := hostServiceSocketsDir(cname, o.IsMacOS)
	args := []string{"-v", socketsDir + ":" + paths.JailHostServicesDir + ":rw"}
	for _, name := range names {
		// A PATH to the 0600 endpoint file. Never an address (the port is
		// kernel-assigned and can change under a running container) and never a
		// token — there is no token environment variable, deliberately: an env var
		// is inherited by every child the terminator spawns.
		args = append(args, "-e", hostServiceEnvVar(name)+"="+hostServiceEndpointPath(name))
	}
	return args
}

// promisedEndpointsFor is promisedEndpoints less the profile-served daemons that
// withoutUnselectedProfileDaemons excluded (no agent's selection delivers a gate they serve)
// and the loopholes whose pointer this nested launch inherits (parentjailpointers.go).
// Neither starts a host daemon or publishes an endpoint file, so the reachability witness
// must not wait on one.
func (o *Options) promisedEndpointsFor(rt string, cfg *jsonx.OrderedMap) []string {
	names := promisedEndpoints(rt, cfg)
	if len(o.unstartedDaemons) > 0 {
		kept := names[:0:0]
		for _, n := range names {
			if !o.isUnstartedProfileDaemon(n) {
				kept = append(kept, n)
			}
		}
		names = kept
	}
	if inherited := o.inheritedLoopholes(rt, cfg); len(inherited) > 0 {
		kept := names[:0:0]
		for _, n := range names {
			if _, ok := inherited[n]; !ok {
				kept = append(kept, n)
			}
		}
		names = kept
	}
	return names
}

// promisedEndpoints names the loopholes whose endpoint variable this launch owes the
// jail: every record endpointPromisedAtAssembly admits that is Active AND whose pack may run
// host code, minus the ones this launch shape cannot publish.
//
// Census site 2, through the converged set (loopholes.NewHostSet) — the same site
// brokerLoopholeActive used to hold on its own, which is why that predicate now reads
// this list instead of building a second view of the same machine.
//
// THE MEMBERSHIP IS endpointPromisedAtAssembly's, the same predicate the spawn reads to blank
// its handle's variable (loopholesruntime.go), which is what keeps "this launch starts it" and
// "the jail is told where it is" from being two independently maintained answers.
//
// HONORED, NOT Active(): the records come from PACKS, and starting a host-side listener
// — or pointing a jail at one — on the strength of a pack record whose origin nobody
// evaluated is exactly the crossing MayRunHostCode exists to govern. For yolo's own
// official packs the gate passes by construction.
//
// Discovery order, not sorted: it is the order every other view of this Set uses, so an
// argv diff between two surfaces is a real difference rather than a collation one.
func promisedEndpoints(rt string, cfg *jsonx.OrderedMap) []string {
	set := loopholes.NewHostSet(loopholes.LaunchBlock(cfg))
	var names []string
	for _, lp := range set.Active() {
		if !endpointPromisedAtAssembly(lp) {
			continue
		}
		if !set.MayRunHostCode(lp) {
			continue
		}
		if promisedEndpointIsUnpublishable(rt, lp.Name) {
			continue
		}
		names = append(names, lp.Name)
	}
	return names
}

// promisedEndpointIsUnpublishable reports the launch shapes in which the optimistic
// emission above is a promise NOTHING ON THIS SIDE CAN EVER KEEP.
//
// ONE SHAPE IS LEFT, and the deletion of the other is this function's whole recent
// history. It had two arms on different axes: a launcher itself inside a jail with no
// broker singleton listening after brokerEnsure had already tried, and the Apple
// Container backend on every launch. The nested arm is GONE (2026-09-20), and it is
// gone rather than reworded because both halves of what justified it are spent:
//
//   - "yolo's image bakes no openssl, and the broker daemon needs it to mint its CA, so
//     the spawn brokerEnsure just performed exits immediately" — measured 2026-08-18 in
//     this repo's own jail, `yolo-claude-oauth-broker-host: cannot locate openssl`, once
//     per launch for months. `openssl` was baked (`431625bc`), and then `EnsureCAAndLeaf`
//     stopped needing it at all (`d5bb1e5d`, in-process crypto/x509).
//   - "the loophole's own CA state files are not in a nested launcher's storage, so the
//     in-jail terminator could not have used the address anyway." MEASURED 2026-09-18: a
//     nested launch minted its OWN P-256 CA in its OWN state directory, mounted the trio,
//     and published /run/yolo-services/claude-oauth-broker.endpoint — `openssl verify
//     -verify_hostname platform.claude.com` returned OK against the real mounted files
//     (docs/reference/claude-oauth-interposition.md#a-nested-jail-runs-its-own-broker). A nested jail runs its own broker;
//     it does not borrow its launcher's.
//
// `OQ-2` ruled exactly that — nesting earns affordances, not exemptions, and a jail that
// behaves differently cannot test the thing it is nested inside — so a nested launch is
// now an ordinary launch here, wired whether or not the launcher's own singleton is up.
// That is the same treatment the HOST already got and for the same reason (below).
//
// # This is NOT the socket gate that 9b77742 removed
//
// That gate was unconditional, and it was removed for a real defect: a HOST jail
// launched while the singleton was slower to bind than BrokerSpawnTimeout got no broker
// address for its entire frozen life, and a relay that published a second later could
// never repair it. That window is unchanged here — a launcher still emits the variable
// whether or not the socket is there, which is what TestBrokerEnvEmittedWhenLoopholeActive
// pins, and with it the accepted consequence in loopback-tls-reachability.md §7.3 that a
// host with a dead singleton refuses its jails. With the nested arm gone, nothing on this
// path reads a socket at all.
//
// # Apple Container has no publisher at all, and no timing to wait out
//
// This arm is not a race: NOTHING in an AC launch is even asked to write the endpoint
// file for anything but the one service its allow list admits: startLoopholes'
// per-runtime allow list admits `openai-auth-broker` alone on this backend (and the Claude
// broker only to write the credential view, CL-D11, never for the jail to dial) — so for
// every other promised loophole both the daemon and the front that would publish for it are
// absent by construction, not late. The jail nevertheless got a path under
// JailHostServicesDir whenever the broker loophole was active, which on AC means
// `packs: ["claude", "codex"]`: codex brings the OpenAI loophole, claude brings the
// broker record. The in-jail terminator then dials a file that never appears, and since
// the witness became fatal that is faultUnpublished — it can refuse the whole launch
// (OQ-R4, OQ-R5), for a service this backend was never going to run.
//
// Suppressing the variable does not cost AC anything it had: the broker's CA state and
// its relay are equally absent there, so no jail ever completed a refresh through it.
//
// ⚠ THE NAME BELOW IS THE BACKEND'S ALLOW LIST, NOT A CENSUS ENTRY. The set of
// promised loopholes is derived (promisedEndpoints); which of them Apple Container
// STARTS is a per-backend fact owned by startLoopholes, and this is the second spelling
// of it. TestAppleContainerAllowListHasOneSpelling ties the two together at the source,
// so widening that allow list without widening this reintroduces the defect one backend
// over.
func promisedEndpointIsUnpublishable(rt, name string) bool {
	if rt == "container" { // parity: Warned — no publisher exists on AC for anything but the OpenAI service (the allow list admits the OpenAI service alone for the jail), and notePackLoopholesInert names the loophole at launch
		return name != openAIAuthBrokerName
	}
	return false
}

// brokerLoopholeActive reports whether this launch's broker loophole is enabled, its
// requirements are met, AND the pack that shipped it may touch the host — the gate the
// certificate mint (brokercerts.go) and the credential view read.
//
// IT IS THE DERIVED LIST'S MEMBERSHIP TEST NOW, not a second view of the same machine.
// It used to build its own loopholes.NewHostSet and ask Lookup + Active + MayRunHostCode
// — which was correct, and was also exactly the computation promisedEndpoints performs
// for every promised record. Two spellings of one predicate are two that can disagree,
// and "the spawn and the wiring are governed by ONE predicate" is the property
// this function keeps (the spawn-side test that pinned it went with the singleton, HD-R1).
//
// ⚠ IT PASSES "" AS THE RUNTIME, deliberately: its callers ask whether the loophole is
// ON, and each carries its own backend half (mintBrokerCertificates' `rt == "container"`,
// claudeview.Selected). Passing a real rt here would fold the AC suppression into those
// decisions, which is a different question from "may this pack's host code run at all".
//
// HONORED, NOT Active(), AND THE UPGRADE IS THE PACK MOVE'S OWN CONSEQUENCE. Until
// 2026-08-19 this stopped at Active(), and the reason it could was written down beside
// cgroupDelegateHonored: the broker's record was BUNDLED — yolo's own manifest, in yolo's
// own tree, under a name no pack could claim, so there was no origin to gate. The manifest
// is a contribution of `packs/claude` now (docs/reference/loophole-system.md, "The Claude OAuth broker, a contribution of the claude pack") and
// the reservation is retired, so both halves of that reason are gone in the same commit:
// the record comes from a pack, and the name is claimable by another one.
//
// What this predicate switches on is not cosmetic — the in-jail TLS terminator, the CA
// mount, the endpoint environment variable, and the certificates this launch mints before
// its argv. Starting all of that on the strength of a pack record whose origin nobody
// evaluated is exactly the crossing the gate exists to govern. For yolo's own official
// `claude` pack the gate passes by construction (an embedded pack carries yolo's own
// authority), so nothing changes for the user this loophole is for.
func brokerLoopholeActive(cfg *jsonx.OrderedMap) bool {
	return inStrSlice(promisedEndpoints("", cfg), broker.BrokerLoopholeName)
}

// deviceArgs builds the device-passthrough args: raw paths, USB by
// vendor:product (resolved via lsusb), and cgroup rules. macOS warns+skips.
func (o *Options) deviceArgs(cfg *jsonx.OrderedMap) []string {
	out := o.pr(o.Stderr)
	var args []string
	for _, devAny := range cfgList(cfg, "devices") {
		switch dev := devAny.(type) {
		case string:
			if o.IsMacOS {
				out.print("[yellow]Warning: device passthrough (" + dev + ") not supported on macOS — skipping[/yellow]")
				continue
			}
			if !o.PathExists(dev) {
				out.print("[yellow]Warning: device " + dev + " not found — skipping[/yellow]")
				continue
			}
			args = append(args, "--device", dev)
		case *jsonx.OrderedMap:
			if usbV, ok := dev.Get("usb"); ok {
				usbID := pyStrCoerce(usbV)
				desc := usbID
				if d := mapStr(dev, "description"); d != "" {
					desc = d
				}
				if o.IsMacOS {
					out.print("[yellow]Warning: USB device passthrough (" + desc + ") not supported on macOS — skipping[/yellow]")
					continue
				}
				args = append(args, o.resolveUSBDevice(usbID, desc)...)
			} else if rule := mapStr(dev, "cgroup_rule"); rule != "" || hasKey(dev, "cgroup_rule") {
				if o.IsMacOS {
					out.print("[yellow]Warning: device cgroup rules not supported on macOS — skipping[/yellow]")
					continue
				}
				args = append(args, "--device-cgroup-rule", mapStr(dev, "cgroup_rule"))
			}
		}
	}
	return args
}

// resolveUSBDevice resolves a USB device via lsusb. Returns the --device args
// (empty on any failure, warned).
func (o *Options) resolveUSBDevice(usbID, desc string) []string {
	out := o.pr(o.Stderr)
	res := o.Exec([]string{"lsusb", "-d", usbID}, "", nil, 5*time.Second)
	if !res.Ran {
		out.print("[yellow]Warning: lsusb not found — cannot resolve USB device IDs[/yellow]")
		return nil
	}
	if res.Timeout || res.RC != 0 || strings.TrimSpace(res.Stdout) == "" {
		out.print("[yellow]Warning: USB device " + desc + " (" + usbID + ") not found — skipping[/yellow]")
		return nil
	}
	line := strings.SplitN(strings.TrimSpace(res.Stdout), "\n", 2)[0]
	parts := strings.Fields(line)
	if len(parts) < 4 {
		return nil
	}
	bus := parts[1]
	device := strings.TrimRight(parts[3], ":")
	devPath := "/dev/bus/usb/" + bus + "/" + device
	if !o.PathExists(devPath) {
		out.print("[yellow]Warning: USB device " + desc + " found by lsusb but " + devPath + " missing — skipping[/yellow]")
		return nil
	}
	out.print("[dim]USB device: " + desc + " → " + devPath + "[/dim]")
	return []string{"--device", devPath}
}

// kvmArgs builds the KVM passthrough block. keepGroupsAlready
// reports whether the assembled command already carries --group-add
// keep-groups (the ROCm block adds it on podman): podman rejects keep-groups
// combined with any other --group-add value, INCLUDING a duplicate of itself,
// so the kvm block must not add a second copy (AMD GPU + kvm together).
func (o *Options) kvmArgs(cfg *jsonx.OrderedMap, rt string, keepGroupsAlready bool) []string {
	if !cfgTrue(cfg, "kvm") {
		return nil
	}
	out := o.pr(o.Stderr)
	if o.IsMacOS || rt == "container" {
		out.print("[yellow]Warning: kvm passthrough is not supported on this runtime — skipping[/yellow]")
		return nil
	}
	if !o.PathExists("/dev/kvm") {
		out.print("[yellow]Warning: /dev/kvm not present on host — skipping kvm passthrough[/yellow]")
		return nil
	}
	args := []string{"--device", "/dev/kvm"}
	if rt == "podman" && !keepGroupsAlready {
		args = append(args, "--group-add", "keep-groups")
	}
	out.print("[dim]KVM passthrough: /dev/kvm[/dim]")
	return args
}

// userConfigMountArgs MOVED to inheritscope.go, where the inner user scope is now
// GENERATED per consumer instead of raw-bound from the human's real config (OQ-LP9).

// loopholesRuntimeArgs builds the host-side loopholes runtime args:
// --add-host, CA cert mounts, NODE_EXTRA_CA_CERTS — plus the YOLO_JAIL_DAEMONS
// env, whose payload is COMPOSED ABOVE THE BACKEND DISPATCH and threaded in
// (jailDaemonsFor; wire-bridge.md §2.1 — one env contract, one writer). This
// call site serializes that one value rather than composing a second copy of
// it, which is what lets the native backend read the same payload it can only
// decline (docs/reference/macos-user-nix-and-features.md).
//
// Census site 3, through the converged set. Enabled() rather than All() keeps the argv
// byte-identical to what a hand-built Discover(IncludeDisabled:false) produced; the
// distinction is moot for the output either way (RuntimeArgsFor's own loop skips anything
// not Active()) and is kept because the ARGV is golden-tested.
// A SET METHOD, not the package-level function, and that is the origin gate's enforcement
// half (§4.3 G3): the package function honors no SourcePack record at all, because a slice
// carries no gate. Going through the Set is how this call site says it evaluated one — an
// unapproved fetched pack's binds, devices, intercepts and CA are then dropped here rather
// than reaching the container. Services need no gate of their own: a service crosses no
// boundary (kinds.go's anti-loophole), so there is nothing on this path for an origin gate
// to withhold. The hoisted payload was composed through the same gate, by the same Set
// constructor, so threading it past this one withholds nothing either.
func (o *Options) loopholesRuntimeArgs(cfg *jsonx.OrderedMap, rt string,
	jailDaemons []loopholes.JailDaemonSpec) []string {
	// A CREDENTIAL-VIEW launch drops the interception from the argv (claudecredentialview.go,
	// CL-D10) and tells the jail it did, so its entrypoint does not link the shared file.
	view := o.claudeCredentialView(rt, cfg)
	// An unmediated grant-declaring loophole's crossing, and any grant-declaring loophole's binds
	// and devices, are carried only under a grant (docs/reference/loophole-grants.md §4.4).
	set := o.withLaunchGrants(loopholes.NewHostSet(loopholes.LaunchBlock(cfg)).WithPackFreeHTTPProxies(cfg, o.Workspace).WithCredentialView(view), rt, cfg)
	// THE MOUNT SENTINELS FIRST, from the same Set over the same records, so every loophole
	// whose state_files names the inert marker has it on disk before the argv resolves its bind
	// sources (loopholes/mountsentinel.go). A nonempty list is what keeps a credential cache
	// out of the jail; without its marker the launch warned that the safe source was missing.
	o.prepareMountSentinels(set, rt)
	args := set.RuntimeArgsWithJailDaemons(set.Enabled(), rt, jailDaemons)
	args = append(args, o.loopholeInertEnvArgs(rt, cfg)...)
	args = append(args, o.loopholeNoGrantEnvArgs(rt, cfg)...)
	return append(args, o.claudeCredentialViewEnvArgs(rt, cfg)...)
}

// prepareMountSentinels writes the mount sentinel of every loophole in set that declares one
// and that this runtime's argv mounts state files for, and warns, naming the loophole and the
// next step, for each it could not write. Keyed on the declaration, never a loophole name: it
// replaced a writer gated on openai-auth's name, which left aws-auth — declaring the same
// marker — warning on every launch.
func (o *Options) prepareMountSentinels(set loopholes.Set, rt string) {
	for _, err := range set.PrepareMountSentinels(set.Enabled(), rt) {
		o.pr(o.Stderr).print("[yellow]Warning: " + err.Error() + ". Make that directory one you " +
			"own and can write; the next launch writes the marker again.[/yellow]")
	}
}

// hasKey reports whether m has key (present, even if the value is falsy).
func hasKey(m *jsonx.OrderedMap, key string) bool {
	_, ok := m.Get(key)
	return ok
}

// resourceArgs builds the resource-limits block: --memory/--cpus with
// Apple-Container defaults, and --pids-limit (podman default 32768).
//
// The DECISION — which flags this backend passes and with what values — is
// appliedResourceLimits, because the briefing states the same list in prose and the two
// must be one answer (docs/reference/backend-parity.md#applied-state-briefings). This function is only its argv spelling.
func (o *Options) resourceArgs(cfg *jsonx.OrderedMap, rt string) []string {
	var args []string
	for _, lim := range appliedResourceLimits(rt, config.Resources(cfg), o.appleContainerDefaultMemory) {
		args = append(args, lim.flag, lim.value)
	}
	return args
}
