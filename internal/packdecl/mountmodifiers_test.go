package packdecl

import (
	"strings"
	"testing"
)

// mountmodifiers_test.go pins the m1 contract: `optional` and `same_platform` on `mount`,
// `when_mount` on `env`, their field placement and refusals, their projection through the
// mount and env views, and the skew behavior of the tolerant reader beside them.

func TestMountAndEnvModifiersDecodeFromTOML(t *testing.T) {
	m, probs := DecodeTOML([]byte(`
name = "claude"
description = "seed"

[[mount]]
host = ".claude/plugins/cache"
into = "claude-plugin-seed/cache"
optional = true
same_platform = true

[[env]]
jail_only = true
when_mount = "claude-plugin-seed/cache"
vars = { CLAUDE_CODE_PLUGIN_SEED_DIR = "/ctx/claude-plugin-seed" }
`))
	if len(probs) > 0 {
		t.Fatalf("unexpected problems: %v", probs)
	}
	if len(m.Contributes) != 2 {
		t.Fatalf("got %d contributions, want 2", len(m.Contributes))
	}
	mount, env := m.Contributes[0], m.Contributes[1]
	if !mount.Optional || !mount.SamePlatform {
		t.Errorf("mount lost its modifiers: optional=%v same_platform=%v", mount.Optional, mount.SamePlatform)
	}
	if env.WhenMount != "claude-plugin-seed/cache" || !env.JailOnly {
		t.Errorf("env lost when_mount/jail_only: when_mount=%q jail_only=%v", env.WhenMount, env.JailOnly)
	}
}

// TestModifierFieldPlacement is the table of refusals. Each row is one contribution whose
// authoring problem must name the field; the valid rows must pass with no problem.
func TestModifierFieldPlacement(t *testing.T) {
	cases := []struct {
		name string
		c    Contribution
		want string // substring of the problem; "" for a valid entry
	}{
		{"optional on mount is valid", Contribution{Kind: KindMount, Host: ".x", Into: "x", Optional: true}, ""},
		{"same_platform on mount is valid", Contribution{Kind: KindMount, Host: ".x", Into: "x", SamePlatform: true}, ""},
		{"optional on env", Contribution{Kind: KindEnv, Vars: map[string]string{"A": "1"}, Optional: true}, `does not take "optional"`},
		{"optional on skills", Contribution{Kind: KindSkills, From: "skills", Into: ".claude/skills", Optional: true}, `does not take "optional"`},
		{"optional on reads-host", Contribution{Kind: KindReadsHost, Host: ".x", Optional: true}, `does not take "optional"`},
		{"same_platform on files", Contribution{Kind: KindFiles, From: "f", Into: ".f", SamePlatform: true}, `does not take "same_platform"`},
		{"same_platform on directory", Contribution{Kind: KindDirectory, At: ".d", SamePlatform: true}, `does not take "same_platform"`},
		{"when_mount valid on env", Contribution{Kind: KindEnv, Vars: map[string]string{"A": "1"}, WhenMount: "seed/x.json"}, ""},
		{"when_mount on mount", Contribution{Kind: KindMount, Host: ".x", Into: "x", WhenMount: "x"}, `does not take "when_mount"`},
		{"when_mount on private bin env", Contribution{Kind: KindEnv, Bin: "claude", ServedBy: "d", Vars: map[string]string{"A": "1"}, WhenMount: "x"}, `private program env does not take "when_mount"`},
		{"when_mount absolute", Contribution{Kind: KindEnv, Vars: map[string]string{"A": "1"}, WhenMount: "/ctx/x"}, "must be relative"},
		{"when_mount parent", Contribution{Kind: KindEnv, Vars: map[string]string{"A": "1"}, WhenMount: "a/../b"}, `must not contain ".."`},
		{"when_mount colon", Contribution{Kind: KindEnv, Vars: map[string]string{"A": "1"}, WhenMount: "a:ro"}, `must not contain ":"`},
		{"when_mount dot segment", Contribution{Kind: KindEnv, Vars: map[string]string{"A": "1"}, WhenMount: "./a"}, "clean relative path"},
		{"when_mount trailing slash", Contribution{Kind: KindEnv, Vars: map[string]string{"A": "1"}, WhenMount: "a/"}, "clean relative path"},
		{"when_mount doubled slash", Contribution{Kind: KindEnv, Vars: map[string]string{"A": "1"}, WhenMount: "a//b"}, "clean relative path"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			probs := validateContribution("contributes[0]", tc.c)
			if tc.want == "" {
				if len(probs) > 0 {
					t.Fatalf("valid entry refused: %v", probs)
				}
				return
			}
			joined := strings.Join(probs, "\n")
			if !strings.Contains(joined, tc.want) {
				t.Fatalf("want a problem containing %q, got %v", tc.want, probs)
			}
		})
	}
}

// TestStrictDecodeRefusesModifierCombinations: the same refusals reach an author through
// Decode, the strict reader, and name the field so the fix is obvious.
func TestStrictDecodeRefusesModifierCombinations(t *testing.T) {
	_, probs := Decode([]byte(`{"name":"acme","contributes":[
		{"kind":"skills","from":"skills","into":".acme/skills","optional":true},
		{"kind":"env","vars":{"A":"1"},"when_mount":"a/../b"}]}`))
	joined := strings.Join(probs, "\n")
	for _, want := range []string{`does not take "optional"`, `must not contain ".."`} {
		if !strings.Contains(joined, want) {
			t.Errorf("strict decode missing %q in:\n%s", want, joined)
		}
	}
}

// TestTolerantReaderSkipsUnknownFieldButKeepsSiblings is the mixed old/new case: a mount this
// build does not fully know (a field from a newer yolo) is skipped and named, while the mount
// beside it, which uses only the fields this build knows, keeps its modifiers. An env with a
// when_mount this build knows keeps the field.
func TestTolerantReaderSkipsUnknownFieldButKeepsSiblings(t *testing.T) {
	manifest := []byte(`{"name":"claude","contributes":[
		{"kind":"mount","host":".claude/plugins/cache","into":"claude-plugin-seed/cache","optional":true,"same_platform":true,"future_flag":true},
		{"kind":"mount","host":".claude/plugins/marketplaces","into":"claude-plugin-seed/marketplaces","optional":true,"same_platform":true},
		{"kind":"env","vars":{"CLAUDE_CODE_PLUGIN_SEED_DIR":"/ctx/claude-plugin-seed"},"jail_only":true,"when_mount":"claude-plugin-seed/marketplaces"}]}`)
	m, problems, skipped := DecodeTolerant(manifest)
	if len(problems) > 0 {
		t.Fatalf("tolerant decode reported problems for a valid manifest: %v", problems)
	}
	if joined := strings.Join(skipped, "\n"); !strings.Contains(joined, `unknown field "future_flag"`) {
		t.Errorf("the mount with the unknown field must be skipped and named, got:\n%s", joined)
	}
	mounts := m.HostMountContributions()
	if len(mounts) != 1 {
		t.Fatalf("got %d mounts after skew, want only the sibling (1)", len(mounts))
	}
	if mounts[0].From != ".claude/plugins/marketplaces" || !mounts[0].Optional || !mounts[0].SamePlatform {
		t.Errorf("sibling mount lost its modifiers: %+v", mounts[0])
	}
	envs := m.WhenMountEnvContributions()
	if len(envs) != 1 || envs[0].WhenMount != "claude-plugin-seed/marketplaces" {
		t.Fatalf("when_mount env not kept readable: %+v", envs)
	}
}

// TestDecodeTolerantRefusesInvalidCombinationAsProblem: a known field in an invalid place is a
// problem on the tolerant path too, the same class as jail_only on a wrong kind. It is not
// skew, because this build knows the field and can say it is misplaced.
func TestDecodeTolerantRefusesInvalidCombinationAsProblem(t *testing.T) {
	_, problems, _ := DecodeTolerant([]byte(`{"name":"acme","contributes":[
		{"kind":"files","from":"f","into":".f","same_platform":true}]}`))
	if joined := strings.Join(problems, "\n"); !strings.Contains(joined, `does not take "same_platform"`) {
		t.Errorf("tolerant decode must report the misplaced field, got: %v", problems)
	}
}

// TestHostMountContributionsRetainModifiers pins the projection: from/into and both modifiers
// survive HostMountContributions, and a plain mount keeps the zero modifiers.
func TestHostMountContributionsRetainModifiers(t *testing.T) {
	m, probs := Decode([]byte(`{"name":"acme","contributes":[
		{"kind":"mount","host":".a","into":"a","optional":true,"same_platform":true},
		{"kind":"mount","host":".b","into":"b"}]}`))
	if len(probs) > 0 {
		t.Fatalf("unexpected problems: %v", probs)
	}
	got := m.HostMountContributions()
	if len(got) != 2 {
		t.Fatalf("got %d, want 2", len(got))
	}
	if got[0].From != ".a" || got[0].To != "a" || !got[0].Optional || !got[0].SamePlatform {
		t.Errorf("modified mount: %+v", got[0])
	}
	if got[1].Optional || got[1].SamePlatform {
		t.Errorf("plain mount must carry no modifiers: %+v", got[1])
	}
}

// TestWhenMountEnvProjectionKeepsGateFacts: the env view keeps when_mount beside jail_only, the
// profile gate, and served_by, the facts a fold or a disclosure reads.
func TestWhenMountEnvProjectionKeepsGateFacts(t *testing.T) {
	m, probs := Decode([]byte(`{"name":"acme","contributes":[
		{"kind":"env","vars":{"A":"1"},"jail_only":true,"when_mount":"x/y"},
		{"kind":"env","vars":{"B":"2"},"profile":"bedrock","when_mount":"x/z"},
		{"kind":"env","vars":{"C":"3"}}]}`))
	if len(probs) > 0 {
		t.Fatalf("unexpected problems: %v", probs)
	}
	got := m.WhenMountEnvContributions()
	if len(got) != 2 {
		t.Fatalf("got %d when_mount envs, want 2: %+v", len(got), got)
	}
	if got[0].WhenMount != "x/y" {
		t.Errorf("first when_mount = %q", got[0].WhenMount)
	}
	if got[1].WhenMount != "x/z" || got[1].Profile != "bedrock" {
		t.Errorf("gated when_mount env lost its gate: %+v", got[1])
	}
}

// TestEnvFoldViewsWithholdWhenMount: a when_mount var is in neither plain nor gated fold view
// (either would export it with no delivery fact), and its jail_only/profile facts survive in
// WhenMountEnvContributions in declaration order. A gated jail_only var keeps jail_only in
// GatedEnvContributions.
func TestEnvFoldViewsWithholdWhenMount(t *testing.T) {
	m, probs := Decode([]byte(`{"name":"acme","contributes":[
		{"kind":"env","vars":{"PLAIN":"1"}},
		{"kind":"env","vars":{"UNGATED_SEED":"1"},"when_mount":"x/y","jail_only":true},
		{"kind":"env","vars":{"GATED_SEED":"2"},"profile":"bedrock","when_mount":"x/z"},
		{"kind":"env","vars":{"GATED_JAIL":"3"},"profile":"bedrock","jail_only":true}]}`))
	if len(probs) > 0 {
		t.Fatalf("unexpected problems: %v", probs)
	}
	plain := m.EnvContributions()
	if _, ok := plain["UNGATED_SEED"]; ok {
		t.Errorf("ungated when_mount var folded unconditionally: %v", plain)
	}
	if plain["PLAIN"] != "1" {
		t.Errorf("plain env lost: %v", plain)
	}
	gated := m.GatedEnvContributions()
	if len(gated) != 1 || gated[0].Vars["GATED_JAIL"] != "3" || !gated[0].JailOnly {
		t.Errorf("gated view must hold only the non-when_mount gated entry with jail_only: %+v", gated)
	}
	wm := m.WhenMountEnvContributions()
	if len(wm) != 2 {
		t.Fatalf("got %d when_mount envs, want 2: %+v", len(wm), wm)
	}
	if wm[0].Vars["UNGATED_SEED"] != "1" || wm[0].WhenMount != "x/y" || !wm[0].JailOnly || wm[0].Profile != "" {
		t.Errorf("ungated when_mount entry lost its facts: %+v", wm[0])
	}
	if wm[1].Vars["GATED_SEED"] != "2" || wm[1].Profile != "bedrock" || wm[1].WhenMount != "x/z" {
		t.Errorf("gated when_mount entry lost its facts: %+v", wm[1])
	}
}
