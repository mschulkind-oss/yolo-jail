package internaldaemon

import (
	"io"
	"os"
	"slices"
	"strings"
	"testing"
)

// TestThePackUpgradeMemberDispatchesToItsHook: `pack-upgrade` runs what the CLI set, with the
// rest of the argv, and a binary that set nothing refuses it rather than calling a nil entry.
func TestThePackUpgradeMemberDispatchesToItsHook(t *testing.T) {
	saved := PackUpgrade
	t.Cleanup(func() { PackUpgrade = saved })
	var got []string
	PackUpgrade = func(args []string) int {
		got = args
		return 9
	}
	if rc := Run([]string{"pack-upgrade", "--socket", "/s"}); rc != 9 || !slices.Equal(got, []string{"--socket", "/s"}) {
		t.Errorf("rc=%d args=%q", rc, got)
	}
	PackUpgrade = nil
	if rc := Run([]string{"pack-upgrade"}); rc != 2 {
		t.Errorf("an unwired pack-upgrade member returned %d, want 2", rc)
	}
}

// argv, and a binary that set nothing refuses it rather than calling a nil entry.
func TestTheKeeperMemberDispatchesToItsHook(t *testing.T) {
	saved := JailKeeper
	t.Cleanup(func() { JailKeeper = saved })
	var got []string
	JailKeeper = func(args []string) int {
		got = args
		return 7
	}
	if rc := Run([]string{"jail-keeper", "--plan", "/p"}); rc != 7 || !slices.Equal(got, []string{"--plan", "/p"}) {
		t.Errorf("rc=%d args=%q", rc, got)
	}
	JailKeeper = nil
	if rc := Run([]string{"jail-keeper"}); rc != 2 {
		t.Errorf("an unwired keeper member returned %d, want 2", rc)
	}
}

// TestTheMacosLogMemberIsDispatched: packs/macos-log's manifest spells
// `yolo internal daemon macos-log`, so the name must reach the bridge rather than "unknown
// daemon". Both refuse a bare argv with 2, so the test reads which one answered.
func TestTheMacosLogMemberIsDispatched(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	saved := os.Stderr
	os.Stderr = w
	rc := Run([]string{"macos-log"})
	os.Stderr = saved
	_ = w.Close()
	out, _ := io.ReadAll(r)
	if rc != 2 || !strings.Contains(string(out), "yolo-macos-log: --socket is required") {
		t.Errorf("rc=%d stderr=%q, want the macos-log bridge's own --socket refusal", rc, out)
	}
}

// TestTheGitBrokerMemberIsDispatched: packs/git's manifest spells
// `yolo internal daemon git-broker`, so the name must reach the broker's own flag check
// rather than "unknown daemon".
func TestTheGitBrokerMemberIsDispatched(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	saved := os.Stderr
	os.Stderr = w
	rc := Run([]string{"git-broker"})
	os.Stderr = saved
	_ = w.Close()
	out, _ := io.ReadAll(r)
	if rc != 2 || !strings.Contains(string(out), "git-broker: --socket and --scope-file are required") {
		t.Errorf("rc=%d stderr=%q, want the git-broker's own flag refusal", rc, out)
	}
}

func TestTheCopilotAuthBrokerMemberIsDispatched(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	saved := os.Stderr
	os.Stderr = w
	rc := Run([]string{"copilot-auth-broker"})
	os.Stderr = saved
	_ = w.Close()
	out, _ := io.ReadAll(r)
	if rc != 2 || !strings.Contains(string(out), "yolo-copilot-auth-broker: --socket is required") {
		t.Errorf("rc=%d stderr=%q, want the copilot-auth-broker's own --socket refusal", rc, out)
	}
}

// TestTheHTTPAuthProxyMemberIsDispatched: CoreHTTPAuthProxyHostDaemon spells
// `yolo internal daemon http-auth-proxy`, so the name must reach httpauthproxy.Main
// rather than "unknown daemon".
func TestTheHTTPAuthProxyMemberIsDispatched(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	saved := os.Stderr
	os.Stderr = w
	rc := Run([]string{"http-auth-proxy"})
	os.Stderr = saved
	_ = w.Close()
	out, _ := io.ReadAll(r)
	if rc != 2 || !strings.Contains(string(out), "yolo-http-auth-proxy: --socket and --settings are required") {
		t.Errorf("rc=%d stderr=%q, want http-auth-proxy's own flag refusal", rc, out)
	}
}

func TestTheHTTPAuthProxyAdapterMemberIsDispatched(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	saved := os.Stderr
	os.Stderr = w
	rc := Run([]string{"http-auth-proxy-adapter"})
	os.Stderr = saved
	_ = w.Close()
	out, _ := io.ReadAll(r)
	if rc != 2 || !strings.Contains(string(out), "http-auth-proxy-adapter: --loophole is required") {
		t.Errorf("rc=%d stderr=%q, want http-auth-proxy-adapter's own flag refusal", rc, out)
	}
}
