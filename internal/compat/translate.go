package compat

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// MountFragment represents one `mounts` table element in the translated config fragment.
type MountFragment struct {
	Host     string `toml:"host"`
	At       string `toml:"at"`
	Mode     string `toml:"mode,omitempty"`
	Write    bool   `toml:"write,omitempty"`
	Optional bool   `toml:"optional,omitempty"`
}

// EnvFragment represents the `[env]` table in the translated config fragment.
type EnvFragment struct {
	Files []string `toml:"files,omitempty"`
}

// Provenance records import metadata in `.imported.toml` (NB-D2).
type Provenance struct {
	Tool        string            `toml:"tool"`
	Version     string            `toml:"version"`
	Date        string            `toml:"date"`
	SourceFiles []string          `toml:"source_files,omitempty"`
	LockHashes  map[string]string `toml:"lock_hashes,omitempty"`
}

// ConfigFragment is the canonical yolo configuration fragment produced by the translator (P1, NB-D1).
type ConfigFragment struct {
	Workspace         string          `toml:"workspace,omitempty"`
	Imported          *Provenance     `toml:"imported,omitempty"`
	Packs             []string        `toml:"packs,omitempty"`
	Mounts            []MountFragment `toml:"mounts,omitempty"`
	Env               *EnvFragment    `toml:"env,omitempty"`
	WorkspaceReadonly []string        `toml:"workspace_readonly,omitempty"`
	Setup             string          `toml:"setup,omitempty"`
}

// SourceLock records a required source lock target path and its SHA-256 hash (NB-D17, P7).
type SourceLock struct {
	Path   string // workspace-relative path
	SHA256 string
}

// TranslateResult is the result of translating a detected setup into yolo config and report.
type TranslateResult struct {
	Config        ConfigFragment
	RequiredLocks []SourceLock
	EnvPass       map[string]string // trial-only launch grants (NB-D22)
	Report        Report
	Command       []string // wrapped agent command and arguments with skip-permission flags stripped (NB-D6)
}

// TranslateSandVault translates a SandVault setup and invocation into a yolo configuration (P1, §4.1).
func TranslateSandVault(env *DetectEnv, inv *SandVaultInvocation, isTrial bool) (*TranslateResult, error) {
	if env == nil {
		env = (&DetectEnv{}).withDefaults()
	} else {
		env = env.withDefaults()
	}

	res := &TranslateResult{
		Report: Report{
			Tool:    "sandvault",
			Version: SandVaultTableVersion,
		},
		EnvPass: make(map[string]string),
	}

	// 1. Validate workspace location inside /Users/Shared/sv-$USER (NB-D4)
	if err := ValidateSandVaultWorkspace(env.WorkDir, env.User, inv.Path); err != nil {
		return nil, err
	}
	res.Report.Add(
		KindApproximated,
		"workspace "+env.WorkDir,
		"workspace restricted to current directory, where SandVault showed whole shared area",
		"",
	)

	// 2. Map subcommand / agent
	if inv.Command != "" {
		if mapping, ok := SandVaultCommandMap[inv.Command]; ok {
			if mapping.Pack != "" {
				res.Config.Packs = appendUnique(res.Config.Packs, mapping.Pack)
				res.Report.Add(mapping.Kind, inv.RawCmd+" ("+inv.Command+")", "pack "+mapping.Pack, mapping.NextStep)
			} else {
				// e.g. shell / s -> bash, or not mirrored agent
				res.Report.Add(mapping.Kind, inv.RawCmd+" ("+inv.Command+")", inv.Command, mapping.NextStep)
			}
		} else {
			res.Report.AddUnknown("command", inv.Command)
		}
	}

	// 3. Flags
	if inv.Flags.Browser {
		res.Config.Packs = appendUnique(res.Config.Packs, "chrome-devtools")
		res.Report.Add(
			KindApproximated,
			"--browser",
			"chrome-devtools pack (DevTools MCP server; no SV_BROWSER_ENDPOINT)",
			"",
		)
	}

	if inv.Flags.NoSandbox {
		res.Report.Add(
			KindDeclined,
			"-x / --no-sandbox",
			"yolo always runs confined; Seatbelt setups always use Seatbelt",
			"use a container setup where Seatbelt does not apply",
		)
	}

	if inv.Flags.Lightpanda {
		res.Report.Add(KindNotMirrored, "--lightpanda", "Lightpanda headless browser not mirrored", "")
	}
	if inv.Flags.Endpoint != "" {
		res.Report.Add(KindNotMirrored, "-e / --endpoint", "custom browser endpoint not mirrored", "")
	}
	if inv.Flags.IOS || inv.Flags.IOSGUI {
		res.Report.Add(
			KindNotMirrored,
			"-i / --ios",
			"iOS simulator bridge needs host bridge yolo does not ship",
			"",
		)
	}
	if inv.Flags.SSH {
		res.Report.Add(
			KindNotNeeded,
			"-s / --ssh",
			"container setups attach via second yolo launch in project",
			"",
		)
	}
	if inv.Flags.NativeInstall {
		res.Report.Add(KindNotNeeded, "-N / --native-install", "yolo manages agent installation in jail", "")
	}
	if inv.Flags.Rebuild || inv.Flags.NoBuild || inv.Flags.FixPermissions || inv.Flags.Version || inv.Flags.Help || inv.Flags.Verbosity > 0 {
		res.Report.Add(KindNotNeeded, "maintenance flags", "SandVault maintenance flags not needed in yolo", "")
	}

	for _, u := range inv.Flags.UnknownFlags {
		res.Report.AddUnknown("flag", u)
	}

	// Standard unmirrored items for SandVault (§4.1)
	res.Report.Add(
		KindNotMirrored,
		"Homebrew tools on PATH",
		"host Homebrew tools are not visible inside jail",
		"list tools in install.nix or packages config",
	)
	res.Report.Add(
		KindNotMirrored,
		"agent logins in sandbox account home",
		"logins in SandVault account home are not read (P2, root-only)",
		"run a one-time /login inside the jail",
	)

	// Command output
	if inv.Command == "shell" || inv.Command == "s" {
		res.Command = append([]string{"bash"}, inv.Args...)
	} else if inv.Command != "" {
		res.Command = append([]string{inv.Command}, inv.Args...)
	}

	res.Config.Workspace = env.WorkDir
	res.Config.Imported = &Provenance{
		Tool:    "sandvault",
		Version: SandVaultTableVersion,
		Date:    time.Now().UTC().Format(time.RFC3339),
	}

	return res, nil
}

// TranslateSafehouse translates a Safehouse setup and invocation into a yolo configuration (P1, §4.2, §4.3).
func TranslateSafehouse(
	env *DetectEnv,
	inv *SafehouseInvocation,
	fileCfg *SafehouseFileConfig,
	trust TrustDecision,
	isTrial bool,
	allowPolicyOnlyDryRun bool,
) (*TranslateResult, error) {
	if env == nil {
		env = (&DetectEnv{}).withDefaults()
	} else {
		env = env.withDefaults()
	}

	// Policy-only no-command check (§4.4, NB-D15):
	if !inv.HasCommand && !allowPolicyOnlyDryRun {
		return nil, NewRefusal(
			"safehouse: copied argument list has no wrapped command",
			"use the import command in dry-run mode for a non-executing translation report",
		)
	}

	// --workdir check (NB-D4)
	if inv.Flags.HasWorkdir && inv.Flags.Workdir != "" {
		cleanReq := filepath.Clean(inv.Flags.Workdir)
		if !filepath.IsAbs(cleanReq) {
			cleanReq = filepath.Clean(filepath.Join(env.WorkDir, cleanReq))
		}
		if cleanReq != filepath.Clean(env.WorkDir) {
			return nil, NewRefusal(
				fmt.Sprintf("safehouse: --workdir %s is different from the current directory %s", inv.Flags.Workdir, env.WorkDir),
				fmt.Sprintf("cd %s, then run the safehouse translation from there", inv.Flags.Workdir),
			)
		}
	} else if inv.Flags.HasWorkdir && inv.Flags.Workdir == "" {
		// --workdir= (empty)
		// not mirrored
	}

	res := &TranslateResult{
		Report: Report{
			Tool:    "safehouse",
			Version: SafehouseTableVersion,
		},
		EnvPass: make(map[string]string),
	}

	var sourceFiles []string
	lockHashes := make(map[string]string)

	// Trust report entry (§4.4)
	if trust.UnmirroredPersistence {
		res.Report.Add(
			KindApproximated,
			"--always-trust-workdir-config",
			"honored for this run only; yolo does not modify Safehouse's trusted-workdirs",
			"use Safehouse itself to change its trust record",
		)
	}

	// 1. Process .safehouse if trusted
	var addDirsRO []string
	var addDirs []string
	var enables []string
	var appendProfiles []string

	dotSafehousePath := filepath.Join(env.WorkDir, ".safehouse")
	if fileCfg != nil && trust.Trusted {
		// Read source lock for .safehouse (NB-D17)
		if data, err := env.ReadFile(dotSafehousePath); err == nil {
			hash := sha256Hex(data)
			sourceFiles = append(sourceFiles, ".safehouse")
			lockHashes[".safehouse"] = hash
			res.RequiredLocks = append(res.RequiredLocks, SourceLock{Path: ".safehouse", SHA256: hash})
			res.Config.WorkspaceReadonly = appendUnique(res.Config.WorkspaceReadonly, ".safehouse")
		}

		addDirsRO = append(addDirsRO, fileCfg.AddDirsRO...)
		addDirs = append(addDirs, fileCfg.AddDirs...)
		enables = append(enables, fileCfg.Enables...)
		appendProfiles = append(appendProfiles, fileCfg.AppendProfiles...)
		res.Report.Add(KindMirrored, ".safehouse", "read trusted .safehouse configuration", "")
	} else if fileCfg != nil && !trust.Trusted {
		res.Report.Add(
			KindNotMirrored,
			".safehouse",
			"untrusted .safehouse file ignored",
			"pass --trust-workdir-config on the try or import command to trust it",
		)
	}

	// Merge CLI grants
	addDirsRO = append(addDirsRO, inv.Flags.AddDirsRO...)
	addDirs = append(addDirs, inv.Flags.AddDirs...)
	enables = append(enables, inv.Flags.Enables...)
	appendProfiles = append(appendProfiles, inv.Flags.AppendProfiles...)

	// 2. Map wrapped command to pack (§4.2)
	if inv.Command != "" {
		cmdBase := filepath.Base(inv.Command)
		if mapping, ok := SafehouseAgentMap[cmdBase]; ok {
			if mapping.Pack != "" {
				res.Config.Packs = appendUnique(res.Config.Packs, mapping.Pack)
				res.Report.Add(mapping.Kind, inv.Command, "pack "+mapping.Pack, mapping.NextStep)
			} else {
				res.Report.Add(mapping.Kind, inv.Command, cmdBase, mapping.NextStep)
			}
		} else {
			res.Report.AddUnknown("agent command", inv.Command)
		}
	}

	// 3. Map --enable features (§4.3)
	for _, feat := range enables {
		if mapping, ok := SafehouseFeatureMap[feat]; ok {
			if mapping.Pack != "" {
				res.Config.Packs = appendUnique(res.Config.Packs, mapping.Pack)
			}
			summary := mapping.Summary
			if summary == "" && mapping.Pack != "" {
				summary = "pack " + mapping.Pack
			}
			res.Report.Add(mapping.Kind, "--enable="+feat, summary, mapping.NextStep)
		} else {
			res.Report.AddUnknown("feature", feat)
		}
	}

	// 4. Map context mounts with /ctx/<basename> deduplication (NB-D18)
	baseCounts := make(map[string]int)

	// Read-only grants (add-dirs-ro)
	for _, rawPath := range addDirsRO {
		targetHost := resolveMountHost(rawPath, env.WorkDir, env.HomeDir)
		base := sanitizeBasename(targetHost)
		baseCounts[base]++
		at := "/ctx/" + base
		if baseCounts[base] > 1 {
			at = fmt.Sprintf("/ctx/%s-%d", base, baseCounts[base])
		}

		res.Config.Mounts = append(res.Config.Mounts, MountFragment{
			Host: targetHost,
			At:   at,
			Mode: "ro",
		})

		summary := fmt.Sprintf("read-only mount at %s", at)
		if isCredentialDir(targetHost) {
			summary = fmt.Sprintf("read-only mount at %s (hands host credentials in)", at)
		}
		res.Report.Add(KindApproximated, "--add-dirs-ro "+rawPath, summary, "")
	}

	// Read-write grants (add-dirs)
	for _, rawPath := range addDirs {
		targetHost := resolveMountHost(rawPath, env.WorkDir, env.HomeDir)

		// Mount safety checks: overlapping workspace, containing home (paths.WritableSourceScopeBreach)
		breach := paths.WritableSourceScopeBreach(targetHost)
		if breach == nil && env.HomeDir != "" {
			breach = paths.WorkspaceScopeBreachUnder(targetHost, env.HomeDir)
		}
		if breach != nil {
			return nil, NewRefusal(
				fmt.Sprintf("safehouse: --add-dirs %s breaches mount rules: %s", rawPath, breach.WhatFor("the read-write source")),
				"use a directory outside your home, state, and config directories",
			)
		}
		if isWithin(targetHost, env.WorkDir) {
			return nil, NewRefusal(
				fmt.Sprintf("safehouse: --add-dirs %s sits inside the workspace %s", rawPath, env.WorkDir),
				"remove the entry or write a source outside the workspace",
			)
		}

		base := sanitizeBasename(targetHost)
		baseCounts[base]++
		at := "/ctx/" + base
		if baseCounts[base] > 1 {
			at = fmt.Sprintf("/ctx/%s-%d", base, baseCounts[base])
		}

		res.Config.Mounts = append(res.Config.Mounts, MountFragment{
			Host:  targetHost,
			At:    at,
			Write: true,
		})

		summary := fmt.Sprintf("read-write mount at %s", at)
		res.Report.Add(KindApproximated, "--add-dirs "+rawPath, summary, "")
	}

	// 5. Env files (--env=FILE) with NB-D12 validation
	withoutProfilesSet := make(map[string]bool)
	for _, p := range inv.Flags.WithoutProfiles {
		withoutProfilesSet[filepath.Clean(p)] = true
		withoutProfilesSet[filepath.Base(p)] = true
	}

	for _, envFile := range inv.Flags.EnvFiles {
		absEnvFile := envFile
		if !filepath.IsAbs(absEnvFile) {
			absEnvFile = filepath.Clean(filepath.Join(env.WorkDir, absEnvFile))
		}

		// Validate env file lines per NB-D12
		data, err := env.ReadFile(absEnvFile)
		if err != nil {
			return nil, NewRefusal(
				fmt.Sprintf("safehouse: failed to read env file %s: %v", envFile, err),
				"check that the env file exists and is readable",
			)
		}

		if err := validateEnvFileLines(absEnvFile, string(data)); err != nil {
			return nil, err
		}

		if res.Config.Env == nil {
			res.Config.Env = &EnvFragment{}
		}
		res.Config.Env.Files = appendUnique(res.Config.Env.Files, absEnvFile)
		res.Report.Add(KindMirrored, "--env="+envFile, "added to [env] files", "")

		// Required source lock if inside workspace (NB-D17)
		if rel, inWS := relIfInside(env.WorkDir, absEnvFile); inWS {
			hash := sha256Hex(data)
			sourceFiles = append(sourceFiles, rel)
			lockHashes[rel] = hash
			res.RequiredLocks = append(res.RequiredLocks, SourceLock{Path: rel, SHA256: hash})
			res.Config.WorkspaceReadonly = appendUnique(res.Config.WorkspaceReadonly, rel)
		}
	}

	// 6. --env-pass / SAFEHOUSE_ENV_PASS handling (NB-D22)
	envPassVars := inv.Flags.EnvPass
	if envLookupVal, set := env.LookupEnv("SAFEHOUSE_ENV_PASS"); set && envLookupVal != "" {
		envPassVars = append(envPassVars, splitCommaOrSingle(envLookupVal)...)
	}

	if isTrial {
		for _, v := range envPassVars {
			if isReservedEnvName(v) {
				res.Report.Add(
					KindDeclined,
					"--env-pass="+v,
					fmt.Sprintf("%s is a reserved variable name and is declined", v),
					"reserved names (PATH, HOME, SHELL, USER, YOLO_*) cannot cross the boundary",
				)
				continue
			}
			if val, ok := env.LookupEnv(v); ok && val != "" {
				res.EnvPass[v] = val
				res.Report.Add(
					KindApproximated,
					"--env-pass="+v,
					fmt.Sprintf("%s passed for this trial launch only (disclosed without values)", v),
					"",
				)
			} else {
				res.Report.Add(
					KindNotNeeded,
					"--env-pass="+v,
					fmt.Sprintf("%s is unset on the host; skipped", v),
					"",
				)
			}
		}
	} else if len(envPassVars) > 0 {
		res.Report.Add(
			KindNotMirrored,
			"--env-pass ("+strings.Join(envPassVars, ", ")+")",
			"env-pass variables are not mirrored into imported configuration files (NB-D22)",
			"put the variables in a dotenv file named in [env] files",
		)
	}

	// 7. Appended profiles (.sb) checking for `(deny` (NB-D19)
	for _, prof := range appendProfiles {
		absProf := prof
		if !filepath.IsAbs(absProf) {
			absProf = filepath.Clean(filepath.Join(env.WorkDir, absProf))
		}

		data, err := env.ReadFile(absProf)
		if err != nil {
			return nil, NewRefusal(
				fmt.Sprintf("safehouse: failed to read appended profile %s: %v", prof, err),
				"check that the profile file exists and is readable",
			)
		}

		content := string(data)
		denies := extractDenyLines(content)

		dropped := withoutProfilesSet[filepath.Clean(prof)] || withoutProfilesSet[filepath.Clean(absProf)] || withoutProfilesSet[filepath.Base(prof)]

		if len(denies) > 0 {
			if dropped {
				res.Report.Add(
					KindNotNeeded,
					"--append-profile="+prof,
					fmt.Sprintf("profile dropped via --without-profile (denies: %s)", strings.Join(denies, "; ")),
					"",
				)
			} else {
				return nil, NewRefusal(
					fmt.Sprintf("safehouse: appended profile %s contains (deny rules: %s", prof, strings.Join(denies, "; ")),
					fmt.Sprintf("express it as workspace_readonly (writes) or by leaving the folder out (reads), then rerun with --without-profile %s", prof),
				)
			}
		} else {
			// No denies
			res.Report.Add(
				KindNotMirrored,
				"--append-profile="+prof,
				"SBPL profile has no yolo counterpart; file is named",
				"",
			)
			// If inside workspace, record source lock (NB-D17)
			if rel, inWS := relIfInside(env.WorkDir, absProf); inWS {
				hash := sha256Hex(data)
				sourceFiles = append(sourceFiles, rel)
				lockHashes[rel] = hash
				res.RequiredLocks = append(res.RequiredLocks, SourceLock{Path: rel, SHA256: hash})
				res.Config.WorkspaceReadonly = appendUnique(res.Config.WorkspaceReadonly, rel)
			}
		}
	}

	// 8. Other Safehouse flags
	if inv.Flags.AllowWorkdirConfigWrites {
		res.Report.Add(KindDeclined, "--allow-workdir-config-writes", "the jail cannot edit the source it was translated from (P7)", "")
	}
	if inv.Flags.AllowProfileWrites {
		res.Report.Add(KindDeclined, "--allow-profile-writes", "the jail cannot edit the source it was translated from (P7)", "")
	}
	if inv.Flags.EnvHost {
		res.Report.Add(KindDeclined, "--env (full host environment)", "full host environment is declined; host environment does not enter jail", "use [env] files with a dotenv file")
	}
	if inv.Flags.Output != "" {
		res.Report.Add(KindNotMirrored, "--output="+inv.Flags.Output, "no SBPL artifact is written", "use Safehouse for an SBPL artifact")
	}
	if inv.Flags.Explain {
		res.Report.Add(KindNotNeeded, "--explain", "yolo always discloses translation facts", "")
	}
	if len(inv.EnvVarsAfterDash) > 0 {
		res.Report.Add(
			KindNotMirrored,
			"NAME=VALUE args ("+strings.Join(inv.EnvVarsAfterDash, ", ")+")",
			"environment assignments right after -- are not written to config",
			"put them in a dotenv file named in [env] files",
		)
	}

	for _, u := range inv.Flags.UnknownFlags {
		res.Report.AddUnknown("flag", u)
	}

	// Build command
	if inv.Command != "" {
		res.Command = append([]string{inv.Command}, inv.Args...)
	}

	res.Config.Workspace = env.WorkDir
	res.Config.Imported = &Provenance{
		Tool:        "safehouse",
		Version:     SafehouseTableVersion,
		Date:        time.Now().UTC().Format(time.RFC3339),
		SourceFiles: sourceFiles,
		LockHashes:  lockHashes,
	}

	return res, nil
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func sanitizeBasename(p string) string {
	b := filepath.Base(filepath.Clean(p))
	if b == "." || b == "/" || b == "\\" || b == "" {
		return "ctx"
	}
	return b
}

func resolveMountHost(p, workdir, home string) string {
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(home, strings.TrimPrefix(p, "~/"))
	}
	if p == "~" {
		return home
	}
	if !filepath.IsAbs(p) {
		return filepath.Clean(filepath.Join(workdir, p))
	}
	return filepath.Clean(p)
}

func isCredentialDir(p string) bool {
	clean := filepath.Clean(p)
	base := filepath.Base(clean)
	return base == ".aws" || base == ".ssh" || base == ".gnupg" || base == ".kube"
}

func isWithin(target, parent string) bool {
	rel, err := filepath.Rel(parent, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func relIfInside(workspace, filePath string) (string, bool) {
	rel, err := filepath.Rel(workspace, filePath)
	if err != nil {
		return "", false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return rel, true
}

func appendUnique(list []string, item string) []string {
	for _, x := range list {
		if x == item {
			return list
		}
	}
	return append(list, item)
}

func isReservedEnvName(name string) bool {
	switch name {
	case "PATH", "HOME", "SHELL", "USER":
		return true
	default:
		return strings.HasPrefix(name, "YOLO_")
	}
}

// validateEnvFileLines enforces NB-D12:
// Refuses any line using $-expansion ($VAR, ${VAR}, $(...)), command substitution (`...`),
// or setting PATH, HOME, SHELL, USER, or YOLO_*.
func validateEnvFileLines(filePath, content string) error {
	lines := strings.Split(content, "\n")
	for i, rawLine := range lines {
		lineNum := i + 1
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		// Check for $-expansion or command substitution
		if strings.Contains(line, "$") || strings.Contains(line, "`") {
			return NewRefusal(
				fmt.Sprintf("safehouse: --env file %s line %d uses $-expansion or command substitution: %q", filePath, lineNum, line),
				"copy the env file without $-expansion or command substitution, then pass the copy instead",
			)
		}

		// Check for reserved variable names
		idx := strings.IndexByte(line, '=')
		if idx > 0 {
			key := strings.TrimSpace(line[:idx])
			if isReservedEnvName(key) {
				return NewRefusal(
					fmt.Sprintf("safehouse: --env file %s line %d sets reserved variable %q", filePath, lineNum, key),
					fmt.Sprintf("copy the env file without setting %s, then pass the copy instead", key),
				)
			}
		}
	}
	return nil
}

func extractDenyLines(content string) []string {
	var denies []string
	lines := strings.Split(content, "\n")
	for _, l := range lines {
		trimmed := strings.TrimSpace(l)
		if strings.Contains(strings.ToLower(trimmed), "(deny") {
			denies = append(denies, trimmed)
		}
	}
	return denies
}
