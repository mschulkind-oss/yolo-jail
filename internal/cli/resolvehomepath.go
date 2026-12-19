package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/homepath"
)

const resolveHomePathUsage = `Usage: yolo resolve-home-path --workspace <dir> [--workspace <dir2>...] [--json] <home-rel>...

Translate one or more home-relative paths into every existing host path
backing each (workspace, home-rel) pair at this point in time.

Flags:
  --workspace <dir>   Workspace directory on the host (required; repeatable)
  --json              Emit machine-readable JSON instead of one path per line
  -h, --help          Show this help

Examples:
  yolo resolve-home-path --workspace . .pi/agent/sessions
  yolo resolve-home-path --workspace ~/code/app --json .claude/projects
`

func runResolveHomePath(args []string) int {
	if answerHelp("resolve-home-path", args, os.Stdout) {
		return 0
	}
	return resolveHomePathMain(args[1:], os.Stdout, os.Stderr)
}

func resolveHomePathMain(args []string, out, errw io.Writer) int {
	var workspaces []string
	var asJSON bool
	var pos []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		switch {
		case arg == "--json":
			asJSON = true
		case arg == "--workspace":
			if i+1 >= len(args) {
				fmt.Fprintln(errw, "yolo resolve-home-path: --workspace requires a directory argument; see `yolo resolve-home-path --help`")
				return 2
			}
			i++
			workspaces = append(workspaces, args[i])
		case strings.HasPrefix(arg, "--workspace="):
			workspaces = append(workspaces, strings.TrimPrefix(arg, "--workspace="))
		case strings.HasPrefix(arg, "-"):
			fmt.Fprintf(errw, "yolo resolve-home-path: unknown flag %q; run `yolo resolve-home-path --help`\n", arg)
			return 2
		default:
			pos = append(pos, arg)
		}
	}

	if len(workspaces) == 0 {
		fmt.Fprintln(errw, "yolo resolve-home-path: at least one --workspace <dir> is required; run `yolo resolve-home-path --help`")
		return 2
	}
	for _, ws := range workspaces {
		if strings.TrimSpace(ws) == "" {
			fmt.Fprintln(errw, "yolo resolve-home-path: --workspace <dir> must not be empty; run `yolo resolve-home-path --help`")
			return 2
		}
	}
	if len(pos) == 0 {
		fmt.Fprintln(errw, "yolo resolve-home-path: expected at least 1 <home-rel> argument; run `yolo resolve-home-path --help`")
		return 2
	}

	combined := homepath.Result{
		SchemaVersion: homepath.SchemaVersion,
		Paths:         []homepath.ResolvedPath{},
	}
	type pathKey struct{ ws, rel, host string }
	seen := map[pathKey]bool{}

	for _, ws := range workspaces {
		for _, rel := range pos {
			res, err := homepath.Resolve(ws, rel)
			if err != nil {
				var verr *homepath.ValidationError
				if errors.As(err, &verr) {
					fmt.Fprintf(errw, "yolo resolve-home-path: %v\n", err)
					return 2
				}
				fmt.Fprintf(errw, "yolo resolve-home-path: %v\n", err)
				return 1
			}
			for _, p := range res.Paths {
				k := pathKey{p.Workspace, p.HomeRel, p.HostPath}
				if seen[k] {
					continue
				}
				seen[k] = true
				combined.Paths = append(combined.Paths, p)
			}
		}
	}

	if asJSON {
		enc := json.NewEncoder(out)
		if err := enc.Encode(combined); err != nil {
			fmt.Fprintf(errw, "yolo resolve-home-path: write json: %v\n", err)
			return 1
		}
		return 0
	}
	seenHost := map[string]bool{}
	for _, p := range combined.Paths {
		if seenHost[p.HostPath] {
			continue
		}
		seenHost[p.HostPath] = true
		fmt.Fprintln(out, p.HostPath)
	}
	return 0
}
