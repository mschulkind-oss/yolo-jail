package cli

// `yolo internal dev-override-resolve` is the source launcher's resolver for a dev override
// (in-jail-source-program-dev-override.md, SDO-D3). It prints the target on stdout and exits with the
// entrypoint.DevOverrideResolve* code the launcher branches on. Its reason goes to stderr.

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
)

const devOverrideResolveUsage = "yolo internal dev-override-resolve: usage: --bin=<bin> --owner=<pack> [--home=<dir>] [--generated-bin-dir=<dir>]"

func runDevOverrideResolve(args []string, out, errw io.Writer) int {
	var bin, owner, home, generatedBinDir string
	var haveHome, haveGenerated bool
	for _, a := range args {
		switch {
		case strings.HasPrefix(a, "--bin="):
			bin = strings.TrimPrefix(a, "--bin=")
		case strings.HasPrefix(a, "--owner="):
			owner = strings.TrimPrefix(a, "--owner=")
		case strings.HasPrefix(a, "--home="):
			home, haveHome = strings.TrimPrefix(a, "--home="), true
		case strings.HasPrefix(a, "--generated-bin-dir="):
			generatedBinDir, haveGenerated = strings.TrimPrefix(a, "--generated-bin-dir="), true
		default:
			fmt.Fprintf(errw, "%s; unexpected argument %q\n", devOverrideResolveUsage, a)
			return entrypoint.DevOverrideResolveCorrupt
		}
	}
	if bin == "" || owner == "" {
		fmt.Fprintf(errw, "%s; --bin and --owner are required\n", devOverrideResolveUsage)
		return entrypoint.DevOverrideResolveCorrupt
	}
	if haveHome && home == "" {
		fmt.Fprintf(errw, "%s; --home must not be empty\n", devOverrideResolveUsage)
		return entrypoint.DevOverrideResolveCorrupt
	}
	if haveGenerated && generatedBinDir == "" {
		fmt.Fprintf(errw, "%s; --generated-bin-dir must not be empty\n", devOverrideResolveUsage)
		return entrypoint.DevOverrideResolveCorrupt
	}
	if !haveHome {
		home = entrypoint.JailEnvFromOS().Home
	}
	if !haveGenerated {
		generatedBinDir = filepath.Join(home, ".yolo", "bin")
	}
	target, code, err := entrypoint.ResolveDevOverrideIn(home, generatedBinDir, bin, owner)
	if err != nil {
		fmt.Fprintf(errw, "yolo: %s: dev override: %v\n", bin, err)
	}
	if code == entrypoint.DevOverrideResolveValid {
		fmt.Fprintln(out, target)
	}
	return code
}
