package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/callbroker"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

func packConformance(ctx context.Context, args []string, out, errw io.Writer, color bool) int {
	var opts callbroker.ConformanceOptions
	var jsonOut bool
	var dirSet bool
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--json":
			jsonOut = true
		case a == "--fixtures":
			if i+1 >= len(args) {
				fmt.Fprintln(errw, "yolo pack conformance: --fixtures requires a file path (see `yolo pack --help`)")
				return 2
			}
			i++
			opts.FixturesPath = args[i]
		case strings.HasPrefix(a, "--fixtures="):
			opts.FixturesPath = strings.TrimPrefix(a, "--fixtures=")
		case a == "--root":
			if i+1 >= len(args) {
				fmt.Fprintln(errw, "yolo pack conformance: --root requires a value (see `yolo pack --help`)")
				return 2
			}
			i++
			opts.Roots = append(opts.Roots, args[i])
		case strings.HasPrefix(a, "--root="):
			opts.Roots = append(opts.Roots, strings.TrimPrefix(a, "--root="))
		case a == "--loophole":
			if i+1 >= len(args) {
				fmt.Fprintln(errw, "yolo pack conformance: --loophole requires a name (see `yolo pack --help`)")
				return 2
			}
			i++
			opts.Loophole = args[i]
		case strings.HasPrefix(a, "--loophole="):
			opts.Loophole = strings.TrimPrefix(a, "--loophole=")
		case strings.HasPrefix(a, "-"):
			fmt.Fprintf(errw, "yolo pack conformance: unknown flag %s — usage: `yolo pack conformance [--fixtures <file>] [--root <root>] [--loophole <name>] [--json] [dir]` (see `yolo pack --help`)\n", a)
			return 2
		default:
			if dirSet {
				fmt.Fprintf(errw, "yolo pack conformance: unexpected argument %q (takes at most one pack directory; see `yolo pack --help`)\n", a)
				return 2
			}
			opts.PackDir = a
			dirSet = true
		}
	}

	report, err := callbroker.RunPackConformance(ctx, opts)
	pr := richtext.Printer{W: out, Color: color}
	if err != nil {
		pr.Printf("[red]✗[/red] %s", err.Error())
		return 1
	}
	if jsonOut {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			fmt.Fprintf(errw, "yolo pack conformance: encode JSON: %v\n", err)
			return 1
		}
		return 0
	}
	for _, lh := range report.Loopholes {
		pr.Printf("[green]✓[/green] pack %s (%s, source=%s, front=%s): %d fixture call(s) deterministic and act/evaluate verdicts match; %d lookup(s) classify as reads",
			report.Pack, lh.Loophole, lh.Source, lh.Front, len(lh.Cases), len(lh.Lookups))
	}
	return 0
}
