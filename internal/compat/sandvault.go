package compat

import (
	"fmt"
	"path/filepath"
	"strings"
)

// SandVaultFlags represents session and maintenance flags parsed from sv argv and SANDVAULT_ARGS.
type SandVaultFlags struct {
	Browser        bool   // -b, --browser, --chrome -> chrome-devtools MCP
	Lightpanda     bool   // --lightpanda -> not mirrored
	Endpoint       string // -e, --endpoint -> not mirrored
	IOS            bool   // -i, --ios -> not mirrored
	IOSGUI         bool   // -I, --ios-gui -> not mirrored
	NoSandbox      bool   // -x, --no-sandbox -> declined
	NativeInstall  bool   // -N, --native-install -> not needed
	SSH            bool   // -s, --ssh -> not needed / not mirrored
	Rebuild        bool   // -r, --rebuild -> not needed
	NoBuild        bool   // -n, --no-build -> not needed
	FixPermissions bool   // --fix-permissions -> not needed
	Version        bool   // --version -> not needed
	Help           bool   // -h, --help -> not needed
	Clone          bool   // -c, --clone -> refusal
	Verbosity      int    // -v, -vv, -vvv -> not needed

	UnknownFlags []string
}

// SandVaultInvocation contains the parsed SandVault command line.
type SandVaultInvocation struct {
	Command string   // normalized agent command: "claude", "codex", "opencode", "pi", "gemini", "muse", "shell", "build", "uninstall", etc.
	RawCmd  string   // original subcommand word, e.g. "cl", "co", "o", "p", "g", "m", "s", "b", "u"
	Path    string   // optional [PATH] argument
	Args    []string // arguments following `--`, with skip-permission flags stripped (NB-D6)
	Flags   SandVaultFlags
}

// SandVaultCommandMap maps SandVault subcommand names and aliases to yolo pack / command info (§4.1).
var SandVaultCommandMap = map[string]struct {
	Pack     string
	Kind     DisclosureKind
	NextStep string
}{
	"claude":   {Pack: "claude", Kind: KindMirrored},
	"cl":       {Pack: "claude", Kind: KindMirrored},
	"codex":    {Pack: "codex", Kind: KindMirrored},
	"co":       {Pack: "codex", Kind: KindMirrored},
	"opencode": {Pack: "opencode", Kind: KindMirrored},
	"o":        {Pack: "opencode", Kind: KindMirrored},
	"pi":       {Pack: "pi", Kind: KindMirrored},
	"p":        {Pack: "pi", Kind: KindMirrored},
	"shell":    {Pack: "", Kind: KindMirrored}, // yolo -- bash
	"s":        {Pack: "", Kind: KindMirrored},
	"gemini":   {Pack: "", Kind: KindNotMirrored, NextStep: "yolo -- bash and install it there, or ask for a pack"},
	"g":        {Pack: "", Kind: KindNotMirrored, NextStep: "yolo -- bash and install it there, or ask for a pack"},
	"muse":     {Pack: "", Kind: KindNotMirrored, NextStep: "yolo pack add muse-code if it is Meta's Muse Code, or yolo -- bash"},
	"m":        {Pack: "", Kind: KindNotMirrored, NextStep: "yolo pack add muse-code if it is Meta's Muse Code, or yolo -- bash"},
}

// ParseSandVaultArgv parses SandVault arguments from command line and SANDVAULT_ARGS (NB-D11).
// SANDVAULT_ARGS is split with xargs -n1 quoting and prepended to argv.
func ParseSandVaultArgv(argv []string, sandvaultArgsEnv string) (*SandVaultInvocation, error) {
	var fullArgs []string
	if strings.TrimSpace(sandvaultArgsEnv) != "" {
		envArgs, err := SplitXargs(sandvaultArgsEnv)
		if err != nil {
			return nil, NewRefusal(
				fmt.Sprintf("failed to parse SANDVAULT_ARGS with xargs rules: %v", err),
				"check quotes and escaping in SANDVAULT_ARGS",
			)
		}
		fullArgs = append(fullArgs, envArgs...)
	}
	fullArgs = append(fullArgs, argv...)

	inv := &SandVaultInvocation{}
	n := len(fullArgs)
	i := 0

	// Parse flags and command.
	// Syntax: sv [flags] <command> [PATH] [-- ARGS]
	for i < n {
		arg := fullArgs[i]

		if arg == "--" {
			i++
			inv.Args = stripSkipPermissionFlags(fullArgs[i:])
			break
		}

		if strings.HasPrefix(arg, "-") && arg != "-" {
			// Flag
			switch {
			case arg == "-b" || arg == "--browser" || arg == "--chrome":
				inv.Flags.Browser = true
			case arg == "--lightpanda":
				inv.Flags.Lightpanda = true
			case arg == "-e" || arg == "--endpoint":
				if i+1 < n && !strings.HasPrefix(fullArgs[i+1], "-") {
					i++
					inv.Flags.Endpoint = fullArgs[i]
				} else {
					inv.Flags.Endpoint = "true"
				}
			case strings.HasPrefix(arg, "--endpoint="):
				inv.Flags.Endpoint = strings.TrimPrefix(arg, "--endpoint=")
			case arg == "-i" || arg == "--ios":
				inv.Flags.IOS = true
			case arg == "-I" || arg == "--ios-gui":
				inv.Flags.IOSGUI = true
			case arg == "-x" || arg == "--no-sandbox":
				inv.Flags.NoSandbox = true
			case arg == "-N" || arg == "--native-install":
				inv.Flags.NativeInstall = true
			case arg == "-s" || arg == "--ssh":
				inv.Flags.SSH = true
			case arg == "-r" || arg == "--rebuild":
				inv.Flags.Rebuild = true
			case arg == "-n" || arg == "--no-build":
				inv.Flags.NoBuild = true
			case arg == "--fix-permissions":
				inv.Flags.FixPermissions = true
			case arg == "--version":
				inv.Flags.Version = true
			case arg == "-h" || arg == "--help":
				inv.Flags.Help = true
			case arg == "-c" || arg == "--clone":
				inv.Flags.Clone = true
			case arg == "-v":
				inv.Flags.Verbosity = 1
			case arg == "-vv":
				inv.Flags.Verbosity = 2
			case arg == "-vvv":
				inv.Flags.Verbosity = 3
			default:
				inv.Flags.UnknownFlags = append(inv.Flags.UnknownFlags, arg)
			}
			i++
			continue
		}

		// Positional argument
		if inv.Command == "" {
			inv.RawCmd = arg
			inv.Command = normalizeSandVaultCommand(arg)
			i++
			continue
		}

		if inv.Path == "" {
			inv.Path = arg
			i++
			continue
		}

		// Extra trailing arguments before `--`
		inv.Args = append(inv.Args, arg)
		i++
	}

	// Refusal checks for SandVault commands and flags:
	if inv.Flags.Clone {
		return nil, NewRefusal(
			"sandvault: -c / --clone was removed in SandVault itself",
			"use sv-clone, then run the translation from the clone",
		)
	}

	if inv.Command == "build" || inv.Command == "b" || inv.Command == "uninstall" || inv.Command == "u" {
		return nil, NewRefusal(
			fmt.Sprintf("sandvault: %q is SandVault's own maintenance command", inv.RawCmd),
			"run maintenance commands with sv directly",
		)
	}

	return inv, nil
}

func normalizeSandVaultCommand(cmd string) string {
	switch cmd {
	case "cl":
		return "claude"
	case "co":
		return "codex"
	case "o":
		return "opencode"
	case "p":
		return "pi"
	case "g":
		return "gemini"
	case "m":
		return "muse"
	case "s":
		return "shell"
	case "b":
		return "build"
	case "u":
		return "uninstall"
	default:
		return cmd
	}
}

// ValidateSandVaultWorkspace verifies that workdir / target path is inside /Users/Shared/sv-$USER (NB-D4).
func ValidateSandVaultWorkspace(workdir, user string, requestedPath string) error {
	sharedPrefix := filepath.Join("/Users/Shared", "sv-"+user)
	cleanWorkdir := filepath.Clean(workdir)

	// Check if workdir is within shared area
	rel, err := filepath.Rel(sharedPrefix, cleanWorkdir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return NewRefusal(
			fmt.Sprintf("sandvault: current directory %s is outside the SandVault shared area %s", workdir, sharedPrefix),
			fmt.Sprintf("cd into %s and use a container setup; no copy-to-Seatbelt import route is defined", sharedPrefix),
		)
	}

	if requestedPath != "" {
		// If PATH was explicitly given, it must be the current directory (NB-D4).
		cleanReq := filepath.Clean(requestedPath)
		if !filepath.IsAbs(cleanReq) {
			cleanReq = filepath.Clean(filepath.Join(cleanWorkdir, cleanReq))
		}
		if cleanReq != cleanWorkdir {
			return NewRefusal(
				fmt.Sprintf("sandvault: requested path %s is different from the current directory %s", requestedPath, workdir),
				fmt.Sprintf("cd %s, then run the sandvault translation from there", requestedPath),
			)
		}
	}

	return nil
}
