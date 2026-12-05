package compat

import (
	"bufio"
	"fmt"
	"strings"
)

// SafehouseFlags represents flags parsed from Safehouse argv (§4.2, §4.3).
type SafehouseFlags struct {
	AddDirs                  []string
	AddDirsRO                []string
	Workdir                  string // --workdir=DIR
	HasWorkdir               bool
	EnvFiles                 []string // --env=FILE
	EnvPass                  []string // --env-pass=VAR[,VAR...]
	AppendProfiles           []string // --append-profile=FILE.sb
	WithoutProfiles          []string // --without-profile=FILE.sb
	Enables                  []string // --enable=FEATURE[,FEATURE...]
	TrustWorkdirConfig       *bool    // --trust-workdir-config[=BOOL]
	AlwaysTrustWorkdirConfig *bool    // --always-trust-workdir-config[=BOOL]
	TrustFlags               SafehouseTrustFlags

	AllowWorkdirConfigWrites bool   // --allow-workdir-config-writes -> declined (P7)
	AllowProfileWrites       bool   // --allow-profile-writes -> declined (P7)
	Stdout                   bool   // --stdout -> policy-only refusal if before command
	Output                   string // --output=FILE -> not mirrored
	Explain                  bool   // --explain -> not needed
	EnvHost                  bool   // --env (full host environment) -> declined

	UnknownFlags []string
}

// SafehouseInvocation contains the parsed Safehouse command line.
type SafehouseInvocation struct {
	Flags            SafehouseFlags
	EnvVarsAfterDash []string // NAME=VALUE words right after `--` (reported, never written)
	Command          string   // wrapped agent command basename, e.g. "claude", "codex", etc.
	Args             []string // command arguments, with skip-permission flags stripped (NB-D6)
	HasCommand       bool     // true if a wrapped command was provided
	StdoutPolicyOnly bool     // true if --stdout appeared before command (policy-only refusal)
}

// SafehouseFileConfig represents parsed .safehouse file content.
type SafehouseFileConfig struct {
	AddDirsRO      []string
	AddDirs        []string
	Enables        []string
	AppendProfiles []string
}

// SafehouseAgentMap maps wrapped command names and aliases to yolo packs (§4.2).
var SafehouseAgentMap = map[string]struct {
	Pack     string
	Kind     DisclosureKind
	NextStep string
}{
	"claude":       {Pack: "claude", Kind: KindMirrored},
	"claude-code":  {Pack: "claude", Kind: KindMirrored},
	"codex":        {Pack: "codex", Kind: KindMirrored},
	"copilot":      {Pack: "copilot", Kind: KindMirrored},
	"copilot-cli":  {Pack: "copilot", Kind: KindMirrored},
	"kilo":         {Pack: "kilo", Kind: KindMirrored},
	"kilocode":     {Pack: "kilo", Kind: KindMirrored},
	"kilo-code":    {Pack: "kilo", Kind: KindMirrored},
	"opencode":     {Pack: "opencode", Kind: KindMirrored},
	"pi":           {Pack: "pi", Kind: KindMirrored},
	"aider":        {Pack: "", Kind: KindNotMirrored, NextStep: "yolo -- bash and install it there, or ask for a pack"},
	"amp":          {Pack: "", Kind: KindNotMirrored, NextStep: "yolo -- bash and install it there, or ask for a pack"},
	"auggie":       {Pack: "", Kind: KindNotMirrored, NextStep: "yolo -- bash and install it there, or ask for a pack"},
	"cline":        {Pack: "", Kind: KindNotMirrored, NextStep: "yolo -- bash and install it there, or ask for a pack"},
	"cursor-agent": {Pack: "", Kind: KindNotMirrored, NextStep: "yolo -- bash and install it there, or ask for a pack"},
	"cursor":       {Pack: "", Kind: KindNotMirrored, NextStep: "yolo -- bash and install it there, or ask for a pack"},
	"agent":        {Pack: "", Kind: KindNotMirrored, NextStep: "yolo -- bash and install it there, or ask for a pack"},
	"droid":        {Pack: "", Kind: KindNotMirrored, NextStep: "yolo -- bash and install it there, or ask for a pack"},
	"gemini":       {Pack: "", Kind: KindNotMirrored, NextStep: "yolo -- bash and install it there, or ask for a pack"},
	"goose":        {Pack: "", Kind: KindNotMirrored, NextStep: "yolo -- bash and install it there, or ask for a pack"},
}

// SafehouseFeatureMap maps Safehouse --enable features to yolo packs / behaviors (§4.3).
var SafehouseFeatureMap = map[string]struct {
	Pack     string
	Kind     DisclosureKind
	Summary  string
	NextStep string
}{
	"chromium-headless":        {Pack: "chrome-devtools", Kind: KindApproximated, Summary: "chrome-devtools pack (DevTools MCP server)"},
	"chromium-full":            {Pack: "chrome-devtools", Kind: KindApproximated, Summary: "chrome-devtools pack (DevTools MCP server)"},
	"playwright-chrome":        {Pack: "chrome-devtools", Kind: KindApproximated, Summary: "chrome-devtools pack (DevTools MCP server)"},
	"agent-browser":            {Pack: "chrome-devtools", Kind: KindApproximated, Summary: "chrome-devtools pack (DevTools MCP server)"},
	"cloud-credentials":        {Pack: "aws-auth", Kind: KindApproximated, Summary: "aws-auth pack (Bedrock-scoped credentials only)"},
	"process-control":          {Pack: "host-processes", Kind: KindApproximated, Summary: "host-processes pack (process view, no signaling)"},
	"docker":                   {Pack: "", Kind: KindApproximated, Summary: "podman inside jail on podman setups (not host Docker socket)"},
	"ssh":                      {Pack: "", Kind: KindDeclined, NextStep: "deploy key or ssh agent forwarding is not mirrored; host credentials are absent from yolo"},
	"gpg":                      {Pack: "", Kind: KindDeclined, NextStep: "gpg credentials are not handed across; host credentials are absent from yolo"},
	"keychain":                 {Pack: "", Kind: KindDeclined, NextStep: "keychain credentials are not handed across; host credentials are absent from yolo"},
	"1password":                {Pack: "", Kind: KindDeclined, NextStep: "1password credentials are not handed across; host credentials are absent from yolo"},
	"kubectl":                  {Pack: "", Kind: KindDeclined, NextStep: "kubectl credentials are not handed across; host credentials are absent from yolo"},
	"shell-init":               {Pack: "", Kind: KindDeclined, NextStep: "host dotfiles never enter the jail"},
	"wide-read":                {Pack: "", Kind: KindDeclined, NextStep: "wide-read allows more than yolo's boundary; use read-only mounts for specific folders"},
	"clipboard":                {Pack: "", Kind: KindNotMirrored},
	"macos-gui":                {Pack: "", Kind: KindNotMirrored},
	"microphone":               {Pack: "", Kind: KindNotMirrored},
	"spotlight":                {Pack: "", Kind: KindNotMirrored},
	"cleanshot":                {Pack: "", Kind: KindNotMirrored},
	"launch-services":          {Pack: "", Kind: KindNotMirrored},
	"vscode":                   {Pack: "", Kind: KindNotMirrored},
	"xcode":                    {Pack: "", Kind: KindNotMirrored},
	"lldb":                     {Pack: "", Kind: KindNotMirrored},
	"electron":                 {Pack: "", Kind: KindNotMirrored},
	"gpu":                      {Pack: "", Kind: KindNotMirrored},
	"browser-native-messaging": {Pack: "", Kind: KindNotMirrored},
	"cloud-storage":            {Pack: "", Kind: KindNotMirrored},
	"herdr":                    {Pack: "", Kind: KindNotMirrored},
	"all-agents":               {Pack: "", Kind: KindApproximated, Summary: "supported agent packs: claude, codex, copilot, kilo, opencode, pi"},
	"all-apps":                 {Pack: "", Kind: KindNotMirrored},
}

// ParseSafehouseArgv parses Safehouse argv enforcing flag termination at `--` or first positional (NB-D15).
func ParseSafehouseArgv(argv []string) (*SafehouseInvocation, error) {
	inv := &SafehouseInvocation{}
	n := len(argv)
	i := 0

	// Parse flags until first `--` or first positional argument
	for i < n {
		arg := argv[i]

		if arg == "--" {
			i++
			break
		}

		if !strings.HasPrefix(arg, "-") || arg == "-" {
			// First positional argument terminates flags!
			break
		}

		// Flag handling
		switch {
		case arg == "--stdout":
			inv.Flags.Stdout = true
			inv.StdoutPolicyOnly = true
		case arg == "--explain":
			inv.Flags.Explain = true
		case arg == "--env":
			inv.Flags.EnvHost = true
		case arg == "--allow-workdir-config-writes":
			inv.Flags.AllowWorkdirConfigWrites = true
		case arg == "--allow-profile-writes":
			inv.Flags.AllowProfileWrites = true
		case strings.HasPrefix(arg, "--add-dirs="):
			paths := splitCommaOrSingle(strings.TrimPrefix(arg, "--add-dirs="))
			inv.Flags.AddDirs = append(inv.Flags.AddDirs, paths...)
		case arg == "--add-dirs":
			if i+1 < n && !strings.HasPrefix(argv[i+1], "-") {
				i++
				inv.Flags.AddDirs = append(inv.Flags.AddDirs, splitCommaOrSingle(argv[i])...)
			}
		case strings.HasPrefix(arg, "--add-dirs-ro="):
			paths := splitCommaOrSingle(strings.TrimPrefix(arg, "--add-dirs-ro="))
			inv.Flags.AddDirsRO = append(inv.Flags.AddDirsRO, paths...)
		case arg == "--add-dirs-ro":
			if i+1 < n && !strings.HasPrefix(argv[i+1], "-") {
				i++
				inv.Flags.AddDirsRO = append(inv.Flags.AddDirsRO, splitCommaOrSingle(argv[i])...)
			}
		case strings.HasPrefix(arg, "--workdir="):
			inv.Flags.Workdir = strings.TrimPrefix(arg, "--workdir=")
			inv.Flags.HasWorkdir = true
		case arg == "--workdir":
			inv.Flags.HasWorkdir = true
			if i+1 < n && !strings.HasPrefix(argv[i+1], "-") {
				i++
				inv.Flags.Workdir = argv[i]
			}
		case strings.HasPrefix(arg, "--env="):
			inv.Flags.EnvFiles = append(inv.Flags.EnvFiles, strings.TrimPrefix(arg, "--env="))
		case arg == "--env":
			// Handled above if exact `--env` (full host environment), or `--env FILE` if followed by positional file
			// In Safehouse: `--env` bare is full host environment; `--env FILE` is env file.
			if i+1 < n && !strings.HasPrefix(argv[i+1], "-") {
				i++
				inv.Flags.EnvFiles = append(inv.Flags.EnvFiles, argv[i])
				inv.Flags.EnvHost = false
			}
		case strings.HasPrefix(arg, "--env-pass="):
			vars := splitCommaOrSingle(strings.TrimPrefix(arg, "--env-pass="))
			inv.Flags.EnvPass = append(inv.Flags.EnvPass, vars...)
		case arg == "--env-pass":
			if i+1 < n && !strings.HasPrefix(argv[i+1], "-") {
				i++
				inv.Flags.EnvPass = append(inv.Flags.EnvPass, splitCommaOrSingle(argv[i])...)
			}
		case strings.HasPrefix(arg, "--append-profile="):
			inv.Flags.AppendProfiles = append(inv.Flags.AppendProfiles, strings.TrimPrefix(arg, "--append-profile="))
		case arg == "--append-profile":
			if i+1 < n && !strings.HasPrefix(argv[i+1], "-") {
				i++
				inv.Flags.AppendProfiles = append(inv.Flags.AppendProfiles, argv[i])
			}
		case strings.HasPrefix(arg, "--without-profile="):
			inv.Flags.WithoutProfiles = append(inv.Flags.WithoutProfiles, strings.TrimPrefix(arg, "--without-profile="))
		case arg == "--without-profile":
			if i+1 < n && !strings.HasPrefix(argv[i+1], "-") {
				i++
				inv.Flags.WithoutProfiles = append(inv.Flags.WithoutProfiles, argv[i])
			}
		case strings.HasPrefix(arg, "--enable="):
			features := splitCommaOrSingle(strings.TrimPrefix(arg, "--enable="))
			inv.Flags.Enables = append(inv.Flags.Enables, features...)
		case arg == "--enable":
			if i+1 < n && !strings.HasPrefix(argv[i+1], "-") {
				i++
				inv.Flags.Enables = append(inv.Flags.Enables, splitCommaOrSingle(argv[i])...)
			}
		case strings.HasPrefix(arg, "--output="):
			inv.Flags.Output = strings.TrimPrefix(arg, "--output=")
		case arg == "--output":
			if i+1 < n && !strings.HasPrefix(argv[i+1], "-") {
				i++
				inv.Flags.Output = argv[i]
			}
		case strings.HasPrefix(arg, "--trust-workdir-config="):
			inv.Flags.TrustFlags.HasTrustWorkdirConfig = true
			inv.Flags.TrustFlags.RawTrustWorkdirConfig = strings.TrimPrefix(arg, "--trust-workdir-config=")
		case arg == "--trust-workdir-config":
			inv.Flags.TrustFlags.HasTrustWorkdirConfig = true
			inv.Flags.TrustFlags.RawTrustWorkdirConfig = "true"
		case strings.HasPrefix(arg, "--always-trust-workdir-config="):
			inv.Flags.TrustFlags.HasAlwaysTrustWorkdirConfig = true
			inv.Flags.TrustFlags.RawAlwaysTrustWorkdirConfig = strings.TrimPrefix(arg, "--always-trust-workdir-config=")
		case arg == "--always-trust-workdir-config":
			inv.Flags.TrustFlags.HasAlwaysTrustWorkdirConfig = true
			inv.Flags.TrustFlags.RawAlwaysTrustWorkdirConfig = "true"
		default:
			inv.Flags.UnknownFlags = append(inv.Flags.UnknownFlags, arg)
		}

		i++
	}

	// Any NAME=VALUE words right after `--` become environment variables (NB-D15)
	for i < n {
		arg := argv[i]
		if isNameValue(arg) {
			inv.EnvVarsAfterDash = append(inv.EnvVarsAfterDash, arg)
			i++
			continue
		}
		break
	}

	// Next word is the wrapped command
	if i < n {
		inv.HasCommand = true
		inv.Command = argv[i]
		i++
		// Remaining words are command arguments. Strip skip-permission flags (NB-D6).
		// Note: if `--stdout` appears here, it is a command argument, NOT Safehouse's policy flag!
		inv.Args = stripSkipPermissionFlags(argv[i:])
	}

	// Refusal check for policy-only requests:
	// 1. `--stdout` before command (in flags)
	if inv.StdoutPolicyOnly {
		return nil, NewRefusal(
			"safehouse: --stdout requests policy output, not execution",
			"remove --stdout and use `yolo import safehouse --dry-run -- <remaining arguments>` for a non-executing translation report; use Safehouse for SBPL output",
		)
	}

	return inv, nil
}

func isNameValue(s string) bool {
	idx := strings.IndexByte(s, '=')
	if idx <= 0 {
		return false
	}
	name := s[:idx]
	// Valid environment variable name: [A-Za-z_][A-Za-z0-9_]*
	for i, r := range name {
		if i == 0 {
			if r != '_' && (r < 'A' || r > 'Z') && (r < 'a' || r > 'z') {
				return false
			}
		} else {
			if r != '_' && (r < 'A' || r > 'Z') && (r < 'a' || r > 'z') && (r < '0' || r > '9') {
				return false
			}
		}
	}
	return true
}

func splitCommaOrSingle(s string) []string {
	parts := strings.Split(s, ",")
	var out []string
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// ParseSafehouseFile parses `<workdir>/.safehouse` using strict grammar (NB-D15).
// Lines must be blank, comments starting with `#`, or `key=value`.
// Supported keys: `add-dirs-ro`, `add-dirs`, `enable`, `append-profile`.
// Unknown keys or malformed lines return a RefusalError.
func ParseSafehouseFile(content string) (*SafehouseFileConfig, error) {
	cfg := &SafehouseFileConfig{}
	scanner := bufio.NewScanner(strings.NewReader(content))
	lineNum := 0

	for scanner.Scan() {
		lineNum++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			return nil, NewRefusal(
				fmt.Sprintf("safehouse: malformed line %d in .safehouse: %q", lineNum, line),
				"fix or remove the malformed line in .safehouse; lines must be key=value or comments starting with #",
			)
		}

		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])

		switch key {
		case "add-dirs-ro":
			cfg.AddDirsRO = append(cfg.AddDirsRO, splitCommaOrSingle(val)...)
		case "add-dirs":
			cfg.AddDirs = append(cfg.AddDirs, splitCommaOrSingle(val)...)
		case "enable":
			cfg.Enables = append(cfg.Enables, splitCommaOrSingle(val)...)
		case "append-profile":
			cfg.AppendProfiles = append(cfg.AppendProfiles, splitCommaOrSingle(val)...)
		default:
			return nil, NewRefusal(
				fmt.Sprintf("safehouse: unknown key %q on line %d in .safehouse", key, lineNum),
				"supported keys in .safehouse are: add-dirs-ro, add-dirs, enable, append-profile",
			)
		}
	}

	if err := scanner.Err(); err != nil {
		return nil, err
	}

	return cfg, nil
}

func stripSkipPermissionFlags(args []string) []string {
	var out []string
	for _, a := range args {
		switch a {
		case "--dangerously-skip-permissions",
			"--dangerously-bypass-approvals-and-sandbox",
			"--yolo",
			"--dangerously-allow-all":
			continue
		default:
			out = append(out, a)
		}
	}
	return out
}
