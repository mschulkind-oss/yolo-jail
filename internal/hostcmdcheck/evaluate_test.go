package hostcmdcheck

import (
	"strings"
	"testing"

	"github.com/mschulkind-oss/goldfish/pkg/decision"

	"github.com/mschulkind-oss/yolo-jail/internal/hostrun"
)

func line(argv ...string) hostrun.Line { return hostrun.Line{Argv: argv} }

func jailSnap() CheckSnapshot {
	return CheckSnapshot{
		HostOS: "linux", InJail: true, HostDir: "/home/you/app", HostDirSet: true,
		SnapshotState: "present",
		Catalog: []CatalogEntry{
			{Pack: "journal", Loophole: "journal", Access: "read the host's journal",
				ClientBin: "yolo-journalctl", Platforms: []string{"linux"},
				Hints: []Hint{{Commands: []string{"journalctl"}, Rewrite: RewriteReplaceBin}}},
			{Pack: "macos-log", Loophole: "macos-log", Access: "read the macOS log",
				Platforms: []string{"darwin"},
				Hints:     []Hint{{Commands: []string{"log"}, Subcommands: []string{"show"}, Rewrite: RewriteReplaceBin}}},
			{Pack: "aws", Loophole: "aws-broker", Access: "scoped aws",
				Hints: []Hint{{Commands: []string{"aws"}, Rewrite: RewriteKeepArgv}}},
			{Pack: "aws-auth", Loophole: "aws-auth", Access: "bedrock sso",
				Hints: []Hint{{Commands: []string{"aws"}, Rewrite: RewriteAdvisory, NarrowedNote: "Bedrock only"}}},
		},
	}
}

func TestEvaluateUnmatchedAsksHumanForHostRun(t *testing.T) {
	res := Evaluate(line("brew", "upgrade"), jailSnap(), nil)
	if res.Decision != "ask" || res.Actor != "human" {
		t.Fatalf("unmatched = %s/%s, want ask/human", res.Decision, res.Actor)
	}
	if len(res.HumanNext) != 1 || !strings.HasPrefix(res.HumanNext[0].Text, "yolo host-run -C /home/you/app -- brew upgrade") {
		t.Fatalf("human_next = %#v", res.HumanNext)
	}
}

func TestEvaluateEnabledReadyAllowsInJailCommand(t *testing.T) {
	snap := jailSnap()
	snap.Selected = map[string]bool{"journal": true}
	snap.Live = map[string]bool{"journal": true}
	res := Evaluate(line("journalctl", "-u", "foo"), snap, nil)
	if res.Decision != "allow" || res.Standing != "active" {
		t.Fatalf("got %s/%s", res.Decision, res.Standing)
	}
	if len(res.AgentNext) != 1 || res.AgentNext[0].Text != "yolo-journalctl -u foo" {
		t.Fatalf("agent_next = %#v", res.AgentNext)
	}
}

func TestEvaluateNeedsGrantWhenSelectedButNotGranted(t *testing.T) {
	snap := jailSnap()
	snap.Selected = map[string]bool{"journal": true}
	snap.Live = map[string]bool{"journal": true}
	snap.Grants = map[string]map[string]string{"journal": {"read": "requestable", "read_all": "not_allowed"}}
	res := Evaluate(line("journalctl"), snap, nil)
	if res.Decision != "ask" || res.Standing != "missing" {
		t.Fatalf("got %s/%s", res.Decision, res.Standing)
	}
}

func TestEvaluatePlatformFilterHidesIncompatibleHints(t *testing.T) {
	res := Evaluate(line("log", "show"), jailSnap(), nil)
	for _, m := range res.Matches {
		if m.Loophole == "macos-log" {
			t.Fatalf("darwin-only loophole matched on linux")
		}
	}
}

func TestEvaluateNormalizesSudoAndEnv(t *testing.T) {
	res := Evaluate(line("sudo", "env", "FOO=1", "--", "journalctl"), jailSnap(), nil)
	if !res.HadSudo {
		t.Fatalf("had_sudo not recorded")
	}
	if len(res.Matches) != 1 || res.Matches[0].Loophole != "journal" {
		t.Fatalf("matches = %#v", res.Matches)
	}
}

func TestEvaluateMultiMatchOrdersAdvisoryAfterExecutable(t *testing.T) {
	snap := jailSnap()
	snap.Selected = map[string]bool{"aws-auth": true}
	res := Evaluate(line("aws", "s3", "ls"), snap, nil)
	if len(res.Matches) != 2 {
		t.Fatalf("matches = %d, want 2", len(res.Matches))
	}
	if res.Matches[0].Pack != "aws" || res.Matches[1].Pack != "aws-auth" {
		t.Fatalf("order = %s, %s", res.Matches[0].Pack, res.Matches[1].Pack)
	}
	if res.Decision == "allow" {
		t.Fatalf("advisory-only aws must never allow")
	}
}

func TestEvaluateYoloVerbClasses(t *testing.T) {
	cases := []struct {
		argv     []string
		decision string
		actor    string
	}{
		{[]string{"yolo", "approve", "r-1"}, "deny", "human"},
		{[]string{"yolo", "config", "apply"}, "deny", "human"},
		{[]string{"yolo", "allow", "journal"}, "deny", "human"},
		{[]string{"yolo", "config", "set", "x", "y"}, "allow", "agent"},
		{[]string{"yolo", "config", "set", "--user", "x", "y"}, "ask", "human"},
		{[]string{"yolo", "access", "--json", "github"}, "allow", "agent"},
	}
	for _, c := range cases {
		res := Evaluate(line(c.argv...), jailSnap(), nil)
		if res.Decision != c.decision || res.Actor != c.actor {
			t.Errorf("%v = %s/%s, want %s/%s", c.argv, res.Decision, res.Actor, c.decision, c.actor)
		}
	}
}

func TestEvaluateRefusesGHCredentialPrint(t *testing.T) {
	res := Evaluate(line("gh", "auth", "token"), jailSnap(), nil)
	if res.Decision != "deny" || len(res.AgentNext) == 0 || res.AgentNext[0].Text != "yolo access --json github" {
		t.Fatalf("gh token = %s %#v", res.Decision, res.AgentNext)
	}
}

func TestEvaluateBrokerPredictionUpgradesNeedsGrant(t *testing.T) {
	snap := jailSnap()
	snap.Selected = map[string]bool{"aws-broker": true}
	snap.Live = map[string]bool{"aws-broker": true}
	res := Evaluate(line("aws", "s3", "ls"), snap, &BrokerPrediction{Loophole: "aws-broker", Decision: "allow"})
	if res.Decision != "allow" {
		t.Fatalf("broker allow not honored: %s", res.Decision)
	}
}

func TestProjectedEnvelopesPassGoldfishValidation(t *testing.T) {
	cases := [][]string{
		{"brew", "reinstall", "--force"},
		{"custom-tool", "--no-verify"},
		{"git", "push", "--force"},
		{"yolo", "approve", "--web"},
		{"journalctl", "-u", "x"},
		{"gh", "auth", "token"},
	}
	for _, argv := range cases {
		res := Evaluate(line(argv...), jailSnap(), nil)
		env := ProjectEnvelope(res)
		if errs := decision.Validate(env); len(errs) != 0 {
			t.Errorf("%v: validate: %v", argv, errs)
		}
		if env.SideEffects != "none" {
			t.Errorf("%v: side_effects = %q", argv, env.SideEffects)
		}
	}
}

func TestBypassTokensStrippedFromNextButKeptInDetails(t *testing.T) {
	res := Evaluate(line("brew", "reinstall", "--force"), jailSnap(), nil)
	env := ProjectEnvelope(res)
	for _, s := range env.HumanNext {
		if strings.Contains(s, "--force") {
			t.Fatalf("bypass token leaked into human_next: %q", s)
		}
	}
	if got, _ := env.Details["host_run_line"].(string); !strings.Contains(got, "--force") {
		t.Fatalf("details.host_run_line lost the verbatim command: %q", got)
	}
	if len(env.Details["warnings"].([]string)) == 0 {
		t.Fatalf("no warning for stripped bypass token")
	}
}

func TestHostNonJailAllowsOrdinaryCommand(t *testing.T) {
	snap := jailSnap()
	snap.InJail = false
	res := Evaluate(line("brew", "upgrade"), snap, nil)
	if res.Decision != "allow" {
		t.Fatalf("host caller = %s, want allow", res.Decision)
	}
}

func TestRenderHumanNamesVerbatimCommandAndStyle(t *testing.T) {
	res := Evaluate(line("brew", "upgrade"), jailSnap(), nil)
	out := RenderHuman(res, StyleCheck)
	if !strings.Contains(out, "brew upgrade") || !strings.Contains(out, "yolo host-run") {
		t.Fatalf("render missing command: %s", out)
	}
	if RenderHuman(res, StyleCheck) != out {
		t.Fatalf("render not deterministic")
	}
}
