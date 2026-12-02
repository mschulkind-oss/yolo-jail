package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// hostRunsAuditNow is the clock seam for appendHostRunAuditLog.
var hostRunsAuditNow = time.Now

// refuseIfForbidHost refuses host-notch commands when user config sets
// `forbid_host = true` (US-D7, docs/design/environment-manager-user-stories.md).
func refuseIfForbidHost(verb string, errw io.Writer) bool {
	if !config.ForbidHostEnabled() {
		return false
	}
	fmt.Fprintf(errw, "%s: refused — user config sets `forbid_host = true` (%s).\n"+
		"To run confined instead, use `yolo -- <cmd>`. "+
		"To allow host runs on this machine, run `yolo config set forbid_host false --user`.\n",
		verb, paths.UserConfigDisplayPath())
	return true
}

// appendHostRunAuditLog appends a single persistent audit line (timestamp, workspace,
// setup, argv) to ~/.local/share/yolo-jail/host-runs.log on every `yolo host -- <cmd>`
// invocation (US-D7). Non-fatal on I/O error: warns to errw rather than blocking the run.
func appendHostRunAuditLog(ws, setupName string, cmd []string, errw io.Writer) {
	logPath := paths.HostRunsLogPath()
	if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		fmt.Fprintf(errw, "yolo host: warning: could not create host audit log directory: %v\n", err)
		return
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		fmt.Fprintf(errw, "yolo host: warning: could not open host audit log %s: %v\n", logPath, err)
		return
	}
	defer f.Close()
	line := fmt.Sprintf("%s workspace=%s setup=%s argv=%s\n",
		hostRunsAuditNow().UTC().Format(time.RFC3339),
		ws,
		setupName,
		shquote.Join(cmd),
	)
	if _, err := io.WriteString(f, line); err != nil {
		fmt.Fprintf(errw, "yolo host: warning: could not write host audit log %s: %v\n", logPath, err)
	}
}
