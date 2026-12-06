package integration

import (
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
)

// TestScopedBrokerNeverCeilingRefusesOneCellThroughTheRealFront runs the shipped aws pack
// against the fake host aws (the s3 fixture) with a user ceiling that grants the whole `all`
// write table but names one cell in `never`. The put refuses at the front with exit 64 and
// files no request, while the delete in the same table runs under standing authority, so the
// `never` list is read by the launch, applied by the broker and visible to the jail as a
// refusal. The fixture's write counter is the witness that the refused put never reached the
// provider. The test names no clock: every step is a command's exit status.
//
// Blind spots stay explicit: this is a fake host executable on a loopback fixture, so it
// says nothing about a real AWS account, a rootless-only path or the macOS backends (see
// docs/reference/loopback-tls-reachability.md).
func TestScopedBrokerNeverCeilingRefusesOneCellThroughTheRealFront(t *testing.T) {
	fx := newS3BrokerJailTOML(t, `
packs = ["aws"]

[allow.aws]
always = ["read", "all"]
never = ["all.put_objects"]
`)
	script := ghScript(
		"aws s3 ls s3://bkt/team/",                              // A: a read runs
		"printf 'x\\n' | aws s3 cp - s3://bkt/team/refused.txt", // B: never, refused
		"aws s3 rm s3://bkt/team/a.txt",                         // C: same table, not named: runs
		"aws s3 ls s3://bkt/",                                   // D: outside the declared root
	)
	r := runCommand(t, fx.workspace, []string{"run", config.AcceptConfigChangesFlag, "--", "bash", "-lc", script}, fx.opts...)
	t.Logf("launch: rc %d\n%s", r.rc, r.combined())
	for k, want := range map[string]string{"RCA": "0", "RCB": "64", "RCC": "0", "RCD": "64"} {
		if got := kvLine(r.stdout, k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if _, ok := fx.server.Object("bkt", "team/refused.txt"); ok {
		t.Errorf("the put named in never reached the provider")
	}
	if _, ok := fx.server.Object("bkt", "team/a.txt"); ok {
		t.Errorf("the delete the ceiling allows did not run")
	}
	if n := fx.server.Writes(); n != 1 {
		t.Errorf("the fixture saw %d writes, want only the allowed delete", n)
	}
	if strings.Contains(r.combined(), "yolo approve") {
		t.Errorf("a never refusal offered an approval:\n%s", r.combined())
	}
}
