package check

import (
	"fmt"
	"os/exec"
	"runtime"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/depcheck"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/render"
)

// sectionSetupPreview previews inert config keys and pack-declared install_hints
// dependencies for the target setup named by `yolo check --setup <name>` (US-D3,
// docs/design/environment-manager-user-stories.md). No-op when --setup was not passed
// so default `yolo check` output stays unchanged.
func (o *Options) sectionSetupPreview(r *reporter, merged *jsonx.OrderedMap) {
	if o.Setup == "" {
		return
	}
	choice, err := o.checkSetup(merged)
	if err != nil {
		return
	}
	notch := render.KindForSetup(choice.Setup.Kind())
	r.sectionHeader(fmt.Sprintf("Setup Preview (%s / %s)", choice.Setup.Name, notch))

	// Report configured keys that are inert at this setup's confinement tier.
	inert := 0
	if notch != render.KindJail {
		if pkgs := config.EffectivePackages(merged, o.checkGOOS()); len(pkgs) > 0 {
			inert++
			if notch == render.KindGuest && o.IsMacOS {
				r.warn(fmt.Sprintf("packages (%d declared) — no baked image at %s; materialized via nix profile on macOS guest",
					len(pkgs), choice.Setup.Name),
					"Run a guest launch to materialize the nix profile, or install host equivalents with `yolo check-deps`.")
			} else {
				r.warn(fmt.Sprintf("packages (%d declared) — inert at %s (no container image to bake)",
					len(pkgs), choice.Setup.Name),
					"Install the host equivalents on this machine, or run `yolo check-deps` for pack-declared remedies.")
			}
		}
		if hasNonEmptyList(merged, "mounts") {
			inert++
			r.warn(fmt.Sprintf("mounts — inert at %s (needs a mount namespace)", choice.Setup.Name),
				"Use a container setup (e.g. `podman-self`) when bind mounts are required.")
		}
		if hasNonEmptyList(merged, "host_files") {
			inert++
			r.warn(fmt.Sprintf("host_files — inert at %s (needs a mount namespace)", choice.Setup.Name),
				"At host/guest, tools read host files directly or through pack settings.")
		}
		if hasNonNilKey(merged, "network") {
			inert++
			r.warn(fmt.Sprintf("network.* — inert at %s (no container network namespace)", choice.Setup.Name),
				"Use a container setup when network isolation or port forwarding is required.")
		}
		if hasNonNilKey(merged, "resources") {
			inert++
			r.warn(fmt.Sprintf("resources.* — inert at %s (no container cgroup boundary)", choice.Setup.Name),
				"Use a container setup when CPU/memory/PID limits are required.")
		}
		if secRaw, ok := merged.Get("security"); ok {
			if secMap, ok := secRaw.(*jsonx.OrderedMap); ok && hasNonEmptyList(secMap, "blocked_tools") {
				inert++
				r.warn(fmt.Sprintf("security.blocked_tools — shims do not isolate PATH at %s", choice.Setup.Name),
					"Run at a container setup for PATH-level command blocking.")
			}
		}
	}
	if inert == 0 {
		r.ok(fmt.Sprintf("No configured keys are inert for setup %s", choice.Setup.Name))
	}

	// Probe pack-declared install_hints via the shared internal/depcheck engine.
	reqs := o.previewDepRequirements(r)
	if len(reqs) == 0 {
		return
	}
	look := func(bin string) (string, error) {
		p, ok := o.LookPath(bin)
		if !ok {
			return "", exec.ErrNotFound
		}
		return p, nil
	}
	for _, res := range depcheck.Check(reqs, look) {
		switch {
		case res.Present:
			r.ok(fmt.Sprintf("dep %s present (%s)", res.Bin, res.Path))
		case res.Unpublished != "":
			r.warn(fmt.Sprintf("dep %s unavailable on this platform: %s", res.Bin, res.Unpublished),
				"Run `yolo check-deps` for full host dependency details.")
		case res.Remedy != "":
			r.warn(fmt.Sprintf("dep %s missing", res.Bin),
				fmt.Sprintf("Remedy: %s (or run `yolo check-deps`)", res.Remedy))
		default:
			r.warn(fmt.Sprintf("dep %s missing (no install_hints remedy for detected package manager)", res.Bin),
				"Install it manually or run `yolo check-deps` for details.")
		}
	}
}

func (o *Options) previewDepRequirements(r *reporter) []depcheck.Requirement {
	entries, err := config.LoadPacksForWorkspace(o.Workspace, r.configWarn)
	if err != nil || len(entries) == 0 {
		return nil
	}
	spec := config.ResolvePackSpec{ReadOnlyStore: true}
	var reqs []depcheck.Requirement
	seen := make(map[string]bool)
	for _, e := range entries {
		res, rerr := config.ResolvePackForProcess(e, spec)
		if rerr != nil || res.Pack == nil || res.Pack.Decl == nil {
			continue
		}
		for _, d := range res.Pack.Decl.DepRequirements() {
			if seen[d.Bin] {
				continue
			}
			seen[d.Bin] = true
			reqs = append(reqs, depcheck.Requirement{
				Bin:                   d.Bin,
				Hints:                 d.Hints,
				SelfInstall:           d.SelfInstall,
				SelfInstallNoTerminal: d.SelfInstallVia == "installer",
				Unpublished:           d.UnpublishedReason(o.checkGOOS(), runtime.GOARCH),
				Prefer:                config.ProvisionerOrder(config.ProvisionerEnvHost, d.Bin),
			})
		}
	}
	return reqs
}

func hasNonEmptyList(m *jsonx.OrderedMap, key string) bool {
	if m == nil {
		return false
	}
	v, ok := m.Get(key)
	if !ok || v == nil {
		return false
	}
	list, ok := v.([]any)
	return ok && len(list) > 0
}

func hasNonNilKey(m *jsonx.OrderedMap, key string) bool {
	if m == nil {
		return false
	}
	v, ok := m.Get(key)
	if !ok || v == nil {
		return false
	}
	if sub, ok := v.(*jsonx.OrderedMap); ok {
		return sub != nil && len(sub.Keys()) > 0
	}
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s) != ""
	}
	return true
}
