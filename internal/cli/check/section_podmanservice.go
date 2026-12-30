package check

import (
	"context"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
)

// sectionPodmanService checks whether the Linux rootless Podman user socket
// ($XDG_RUNTIME_DIR/podman/podman.sock) is active. When active, yolo-jail uses
// it directly for read-only libpod API queries instead of spawning the podman
// CLI (~0.8-1.2s per call on a busy host).
func (o *Options) sectionPodmanService(r *reporter, runtimeSel string) {
	if o.IsMacOS || o.inJail() || runtimeSel != "podman" {
		return
	}
	sockPath := runtime.DefaultPodmanSocketPath(o.Getenv)
	if sockPath == "" {
		return
	}
	probe := o.ProbePodmanSocket
	if probe == nil {
		probe = func(p string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			return runtime.NewPodmanSocketClient(p).Ping(ctx)
		}
	}
	r.sectionHeader("Podman Service")
	defer r.blank()
	if err := probe(sockPath); err == nil {
		r.ok("Podman user socket is active (" + sockPath + ") — read-only queries use it directly")
		return
	}
	r.warn(
		"Podman user socket is not active ("+sockPath+")",
		"Without podman.socket, each read-only podman query (info, ps, inspect) spawns the podman CLI (~0.8-1.2s on a busy host).\n"+
			"Enable the socket-activated user service:\n"+
			"  systemctl --user enable --now podman.socket\n"+
			"Verify with:\n"+
			"  curl --unix-socket \"$XDG_RUNTIME_DIR/podman/podman.sock\" http://d/_ping\n"+
			recheckLine,
	)
}
