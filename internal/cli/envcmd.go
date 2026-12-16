package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	goruntime "runtime"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/envshims"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

const envUsage = `Usage: yolo env <list|show|shim|run> [args]

Manage and run named execution environments ("virtualenvs") declared in user
config under [envs.<name>].

Verbs:
  list                        List all named execution environments in user config
  show <name>                 Show an environment's configuration and shim directory
  shim <name> [cmd...]        Generate shims in ~/.local/share/yolo-jail/envs/<name>/bin/
  shim --all                  Generate shims for all environments declaring shims
  run <name> [--workdir dir] -- <cmd...>
                              Run a command in the named execution environment

Options:
  --help, -h                  Show this help

Examples:
  yolo env list
  yolo env shim triage
  yolo env run triage -- claude -p "summarize inbox"`

func runEnv(args []string) int {
	return envMain(args, os.Stdout, os.Stderr)
}

type envLaunchFunc func(opts run.Options) int

var envLaunchJail envLaunchFunc = wireAndLaunchRunPipeline

var envLaunchHost = func(args []string, stdout, stderr io.Writer) int {
	return hostMain(args, stdout, stderr, colorForWriter(stdout), nil)
}

func envMain(args []string, stdout, stderr io.Writer) int {
	if answerHelp("env", args, stdout) {
		return 0
	}
	rest := args
	if len(rest) > 0 && rest[0] == "env" {
		rest = rest[1:]
	}
	if len(rest) == 0 {
		fmt.Fprintln(stdout, envUsage)
		return 0
	}
	verb := rest[0]
	switch verb {
	case "list", "ls":
		if refuseUnknownFlags("env list", rest[1:], []string{"--help", "-h"}, stderr) {
			return 2
		}
		return envList(stdout)
	case "show":
		if len(rest) < 2 {
			fmt.Fprintln(stderr, "yolo env show: missing environment name. List defined envs:\n    yolo env list")
			return 2
		}
		return envShow(rest[1], stdout, stderr)
	case "shim", "shims":
		return envShimCmd(rest[1:], stdout, stderr)
	case "run":
		return envRunCmd(rest[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "yolo env: unknown verb %q. Run `yolo env --help` for usage.\n", verb)
		return 2
	}
}

func envList(stdout io.Writer) int {
	envs := config.UserEnvsFromConfig()
	if len(envs) == 0 {
		fmt.Fprintln(stdout, "No execution environments defined in user config.")
		return 0
	}
	names := make([]string, 0, len(envs))
	for name := range envs {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		e := envs[name]
		setupLabel := e.Setup
		if setupLabel == "" {
			setupLabel = "(default)"
		}
		line := fmt.Sprintf("%-20s  setup=%s", name, setupLabel)
		if len(e.Packs) > 0 {
			line += "  packs=" + strings.Join(e.Packs, ",")
		}
		if e.Ephemeral {
			line += "  ephemeral"
		} else if e.Workdir != "" {
			line += "  workdir=" + e.Workdir
		}
		if len(e.Shims) > 0 {
			line += "  shims=" + strings.Join(e.Shims, ",")
		}
		if e.Description != "" {
			line += "  # " + e.Description
		}
		fmt.Fprintln(stdout, line)
	}
	return 0
}

func envShow(name string, stdout, stderr io.Writer) int {
	e, ok := config.LookupEnv(name)
	if !ok {
		fmt.Fprintf(stderr, "yolo env show: environment %q is not defined in user config. List defined envs:\n    yolo env list\n", name)
		return 1
	}
	fmt.Fprintf(stdout, "name:         %s\n", e.Name)
	if e.Description != "" {
		fmt.Fprintf(stdout, "description:  %s\n", e.Description)
	}
	if e.Setup != "" {
		fmt.Fprintf(stdout, "setup:        %s\n", e.Setup)
	} else {
		fmt.Fprintf(stdout, "setup:        (default)\n")
	}
	if len(e.Packs) > 0 {
		fmt.Fprintf(stdout, "packs:        %s\n", strings.Join(e.Packs, ", "))
	}
	if len(e.Packages) > 0 {
		fmt.Fprintf(stdout, "packages:     %s\n", strings.Join(e.Packages, ", "))
	}
	if e.Network != "" {
		fmt.Fprintf(stdout, "network:      %s\n", e.Network)
	}
	if len(e.Loopholes) > 0 {
		fmt.Fprintf(stdout, "loopholes:    %s\n", strings.Join(e.Loopholes, ", "))
	}
	if e.Workdir != "" {
		fmt.Fprintf(stdout, "workdir:      %s\n", e.Workdir)
	}
	if e.ScratchRoot != "" {
		fmt.Fprintf(stdout, "scratch_root: %s\n", e.ScratchRoot)
	}
	if e.Ephemeral {
		fmt.Fprintf(stdout, "ephemeral:    true\n")
	}
	if len(e.Shims) > 0 {
		fmt.Fprintf(stdout, "shims:        %s\n", strings.Join(e.Shims, ", "))
	}
	fmt.Fprintf(stdout, "shim_dir:     %s\n", paths.EnvBinDir(e.Name))
	return 0
}

func envShimCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "yolo env shim: specify an environment name or --all. Run `yolo env --help` for usage.")
		return 2
	}
	envs := config.UserEnvsFromConfig()
	if args[0] == "--all" {
		if len(args) > 1 {
			fmt.Fprintln(stderr, "yolo env shim: --all takes no additional arguments")
			return 2
		}
		names := make([]string, 0, len(envs))
		for name := range envs {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			e := envs[name]
			if len(e.Shims) == 0 {
				continue
			}
			binDir, res, err := envshims.GenerateShims("", name, e.Shims, "")
			if err != nil {
				fmt.Fprintf(stderr, "yolo env shim %s: %v\n", name, err)
				return 1
			}
			fmt.Fprintf(stdout, "%s: %s (written=%d unchanged=%d removed=%d)\n", name, binDir, len(res.Written), len(res.Unchanged), len(res.Removed))
		}
		return 0
	}

	name := args[0]
	e, ok := envs[name]
	if !ok {
		fmt.Fprintf(stderr, "yolo env shim: environment %q is not defined in user config. List defined envs:\n    yolo env list\n", name)
		return 1
	}
	cmds := e.Shims
	if len(args) > 1 {
		cmds = args[1:]
	}
	if len(cmds) == 0 {
		fmt.Fprintf(stderr, "yolo env shim %s: no shims configured and no commands specified\n", name)
		return 2
	}
	binDir, res, err := envshims.GenerateShims("", name, cmds, "")
	if err != nil {
		fmt.Fprintf(stderr, "yolo env shim %s: %v\n", name, err)
		return 1
	}
	fmt.Fprintf(stdout, "%s: %s (written=%d unchanged=%d removed=%d)\n", name, binDir, len(res.Written), len(res.Unchanged), len(res.Removed))
	return 0
}

func envRunCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "yolo env run: missing environment name. Usage: yolo env run <name> [--workdir dir] -- <cmd...>")
		return 2
	}
	name := args[0]
	rest := args[1:]
	var workdirFlag string
	var cmdArgs []string
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		if a == "--" {
			cmdArgs = rest[i+1:]
			break
		}
		if a == "--workdir" || a == "-w" {
			if i+1 >= len(rest) {
				fmt.Fprintf(stderr, "yolo env run: %s requires a directory path\n", a)
				return 2
			}
			i++
			workdirFlag = rest[i]
			continue
		}
		if strings.HasPrefix(a, "--workdir=") {
			workdirFlag = strings.TrimPrefix(a, "--workdir=")
			continue
		}
		if strings.HasPrefix(a, "-") {
			fmt.Fprintf(stderr, "yolo env run: unknown flag %q\n", a)
			return 2
		}
		cmdArgs = rest[i:]
		break
	}
	if len(cmdArgs) == 0 {
		fmt.Fprintln(stderr, "yolo env run: missing command after environment name. Usage: yolo env run <name> -- <cmd...>")
		return 2
	}

	e, ok := config.LookupEnv(name)
	if !ok {
		fmt.Fprintf(stderr, "yolo env run: environment %q is not defined in user config. List defined envs:\n    yolo env list\n", name)
		return 1
	}

	workdir, cleanup, err := resolveEnvWorkdir(e, workdirFlag)
	if err != nil {
		fmt.Fprintf(stderr, "yolo env run %s: %v\n", name, err)
		return 1
	}
	if cleanup != nil {
		defer cleanup()
	}

	// Determine whether this environment targets a host setup or a jailed setup.
	isHost := false
	if e.Setup != "" {
		userSetups := config.UserSetups(config.UserScopeConfigOrEmpty())
		s, _, err := setup.Select("", "", e.Setup, userSetups, goruntime.GOOS)
		if err != nil {
			fmt.Fprintf(stderr, "yolo env run %s: %v\n", name, err)
			return 1
		}
		isHost = s.Kind() == setup.KindHost
	}

	if isHost {
		return runEnvOnHost(e, workdir, cmdArgs, stdout, stderr)
	}

	opts := run.NewDefaultOptions()
	opts.Color = true
	opts.Invocation = append([]string{}, os.Args[1:]...)
	opts.Verbose = explicitVerbose()
	opts.Workspace = workdir
	if e.Setup != "" {
		opts.SetupName = e.Setup
	}
	if e.Network != "" {
		opts.Network = e.Network
	}
	if len(e.Packs) > 0 {
		opts.EnvPacks = append([]string(nil), e.Packs...)
	}
	if len(e.Profile) > 0 {
		if def, ok := e.Profile["*"]; ok && len(e.Profile) == 1 {
			opts.ProfileName = def
		} else {
			opts.UseProfiles = e.Profile
		}
	}
	if len(e.Env) > 0 {
		opts.TrialEnvPass = e.Env
	}
	opts.Args = cmdArgs
	return envLaunchJail(opts)
}

func resolveEnvWorkdir(e config.ExecEnv, workdirFlag string) (string, func(), error) {
	if workdirFlag != "" {
		abs, err := filepath.Abs(config.ExpandEnvPath(workdirFlag))
		if err != nil {
			return "", nil, err
		}
		return abs, nil, nil
	}
	if e.Workdir != "" {
		abs, err := filepath.Abs(config.ExpandEnvPath(e.Workdir))
		if err != nil {
			return "", nil, err
		}
		if err := os.MkdirAll(abs, 0o755); err != nil {
			return "", nil, err
		}
		return abs, nil, nil
	}
	if e.Ephemeral || e.ScratchRoot != "" {
		base := ""
		if e.ScratchRoot != "" {
			base = config.ExpandEnvPath(e.ScratchRoot)
			if err := os.MkdirAll(base, 0o755); err != nil {
				return "", nil, err
			}
		}
		var dir string
		var err error
		if base == "" {
			dir, err = paths.MkdirTemp("yolo-env-" + e.Name + "-*")
		} else {
			dir, err = os.MkdirTemp(base, "yolo-env-"+e.Name+"-*")
		}
		if err != nil {
			return "", nil, err
		}
		return dir, func() { _ = os.RemoveAll(dir) }, nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", nil, err
	}
	return cwd, nil, nil
}

func runEnvOnHost(e config.ExecEnv, workdir string, cmdArgs []string, stdout, stderr io.Writer) int {
	if workdir != "" {
		prev, err := os.Getwd()
		if err == nil {
			if chErr := os.Chdir(workdir); chErr == nil {
				defer func() { _ = os.Chdir(prev) }()
			}
		}
	}
	if len(e.Env) > 0 {
		prevEnv := make(map[string]*string, len(e.Env))
		for k, v := range e.Env {
			if old, had := os.LookupEnv(k); had {
				oldCopy := old
				prevEnv[k] = &oldCopy
			} else {
				prevEnv[k] = nil
			}
			_ = os.Setenv(k, v)
		}
		defer func() {
			for k, old := range prevEnv {
				if old == nil {
					_ = os.Unsetenv(k)
				} else {
					_ = os.Setenv(k, *old)
				}
			}
		}()
	}
	var hostArgs []string
	if prof, ok := e.Profile["*"]; ok && prof != "" {
		hostArgs = append(hostArgs, "-p", prof)
	}
	hostArgs = append(hostArgs, "--")
	hostArgs = append(hostArgs, cmdArgs...)
	return envLaunchHost(hostArgs, stdout, stderr)
}
