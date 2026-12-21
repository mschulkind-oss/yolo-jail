package run

import (
	"errors"
	"slices"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
)

// podmanWorkloadsLoophole is the pack loophole that grants a jail the shared yolo-workloads
// Podman machine (packs/podman-workloads). Its one grant kind is "use".
const podmanWorkloadsLoophole = "podman-workloads"

// podmanWorkloadsForLaunch is the host CLI's decision on the podman-workloads grant for one
// launch, made before any backend arm runs. It returns the verified machine when the grant is
// active on seatbelt-self, and refused=true when the launch must stop (the refusal is printed).
//
//   - not granted: nothing is verified and nothing is printed.
//   - seatbelt-self: EnsurePodmanWorkloads verifies the machine (zero host mounts, PMW-D1/D5). A
//     failure refuses the launch; success prints the PMW-D3/PMW-D4 trust disclosure, which is not
//     suppressible (OQ-RO3).
//   - seatbelt-yolo-account: refused by name, since the account has no path to the machine.
//   - any other setup (Linux podman-self, apple-container-self, yolo host): the grant is inert
//     there, and it is disclosed as such without touching `podman machine`.
func (o *Options) podmanWorkloadsForLaunch(rt string, cfg *jsonx.OrderedMap) (ready macosuser.PodmanWorkloadsReady, active, refused bool) {
	if !slices.Contains(grantedKinds(o.loopholeGrantStandings(rt, cfg))[podmanWorkloadsLoophole], "use") {
		return ready, false, false
	}
	pr := o.pr(o.Stderr)
	switch o.Setup.Name {
	case "seatbelt-self":
		ensure := o.EnsurePodmanWorkloads
		if ensure == nil {
			ensure = macosuser.EnsurePodmanWorkloads
		}
		verified, err := ensure()
		if err != nil {
			var refusal *macosuser.PodmanWorkloadsRefusal
			if errors.As(err, &refusal) {
				pr.print("podman-workloads is granted, but the yolo-workloads Podman machine did not verify: " +
					err.Error() + "\nNothing was launched.")
				return ready, false, true
			}
			pr.print("podman-workloads is granted, but the yolo-workloads Podman machine did not verify: " +
				err.Error() + ". Nothing was launched. Fix it with: yolo check (then retry the launch)")
			return ready, false, true
		}
		pr.print("podman-workloads: this jail shares the yolo-workloads Podman machine with every other jail " +
			"granted podman-workloads. Its containers reach host.containers.internal loopback. " +
			"Socket: " + verified.Socket)
		return verified, true, false
	case "seatbelt-yolo-account":
		pr.print("podman-workloads cannot be granted on seatbelt-yolo-account: that account has no path to " +
			"the yolo-workloads Podman machine. Use the seatbelt-self setup instead: yolo --setup seatbelt-self")
		return ready, false, true
	default:
		pr.print("podman-workloads is granted but inert on setup " + o.Setup.Name +
			": it reaches the shared yolo-workloads machine only on seatbelt-self (macOS). No podman machine was touched.")
		return ready, false, false
	}
}
