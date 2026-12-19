package macosuser

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// THE DISCLOSURE NAMES THE ACCOUNT THE DAEMONS RUN AS (OQ-RO3). Under seatbelt-self the supervisor
// runs as the invoking user, so the line says "as you"; under seatbelt-yolo-account it says
// _yolojail. Both are checked through RunMacosUser, the production call site of startJailDaemons,
// and the whole rendered line is compared. Deleting the account argument from the call fails this.
func TestTheDaemonDisclosureNamesTheAccountEachSetupRunsAs(t *testing.T) {
	line := func(ws, names, account string) string {
		logDir := pathParent(SupervisorLogPath(paths.LegacyHomeState(ws)))
		return fmt.Sprintf("Started %s inside the sandbox (confined by its Seatbelt profile, as %s) "+
			"under yolo-jaild supervise, until the command exits. Logs: %s "+
			"(~/.local/state/yolo-jail-daemons in the sandbox).", names, account, logDir)
	}
	t.Run("seatbelt-self", func(t *testing.T) {
		ws := "/Users/you/code/alpha"
		var rec []string
		d := selfModeDeps(&rec)
		fakeSupervisor(&d, &rec, ws, "", readyLine, "", false)
		d.GuestBinaries = func(string) (string, error) { return "/opt/yolo/bin/darwin-arm64", nil }
		var buf bytes.Buffer
		d.Out = &buf
		o := selfModeOpts(ws)
		o.JailDaemons = selfModeWireBridgeDaemons("")
		if rc := RunMacosUser(d, o); rc != 42 {
			t.Fatalf("rc = %d\n%s", rc, buf.String())
		}
		want := line(ws, "wire-bridge", "you")
		if !strings.Contains(buf.String(), want+"\n") {
			t.Errorf("the self-mode disclosure is not %q:\n%s", want, buf.String())
		}
		if strings.Contains(buf.String(), "as "+SandboxUser+")") {
			t.Errorf("the self-mode disclosure names the sandbox account:\n%s", buf.String())
		}
	})
	t.Run("seatbelt-yolo-account", func(t *testing.T) {
		ws := "/Users/Shared/yolo/proj" // a neutral workspace: the account refuses a home-folder one
		var rec []string
		d := mockDeps(&rec)
		fakeSupervisor(&d, &rec, ws, "", readyLine, "", false)
		d.GuestBinaries = func(string) (string, error) { return "/opt/yolo/bin/darwin-arm64", nil }
		var buf bytes.Buffer
		d.Out = &buf
		o := newOpts(ws)
		o.JailDaemons = openAIAdapterDaemons("")
		if rc := RunMacosUser(d, o); rc != 42 {
			t.Fatalf("rc = %d\n%s", rc, buf.String())
		}
		want := line(ws, "openai-auth-broker", SandboxUser)
		if !strings.Contains(buf.String(), want+"\n") {
			t.Errorf("the account-mode disclosure is not %q:\n%s", want, buf.String())
		}
	})
}
