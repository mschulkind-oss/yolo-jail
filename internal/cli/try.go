package cli

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/compat"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

const tryUsage = `usage: yolo try sandvault [--setup <name>] [--dry-run] <sandvault arguments>
       yolo try safehouse [--setup <name>] [--trust-workdir-config[=BOOL]] [--without-profile FILE] [--dry-run] -- <safehouse arguments>

Try a detected SandVault or Agent Safehouse setup on a container backend
(podman-self or apple-container-self) without writing any configuration file.

Flags:
  --setup <name>                         Container setup to use (podman-self, apple-container-self)
  --trust-workdir-config[=BOOL]          Trust <workdir>/.safehouse for this trial (Safehouse)
  --always-trust-workdir-config[=BOOL]   Honor Safehouse trust for this run without editing trusted-workdirs
  --without-profile FILE                 Drop a Safehouse .sb profile containing (deny rules
  --dry-run                              Print the disclosure and in-memory layer without launching
  --help, -h                             Show this help

Note:
  Safehouse's --stdout requests policy output rather than execution and is refused;
  use "yolo import safehouse --dry-run" instead.

Examples:
  yolo try sandvault
  yolo try safehouse --dry-run -- --rw=/tmp/out`

type tryEnv struct {
	inJail                func() bool
	getwd                 func() (string, error)
	readFile              func(string) ([]byte, error)
	stat                  func(string) (fs.FileInfo, error)
	lookupEnv             func(string) (string, bool)
	environ               func() []string
	lookPath              func(string) (string, error)
	dsclUserExists        func(string) (bool, error)
	appleContainerVersion func() (string, bool)
	user                  func() string
	homeDir               func() string
	goos                  string
	importedFilePath      func(string) string
	userConfig            func() *jsonx.OrderedMap
	selectSetup           func(flag string) (config.SetupChoice, error)
	probeRunningJail      func(ws, setupFlag string) (string, bool)
	launch                func(run.Options) int
	stdout                io.Writer
	stderr                io.Writer
}

func hostTryEnv() tryEnv {
	imp := hostImportEnv()
	return tryEnv{
		inJail:                imp.inJail,
		getwd:                 imp.getwd,
		readFile:              imp.readFile,
		stat:                  imp.stat,
		lookupEnv:             imp.lookupEnv,
		environ:               imp.environ,
		lookPath:              imp.lookPath,
		dsclUserExists:        imp.dsclUserExists,
		appleContainerVersion: imp.appleContainerVersion,
		user:                  imp.user,
		homeDir:               imp.homeDir,
		goos:                  imp.goos,
		importedFilePath:      imp.importedFilePath,
		userConfig:            imp.userConfig,
		selectSetup:           imp.selectSetup,
		probeRunningJail:      run.ProbeRunningJail,
		launch:                run.Run,
		stdout:                os.Stdout,
		stderr:                os.Stderr,
	}
}

func runTry(args []string) int {
	return tryMain(args[1:], hostTryEnv())
}

func tryMain(args []string, e tryEnv) int {
	// Answer --help before any host/workspace guard or side effect.
	// Stop scanning at `--` so `yolo try safehouse -- --help` is not intercepted.
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		if a == "--setup" || a == "--without-profile" {
			i++
			continue
		}
		if isHelpToken(a) {
			fmt.Fprintln(e.stdout, tryUsage)
			return 0
		}
	}

	sayErr := func(format string, a ...any) {
		fmt.Fprintf(e.stderr, "yolo try: "+format+"\n", a...)
	}

	var (
		tool            string
		setupFlag       string
		dryRun          bool
		withoutProfiles []string
		trustFlags      compat.SafehouseTrustFlags
		safehouseArgs   []string
		toolArgs        []string
	)

	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			if tool == "sandvault" {
				toolArgs = append(toolArgs, args[i:]...)
				break
			}
			if tool == "" {
				sayErr("missing tool name. Name `sandvault` or `safehouse`, e.g. `yolo try sandvault` or `yolo try safehouse -- <args>`.")
				return 2
			}
			safehouseArgs = args[i+1:]
			break
		}
		switch {
		case a == "--dry-run":
			dryRun = true
		case a == "--setup":
			if i+1 >= len(args) {
				sayErr("--setup requires a setup name; see `yolo setup list`.")
				return 2
			}
			i++
			setupFlag = args[i]
		case strings.HasPrefix(a, "--setup="):
			setupFlag = strings.TrimPrefix(a, "--setup=")
		case a == "--without-profile":
			if i+1 >= len(args) {
				sayErr("--without-profile requires a file path.")
				return 2
			}
			i++
			withoutProfiles = append(withoutProfiles, args[i])
		case strings.HasPrefix(a, "--without-profile="):
			withoutProfiles = append(withoutProfiles, strings.TrimPrefix(a, "--without-profile="))
		case a == "--trust-workdir-config":
			trustFlags.HasTrustWorkdirConfig = true
			trustFlags.RawTrustWorkdirConfig = "true"
		case strings.HasPrefix(a, "--trust-workdir-config="):
			trustFlags.HasTrustWorkdirConfig = true
			trustFlags.RawTrustWorkdirConfig = strings.TrimPrefix(a, "--trust-workdir-config=")
		case a == "--always-trust-workdir-config":
			trustFlags.HasAlwaysTrustWorkdirConfig = true
			trustFlags.RawAlwaysTrustWorkdirConfig = "true"
		case strings.HasPrefix(a, "--always-trust-workdir-config="):
			trustFlags.HasAlwaysTrustWorkdirConfig = true
			trustFlags.RawAlwaysTrustWorkdirConfig = strings.TrimPrefix(a, "--always-trust-workdir-config=")
		case strings.HasPrefix(a, "-"):
			if tool == "sandvault" {
				toolArgs = append(toolArgs, a)
				continue
			}
			if tool == "safehouse" {
				sayErr("unknown flag %s (pass Safehouse arguments after `--`)\n\n%s", shquote.QuoteDisplay(a), tryUsage)
				return 2
			}
			sayErr("unknown flag %s\n\n%s", shquote.QuoteDisplay(a), tryUsage)
			return 2
		default:
			if tool == "" {
				switch a {
				case "sandvault", "safehouse":
					tool = a
				default:
					sayErr("unknown tool %q. Name `sandvault` or `safehouse`.", a)
					return 2
				}
			} else if tool == "sandvault" {
				toolArgs = append(toolArgs, a)
			} else {
				sayErr("unexpected argument %q before `--` (pass Safehouse arguments after `--`).", a)
				return 2
			}
		}
	}

	if tool == "" {
		sayErr("missing tool name. Name `sandvault` or `safehouse`, e.g. `yolo try sandvault` or `yolo try safehouse -- <args>`.")
		return 2
	}

	// 1. Host-only guard.
	if e.inJail() {
		sayErr("cannot run inside a jail. Run on the host, in this workspace:\n\n    yolo %s", strings.Join(append([]string{"try"}, args...), " "))
		return 1
	}

	ws, err := e.getwd()
	if err != nil {
		sayErr("cannot determine working directory: %v", err)
		return 1
	}
	if resolved, err := filepath.EvalSymlinks(ws); err == nil {
		ws = resolved
	}

	// 2. Workspace-scope guard (paths.WorkspaceScopeBreach).
	if breach := paths.WorkspaceScopeBreach(ws); breach != nil {
		sayErr("refusing %s: %s. Change into a project workspace directory and run `yolo try` there.", ws, breach.What())
		return 1
	}

	// 3. Refuse when .imported.toml already exists (§6 step 2).
	impPath := e.importedFilePath(ws)
	if _, err := e.stat(impPath); err == nil {
		sayErr("an imported configuration already exists at %s. Run a plain `yolo` launch to use it, or remove it with `yolo import --remove` before running `yolo try`.", impPath)
		return 1
	}

	// 4. Refuse when a jail is already running for the workspace (§6 step 1).
	if !dryRun && e.probeRunningJail != nil {
		if cname, running := e.probeRunningJail(ws, setupFlag); running {
			sayErr("a jail (%s) is already running for this workspace. An attach never re-stages, so stop it with `yolo stop` before running `yolo try`.", cname)
			return 1
		}
	}

	// 5. Seatbelt preflight refusal (NB-D21, §7) before any detection or launch.
	if setupFlag == "seatbelt-self" || setupFlag == "seatbelt-yolo-account" {
		sayErr("setup %q is not supported for SandVault or Safehouse trials (Seatbelt compatibility is deferred). Use `--setup podman-self` or `--setup apple-container-self`.", setupFlag)
		return 1
	}
	if setupFlag == "" {
		if envSetup, ok := e.lookupEnv(setup.EnvVar); ok && (envSetup == "seatbelt-self" || envSetup == "seatbelt-yolo-account") {
			sayErr("setup %q (from %s) is not supported for SandVault or Safehouse trials. Pass `--setup podman-self` or `--setup apple-container-self`, or unset %s.", envSetup, setup.EnvVar, setup.EnvVar)
			return 1
		}
		if cfgSetup, _, _ := config.SelectedSetupFromConfig(); cfgSetup == "seatbelt-self" || cfgSetup == "seatbelt-yolo-account" {
			sayErr("setup %q (from config) is not supported for SandVault or Safehouse trials. Pass `--setup podman-self` or `--setup apple-container-self`, or update your setup setting.", cfgSetup)
			return 1
		}
	}

	choice, err := e.selectSetup(setupFlag)
	if err != nil {
		sayErr("%v", err)
		return 1
	}
	if choice.Setup.Confinement == setup.ConfinementSeatbelt ||
		choice.Setup.Name == "seatbelt-self" ||
		choice.Setup.Name == "seatbelt-yolo-account" {
		sayErr("setup %q is not supported for SandVault or Safehouse trials (Seatbelt compatibility is deferred). Use `--setup podman-self` or `--setup apple-container-self`.", choice.Setup.Name)
		return 1
	}

	// 6. Read-only detection (P2, NB-D3).
	var detectArgv []string
	if tool == "safehouse" {
		detectArgv = safehouseArgs
	}
	detectEnv := &compat.DetectEnv{
		ReadFile:       e.readFile,
		Stat:           e.stat,
		LookupEnv:      e.lookupEnv,
		Environ:        e.environ,
		LookPath:       e.lookPath,
		DSCLUserExists: e.dsclUserExists,
		User:           e.user(),
		HomeDir:        e.homeDir(),
		WorkDir:        ws,
		Argv:           detectArgv,
	}
	det, err := compat.Detect(detectEnv)
	if err != nil {
		sayErr("detection failed: %v", err)
		return 1
	}

	// 7. Translate per tool (P1, NB-D1).
	var res *compat.TranslateResult
	switch tool {
	case "sandvault":
		if det.SandVault.Presence == compat.PresencePartial {
			sayErr("%s. Next step: run `sv build` first.", det.SandVault.PartialReason)
			return 1
		}
		if det.SandVault.Presence == compat.PresenceAbsent {
			sayErr("no SandVault setup detected (checked %s, account %s, shared workspace %s).",
				det.SandVault.InstallMarker, det.SandVault.Account, det.SandVault.SharedWorkspace)
			return 1
		}
		svArgsEnv, _ := e.lookupEnv("SANDVAULT_ARGS")
		inv, err := compat.ParseSandVaultArgv(toolArgs, svArgsEnv)
		if err != nil {
			sayErr("%v", err)
			return 1
		}
		res, err = compat.TranslateSandVault(detectEnv, inv, true)
		if err != nil {
			sayErr("%v", err)
			return 1
		}
	case "safehouse":
		if det.Safehouse.Presence == compat.PresenceAbsent {
			sayErr("no Agent Safehouse setup detected (checked SAFEHOUSE_*, .safehouse, ~/.config/safehouse/trusted-workdirs, and -- <args>). Pass `yolo try safehouse -- <safehouse arguments>` to try Safehouse flags directly.")
			return 1
		}
		inv, err := compat.ParseSafehouseArgv(safehouseArgs)
		if err != nil {
			if strings.Contains(err.Error(), "--stdout") {
				remaining := removeStdoutFlag(safehouseArgs)
				sayErr("safehouse: --stdout requests policy output, not execution. Next step: remove --stdout and use `yolo import safehouse --dry-run -- %s` for a non-executing translation report; use Safehouse for SBPL output.", strings.Join(remaining, " "))
				return 1
			}
			sayErr("%v", err)
			return 1
		}
		if len(withoutProfiles) > 0 {
			inv.Flags.WithoutProfiles = append(inv.Flags.WithoutProfiles, withoutProfiles...)
		}
		if trustFlags.HasTrustWorkdirConfig {
			if inv.Flags.TrustFlags.HasTrustWorkdirConfig &&
				inv.Flags.TrustFlags.RawTrustWorkdirConfig != trustFlags.RawTrustWorkdirConfig {
				sayErr("conflicting --trust-workdir-config values before and after `--`.")
				return 1
			}
			inv.Flags.TrustFlags.HasTrustWorkdirConfig = true
			inv.Flags.TrustFlags.RawTrustWorkdirConfig = trustFlags.RawTrustWorkdirConfig
		}
		if trustFlags.HasAlwaysTrustWorkdirConfig {
			if inv.Flags.TrustFlags.HasAlwaysTrustWorkdirConfig &&
				inv.Flags.TrustFlags.RawAlwaysTrustWorkdirConfig != trustFlags.RawAlwaysTrustWorkdirConfig {
				sayErr("conflicting --always-trust-workdir-config values before and after `--`.")
				return 1
			}
			inv.Flags.TrustFlags.HasAlwaysTrustWorkdirConfig = true
			inv.Flags.TrustFlags.RawAlwaysTrustWorkdirConfig = trustFlags.RawAlwaysTrustWorkdirConfig
		}

		// Policy-only no-command refusal (§4.4, NB-D15).
		if !inv.HasCommand {
			sayErr("safehouse: copied argument list has no wrapped command. Next step: use `yolo import safehouse --dry-run -- %s` for a non-executing translation report.", strings.Join(safehouseArgs, " "))
			return 1
		}

		storedTrusted := slices.Contains(det.Safehouse.Triggers, "trusted-workdirs")
		trust, err := compat.ResolveSafehouseTrust(ws, inv.Flags.TrustFlags, e.lookupEnv, func(string) (bool, error) {
			return storedTrusted, nil
		})
		if err != nil {
			sayErr("%v", err)
			return 1
		}

		var fileCfg *compat.SafehouseFileConfig
		dotSafehouse := filepath.Join(ws, ".safehouse")
		if data, readErr := e.readFile(dotSafehouse); readErr == nil {
			if trust.Trusted {
				parsed, parseErr := compat.ParseSafehouseFile(string(data))
				if parseErr != nil {
					sayErr("failed to parse %s: %v", dotSafehouse, parseErr)
					return 1
				}
				fileCfg = parsed
			} else {
				fileCfg = &compat.SafehouseFileConfig{}
			}
		}

		res, err = compat.TranslateSafehouse(detectEnv, inv, fileCfg, trust, true, false)
		if err != nil {
			sayErr("%v", err)
			return 1
		}
		if det.Safehouse.IsPartial {
			res.Report.Add(compat.KindNotMirrored, "shell functions",
				"safehouse is on PATH, but shell functions could not be read (P2)",
				"pass arguments explicitly: `yolo try safehouse -- <args>`")
		}
	}

	// Only set `setup` when explicitly passed via --setup (NB-D16).
	if setupFlag != "" {
		res.Config.Setup = setupFlag
	}
	// Provenance fields are not configuration (NB-D16).
	res.Config.Imported = nil

	// 8. Apple Container < 1.1.0 / unknown version gate when locks or RO grants are needed (§7, NB-D21).
	needsRO := len(res.RequiredLocks) > 0 || hasROMount(res.Config.Mounts)
	if needsRO && !dryRun &&
		(choice.Setup.Confinement == setup.ConfinementAppleContainer || choice.Setup.Name == "apple-container-self") {
		ver, ok := e.appleContainerVersion()
		if !ok {
			sayErr("refusing trial: required source locks or read-only mounts cannot be enforced because `container --version` could not be read (Apple Container 1.1.0 or later is required). Upgrade Apple Container or pass `--setup podman-self`.")
			return 1
		}
		if !importVersionAtLeast(ver, "1.1.0") {
			sayErr("refusing trial: Apple Container %s ignores read-only (:ro) mounts (1.1.0 or later is required). Upgrade Apple Container or pass `--setup podman-self`.", ver)
			return 1
		}
	}

	// 9. Drop exact duplicates against user's own config and name them (NB-D14, NB-D1).
	deduplicateImportAgainstUserConfig(&res.Config, &res.Report, e.userConfig())

	tomlBytes, err := encodeImportTOML(res.Config, "")
	if err != nil {
		sayErr("cannot encode in-memory trial layer: %v", err)
		return 1
	}

	// Determine whether <workspace>/.yolo/ will be newly created by this trial (NB-D23).
	_, yoloStatErr := e.stat(filepath.Join(ws, ".yolo"))
	newlyCreatedYoloDir := os.IsNotExist(yoloStatErr) || yoloStatErr != nil

	disclosure := renderTrialDisclosure(&res.Report, res.Config.Packs, trialBackendLine(tool, choice.Setup), newlyCreatedYoloDir, impPath)

	// 10. --dry-run prints disclosure and in-memory layer without launching or creating .yolo/.
	if dryRun {
		fmt.Fprint(e.stdout, disclosure)
		fmt.Fprintf(e.stdout, "\n# In-memory trial layer (no configuration file written)\n%s", tomlBytes)
		return 0
	}

	// 11. Print disclosure block before anything is built (§6 step 5, §6.2).
	fmt.Fprint(e.stderr, disclosure)

	lockPaths := make([]string, 0, len(res.RequiredLocks))
	for _, l := range res.RequiredLocks {
		lockPaths = append(lockPaths, l.Path)
	}

	opts := run.NewDefaultOptions()
	opts.Color = true
	opts.Invocation = append([]string{}, os.Args[1:]...)
	opts.Workspace = ws
	opts.SetupName = setupFlag
	opts.Args = res.Command
	opts.TrialLayer = &config.TrialLayer{
		Workspace:     ws,
		Tool:          tool,
		TOML:          tomlBytes,
		RequiredLocks: lockPaths,
	}
	opts.TrialEnvPass = res.EnvPass

	return e.launch(opts)
}

func removeStdoutFlag(args []string) []string {
	var out []string
	for _, a := range args {
		if a == "--stdout" {
			continue
		}
		out = append(out, a)
	}
	return out
}

func trialYoloAddsSummary(packs []string) string {
	const base = "pinned packages, composed agent config, skills, brokers"
	if len(packs) == 0 {
		return base
	}
	return fmt.Sprintf("%s (packs: %s)", base, strings.Join(packs, ", "))
}

func trialBackendLine(tool string, s setup.Setup) string {
	boundary := "SandVault's account boundary"
	if tool == "safehouse" {
		boundary = "Safehouse's Seatbelt boundary"
	}
	if s.Confinement == setup.ConfinementAppleContainer || s.Name == "apple-container-self" {
		return fmt.Sprintf("Apple Container (%s is approximated by a VM)", boundary)
	}
	return fmt.Sprintf("podman (%s; %s is approximated by a container)", s.Name, boundary)
}

func renderTrialDisclosure(r *compat.Report, packs []string, backend string, newlyCreatedYoloDir bool, importFileTarget string) string {
	var b strings.Builder
	toolTitle := "SandVault"
	if r.Tool == "safehouse" {
		toolTitle = "Agent Safehouse"
	}
	verStr := r.Version
	if verStr == "" || verStr == "unknown" {
		verStr = "setup"
	} else {
		verStr = verStr + " setup"
	}

	fmt.Fprintf(&b, "Trying yolo on your %s %s — no configuration written. yolo adds: %s.\n",
		toolTitle, verStr, trialYoloAddsSummary(packs))
	if backend != "" {
		fmt.Fprintf(&b, "  backend:      %s\n", backend)
	}

	for _, kind := range []compat.DisclosureKind{
		compat.KindMirrored,
		compat.KindApproximated,
		compat.KindNotMirrored,
		compat.KindDeclined,
		compat.KindNotNeeded,
	} {
		entries := r.EntriesFor(kind)
		if len(entries) == 0 {
			continue
		}
		prefix := fmt.Sprintf("  %-14s", string(kind)+":")
		for i, e := range entries {
			line := e.Input
			if e.Summary != "" && e.Summary != e.Input {
				line = fmt.Sprintf("%s → %s", e.Input, e.Summary)
			}
			if e.NextStep != "" {
				line = fmt.Sprintf("%s (next step: %s)", line, e.NextStep)
			}
			if i == 0 {
				fmt.Fprintf(&b, "%s%s\n", prefix, line)
			} else {
				fmt.Fprintf(&b, "                %s\n", line)
			}
		}
	}

	if newlyCreatedYoloDir {
		fmt.Fprintf(&b, "  state:        created .yolo/ in this project (untracked in git); undo with: rm -rf .yolo\n")
	}

	if importFileTarget != "" {
		fmt.Fprintf(&b, "  Keep it: yolo import %s   (writes %s)\n", r.Tool, importFileTarget)
	} else {
		fmt.Fprintf(&b, "  Keep it: yolo import %s\n", r.Tool)
	}

	return b.String()
}
