package check

// nextsteps.go holds the next steps several `yolo check` findings share: the re-check, the
// repo-root fix, the container runtime's and Nix's install lines for this host, and the note for
// a fault that is yolo's own. A next step is something the user can do at once with no research — a
// command, or exact instructions for this platform — and a finding without one is a dead end;
// both terms are coined in docs/reference/happy-path-principle.md, the rule this file applies.

import (
	"encoding/json"
	"os"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/depcheck"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/reporoot"
	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
	"github.com/mschulkind-oss/yolo-jail/internal/storage"
)

// recheck ends a next step: after a fix, check again rather than take it on faith (rule 5).
const recheck = "then run `yolo check` again."

// recheckLine is recheck as its own sentence, for a next step that puts it on a line of its own.
const recheckLine = "Then run `yolo check` again."

// issuesURL is where a fault that is yolo's own is reported: the one spelling the jail's
// launchers name too (entrypoint.IssuesURL). TestIssuesURLIsThisModulesRepo pins it to go.mod's
// module path, so a moved repository fails a test instead of the link.
const issuesURL = entrypoint.IssuesURL

// yoloBugNote is rung 4 for a fault no setup change can fix: it says so and names who can act.
func yoloBugNote(what string) string {
	return what + " is a yolo bug, not something your setup can fix: report it at " + issuesURL +
		" with the output of `yolo --version`."
}

// repoRootFix is the next step when no executable-relative or installed matched bundle resolves.
const repoRootFix = "yolo cannot find the Nix recipe it builds each jail from.\n" +
	"Fix: " + reporoot.ReinstallSteps + "\nThen run `yolo check` again."

func repoRootFailureFix(rr reporoot.Resolution) string {
	if rr.Error != nil {
		return rr.Error.Error()
	}
	return repoRootFix
}

// flakeMissingNote is the next step for an incomplete resolved executable-relative bundle.
func flakeMissingNote(rr reporoot.Resolution) string {
	return "The flake bundle at " + rr.Root + " is incomplete.\n" + repoRootFix
}

// probeNote is the next step for a probe that did not answer: run it yourself, where its own
// error is visible, then check again.
func probeNote(argv ...string) string {
	return "Run `" + shquote.Join(argv) + "` yourself to see why it does not answer, " + recheck
}

// podmanInstallHints is internal/depcheck's per-manager hint for installing Podman on Linux.
//
// Source: userguide/getting-started.md, "Linux: Podman" — each value is the package list that
// guide's line for the manager installs (TestPodmanInstallHintsMatchTheGuide reads the guide).
// No "nix" entry: a nix-profile podman on another distribution lacks the setuid newuidmap that
// rootless podman needs, and NixOS takes a system option instead (runtimeInstallNote). No "brew"
// entry: on Linux the guide installs Podman from the distribution.
var podmanInstallHints = map[string]string{
	"apt":    "podman passt slirp4netns uidmap",
	"dnf":    "podman",
	"pacman": "podman",
}

// macPodmanMachineFlags are the resources the getting-started guide's `podman machine init`
// gives a new machine ("macOS: Podman"). The shares it adds are computed (podmanMachineInit).
const macPodmanMachineFlags = "--cpus 4 --memory 8192 --disk-size 50"

// lookup adapts the check's LookPath seam to the depcheck.Lookup every remedy is found through,
// so the manager a note names is one on the PATH this check searched.
func (o *Options) lookup() depcheck.Lookup {
	return func(bin string) (string, error) {
		if p, ok := o.LookPath(bin); ok {
			return p, nil
		}
		return "", os.ErrNotExist
	}
}

// runtimeInstallNote is the next step when no container runtime is installed: THIS host's
// command, never a menu across platforms. On Linux it is depcheck's install line for the
// manager the lookup finds; on a Mac it is the runtime the getting-started guide names for this
// Mac's chip and macOS version.
func (o *Options) runtimeInstallNote() string {
	if o.IsMacOS {
		return o.macRuntimeInstallNote()
	}
	res := depcheck.Check([]depcheck.Requirement{{Bin: "podman", Hints: podmanInstallHints}}, o.lookup())
	switch {
	case len(res) == 1 && res[0].Remedy != "":
		return "Install Podman, the container runtime yolo uses on Linux:\n  " + res[0].Remedy + "\n" + recheckLine
	case o.PathExists("/etc/NIXOS"):
		return "On NixOS, Podman is a system option. Add this line to your NixOS configuration\n" +
			"(/etc/nixos/configuration.nix by default):\n" +
			"  virtualisation.podman.enable = true;\n" +
			"then run `sudo nixos-rebuild switch`, and run `yolo check` again."
	}
	return "None of apt, dnf or pacman is on this PATH, so yolo has no install line to name.\n" +
		"Install Podman with your distribution's command, listed at https://podman.io/docs/installation\n" +
		recheckLine
}

// macRuntimeInstallNote is runtimeInstallNote on a Mac. Source: userguide/getting-started.md,
// "Step 2: Install a container runtime" — Apple Container on Apple silicon running macOS 26 or
// later, Podman from Homebrew on an older Apple silicon Mac, Podman's 5.8 installer package on
// an Intel Mac (Podman 6 and Homebrew dropped those).
func (o *Options) macRuntimeInstallNote() string {
	machine := "  " + o.podmanMachineInit() + "\n  podman machine start\n" + recheckLine
	if o.Machine != "arm64" {
		return "Podman 6 no longer supports Intel Macs, and Homebrew has no Intel build of it.\n" +
			"Install podman-installer-macos-amd64.pkg from the newest 5.8 release at\n" +
			"https://github.com/containers/podman/releases, then create and start its machine:\n" + machine
	}
	major, ok := o.macOSMajorVersion()
	switch {
	case ok && major >= 26:
		return "Install Apple Container, the recommended runtime on this Mac, and answer Y when\n" +
			"`container system start` offers to install a kernel:\n" +
			"  brew install container\n  container system start\n" + recheckLine
	case ok:
		return "Apple Container needs macOS 26 or later, and this Mac runs macOS " + itoa(major) +
			", so install Podman\nand create its machine:\n  brew install podman\n" + machine
	}
	return "yolo could not read this Mac's version (`sw_vers -productVersion`). Apple Container\n" +
		"needs macOS 26 or later; on an older Mac, install Podman and create its machine:\n" +
		"  brew install podman\n" + machine
}

// podmanMachineInit is the `podman machine init` for a new machine: the guide's resources, and
// the shares a jail launched from here binds — Podman's own defaults written out, since a
// `-v` list replaces them, plus whatever of the workspace and yolo's own files they do not
// reach (machineShareSources, the folders checkPodmanMachineShares grades).
func (o *Options) podmanMachineInit() string {
	defaults := runtime.MachineShares{Shares: []runtime.MachineShare{
		{Source: "/Users", Target: "/Users"},
		{Source: "/private", Target: "/private"},
		{Source: "/var/folders", Target: "/var/folders"},
	}}
	cmd := defaults.MachineInitCommand(defaults.Unreachable(o.machineShareSources(), runtime.ResolveThroughExisting))
	return strings.Replace(cmd, "podman machine init", "podman machine init "+macPodmanMachineFlags, 1)
}

// nixRecheck ends a Nix install's next step: the installer puts nix on the PATH of new shells
// only, so the check that sees it runs in a new terminal.
const nixRecheck = "then open a new terminal and run `yolo check` again."

// containerJailNixNote is the next step for a nix missing or broken inside a container jail: the
// jail's nix comes from its image, so an install inside it does not outlast the jail.
var containerJailNixNote = "This nix comes from the jail's image, so installing one here does not last:\n" +
	"relaunch the jail, then run `yolo check` again.\nIf that does not fix it, " + yoloBugNote("a jail image without a working nix")

// inContainerJail is whether this check runs inside a podman or Apple Container jail, whose tools
// are the image's. A macos-user jail runs the host's own nix, so it is not one.
func (o *Options) inContainerJail() bool { return o.inJail() && !o.IsMacOS }

// macosUserJailNixFix ends the next step for a nix missing or broken inside a macos-user jail. Its
// nix is the host's own, which this sandbox account can neither install nor repair (rung 4: the
// host's user can), so the step is the host's check and then a relaunch, which delivers the host's
// nix again.
const macosUserJailNixFix = "run `yolo check` on the host, fix what it reports there,\nthen relaunch the jail."

// macosUserJailNixMissing is the next step for no nix inside a macos-user jail: the launch puts
// the host's nix on the sandbox's PATH when it can, and its output says why when it cannot
// (macosuser's "nix is not available inside the sandbox: <reason>.").
const macosUserJailNixMissing = "This jail runs the host's nix, and its launch did not put it on the sandbox's PATH\n" +
	"(the launch's line \"nix is not available inside the sandbox: …\" says why). This account\n" +
	"cannot install Nix for the host, so " + macosUserJailNixFix

// nixInstallLines is the getting-started guide's install of Nix for this machine
// (storage.NixInstall: the nixos.org script on an Intel Mac, the NixOS Nix installer elsewhere),
// introduced and indented as a note's commands.
func (o *Options) nixInstallLines() string {
	intro, cmds := storage.NixInstall(o.IsMacOS && o.Machine != "arm64")
	return intro + ":\n  " + strings.Join(cmds, "\n  ") + "\n"
}

// nixInstallNote is the next step for a machine with no nix: this machine's install, then the
// re-check. It used to be "Install Nix: https://nixos.org/download/", a page that leaves the
// choice of installer to the reader.
func (o *Options) nixInstallNote() string {
	switch {
	case o.inContainerJail():
		return containerJailNixNote
	case o.inJail():
		return macosUserJailNixMissing
	}
	return o.nixInstallLines() + nixRecheck
}

// nixBrokenNote is the next step for a nix the lookup found and that would not start, or that
// exited non-zero on `nix --version` and printed nothing: the command that shows nix's own error,
// then the reinstall (nixRepairNote).
func (o *Options) nixBrokenNote(nixPath string) string {
	return "Run it yourself to see nix's own error:\n  " + shquote.Join([]string{nixPath, "--version"}) + "\n" +
		o.nixRepairNote()
}

// nixRepairNote is the reinstall that ends nixBrokenNote, alone, for a nix whose own error is
// already in the note (sectionNix prints the stderr of a `nix --version` that exited non-zero
// above it), where a line saying to run nix to see that error would send the reader to fetch what
// they are reading (docs/reference/happy-path-principle.md, rule 7). The NixOS Nix installer, and
// the Determinate installer it grew from, remove their own install (storage.NixInstallerReceipt);
// a nix from the nixos.org script, which has no uninstaller, or from a distribution's package is
// removed the way it was installed.
func (o *Options) nixRepairNote() string {
	switch {
	case o.inContainerJail():
		return containerJailNixNote
	case o.inJail():
		return "This nix is the host's, which this account cannot repair or reinstall, so\n" +
			macosUserJailNixFix
	}
	if o.PathExists(storage.NixInstallerReceipt) {
		return "If the install is broken, remove it and install Nix again:\n  " +
			storage.NixInstallerUninstall + "\n" + o.nixInstallLines() + nixRecheck
	}
	return "If the install is broken, remove it the way it was installed (for the nixos.org script,\n" +
		"which has no uninstaller: " + storage.NixUninstallManual + "), then install Nix again.\n" +
		o.nixInstallLines() + nixRecheck
}

// configRecheck is the re-check a config finding's next step ends with: the config-only report
// re-runs its own verb, and the broad check re-runs `yolo check`.
func configRecheck(mode string) string {
	if mode == "config" {
		return "then: yolo config check"
	}
	return recheck
}

// configNote is the next step for a config finding: where to edit, and the re-check. A message
// config validation located already leads with the file and line it was written at
// (config.Sources.Annotate); an unlocated one names only the key, so the note names the files.
func configNote(msg, workspace, again string) string {
	where := "Fix it where this says it was written"
	switch {
	case config.LocatedInLaunchCopy(msg):
		// Set in a host file this jail reads a launch copy of (the message names it): the jail's
		// copy is read-only, and an edit counts once the jail is relaunched.
		return "Edit the host file this names, then relaunch the jail (`yolo config-ref` documents every key)"
	case strings.HasPrefix(msg, "config."):
		// The workspace and user config files the format-aware loader reads
		// (config.ResolveReadableWorkspaceConfigPath, config.UserConfigFile): naming
		// `yolo-jail.jsonc` beside a `yolo-jail.json` sent the user to create a file that shadows
		// it, and naming either legacy file beside a TOML one sends them to a file nothing reads.
		wsPath, _ := config.ResolveReadableWorkspaceConfigPath(workspace, config.WorkspaceConfigName)
		where = "Fix it in " + wsPath + " or " + userConfigFile()
	}
	return where + " (`yolo config-ref` documents every key), " + again
}

// userConfigFile is the user config file a check message sends the user to edit: the one the
// format-aware loader reads (config.UserConfigFile — config.toml, else the legacy names), not
// paths.UserConfigPath, which knows only the legacy names and so sent a TOML user to a
// config.jsonc nothing reads.
func userConfigFile() string {
	p, _ := config.UserConfigFile()
	return p
}

// lockfileNote is the next step for a lockfile LoadLock refused: a newer yolo's file wants a
// newer yolo, a corrupt one is regenerated, and one this user cannot read needs its mode fixed.
func lockfileNote(path string, err error) string {
	if os.IsPermission(err) {
		return "Make " + path + " readable by you (`ls -l " + shquote.Quote(path) + "` shows its owner), " + recheck
	}
	if data, rerr := os.ReadFile(path); rerr == nil {
		var head struct {
			Schema int `json:"schema"`
		}
		if json.Unmarshal(data, &head) == nil && head.Schema > packsrc.LockSchema {
			return "A newer yolo wrote it. `yolo update` installs the newer yolo, " + recheck
		}
	}
	return "Remove it and let yolo write it again:\n  rm " + shquote.Quote(path) + " && yolo pack install\n" + recheckLine
}

// entrypointPreflightNote follows a generator failure in the Entrypoint Dry-Run: the jail's boot
// runs the same generators and refuses on the same error (A12), so the fix is the config it
// names, or, when it names none, a yolo bug.
var entrypointPreflightNote = "A jail booting this config refuses on the same error. Fix the config key or pack it\n" +
	"names (`yolo config-ref` documents every key), " + recheck + "\n" +
	"If it names neither, " + yoloBugNote("it")

// runtimeFindingNote is the next step for Merged Configuration's runtime finding: the setup a
// launch would select cannot run here. The fix is the selection's own source.
//
// A refusal of the selection itself (a removed input, a setup this OS does not have, a host
// setup) already names its fix in the line above, and installing or starting a runtime clears
// none of them, because the launch refuses whatever that runtime does.
func (o *Options) runtimeFindingNote(merged *jsonx.OrderedMap) string {
	choice, err := o.checkSetup(merged)
	s := o.containerSetup(choice.Setup)
	if err != nil || setup.Buildable(s, o.checkGOOS(), nil) != nil {
		return "The line above names the change that clears it, " + recheck
	}
	rt := s.Backend()
	var unselect string
	switch {
	case choice.Source == setup.FromDefault || s.Name != choice.Setup.Name:
		return "Container Runtime, above, names the command that installs or starts one, " + recheck
	case choice.Source == setup.FromEnv:
		unselect = "unset " + setup.EnvVar
	default:
		unselect = "choose another default (`yolo config set setup <name> --user`; `yolo setup list` names them)"
	}
	return "Install or start " + rt + ", or " + unselect + " to use a setup whose runtime answers, " + recheck
}
