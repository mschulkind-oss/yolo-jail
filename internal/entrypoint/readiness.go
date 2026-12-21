package entrypoint

// readiness.go is the jail notch's READINESS ACT (docs/reference/program-readiness.md, OQ-JR1):
// every program a selected pack declares is installed in the provisioning stage, before the
// command runs, and a program the stage cannot install STOPS the launch.
//
// # Where it runs, and what it runs
//
// In the bootstrap script (shell.go), after the Node floors and before the stage's verdict, so
// it runs after the CA bundle and after `mise install`, in the one place a launch already
// installs over the network (the reference's "How the act runs" names why it cannot go in launcher generation:
// `yolo check` runs the generators, and an observe verb must install nothing).
//
// What it runs is each program's OWN LAUNCHER, in install-only mode (InstallOnlyEnv): the npm,
// installer and source launchers each install when the program is absent and stop without
// running it, and do nothing at all when it is present. So there is one implementation of each
// install, the launcher's, and the readiness act is a caller of it, as `yolo pack update` and
// `yolo capture` are. Install-only never refreshes a program that is present: currency stays at
// invocation (OQ-PD12a), and readiness is about presence alone (the reference's "Readiness and currency are different questions").
//
// # Which programs
//
// Every program a SELECTED pack declares that got a launcher this boot (OQ-JR2, answered by
// HP-DIR2: no narrowing to what the launch might run). The set is decided by the same
// predicates GenerateAgentLaunchers applies, in the same order, so a program it declined is not
// one readiness asks for: a name the image or a declared mise tool already provides is ready
// already, and a program whose vendor publishes no build for this platform has no launcher and
// keeps the generator's own line, as launchercollision.go rules for that fault class. A test
// holds the two lists together (TestReadinessAsksForExactlyTheLaunchersTheBootWrote).
//
// # What a failure does
//
// It refuses the launch, naming the pack, the program and the install's error, offline
// included, and a degraded launch is opt-in, never the default (the maintainer's ruling on
// OQ-JR1, 2026-10-05: "we can have a bypass var or whatever, but by default, no"). The refusal
// is provision.RefusedStatus, the one status the stage passes through without asking.
// paths.AllowMissingProgramsEnv is the hatch the refusal offers: the jail starts and lists each
// program it could not install, and each installs on first use, as before.
//
// # macos-user
//
// macos-user renders this same act into its bootstrap. Its host admits the confined stage
// when it cannot prove every selected program is already present; on a hit, no stage or install
// is needed.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// readyProgram is one program the readiness act installs: its bin, which names its launcher in
// the launch dir, and "program <bin> (pack <name>)", the words the refusal says. inst is the
// declaration, for the macos-user report's presence check.
type readyProgram struct {
	Bin  string
	Who  string
	Pack string
	inst packdecl.Install
}

// ProgramPreparationMode distinguishes presence-only readiness from an explicit fresh refresh.
type ProgramPreparationMode uint8

const (
	ProgramInstallOnly ProgramPreparationMode = iota + 1
	ProgramFreshRefresh
)

// ProgramPreparation is one selected declaration the readiness and explicit refresh paths share.
type ProgramPreparation struct {
	Bin     string
	Who     string
	Pack    string
	Install packdecl.Install
	Mode    ProgramPreparationMode
}

// ProgramPreparationEnv names the launcher mode for an authorized selected-program preparation.
func ProgramPreparationEnv(mode ProgramPreparationMode) (string, error) {
	switch mode {
	case ProgramInstallOnly:
		return InstallOnlyEnv, nil
	case ProgramFreshRefresh:
		return FreshRefreshEnv, nil
	default:
		return "", fmt.Errorf("unknown program preparation mode %d", mode)
	}
}

// SelectedProgramPreparations resolves exactly the launcher-backed, honored program declarations
// selected for this staged environment. Readiness and explicit fresh refresh share this vector.
func SelectedProgramPreparations(e *Env, packs []*packload.Pack, mode ProgramPreparationMode) ([]ProgramPreparation, error) {
	return selectedProgramPreparations(e, packs, mode, imageProbePath(e), runtime.GOOS, runtime.GOARCH)
}

// SelectedHostProgramPreparations is SelectedProgramPreparations for a caller that is NOT inside
// the image the programs are for: the host's ordinary preparation, which selects what to prepare
// before the jail exists. It skips no name for being in a /bin, because the only /bin it can see
// is the host's, and the host's /bin says nothing about the image's: a host without fzf selected
// a pack's `program fzf` the image bakes (and refused the launch when its npm package had no such
// bin), while a host with a tool the image lacks skipped preparing it. The image half of the
// collision check runs where the image is, in the sealed producer (ImageProvides), and the jail's
// own launcher generation still applies it in full.
//
// For the same reason it judges the vendor's published platforms against the JAIL's platform,
// `<os>/<arch>` (the request's Platform: linux/<arch> for a container jail, the host's own for
// macos-user, whose sandbox is a process on the host), never the host's GOOS/GOARCH: a macOS host
// preparing a Linux jail must not be told a Linux-only vendor publishes nothing.
func SelectedHostProgramPreparations(e *Env, packs []*packload.Pack, mode ProgramPreparationMode, platform string) ([]ProgramPreparation, error) {
	goos, goarch, ok := strings.Cut(platform, "/")
	if !ok || goos == "" || goarch == "" || strings.Contains(goarch, "/") {
		return nil, fmt.Errorf("invalid jail platform %q for program preparation — want <os>/<arch>", platform)
	}
	return selectedProgramPreparations(e, packs, mode, "", goos, goarch)
}

// ImageProvides reports the path at which the image's own bin dirs provide bin, or "" when they
// do not. Meaningful only inside the image: the sealed producer asks it before preparing a
// program its jail would never write a launcher for (launcherShadows' image half).
func ImageProvides(bin string) string {
	return lookPathIn(imageProbeBase, bin)
}

func selectedProgramPreparations(e *Env, packs []*packload.Pack, mode ProgramPreparationMode, probePath, goos, goarch string) ([]ProgramPreparation, error) {
	if _, err := ProgramPreparationEnv(mode); err != nil {
		return nil, err
	}
	selected := selectedReadyPrograms(e, packs, probePath, goos, goarch)
	out := make([]ProgramPreparation, 0, len(selected))
	for _, p := range selected {
		out = append(out, ProgramPreparation{Bin: p.Bin, Who: p.Who, Pack: p.Pack, Install: p.inst, Mode: mode})
	}
	return out, nil
}

// declaredReadyPrograms is the set the readiness act installs, in pack-load order.
//
// A boot that cannot load its packs contributes nothing here: it has a louder problem, reported
// on its own path, and a pack that cannot say what it installs cannot be shown to need it.
func declaredReadyPrograms(e *Env) []readyProgram {
	packs, err := LoadJailPacks(e)
	if err != nil {
		return nil
	}
	return readyProgramsOf(e, packs)
}

// readyProgramsOf is declaredReadyPrograms over packs already loaded. Its skips are
// GenerateAgentLaunchers', in that function's order: an unusable bin name, a kind with no
// launcher, a name the image or a mise tool provides (launcherShadows), a platform the vendor
// does not publish for (UnpublishedReason), and a bin an earlier pack already took.
func readyProgramsOf(e *Env, packs []*packload.Pack) []readyProgram {
	selected, _ := SelectedProgramPreparations(e, packs, ProgramInstallOnly)
	out := make([]readyProgram, 0, len(selected))
	for _, p := range selected {
		out = append(out, readyProgram{Bin: p.Bin, Who: p.Who, Pack: p.Pack, inst: p.Install})
	}
	return out
}

// selectedReadyPrograms is declaredReadyPrograms over packs already loaded. Its skips are
// GenerateAgentLaunchers', in that function's order: an unusable bin name, a kind with no
// launcher, a name the image or a mise tool provides (launcherShadows), a platform the vendor
// does not publish for (UnpublishedReason), and a bin an earlier pack already took.
func selectedReadyPrograms(e *Env, packs []*packload.Pack, probePath, goos, goarch string) []readyProgram {
	miseBins := declaredMiseBins(e)
	seen := map[string]bool{}
	var out []readyProgram
	for _, p := range packs {
		if p == nil {
			continue
		}
		installs, _ := p.HonoredInstalls()
		for _, inst := range installs {
			if !packdecl.ValidBinName(inst.Bin) {
				continue
			}
			switch inst.Kind {
			case "npm", "native", packdecl.InstallKindSource, packdecl.InstallKindBrew:
			default:
				continue
			}
			if launcherShadows(inst.Bin, probePath, miseBins) != "" {
				continue
			}
			if inst.UnpublishedReason(goos, goarch) != "" {
				continue
			}
			if seen[inst.Bin] {
				continue
			}
			seen[inst.Bin] = true
			who := "program " + inst.Bin + " (pack " + p.Name + ")"
			if p.WorkspaceFile != "" {
				who = fmt.Sprintf("program %s (pack %s, selected by %s — veto with `yolo config set workspace_packs.%s false --user`)",
					inst.Bin, p.Name, p.WorkspaceFile, p.Name)
			}
			out = append(out, readyProgram{
				Bin:  inst.Bin,
				Who:  who,
				Pack: p.Name,
				inst: inst,
			})
		}
	}
	return out
}

// readinessChecks renders the readiness act's calls for the bootstrap: one `_yolo_ready <bin>
// <who>` line per program, or "" when no selected pack declares one, so a jail with none runs
// and prints exactly what it did before (the reference's "How the act runs": no call, no output).
//
// Every value is shquote'd into a bare word: the bin is validated, the pack name is a
// pack-supplied string, and this is shell source.
//
// The capture/build environment renders a notice rather than calls, and installs nothing.
func readinessChecks(e *Env) string {
	progs := declaredReadyPrograms(e)
	if len(progs) == 0 {
		return ""
	}
	if v := e.Getenv(paths.NoProgramReadinessEnv); v == paths.NoProgramReadinessCaptureJail {
		// The launcher's value for a capture or build jail, not the user's: say the jail's
		// reason, not a variable nobody typed.
		return "echo " + shquote.Quote("  ↳ a capture or build jail: its command is the install, "+
			"so nothing is installed ahead of it") + " >&2"
	} else if v != "" && e.Getenv(paths.LaunchUpdateEnv) != "1" {
		var who []string
		for _, p := range progs {
			who = append(who, p.Who)
		}
		return "echo " + shquote.Quote("  ↳ "+paths.NoProgramReadinessEnv+
			" is set, so nothing is installed ahead of the command; each of these installs the "+
			"first time it is run: "+strings.Join(who, ", ")) + " >&2"
	}
	calls := make([]string, len(progs))
	for i, p := range progs {
		mode := "0"
		if e.Getenv(paths.LaunchUpdateEnv) == "1" && p.inst.Kind != packdecl.InstallKindSource && p.inst.Kind != packdecl.InstallKindBrew {
			mode = "1"
		}
		host := "0"
		if p.inst.Kind == packdecl.InstallKindSource {
			host = "1"
		}
		calls[i] = "_yolo_ready " + shquote.Quote(p.Bin) + " " + shquote.Quote(p.Who) + " " + mode + " " + host
	}
	lanes := readyLanes(progs)
	if len(lanes) <= 1 || e.Getenv(SerialProvisionEnv) == "1" {
		return strings.Join(calls, "\n")
	}
	return parallelReadinessChecks(calls, lanes)
}

// SerialProvisionEnv set to "1" in the launch's environment makes the readiness act run its
// programs one after another, in declaration order, as it did before lanes. Baked at render time.
const SerialProvisionEnv = "YOLO_SERIAL_PROVISION"

// maxReadyLanes caps how many lanes run at once.
const maxReadyLanes = 4

// readyLanes partitions the programs, by index into progs, into lanes that share no install
// prefix or update lock, each lane in declaration order. Lanes are ordered by their first
// program, so the result is deterministic. npm programs share $NPM_CONFIG_PREFIX (and its
// .yolo-update.lock) and so form ONE lane; native programs share $HOME/.local and form ONE lane;
// every source and brew program is a lane of its own.
func readyLanes(progs []readyProgram) [][]int {
	var lanes [][]int
	shared := map[string]int{}
	for i, p := range progs {
		switch p.inst.Kind {
		case packdecl.InstallKindSource, packdecl.InstallKindBrew:
			lanes = append(lanes, []int{i})
		default: // npm, native: one lane per shared prefix
			if at, ok := shared[p.inst.Kind]; ok {
				lanes[at] = append(lanes[at], i)
			} else {
				shared[p.inst.Kind] = len(lanes)
				lanes = append(lanes, []int{i})
			}
		}
	}
	return lanes
}

// parallelReadinessChecks renders each lane as a shell function and runs the functions as
// background jobs, at most maxReadyLanes at a time, in bash 3.2 terms: no `wait -n`, no
// associative arrays. A lane's calls are QUIET (slot argument): the parent replays their output
// and failure summaries in declaration order after every lane has finished. A completion FIFO
// frees a slot as soon as any lane finishes, rather than waiting for the oldest lane. If the
// staging directory or FIFO cannot be made, the lanes run serially with live output.
func parallelReadinessChecks(calls []string, lanes [][]int) string {
	var b strings.Builder
	b.WriteString("_yolo_ready_dir=$(mktemp -d \"${TMPDIR:-/tmp}/yolo-ready.XXXXXX\" 2>/dev/null) || _yolo_ready_dir=\"\"\n")
	for li, lane := range lanes {
		fmt.Fprintf(&b, "_yolo_ready_lane%d() {\n", li)
		for _, i := range lane {
			fmt.Fprintf(&b, "    %s %d\n", calls[i], i)
		}
		b.WriteString("}\n")
	}
	b.WriteString(`if [ -n "$_yolo_ready_dir" ] &&
    mkfifo "$_yolo_ready_dir/completed" 2>/dev/null &&
    { exec 9<>"$_yolo_ready_dir/completed"; } 2>/dev/null; then
    # Keep both ends open so reads wait for a completion, not EOF between writers.
    # Launchers do not inherit this descriptor; only the lane wrapper reports completion.
    _yolo_ready_pids=()
    _yolo_ready_wait() {
        local _completed
        IFS= read -r _completed <&9
        wait "${_yolo_ready_pids[$_completed]}" || true
    }
`)
	for li := range lanes {
		if li >= maxReadyLanes {
			b.WriteString("    _yolo_ready_wait\n")
		}
		fmt.Fprintf(&b, "    { _yolo_ready_lane%d 9>&-; printf '%%s\\n' %d >&9; } & _yolo_ready_pids[%d]=$!\n", li, li, li)
	}
	for li := 0; li < min(len(lanes), maxReadyLanes); li++ {
		b.WriteString("    _yolo_ready_wait\n")
	}
	fmt.Fprintf(&b, "    exec 9>&-\n    _yolo_ready_replay \"$_yolo_ready_dir\" %d\nelse\n", len(calls))
	b.WriteString("    if [ -n \"$_yolo_ready_dir\" ]; then rm -rf \"$_yolo_ready_dir\"; fi\n    _yolo_ready_dir=\"\"\n")
	for li := range lanes {
		fmt.Fprintf(&b, "    _yolo_ready_lane%d\n", li)
	}
	b.WriteString("fi")
	return b.String()
}

// allowMissingPrograms is the hatch's value as the bootstrap bakes it: "1" or "0". Baked, like
// every other value in that script, so the stage reads the launch's decision and not whatever its
// own environment happens to hold.
func allowMissingPrograms(e *Env) string {
	return boolFlag(e.Getenv(paths.AllowMissingProgramsEnv) != "")
}

// MissingProgramReadiness reports the launcher-backed selected programs the host cannot prove
// present for a macos-user launch. vars must carry the staged pack root, sandbox login PATH,
// effective environment and merged mise declaration used by the bootstrap. workspaceHome is the
// incoming workspace's physical home sidecar, not a symlink under the sandbox account home (which
// may still point into a different workspace until the bootstrap runs). An error is an unknown
// answer, so the caller starts the stage rather than silently treating it as ready.
func MissingProgramReadiness(vars map[string]string, home, workspace, workspaceHome string) ([]string, error) {
	probes, err := ProgramReadinessProbes(vars, home, workspace, workspaceHome)
	if err != nil {
		return nil, err
	}
	var missing []string
	for _, p := range probes {
		if !p.Present {
			missing = append(missing, p.Who)
		}
	}
	return missing, nil
}

// ProgramProbe is one selected launcher-backed program as the host sees it: the declaration, the
// real binary path its install-only launcher looks for (programRealBin) and whether that path is
// an executable file now.
type ProgramProbe struct {
	Bin     string
	Who     string
	Pack    string
	Install packdecl.Install
	Path    string
	Present bool
}

// ProgramReadinessProbes is MissingProgramReadiness's per-program answer, in pack-load order. An
// error is an unknown answer, and the caller starts the stage.
func ProgramReadinessProbes(vars map[string]string, home, workspace, workspaceHome string) ([]ProgramProbe, error) {
	probeVars := make(map[string]string, len(vars)+1)
	for key, value := range vars {
		probeVars[key] = value
	}
	probeVars["JAIL_HOME"] = home
	if workspace != "" {
		probeVars["YOLO_DARWIN_WORKSPACE"] = workspace
	}
	if workspaceHome != "" {
		probeVars[DarwinHomeSidecarEnv] = workspaceHome
	}
	e := DarwinEnvFrom(probeVars, home)
	root := e.Getenv("YOLO_PACK_ROOT")
	if root == "" {
		return nil, nil
	}
	packs, err := loadPackRootAsStaged(e, root)
	if err != nil {
		return nil, err
	}
	packs, err = packload.ApplyForks(packs)
	if err != nil {
		return nil, err
	}
	layout, _ := darwinHomeLayoutFor(e, packs)
	var out []ProgramProbe
	for _, p := range readyProgramsOf(e, packs) {
		path, err := programRealBin(e, p.inst, workspace, layout)
		if err != nil {
			return nil, err
		}
		out = append(out, ProgramProbe{Bin: p.Bin, Who: p.Who, Pack: p.Pack, Install: p.inst, Path: path, Present: isExecutableFile(path)})
	}
	return out, nil
}

// programRealBin is where the install-only launcher looks for its program. npm uses the
// effective configured prefix; installer and source launchers use the sandbox's local bin.
// resolveIncomingLayoutPath maps either through the same DarwinHomeLayout the bootstrap applies,
// including core links and selected pack workspace directories.
func programRealBin(e *Env, inst packdecl.Install, workspace string, layout DarwinHomeLayout) (string, error) {
	var path string
	if inst.Kind == "npm" {
		prefix := e.NpmPrefix
		if prefix == "" {
			// Match the bootstrap/launcher `${NPM_CONFIG_PREFIX:-$HOME/.npm-global}` default.
			prefix = filepath.Join(e.Home, ".npm-global")
		}
		if !filepath.IsAbs(prefix) {
			if workspace == "" {
				return "", fmt.Errorf("the workspace-relative NPM_CONFIG_PREFIX cannot be resolved")
			}
			if hasParentPathComponent(prefix) {
				return "", fmt.Errorf("the workspace-relative NPM_CONFIG_PREFIX contains a parent traversal")
			}
			prefix = filepath.Join(workspace, prefix)
		}
		path = filepath.Join(prefix, "bin", inst.Bin)
	} else {
		path = filepath.Join(e.LocalBin(), inst.Bin)
	}
	return resolveIncomingLayoutPath(e.Home, path, layout)
}

// resolveIncomingLayoutPath translates the sandbox account-home side of the links which this
// launch will lay to their incoming-workspace targets. This is the bootstrap's layout, derived
// from the staged selected packs, not a second list of known home roots. It must run before any
// filesystem lookup: the account home's existing symlinks still name the previous workspace.
// Unmapped symlinks below the account home are not evidence about this workspace, so they return
// an unknown result and admit the confined stage.
func resolveIncomingLayoutPath(home, path string, layout DarwinHomeLayout) (string, error) {
	if hasParentPathComponent(path) {
		return "", fmt.Errorf("program path contains a parent traversal: %s", path)
	}
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("program path is not absolute: %s", path)
	}
	path = filepath.Clean(path)
	// In workspace-home mode the account home IS the workspace, so its links are not stale
	// evidence about a previous workspace; otherwise they are, and stay refused.
	workspaceHome := layout.Sidecar != "" && filepath.Clean(layout.Home) == filepath.Clean(layout.Sidecar)
	for traversals := 0; traversals < 40; traversals++ {
		if mapped, ok := incomingLayoutPath(path, layout); ok && mapped != path {
			path = mapped
			continue
		}
		root := filepath.VolumeName(path) + string(filepath.Separator)
		remainder := strings.TrimPrefix(path, root)
		parts := strings.Split(remainder, string(filepath.Separator))
		current := root
		followed := false
		for i, part := range parts {
			if part == "" {
				continue
			}
			current = filepath.Join(current, part)
			if mapped, ok := incomingLayoutPath(current, layout); ok && mapped != current {
				path = filepath.Join(mapped, filepath.Join(parts[i+1:]...))
				followed = true
				break
			}
			info, err := os.Lstat(current)
			if errors.Is(err, fs.ErrNotExist) {
				return path, nil
			}
			if err != nil {
				return "", fmt.Errorf("could not inspect program path %s: %w", current, err)
			}
			if info.Mode()&os.ModeSymlink == 0 {
				continue
			}
			if workspaceHome && i == len(parts)-1 {
				// The program's own path is what the launcher installs and what the receipt
				// snapshots; presence follows the link (isExecutableFile), the path does not.
				return path, nil
			}
			if !workspaceHome && pathIsWithin(home, current) {
				return "", fmt.Errorf("program path traverses an unselected account-home link: %s", current)
			}
			target, err := os.Readlink(current)
			if err != nil {
				return "", fmt.Errorf("could not read program-path link %s: %w", current, err)
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(current), target)
			}
			path = filepath.Clean(filepath.Join(target, filepath.Join(parts[i+1:]...)))
			followed = true
			break
		}
		if !followed {
			return path, nil
		}
	}
	return "", fmt.Errorf("program path has too many symbolic-link traversals")
}

// incomingLayoutPath maps a path at or below one of the actual account-home links to the link's
// workspace target. The longest match wins because a selected pack link may be nested beneath a
// core link such as .config.
func incomingLayoutPath(path string, layout DarwinHomeLayout) (string, bool) {
	links := make([]DarwinHomeLink, 0, len(layout.Links)+len(layout.HostFileDirLinks)+len(layout.FileRedirects)+len(layout.HostFileRedirects))
	links = append(links, layout.Links...)
	links = append(links, layout.HostFileDirLinks...)
	links = append(links, layout.FileRedirects...)
	links = append(links, layout.HostFileRedirects...)
	bestLen := -1
	var mapped string
	for _, link := range links {
		root := filepath.Clean(link.Path)
		rel, err := filepath.Rel(root, path)
		if err != nil || !pathWithinRel(rel) || len(root) <= bestLen {
			continue
		}
		bestLen = len(root)
		target := filepath.Clean(link.Target)
		if !filepath.IsAbs(target) {
			// Home-root redirects use the same relative target the Darwin bootstrap lays.
			// Resolve it from the link's parent before translating its descendants.
			target = filepath.Join(filepath.Dir(root), target)
		}
		mapped = filepath.Join(target, rel)
	}
	return mapped, bestLen >= 0
}

func hasParentPathComponent(path string) bool {
	for _, component := range strings.Split(path, string(filepath.Separator)) {
		if component == ".." {
			return true
		}
	}
	return false
}

func pathIsWithin(root, path string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(path))
	return err == nil && pathWithinRel(rel)
}

func pathWithinRel(rel string) bool {
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// launchInvocation is a host-provided display hint, never shell source to execute. A container
// carries it as the read-only file the launcher mounts at the jail home (paths.LaunchInvocationFileName),
// because the environment is visible to `podman inspect`; macOS and tests set the variable.
func launchInvocation(e *Env) string {
	if invocation := e.Getenv(paths.LaunchInvocationEnv); invocation != "" {
		return invocation
	}
	if data, err := os.ReadFile(filepath.Join(e.Home, paths.LaunchInvocationFileName)); err == nil && len(data) > 0 {
		return string(data)
	}
	return "yolo"
}
