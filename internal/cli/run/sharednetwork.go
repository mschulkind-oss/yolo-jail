package run

import (
	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/render"
	"github.com/mschulkind-oss/yolo-jail/internal/setupcensus"
)

// sharednetwork.go is the launch half of OQ-NC3 (docs/plans/notch-convergence.md, ruled
// 2026-09-28, A): a jail on a shared network namespace — `network.mode: "host"`, a nested podman
// forced onto the launcher's namespace, and every macos-user jail — keeps the autonomous posture,
// and the launch SAYS SO. The briefing says it to the agent from the same profile
// (jailcontent.LaunchProfile), in the same sentence (render.SharedNetworkFact).

// launchProfile is this launch's confinement profile with the network primitive set from
// sharesLauncherNetns, the one predicate the assembler, the advertised addresses and the
// briefing's network mode already read.
func (o *Options) launchProfile(cfg *jsonx.OrderedMap, rt string) render.Profile {
	notch := render.KindForSetup(o.Setup.Kind())
	return jailcontent.LaunchProfile(notch, rt, o.IsMacOS,
		sharesLauncherNetns(rt, o.resolveNetMode(cfg), o.inContainer(), o.IsMacOS))
}

// noteSharedNetwork prints the shared-network fact on a launch whose jail shares the host's
// network, and nothing on one whose loopback is its own (a bridged podman, Apple Container).
//
// ABOVE THE BACKEND DISPATCH, so the container arm, an attach and the macos-user arm all print it
// from one call site, the placement the launch-flag disclosure takes for the same reason
// (launchflagdisclosure.go). NOT SUPPRESSIBLE: a launch has no quiet mode (OQ-RO3), and this is a
// disclosure about what the agent can reach, not progress.
//
// NOR A SEALED BUILD JAIL'S (Options.Sealed, pi-extensions.md PPX-D48): it is no user launch and
// runs no agent, the fact is about what an agent reaches, and the build's own disclosure — its
// start line's "sealed: …" network clause (internal/cli's sealDisclosure) — already says what
// the build reaches. Printed there, it was one more line in every build's output.
func (o *Options) noteSharedNetwork(cfg *jsonx.OrderedMap, rt string) {
	if o.Sealed {
		return
	}
	if fact := render.SharedNetworkFact(o.launchProfile(cfg, rt)); fact != "" {
		o.pr(o.Stderr).print("[yellow]" + fact + "[/yellow]")
	}
}

// notePodmanMacHostNetwork warns on a non-sealed macOS podman launch whose resolved network
// mode is "host" (BP-D38): podman applies --net=host to the Podman Machine Linux VM rather
// than the Mac. The line is read from setupcensus so the table owns the wording (BP-D19), and
// is not suppressible (OQ-BP-3 / OQ-RO3).
func (o *Options) notePodmanMacHostNetwork(cfg *jsonx.OrderedMap, rt string) {
	if o.Sealed || !o.IsMacOS {
		return
	}
	if rt != "podman" { // parity: NotApplicable — podman on macOS runs inside a Linux VM, so --net=host applies to the VM rather than the Mac; Linux podman shares the host netns, AC refuses host mode, and macos-user shares the Mac's stack
		return
	}
	if o.resolveNetMode(cfg) != "host" {
		return
	}
	o.pr(o.Stderr).print(setupcensus.Warning(setupcensus.PodmanMac, "network.mode_host").Line(""))
}
