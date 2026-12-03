package run

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	goruntime "runtime"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/tapprograms"
)

type declaredTapProgram struct {
	Pack    string
	Bin     string
	Formula string
	RelPath string
}

type tapProgramDelivery struct {
	Pack         string
	Bin          string
	Formula      string
	Platform     string
	HostPath     string
	Digest       string
	Version      string
	FetchedAt    time.Time
	UsedLastGood bool
}

func collectBrewTapPrograms(packs []*packload.Pack) []declaredTapProgram {
	var out []declaredTapProgram
	seen := map[string]bool{}
	for _, p := range packs {
		if p == nil {
			continue
		}
		installs, _ := p.HonoredInstalls()
		for _, inst := range installs {
			if inst.Kind != packdecl.InstallKindBrew || !packdecl.ValidBinName(inst.Bin) {
				continue
			}
			if seen[inst.Bin] {
				continue
			}
			seen[inst.Bin] = true
			out = append(out, declaredTapProgram{
				Pack:    p.Name,
				Bin:     inst.Bin,
				Formula: inst.Formula,
				RelPath: inst.BrewPath,
			})
		}
	}
	return out
}

func normalizeArch(a string) string {
	switch strings.ToLower(strings.TrimSpace(a)) {
	case "x86_64", "amd64":
		return "amd64"
	case "aarch64", "arm64":
		return "arm64"
	default:
		return strings.ToLower(strings.TrimSpace(a))
	}
}

// podmanVMArchProblem refuses when podman info reports a VM/host architecture different from
// the launcher's own architecture, naming both before any brew fetch runs (PT-D12).
func podmanVMArchProblem(launcherArch, vmArch string) error {
	l := normalizeArch(launcherArch)
	v := normalizeArch(vmArch)
	if l == "" || v == "" || l == v {
		return nil
	}
	return fmt.Errorf("podman reports host.arch=%q but this yolo launcher is %q — cannot fetch or deliver matching tap binaries; use a yolo build matching the podman machine's architecture", vmArch, launcherArch)
}

// tapProgramHeldByAgentUpdates reports whether the user-scope `agent_updates` wire freezes
// updates for pack (PT-D15).
func tapProgramHeldByAgentUpdates(wire, pack string) bool {
	wire = strings.TrimSpace(wire)
	if wire == "" {
		return false
	}
	var b bool
	if err := json.Unmarshal([]byte(wire), &b); err == nil {
		return !b
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(wire), &m); err != nil {
		return false
	}
	if v, ok := m[pack]; ok {
		if bv, isBool := v.(bool); isBool {
			return !bv
		}
		return false
	}
	if v, ok := m["*"]; ok {
		if bv, isBool := v.(bool); isBool {
			return !bv
		}
	}
	return false
}

func (o *Options) tapFetcher() *tapprograms.Fetcher {
	if o.TapFetcher != nil {
		return o.TapFetcher
	}
	return &tapprograms.Fetcher{}
}

func (o *Options) podmanVMArch() string {
	if o.podmanFacts == nil || !o.podmanFacts.parsed {
		return ""
	}
	return o.podmanFacts.info.Host.Arch
}

// prepareTapPrograms fetches and admits all selected `via = "brew"` programs for one fresh
// jail launch (PT-D1..PT-D8, PT-D12, PT-D15..PT-D17).
//
// Zero tap programs returns (nil, true) with zero brew invocations.
// Nested launches never fetch (PT-P4).
func (o *Options) prepareTapPrograms(ctx context.Context, packs []*packload.Pack, platform, rt, vmArch string) ([]tapProgramDelivery, bool) {
	declared := collectBrewTapPrograms(packs)
	if len(declared) == 0 {
		return nil, true
	}
	out := o.pr(o.launchStderr())
	allowMissing := os.Getenv(paths.AllowMissingProgramsEnv) != ""

	// PT-P4: a nested jail never fetches and inherits nothing from the outer jail.
	if launcherInJail() {
		var names []string
		for _, d := range declared {
			names = append(names, fmt.Sprintf("%s (%s, pack %s)", d.Bin, d.Formula, d.Pack))
		}
		if allowMissing {
			out.printf("[yellow]⚠ %s is set: nested jail cannot fetch Homebrew tap programs (%s); starting without them[/yellow]",
				paths.AllowMissingProgramsEnv, strings.Join(names, ", "))
			return nil, true
		}
		out.printf("[red]REFUSING to launch: nested jails cannot fetch Homebrew tap programs (%s) — run from the host, or bypass with %s=1[/red]",
			strings.Join(names, ", "), paths.AllowMissingProgramsEnv)
		return nil, false
	}

	// PT-D12: check podman info host.arch against launcher arch before running brew.
	if rt == "podman" && vmArch != "" { // parity: NotApplicable — podman's Linux VM arch can differ from the host; other backends match host arch
		if err := podmanVMArchProblem(goruntime.GOARCH, vmArch); err != nil {
			out.printf("[red]REFUSING to launch: %s[/red]", err.Error())
			return nil, false
		}
	}

	fetcher := o.tapFetcher()
	updatesWire := config.AgentUpdatesWire()
	var deliveries []tapProgramDelivery
	var failures []string

	for _, d := range declared {
		res, err := fetcher.Fetch(ctx, tapprograms.FetchRequest{
			Formula:     d.Formula,
			Bin:         d.Bin,
			RelPath:     d.RelPath,
			Platform:    platform,
			HoldUpdates: tapProgramHeldByAgentUpdates(updatesWire, d.Pack),
		})
		if err != nil {
			failures = append(failures, fmt.Sprintf("  %s (pack %s): %s", d.Bin, d.Pack, err.Error()))
			continue
		}
		// PT-D8: unsuppressible disclosure line per tap program on every launch.
		out.printf("[dim]Tap program %s (pack %s): %s for %s via host brew[/dim]",
			d.Bin, d.Pack, d.Formula, platform)
		// PT-D7: one-line notice when offline fallback used last-good build.
		if res.UsedLastGood {
			ver := res.Version
			if ver == "" {
				ver = "unknown"
			}
			ts := "unknown"
			if !res.FetchedAt.IsZero() {
				ts = res.FetchedAt.UTC().Format(time.RFC3339)
			}
			out.printf("[yellow]Tap program %s (%s): offline/fetch failed; using last-good build (version %s, fetched %s)[/yellow]",
				d.Bin, d.Formula, ver, ts)
		}
		deliveries = append(deliveries, tapProgramDelivery{
			Pack:         d.Pack,
			Bin:          d.Bin,
			Formula:      d.Formula,
			Platform:     platform,
			HostPath:     res.Path,
			Digest:       res.Digest,
			Version:      res.Version,
			FetchedAt:    res.FetchedAt,
			UsedLastGood: res.UsedLastGood,
		})
	}

	if len(failures) > 0 {
		if allowMissing {
			out.printf("[yellow]⚠ %s is set: starting without missing Homebrew tap program(s):\n%s[/yellow]",
				paths.AllowMissingProgramsEnv, strings.Join(failures, "\n"))
			return deliveries, true
		}
		out.printf("[red]REFUSING to launch: Homebrew tap program(s) could not be prepared:\n%s\n  To launch without them, set %s=1[/red]",
			strings.Join(failures, "\n"), paths.AllowMissingProgramsEnv)
		return nil, false
	}
	return deliveries, true
}

// tapProgramMountArgs emits one read-only single-file bind mount per admitted tap program
// at `/run/yolo/tap-programs/<bin>` (PT-D3, PT-D5). Never mounts the whole tap store.
func tapProgramMountArgs(deliveries []tapProgramDelivery) []string {
	if len(deliveries) == 0 {
		return nil
	}
	args := make([]string, 0, len(deliveries)*2)
	for _, d := range deliveries {
		if d.HostPath == "" || d.Bin == "" {
			continue
		}
		args = append(args, "-v", d.HostPath+":"+paths.TapProgramContainerDir+"/"+d.Bin+":ro")
	}
	return args
}

func tapProgramDigests(deliveries []tapProgramDelivery) []string {
	if len(deliveries) == 0 {
		return nil
	}
	out := make([]string, 0, len(deliveries))
	for _, d := range deliveries {
		if d.Digest != "" {
			out = append(out, d.Digest)
		}
	}
	return out
}

func tapProgramHostMap(deliveries []tapProgramDelivery) map[string]string {
	if len(deliveries) == 0 {
		return nil
	}
	m := make(map[string]string, len(deliveries))
	for _, d := range deliveries {
		if d.Bin != "" && d.HostPath != "" {
			m[d.Bin] = d.HostPath
		}
	}
	return m
}
