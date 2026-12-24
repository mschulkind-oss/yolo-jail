package cli

// hostmcpprelaunch.go is the early canonical refresh at `yolo host` (docs/design/
// host-mcp-auth-delivery.md HMA-D3). It runs before hostApplyGate, so an expired access token
// does not make the gate render a plain sign-in point for a server the one sign-in covers. The
// launch waits at most oncePreLaunchWait; a slower refresh keeps running in this process, which
// stays resident until it commits.

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// oncePreLaunchWait is how long the launch waits for the early refresh before it goes on.
var oncePreLaunchWait = 8 * time.Second

// hostOncePreLaunch starts the early refresh for this launch, or returns nil when there is none
// to start (inside a jail, or no expired live record). A pass still running after the wait is
// named on errw; the caller must Finish it before the process ends.
func hostOncePreLaunch(errw io.Writer, log *run.HostLaunchLog) *run.HostOncePreLaunch {
	if config.InJail() {
		return nil
	}
	pass := run.StartHostOncePreLaunch(config.UserScopeConfigOrEmpty(), selectConfiguredHostPacks().packs, paths.Home(),
		func(line string) { log.Record("mcp-auth: " + line) })
	if pass == nil {
		return nil
	}
	if !pass.Settled(oncePreLaunchWait) {
		fmt.Fprintf(errw, "yolo host: MCP one sign-in: the refresh of %s is still running after %s; the launch goes on, "+
			"the program stays open until the refreshed token is saved. `yolo mcp-auth status` shows it\n",
			strings.Join(pass.Names(), ", "), oncePreLaunchWait)
	}
	return pass
}
