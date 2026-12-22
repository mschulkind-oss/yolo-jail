package hostcmdcheck

import (
	"strings"
	"testing"

	"github.com/mschulkind-oss/goldfish/pkg/decision"
)

// Refusals print no host-run line, so a human is never handed a paste line that cannot run.
func TestRefusalsCarryNoHostRunLine(t *testing.T) {
	for _, argv := range [][]string{
		{"yolo", "approve", "r-1"},
		{"yolo", "config", "apply"},
		{"yolo", "allow", "journal"},
		{"gh", "auth", "token"},
	} {
		res := Evaluate(line(argv...), jailSnap(), nil)
		if res.HostRunLine != "" {
			t.Errorf("%v: HostRunLine = %q, want empty", argv, res.HostRunLine)
		}
		env := ProjectEnvelope(res)
		if env.Details["host_run_line"] != "" {
			t.Errorf("%v: details.host_run_line = %v, want empty", argv, env.Details["host_run_line"])
		}
	}
}

// Interactive host logins put the bare host-terminal command first.
func TestLoginAdviceIsBareTerminalFirst(t *testing.T) {
	res := Evaluate(line("yolo", "auth", "login", "github"), jailSnap(), nil)
	if res.Decision != "ask" || res.Actor != "human" {
		t.Fatalf("decision=%q actor=%q, want ask/human", res.Decision, res.Actor)
	}
	if len(res.HumanNext) < 2 || res.HumanNext[0].Text != res.HostCommand {
		t.Fatalf("HumanNext = %+v, want the bare host command first", res.HumanNext)
	}
	if errs := decision.Validate(ProjectEnvelope(res)); len(errs) != 0 {
		t.Fatalf("login envelope invalid: %v", errs)
	}
}

// Every projected envelope names its schema.
func TestEnvelopeCarriesSchema(t *testing.T) {
	env := ProjectEnvelope(Evaluate(line("brew", "upgrade"), jailSnap(), nil))
	if env.Details["schema"] != CheckSchema {
		t.Errorf("details.schema = %v, want %s", env.Details["schema"], CheckSchema)
	}
}

// Only whole --force / --no-verify tokens are bypasses; a look-alike flag is kept.
func TestBypassMatchesWholeTokensOnly(t *testing.T) {
	if got, _ := safeNext(Action{Text: "git push --force-with-lease", Kind: "host_run"}); got != "git push --force-with-lease" {
		t.Errorf("--force-with-lease was replaced: %q", got)
	}
	if got, w := safeNext(Action{Text: "git push --force origin", Kind: "host_run"}); w == "" || strings.Contains(got, "--force") {
		t.Errorf("--force not replaced: %q warning=%q", got, w)
	}
}

// The legacy in-jail framing keeps its own head.
func TestRenderHumanRefusalStyleHead(t *testing.T) {
	res := Evaluate(line("brew", "upgrade"), jailSnap(), nil)
	if out := RenderHuman(res, StyleHostRunRefusal); !strings.HasPrefix(out, "yolo host-run:") {
		t.Errorf("refusal head: %s", out)
	}
	if out := RenderHuman(res, StyleHostRunRefusal); strings.Contains(out, "host run line:") {
		t.Errorf("refusal style printed a paste line: %s", out)
	}
}
