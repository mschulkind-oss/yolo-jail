package cli

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/mschulkind-oss/yolo-jail/internal/compat"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

const importUsage = `usage: yolo import sandvault [--setup <name>] [--dry-run] [--replace] [--global]
       yolo import safehouse [--setup <name>] [--trust-workdir-config[=BOOL]] [--without-profile FILE] [--dry-run] [--replace] [--global] [-- <safehouse arguments>]
       yolo import --remove

Import a detected SandVault or Agent Safehouse setup into a per-workspace
configuration file (~/.config/yolo-jail/workspaces/<slug>-<hash>.imported.toml)
for container setups (podman-self or apple-container-self).

Flags:
  --setup <name>                         Container setup to record (podman-self, apple-container-self)
  --trust-workdir-config[=BOOL]          Trust <workdir>/.safehouse for this import (Safehouse)
  --always-trust-workdir-config[=BOOL]   Honor Safehouse trust for this run without editing trusted-workdirs
  --without-profile FILE                 Drop a Safehouse .sb profile containing (deny rules
  --dry-run                       Print the translation report and file contents without writing
  --replace                       Overwrite an existing .imported.toml atomically
  --remove                        Delete this workspace's .imported.toml regardless of tool
  --global                        Print a config.toml block to paste and write nothing
  --help, -h                      Show this help

Examples:
  yolo import sandvault
  yolo import safehouse --dry-run -- --rw=/tmp/out
  yolo import --remove`

type importEnv struct {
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
	stdout                io.Writer
	stderr                io.Writer
}

func hostImportEnv() importEnv {
	return importEnv{
		inJail:         config.InJail,
		getwd:          os.Getwd,
		readFile:       os.ReadFile,
		stat:           os.Stat,
		lookupEnv:      os.LookupEnv,
		environ:        os.Environ,
		lookPath:       exec.LookPath,
		dsclUserExists: nil, // compat.Detect uses its default darwin dscl reader
		appleContainerVersion: func() (string, bool) {
			bin, err := exec.LookPath("container")
			if err != nil {
				return "", false
			}
			out, err := exec.Command(bin, "--version").Output()
			if err != nil {
				return "", false
			}
			v := importACVersionRe.FindString(strings.TrimSpace(string(out)))
			return v, v != ""
		},
		user: func() string { return os.Getenv("USER") },
		homeDir: func() string {
			h, _ := os.UserHomeDir()
			return h
		},
		goos:             runtime.GOOS,
		importedFilePath: config.ImportedFilePath,
		userConfig:       config.UserScopeConfigOrEmpty,
		selectSetup: func(flag string) (config.SetupChoice, error) {
			return config.SelectSetup(config.SetupInputs{
				Verb: config.SetupForLaunch,
				Flag: flag,
				GOOS: runtime.GOOS,
			})
		},
		stdout: os.Stdout,
		stderr: os.Stderr,
	}
}

var importACVersionRe = regexp.MustCompile(`([0-9]+(?:\.[0-9]+){1,2})`)

func importVersionAtLeast(have, floor string) bool {
	hp, fp := strings.Split(have, "."), strings.Split(floor, ".")
	for i := 0; i < len(hp) || i < len(fp); i++ {
		h, f := 0, 0
		var err error
		if i < len(hp) {
			if h, err = strconv.Atoi(hp[i]); err != nil {
				return false
			}
		}
		if i < len(fp) {
			if f, err = strconv.Atoi(fp[i]); err != nil {
				return false
			}
		}
		if h != f {
			return h > f
		}
	}
	return true
}

func runImport(args []string) int {
	return importMain(args[1:], hostImportEnv())
}

func importMain(args []string, e importEnv) int {
	// Answer --help before any host/workspace guard or side effect.
	// Stop scanning at `--` so `yolo import safehouse -- --help` is not intercepted.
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
			fmt.Fprintln(e.stdout, importUsage)
			return 0
		}
	}

	sayErr := func(format string, a ...any) {
		fmt.Fprintf(e.stderr, "yolo import: "+format+"\n", a...)
	}

	var (
		tool            string
		setupFlag       string
		dryRun          bool
		replace         bool
		remove          bool
		global          bool
		withoutProfiles []string
		trustFlags      compat.SafehouseTrustFlags
		safehouseArgs   []string
		toolArgs        []string
	)

	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			safehouseArgs = args[i+1:]
			break
		}
		switch {
		case a == "--dry-run":
			dryRun = true
		case a == "--replace":
			replace = true
		case a == "--remove":
			remove = true
		case a == "--global":
			global = true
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
			sayErr("unknown flag %s\n\n%s", shquote.QuoteDisplay(a), importUsage)
			return 2
		default:
			if tool == "" {
				switch a {
				case "sandvault", "safehouse":
					tool = a
				default:
					sayErr("unknown tool %q. Name `sandvault` or `safehouse`, or pass `--remove`.", a)
					return 2
				}
			} else {
				toolArgs = append(toolArgs, a)
			}
		}
	}

	// 1. Host-only guard.
	if e.inJail() {
		sayErr("cannot run inside a jail because imported configurations live in your host config directory. Run on the host, in this workspace:\n\n    yolo %s", strings.Join(append([]string{"import"}, args...), " "))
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
		sayErr("refusing %s: %s. Change into a project workspace directory and run `yolo import` there.", ws, breach.What())
		return 1
	}

	impPath := e.importedFilePath(ws)

	// 3. --remove deletes the per-workspace .imported.toml regardless of tool.
	if remove {
		if err := os.Remove(impPath); err != nil {
			if os.IsNotExist(err) {
				fmt.Fprintf(e.stdout, "No imported file at %s\n", impPath)
				return 0
			}
			sayErr("cannot remove %s: %v", impPath, err)
			return 1
		}
		fmt.Fprintf(e.stdout, "Removed %s\n", impPath)
		return 0
	}

	// 4. Seatbelt preflight refusal (NB-D21, §7) before any write.
	if setupFlag == "seatbelt-self" || setupFlag == "seatbelt-yolo-account" {
		sayErr("setup %q is not supported for SandVault or Safehouse imports (Seatbelt compatibility is deferred). Use `--setup podman-self` or `--setup apple-container-self`.", setupFlag)
		return 1
	}
	if setupFlag == "" {
		if envSetup, ok := e.lookupEnv(setup.EnvVar); ok && (envSetup == "seatbelt-self" || envSetup == "seatbelt-yolo-account") {
			sayErr("setup %q (from %s) is not supported for SandVault or Safehouse imports. Pass `--setup podman-self` or `--setup apple-container-self`, or unset %s.", envSetup, setup.EnvVar, setup.EnvVar)
			return 1
		}
		if cfgSetup, _, _ := config.SelectedSetupFromConfig(); cfgSetup == "seatbelt-self" || cfgSetup == "seatbelt-yolo-account" {
			sayErr("setup %q (from config) is not supported for SandVault or Safehouse imports. Pass `--setup podman-self` or `--setup apple-container-self`, or update your setup setting.", cfgSetup)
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
		sayErr("setup %q is not supported for SandVault or Safehouse imports (Seatbelt compatibility is deferred). Use `--setup podman-self` or `--setup apple-container-self`.", choice.Setup.Name)
		return 1
	}

	// 5. Read-only detection (P2, NB-D3).
	var detectArgv []string
	if tool == "safehouse" || tool == "" {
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

	if tool == "" {
		if err := det.RefusalIfBoth("import"); err != nil {
			sayErr("%v", err)
			return 1
		}
		switch {
		case det.SandVault.Presence == compat.PresencePresent:
			tool = "sandvault"
		case det.Safehouse.Presence == compat.PresencePresent || det.Safehouse.Presence == compat.PresencePartial:
			tool = "safehouse"
		case det.SandVault.Presence == compat.PresencePartial:
			sayErr("%s. Next step: run `sv build` to finish SandVault setup, or pass `safehouse`.", det.SandVault.PartialReason)
			return 1
		default:
			sayErr("no SandVault or Agent Safehouse setup detected (checked ~/.config/codeofhonor/sandvault/install, sandvault-$USER, /Users/Shared/sv-$USER, SAFEHOUSE_*, .safehouse, and ~/.config/safehouse/trusted-workdirs). Pass `yolo import safehouse -- <args>` to import Safehouse flags directly.")
			return 1
		}
	}

	// 6. Translate per tool.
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
		res, err = compat.TranslateSandVault(detectEnv, inv, false)
		if err != nil {
			sayErr("%v", err)
			return 1
		}
	case "safehouse":
		if det.Safehouse.Presence == compat.PresenceAbsent {
			sayErr("no Agent Safehouse setup detected (checked SAFEHOUSE_*, .safehouse, ~/.config/safehouse/trusted-workdirs, and -- <args>). Pass `yolo import safehouse -- <safehouse arguments>` to import Safehouse flags.")
			return 1
		}
		inv, err := compat.ParseSafehouseArgv(safehouseArgs)
		if err != nil {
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

		// Policy-only --stdout refusal before doing anything (§4.2, §4.4, NB-D15).
		if inv.StdoutPolicyOnly {
			sayErr("safehouse: --stdout requests policy output, not execution. Next step: remove --stdout and use `yolo import safehouse --dry-run -- <remaining arguments>` for a non-executing translation report; use Safehouse for SBPL output.")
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

		res, err = compat.TranslateSafehouse(detectEnv, inv, fileCfg, trust, false, dryRun)
		if err != nil {
			sayErr("%v", err)
			return 1
		}
		if det.Safehouse.IsPartial {
			res.Report.Add(compat.KindNotMirrored, "shell functions",
				"safehouse is on PATH, but shell functions could not be read (P2)",
				"pass arguments explicitly: `yolo import safehouse -- <args>`")
		}
	}

	// Only write `setup` when explicitly passed via --setup (§5).
	if setupFlag != "" {
		res.Config.Setup = setupFlag
	}

	// 7. Apple Container < 1.1.0 / unknown version gate when locks or RO grants are needed (§7, NB-D21).
	needsRO := len(res.RequiredLocks) > 0 || hasROMount(res.Config.Mounts)
	if needsRO && !dryRun && !global &&
		(choice.Setup.Confinement == setup.ConfinementAppleContainer || choice.Setup.Name == "apple-container-self") {
		ver, ok := e.appleContainerVersion()
		if !ok {
			sayErr("refusing import: required source locks or read-only mounts cannot be enforced because `container --version` could not be read (Apple Container 1.1.0 or later is required). Upgrade Apple Container or pass `--setup podman-self`.")
			return 1
		}
		if !importVersionAtLeast(ver, "1.1.0") {
			sayErr("refusing import: Apple Container %s ignores read-only (:ro) mounts (1.1.0 or later is required). Upgrade Apple Container or pass `--setup podman-self`.", ver)
			return 1
		}
	}

	// 8. Drop exact duplicates against user's own config and name them (NB-D14, §5).
	deduplicateImportAgainstUserConfig(&res.Config, &res.Report, e.userConfig())

	// 9. --global prints a config.toml block and writes nothing (OQ-NB4).
	if global {
		printImportReport(e.stdout, &res.Report)
		globalCfg := res.Config
		globalCfg.Workspace = ""
		globalCfg.Imported = nil
		block, err := encodeImportTOML(globalCfg, "# Paste into ~/.config/yolo-jail/config.toml\n")
		if err != nil {
			sayErr("cannot encode config.toml block: %v", err)
			return 1
		}
		fmt.Fprintf(e.stdout, "\n%s", block)
		return 0
	}

	// 10. Degenerate empty-result case (§5): writes no file and says so.
	if isEmptyConfigFragment(res.Config) {
		printImportReport(e.stdout, &res.Report)
		fmt.Fprintln(e.stdout, "No configuration keys to import; no file written.")
		return 0
	}

	const header = "# Generated by yolo import. Hand edits are allowed, and are replaced by `yolo import --replace`.\n\n"
	newBytes, err := encodeImportTOML(res.Config, header)
	if err != nil {
		sayErr("cannot encode %s: %v", impPath, err)
		return 1
	}

	// 11. --dry-run prints report and file contents and writes nothing.
	if dryRun {
		printImportReport(e.stdout, &res.Report)
		fmt.Fprintf(e.stdout, "\n# Would write %s\n%s", impPath, newBytes)
		return 0
	}

	// 12. Check existing .imported.toml, source hash drift (NB-D17), and --replace (NB-D7).
	if oldBytes, readErr := e.readFile(impPath); readErr == nil {
		oldImp := config.ReadImportedFile(ws)
		drifted := detectLockHashDrift(oldImp.LockHashes, res.Config.Imported)
		diff := renderLineDiff(impPath, string(oldBytes), string(newBytes))

		if !replace {
			printImportReport(e.stdout, &res.Report)
			if len(drifted) > 0 {
				fmt.Fprintf(e.stderr, "Source file hash drift detected: %s\n", strings.Join(drifted, ", "))
			}
			if diff != "" {
				fmt.Fprintf(e.stdout, "\n%s", diff)
			}
			sayErr("%s already exists. Pass `--replace` to overwrite it.", impPath)
			return 1
		}

		// Re-import with --replace after source hash drift prints the diff first (NB-D17).
		if len(drifted) > 0 {
			fmt.Fprintf(e.stdout, "Source file hash drift detected: %s\n", strings.Join(drifted, ", "))
			if diff != "" {
				fmt.Fprintf(e.stdout, "%s\n", diff)
			}
		}
	}

	// 13. Atomic write via temp file + rename (NB-D7).
	if err := writeFileAtomic(impPath, newBytes, 0o600); err != nil {
		sayErr("cannot write %s: %v", impPath, err)
		return 1
	}

	printImportReport(e.stdout, &res.Report)
	fmt.Fprintf(e.stdout, "\nWrote %s\nApplies from the next fresh launch.\n", impPath)
	return 0
}

func hasROMount(mounts []compat.MountFragment) bool {
	for _, m := range mounts {
		if m.Mode == "ro" || !m.Write {
			return true
		}
	}
	return false
}

func isEmptyConfigFragment(cfg compat.ConfigFragment) bool {
	return len(cfg.Packs) == 0 &&
		len(cfg.Mounts) == 0 &&
		(cfg.Env == nil || len(cfg.Env.Files) == 0) &&
		len(cfg.WorkspaceReadonly) == 0 &&
		cfg.Setup == ""
}

func encodeImportTOML(cfg compat.ConfigFragment, header string) ([]byte, error) {
	if len(cfg.Packs) == 0 {
		cfg.Packs = nil
	}
	if len(cfg.Mounts) == 0 {
		cfg.Mounts = nil
	}
	if cfg.Env != nil && len(cfg.Env.Files) == 0 {
		cfg.Env = nil
	}
	if len(cfg.WorkspaceReadonly) == 0 {
		cfg.WorkspaceReadonly = nil
	}
	var buf bytes.Buffer
	buf.WriteString(header)
	enc := toml.NewEncoder(&buf)
	if err := enc.Encode(cfg); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return os.Rename(tmpName, path)
}

func printImportReport(w io.Writer, r *compat.Report) {
	fmt.Fprintf(w, "Import report (%s %s):\n", r.Tool, r.Version)
	for _, kind := range []compat.DisclosureKind{
		compat.KindMirrored,
		compat.KindApproximated,
		compat.KindNotMirrored,
		compat.KindDeclined,
		compat.KindNotNeeded,
	} {
		entries := r.EntriesFor(kind)
		for _, e := range entries {
			line := e.Input
			if e.Summary != "" && e.Summary != e.Input {
				line = fmt.Sprintf("%s -> %s", e.Input, e.Summary)
			}
			if e.NextStep != "" {
				line = fmt.Sprintf("%s (next step: %s)", line, e.NextStep)
			}
			fmt.Fprintf(w, "  %-14s%s\n", string(kind)+":", line)
		}
	}
}

func detectLockHashDrift(oldHashes map[string]string, prov *compat.Provenance) []string {
	if len(oldHashes) == 0 && (prov == nil || len(prov.LockHashes) == 0) {
		return nil
	}
	var newHashes map[string]string
	if prov != nil {
		newHashes = prov.LockHashes
	}
	seen := make(map[string]bool)
	var drifted []string
	for k, oldV := range oldHashes {
		seen[k] = true
		if newV, ok := newHashes[k]; !ok || newV != oldV {
			drifted = append(drifted, k)
		}
	}
	for k := range newHashes {
		if !seen[k] {
			drifted = append(drifted, k)
		}
	}
	slices.Sort(drifted)
	return drifted
}

func renderLineDiff(label, oldText, newText string) string {
	if oldText == newText {
		return ""
	}
	oldLines := strings.Split(strings.TrimSuffix(oldText, "\n"), "\n")
	newLines := strings.Split(strings.TrimSuffix(newText, "\n"), "\n")
	var b strings.Builder
	fmt.Fprintf(&b, "--- existing %s\n", label)
	fmt.Fprintf(&b, "+++ new %s\n", label)
	// Simple LCS line diff.
	m, n := len(oldLines), len(newLines)
	dp := make([][]int, m+1)
	for i := range dp {
		dp[i] = make([]int, n+1)
	}
	for i := m - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			if oldLines[i] == newLines[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	i, j := 0, 0
	for i < m && j < n {
		if oldLines[i] == newLines[j] {
			fmt.Fprintf(&b, " %s\n", oldLines[i])
			i++
			j++
		} else if dp[i+1][j] >= dp[i][j+1] {
			fmt.Fprintf(&b, "-%s\n", oldLines[i])
			i++
		} else {
			fmt.Fprintf(&b, "+%s\n", newLines[j])
			j++
		}
	}
	for ; i < m; i++ {
		fmt.Fprintf(&b, "-%s\n", oldLines[i])
	}
	for ; j < n; j++ {
		fmt.Fprintf(&b, "+%s\n", newLines[j])
	}
	return b.String()
}

func deduplicateImportAgainstUserConfig(cfg *compat.ConfigFragment, rep *compat.Report, userCfg *jsonx.OrderedMap) {
	if userCfg == nil || cfg == nil {
		return
	}

	// Packs
	if v, ok := userCfg.Get("packs"); ok {
		existing := make(map[string]bool)
		if list, ok := v.([]any); ok {
			for _, item := range list {
				if s, ok := item.(string); ok {
					existing[s] = true
					existing[strings.TrimPrefix(s, "yolo/")] = true
				} else if m, ok := item.(*jsonx.OrderedMap); ok {
					if n, ok := m.Get("name"); ok {
						if ns, ok := n.(string); ok {
							existing[ns] = true
							existing[strings.TrimPrefix(ns, "yolo/")] = true
						}
					}
				}
			}
		}
		var kept []string
		for _, p := range cfg.Packs {
			if existing[p] || existing[strings.TrimPrefix(p, "yolo/")] {
				rep.Add(compat.KindNotNeeded, "pack "+p, "already in user config (dropped duplicate)", "")
				continue
			}
			kept = append(kept, p)
		}
		cfg.Packs = kept
	}

	// Mounts
	if v, ok := userCfg.Get("mounts"); ok {
		type mountKey struct{ host, at string }
		existing := make(map[mountKey]bool)
		if list, ok := v.([]any); ok {
			for _, item := range list {
				if m, ok := item.(*jsonx.OrderedMap); ok {
					hs, _ := m.Get("host")
					at, _ := m.Get("at")
					hStr, _ := hs.(string)
					aStr, _ := at.(string)
					if hStr != "" && aStr != "" {
						existing[mountKey{hStr, aStr}] = true
					}
				}
			}
		}
		var kept []compat.MountFragment
		for _, m := range cfg.Mounts {
			if existing[mountKey{m.Host, m.At}] {
				rep.Add(compat.KindNotNeeded, fmt.Sprintf("mount %s -> %s", m.Host, m.At), "already in user config (dropped duplicate)", "")
				continue
			}
			kept = append(kept, m)
		}
		cfg.Mounts = kept
	}

	// Env.files
	if cfg.Env != nil && len(cfg.Env.Files) > 0 {
		if ev, ok := userCfg.Get("env"); ok {
			if em, ok := ev.(*jsonx.OrderedMap); ok {
				if fv, ok := em.Get("files"); ok {
					existing := make(map[string]bool)
					if list, ok := fv.([]any); ok {
						for _, item := range list {
							if s, ok := item.(string); ok {
								existing[s] = true
							}
						}
					}
					var kept []string
					for _, f := range cfg.Env.Files {
						if existing[f] {
							rep.Add(compat.KindNotNeeded, "env.files "+f, "already in user config (dropped duplicate)", "")
							continue
						}
						kept = append(kept, f)
					}
					cfg.Env.Files = kept
					if len(cfg.Env.Files) == 0 {
						cfg.Env = nil
					}
				}
			}
		}
	}

	// WorkspaceReadonly
	if len(cfg.WorkspaceReadonly) > 0 {
		if rv, ok := userCfg.Get("workspace_readonly"); ok {
			existing := make(map[string]bool)
			if list, ok := rv.([]any); ok {
				for _, item := range list {
					if s, ok := item.(string); ok {
						existing[s] = true
					}
				}
			}
			var kept []string
			for _, r := range cfg.WorkspaceReadonly {
				if existing[r] {
					rep.Add(compat.KindNotNeeded, "workspace_readonly "+r, "already in user config (dropped duplicate)", "")
					continue
				}
				kept = append(kept, r)
			}
			cfg.WorkspaceReadonly = kept
		}
	}

	// Ensure time import is used if needed; compat handles Date.
	_ = time.RFC3339
}
