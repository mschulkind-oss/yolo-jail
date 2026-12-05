package cli

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/render"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// readsHostDisclosure is one pack-declared surface that reads a file from the host
// (manifest.Surface.ReadsHost), disclosed on `apply --sealed` and `describe` (US-D2, US-D8).
type readsHostDisclosure struct {
	Pack    string
	Surface string
	Path    string
}

// loadResolvedPacksReadOnly resolves configured pack entries read-only, skipping any that
// fail to resolve so read-only reporting verbs (`describe`, `apply --sealed` disclosure)
// degrade gracefully.
func loadResolvedPacksReadOnly(entries []config.PackEntry) []*packload.Pack {
	out := make([]*packload.Pack, 0, len(entries))
	spec := hostPackResolveSpec(true)
	for _, e := range entries {
		p, err := resolveConfiguredPackWithSpec(e, spec)
		if err != nil || p == nil {
			continue
		}
		out = append(out, p)
	}
	return out
}

// declaredReadsHostSurfaces collects every declared readsHost surface across entries, sorted
// deterministically by pack then surface id.
func declaredReadsHostSurfaces(entries []config.PackEntry) []readsHostDisclosure {
	var out []readsHostDisclosure
	seen := make(map[string]bool)
	for _, p := range loadResolvedPacksReadOnly(entries) {
		surfaces, _ := p.Surfaces()
		for _, s := range surfaces {
			if !s.ReadsHost {
				continue
			}
			id := s.Agent + "/" + s.Name
			if seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, readsHostDisclosure{
				Pack:    p.Name,
				Surface: id,
				Path:    s.Path,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Pack != out[j].Pack {
			return out[i].Pack < out[j].Pack
		}
		return out[i].Surface < out[j].Surface
	})
	return out
}

// openClosureSummary returns a one-line summary of undeclared inputs present in ws
// (a machine-local workspace config or outstanding captured in-jail edits), or ""
// when the closure has no undeclared inputs (US-D2).
func openClosureSummary(ws string, store configTarget) string {
	var reasons []string
	localPath, localName := config.ResolveReadableWorkspaceConfigPath(ws, config.WorkspaceLocalConfigName)
	if _, err := os.Stat(localPath); err == nil {
		reasons = append(reasons, localName+" present")
	}
	capturedKeys := 0
	capturedSurfaces := 0
	for _, s := range surfaceManifest().Surfaces() {
		if n := overlayKeyCountAt(store.overlayFile(s.Agent, s.Name)); n > 0 {
			capturedKeys += n
			capturedSurfaces++
		}
	}
	if capturedKeys > 0 {
		reasons = append(reasons, fmt.Sprintf("%d captured edit(s) across %d config file(s)", capturedKeys, capturedSurfaces))
	}
	if len(reasons) == 0 {
		return ""
	}
	return strings.Join(reasons, "; ")
}

// printOpenClosureSummary prints the one-line open-closure notice on unsealed `yolo apply`
// whenever undeclared inputs are present (US-D2).
func printOpenClosureSummary(pr richtext.Printer, ws string, store configTarget) {
	if summary := openClosureSummary(ws, store); summary != "" {
		pr.Printf("[yellow]undeclared inputs:[/yellow] %s [dim](run `yolo apply --sealed` to refuse them)[/dim]",
			richtext.Escape(summary))
	}
}

// describeNetworkSummary returns a one-line directional network summary so outbound
// internet access is never left implicit (US-D8).
func describeNetworkSummary(cfg *jsonx.OrderedMap, notch render.Kind) string {
	if notch == render.KindHost {
		return "host machine network (unconfined — full outbound and local network)"
	}
	mode := "bridge"
	var publishPorts, forwardPorts []string
	if netRaw, ok := cfg.Get("network"); ok {
		if netMap, ok := netRaw.(*jsonx.OrderedMap); ok && netMap != nil {
			if m, ok := netMap.Get("mode"); ok {
				if ms, ok := m.(string); ok && strings.TrimSpace(ms) != "" {
					mode = strings.TrimSpace(ms)
				}
			}
			if ps, ok := netMap.Get("ports"); ok {
				if list, ok := ps.([]any); ok {
					for _, item := range list {
						publishPorts = append(publishPorts, fmt.Sprint(item))
					}
				}
			}
			if fs, ok := netMap.Get("forward_host_ports"); ok {
				if list, ok := fs.([]any); ok {
					for _, item := range list {
						forwardPorts = append(forwardPorts, fmt.Sprint(item))
					}
				}
			}
		}
	}
	if notch == render.KindGuest {
		return "outbound: unrestricted (host network stack; no container network namespace)"
	}
	var outbound string
	switch mode {
	case "none":
		outbound = "outbound: none (network.mode = none)"
	case "host":
		outbound = "outbound: unrestricted (host network namespace)"
	default:
		outbound = fmt.Sprintf("outbound: unrestricted (%s)", mode)
	}
	inbound := "inbound: none"
	if len(publishPorts) > 0 {
		inbound = "inbound ports: " + strings.Join(publishPorts, ", ")
	}
	hostPorts := "host ports: none"
	if len(forwardPorts) > 0 {
		hostPorts = "host ports: " + strings.Join(forwardPorts, ", ")
	}
	return outbound + " · " + inbound + " · " + hostPorts
}

// printDescribeExposure renders `yolo describe --exposure` — a concrete, noun-oriented
// reachability view for security reviewers and operators (US-D8).
func printDescribeExposure(pr richtext.Printer, ws string, cfg *jsonx.OrderedMap, notch render.Kind, setupLine string, entries []config.PackEntry) {
	pr.Printf("[bold]setup[/bold]        %s", setupLine)
	pr.Printf("[bold]confinement[/bold]  [cyan]%s[/cyan]", notch)
	pr.Printf("")

	wsMode := "read-write (the workspace, live — not a copy)"
	if ro, ok := cfg.Get("workspace_readonly"); ok {
		if b, ok := ro.(bool); ok && b {
			wsMode = "read-only (workspace_readonly = true)"
		}
	}

	pr.Printf("[bold]CAN REACH[/bold]")
	pr.Printf("  %-34s %s", richtext.Escape(ws), wsMode)

	// Configured mounts.
	if mRaw, ok := cfg.Get("mounts"); ok {
		if list, ok := mRaw.([]any); ok {
			for _, item := range list {
				pr.Printf("  %-34s %s", richtext.Escape(fmt.Sprint(item)), "configured mount")
			}
		}
	}

	// Configured host_files.
	if hfRaw, ok := cfg.Get("host_files"); ok {
		if list, ok := hfRaw.([]any); ok {
			for _, item := range list {
				pr.Printf("  %-34s %s", richtext.Escape(fmt.Sprint(item)), "configured host_files grant")
			}
		}
	}

	// Pack-declared readsHost surfaces.
	for _, rh := range declaredReadsHostSurfaces(entries) {
		pr.Printf("  %-34s read-only (declared readsHost by pack %s for %s)",
			richtext.Escape(rh.Path), richtext.Escape(rh.Pack), richtext.Escape(rh.Surface))
	}

	// Network.
	pr.Printf("  %-34s %s", "network", richtext.Escape(describeNetworkSummary(cfg, notch)))

	// Brokered / loophole services from selected packs.
	var loopholes []string
	for _, p := range loadResolvedPacksReadOnly(entries) {
		if p.Decl == nil {
			continue
		}
		for _, c := range p.Decl.Contributes {
			if c.Kind == packdecl.KindLoophole && c.Name != "" {
				loopholes = append(loopholes, c.Name+" (pack "+p.Name+")")
			}
		}
	}
	sort.Strings(loopholes)
	if len(loopholes) > 0 {
		pr.Printf("  %-34s %s", "brokered / loophole services", richtext.Escape(strings.Join(loopholes, ", ")))
	}

	pr.Printf("")
	pr.Printf("[bold]CANNOT REACH[/bold]")
	if notch == render.KindHost {
		pr.Printf("  nothing is isolated — runs directly on this machine with your full identity")
	} else {
		pr.Printf("  %-34s %s", "everything else on this machine", "no mount exists")
		pr.Printf("  %-34s %s", "~/.ssh, ~/.aws, ~/.config/gh", "omitted by default (host credentials never copied in)")
		pr.Printf("  %-34s %s", "other yolo workspaces", "separate homes")
	}

	pr.Printf("")
	pr.Printf("[bold]ESCALATION AVAILABLE TO THE USER[/bold]")
	if config.ForbidHostEnabled() {
		pr.Printf("  %-34s refused (user config sets forbid_host = true in %s)",
			"yolo host -- <cmd>", richtext.Escape(paths.UserConfigDisplayPath()))
	} else {
		pr.Printf("  %-34s runs with your full identity — no confinement (logged to %s)",
			"yolo host -- <cmd>", richtext.Escape(paths.HostRunsLogPath()))
	}
}
