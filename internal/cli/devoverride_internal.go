package cli

// `yolo internal dev-override-resolve` is the source launcher's resolver for a dev override
// (in-jail-source-program-dev-override.md). It prints the target on stdout and exits with the
// entrypoint.DevOverrideResolve* code the launcher branches on. Its reason goes to stderr.

import (
	"fmt"
	"io"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
)

func runDevOverrideResolve(args []string, out, errw io.Writer) int {
	var bin, owner string
	for _, a := range args {
		switch {
		case strings.HasPrefix(a, "--bin="):
			bin = strings.TrimPrefix(a, "--bin=")
		case strings.HasPrefix(a, "--owner="):
			owner = strings.TrimPrefix(a, "--owner=")
		default:
			fmt.Fprintf(errw, "yolo internal dev-override-resolve: unexpected argument %q\n", a)
			return entrypoint.DevOverrideResolveCorrupt
		}
	}
	if bin == "" || owner == "" {
		fmt.Fprintln(errw, "yolo internal dev-override-resolve: --bin and --owner are required")
		return entrypoint.DevOverrideResolveCorrupt
	}
	e := entrypoint.JailEnvFromOS()
	target, code, err := entrypoint.ResolveDevOverride(e, bin, owner)
	if err != nil {
		fmt.Fprintf(errw, "yolo: %s: dev override: %v\n", bin, err)
	}
	if code == entrypoint.DevOverrideResolveValid {
		fmt.Fprintln(out, target)
	}
	return code
}
