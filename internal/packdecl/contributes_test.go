package packdecl

import (
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// The legacy-shaped projections re-derive the per-field views the read paths
// consume, from a contributes[] manifest.
func TestProjectionsFromContributes(t *testing.T) {
	m := &Manifest{Contributes: []Contribution{
		{Kind: KindProgram, Bin: "claude", Via: "installer", URL: "https://x/i.sh"},
		{Kind: KindSkills, From: "skills", Into: ".claude/skills"},
		{Kind: KindBriefing, From: "briefing/claude.md", Into: ".claude/CLAUDE.md", After: "host:.claude/CLAUDE.md"},
		{Kind: KindState, At: ".claude", Scope: "workspace"},
		{Kind: KindState, At: ".creds", Scope: "machine", Why: "shared creds"},
		{Kind: KindReadsHost, Host: ".claude/settings.json", Into: "host-claude/settings.json"},
		{Kind: KindHook, Hook: "shared_credentials", From: ".claude/.credentials.json", At: ".creds"},
	}}

	if in := m.InstallContributions(); len(in) != 1 || in[0].Kind != "native" ||
		in[0].InstallerURL != "https://x/i.sh" {
		t.Errorf("InstallContributions wrong: %+v", in)
	}
	if hf := m.HostFileContributions(); len(hf) != 1 || hf[0].From != ".claude/settings.json" {
		t.Errorf("HostFileContributions wrong: %+v", hf)
	}
	if wd := m.WritableDirContributions(); len(wd) != 1 || wd[0] != ".claude" {
		t.Errorf("WritableDirContributions wrong: %+v", wd)
	}
	if sd := m.SharedDirContributions(); len(sd) != 1 || sd[0] != ".creds" {
		t.Errorf("SharedDirContributions wrong: %+v", sd)
	}
	if hk := m.HookContributions(); len(hk) != 1 || hk[0].Name != "shared_credentials" {
		t.Errorf("HookContributions wrong: %+v", hk)
	}
	// mounts: skills + briefing (with host overlay reconstructed).
	mounts := m.MountContributions()
	var sawSkills, sawBriefing bool
	for _, mt := range mounts {
		if mt.From == "skills" {
			sawSkills = true
		}
		if mt.From == "briefing/claude.md" && mt.HostOverlay == ".claude/CLAUDE.md" {
			sawBriefing = true
		}
	}
	if !sawSkills || !sawBriefing {
		t.Errorf("MountContributions missing skills/briefing: %+v", mounts)
	}
	// host crossings: reads-host + installer both present.
	if c := hostCrossings(m); len(c) < 2 {
		t.Errorf("the manifest should declare reads-host + installer crossings: %v", c)
	}
}

// hostCrossings enumerates every HOST CROSSING a pack.json can express, as one string each.
//
// IT IS A TEST HELPER AND USED TO BE PRODUCTION CODE: packdecl.Manifest.HostAccessClaims,
// the specific set `yolo pack install` prompted on and the lockfile stored, plus its display
// twin NeedsHostAccess. OQ-TP9 (docs/reference/trust-paths.md, 2026-09-04) deleted the prompt,
// the lockfile record and the launch gate, and with them both functions — a pack's
// declarations are honored whoever shipped it.
//
// The four shapes are still worth pinning HERE, one layer below the disclosure that replaced
// the prompt. packload.FootprintOf is what a user actually reads, and it is where the
// review-worthy flag is asserted (packload/footprint_test.go), but packload imports packdecl
// and not the reverse — so a kind that must cross NOTHING (`provider`, `profile`, `env`,
// `skills`) is checked against the raw declarations, where the question has no dependencies.
func hostCrossings(m *Manifest) []string {
	var out []string
	for _, hf := range m.HostFileContributions() {
		out = append(out, "reads-host "+hf.From)
	}
	for _, mt := range m.HostMountContributions() {
		out = append(out, "mount "+mt.From)
	}
	for _, in := range m.InstallContributions() {
		if in.InstallerURL != "" {
			out = append(out, "installer "+in.InstallerURL)
		}
	}
	for _, c := range m.Contributions() {
		if c.Kind == KindBriefing && strings.HasPrefix(c.After, "host:") {
			out = append(out, "briefing "+strings.TrimPrefix(c.After, "host:"))
		}
	}
	sort.Strings(out)
	return out
}

// contributes[] validates per-kind: an unknown kind, and a missing required field.
func TestValidateContributes(t *testing.T) {
	cases := []struct {
		name string
		c    Contribution
		want string // substring the problem must contain; "" = must be valid
	}{
		{"good program", Contribution{Kind: KindProgram, Bin: "x", Via: "npm", Package: "p"}, ""},
		{"unknown kind", Contribution{Kind: "mcp-server", Bin: "x"}, "unknown kind"},
		// No via is a NEED (OQ-PS11), valid on its own; a recipe field beside it is refused.
		{"program no via with a recipe field", Contribution{Kind: KindProgram, Bin: "x", Package: "x"},
			`a program with no "via" does not take "package"`},
		// `bin` is a bare program name, not a path: a host launch wrapper and a jail lazy
		// launcher are both FILED at filepath.Join(dir, bin), so a bin carrying path
		// structure writes an executable outside the generated dir (the wrap dir is
		// prepended to PATH, and the file it can overwrite is ~/.bashrc). The same guard
		// every other path-bearing field gets, stated for the one field that names a FILE
		// IN a yolo-owned directory rather than a path under a user-owned tree.
		{"program escaping bin", Contribution{Kind: KindProgram, Bin: "../../.bashrc", Via: "npm", Package: "p"},
			"bare program name"},
		{"program absolute bin", Contribution{Kind: KindProgram, Bin: "/bin/sh", Via: "npm", Package: "p"},
			"bare program name"},
		{"program subdir bin", Contribution{Kind: KindProgram, Bin: "tools/claude", Via: "npm", Package: "p"},
			"bare program name"},
		{"program colon bin", Contribution{Kind: KindProgram, Bin: "a:b", Via: "npm", Package: "p"},
			"bare program name"},
		{"requires escaping bin", Contribution{Kind: KindProgram, Bin: "../x"}, "bare program name"},
		{"autonomy escaping launch bin", Contribution{Kind: KindAutonomy,
			Autonomous: &AutonomyPosture{Launch: []AutonomyLaunch{{Bin: "../x"}}}},
			"bare program name"},
		// A content contribution naming neither `into` nor `agents` is a BROADCAST on skills and
		// briefing (docs/reference/pack-system.md#briefing-p2); a DESTINATION (`agent` set) still needs its
		// path. briefingdefaults_test.go pins the same boundary through Decode.
		{"skills broadcast", Contribution{Kind: KindSkills, From: "skills"}, ""},
		{"skills destination no into", Contribution{Kind: KindSkills, Agent: "acme"}, "needs \"into\""},
		// `from` is CONVENTIONAL on skills/briefing and MANDATORY on files. The three
		// live together because the boundary between them is the schema decision, and a
		// regression would move exactly one of these rows.
		{"skills no from", Contribution{Kind: KindSkills, Into: ".acme/skills"}, ""},
		{"briefing no from", Contribution{Kind: KindBriefing, Into: ".acme/A.md"}, ""},
		{"files no from", Contribution{Kind: KindFiles, Into: ".acme/prompts"}, "needs \"from\""},
		// `into` is required of a DESTINATION on all three, and of `files` CONTENT that names no
		// audience — files cannot broadcast, and its refusal says why. Briefing content with
		// neither is the broadcast.
		{"briefing broadcast", Contribution{Kind: KindBriefing, From: "briefing/acme.md"}, ""},
		{"briefing destination no into", Contribution{Kind: KindBriefing, Agent: "acme"}, "needs \"into\""},
		{"files no into", Contribution{Kind: KindFiles, From: "prompts"}, "needs \"into\""},
		{"files no into says why", Contribution{Kind: KindFiles, From: "prompts"}, "cannot broadcast"},
		{"machine state no because", Contribution{Kind: KindState, At: ".x", Scope: "machine"}, "needs a \"because\""},
		{"state escaping path", Contribution{Kind: KindState, At: "../etc"}, "must not contain"},
		{"unknown hook", Contribution{Kind: KindHook, Hook: "nope"}, "unknown hook"},
		{"good mount", Contribution{Kind: KindMount, Host: "datasets/acme", Into: "acme-data"}, ""},
		{"mount no host", Contribution{Kind: KindMount, Into: "acme-data"}, "needs \"host\""},
		{"mount escaping host", Contribution{Kind: KindMount, Host: "../../etc", Into: "x"}, "must not"},
		{"good env", Contribution{Kind: KindEnv, Vars: map[string]string{"ACME_MODE": "fast"}}, ""},
		{"env empty map", Contribution{Kind: KindEnv}, "non-empty \"vars\""},
		{"env empty key", Contribution{Kind: KindEnv, Vars: map[string]string{"": "x"}}, "empty variable name"},
		// `loophole` points at a module dir. `from` is REQUIRED (there is no conventional
		// location to fall back to, and the dir's basename IS the loophole's name), it runs
		// through the same traversal guard every path-bearing field gets, and `into` is
		// refused BY NAME rather than accepted-and-ignored.
		{"good loophole", Contribution{Kind: KindLoophole, From: "loopholes/acme"}, ""},
		{"loophole no from", Contribution{Kind: KindLoophole}, "needs \"from\""},
		{"loophole absolute from", Contribution{Kind: KindLoophole, From: "/etc/loopholes/acme"},
			"must be relative"},
		{"loophole escaping from", Contribution{Kind: KindLoophole, From: "../../etc"},
			"must not contain"},
		{"loophole colon in from", Contribution{Kind: KindLoophole, From: "loopholes/a:b"},
			"must not contain"},
		{"loophole with into", Contribution{Kind: KindLoophole, From: "loopholes/acme", Into: ".acme"},
			"does not take \"into\""},
		// provider: `name` is the identity (required) and a base_url must be an http(s)
		// URL with NO userinfo (a credential in a shipped manifest is a credential handed
		// to everyone who installs it).
		{"good provider", Contribution{Kind: KindProvider, Name: "acme",
			Endpoints:     map[string]ProviderEndpoint{"openai": {BaseURL: "https://api.acme.dev/v4", WireAPI: "openai-chat-completions"}},
			APIKeyEnvName: EnvNames{"ACME_API_KEY"}, Models: map[string]string{"default": "acme-large"}}, ""},
		{"provider no name", Contribution{Kind: KindProvider,
			Endpoints: map[string]ProviderEndpoint{"openai": {BaseURL: "https://api.acme.dev/v4"}}},
			"needs \"name\""},
		{"provider name-only", Contribution{Kind: KindProvider, Name: "acme"}, ""},
		{"provider endpoint no base_url", Contribution{Kind: KindProvider, Name: "acme",
			Endpoints: map[string]ProviderEndpoint{"openai": {WireAPI: "openai-responses"}}},
			"needs a \"base_url\""},
		{"provider non-http scheme", Contribution{Kind: KindProvider, Name: "acme",
			Endpoints: map[string]ProviderEndpoint{"openai": {BaseURL: "ftp://api.acme.dev/v4"}}},
			"must be an http or https URL"},
		{"provider bare-host base_url", Contribution{Kind: KindProvider, Name: "acme",
			Endpoints: map[string]ProviderEndpoint{"openai": {BaseURL: "api.acme.dev/v4"}}},
			"must be an http or https URL"},
		{"provider userinfo base_url", Contribution{Kind: KindProvider, Name: "acme",
			Endpoints: map[string]ProviderEndpoint{"openai": {BaseURL: "https://user:tok@api.acme.dev/v4"}}},
			"must not carry userinfo"},
		// capabilities: the two-kind field. Both AUTHENTICATION SOURCES take it — a
		// provider speaks for itself, a program for the built-in login its CLI uses — and
		// nothing else does, because nothing else names a source for it to describe.
		{"provider with capabilities", Contribution{Kind: KindProvider, Name: "acme",
			Capabilities: []string{"web_search"}}, ""},
		{"program with capabilities", Contribution{Kind: KindProgram, Bin: "acme", Via: "npm",
			Package: "acme-cli", Capabilities: []string{"web_search"}}, ""},
		// An open vocabulary, so an unrecognized NAME is fine; a source that declares it
		// twice is fine too (the reader is a set).
		{"provider unknown capability name", Contribution{Kind: KindProvider, Name: "acme",
			Capabilities: []string{"time_travel"}}, ""},
		{"capabilities on another kind", Contribution{Kind: KindEnv,
			Vars: map[string]string{"A": "b"}, Capabilities: []string{"web_search"}},
			"does not take \"capabilities\""},
		{"empty capability name", Contribution{Kind: KindProvider, Name: "acme",
			Capabilities: []string{"web_search", " "}},
			"capabilities[1]: empty entry"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := &Manifest{Contributes: []Contribution{tc.c}}
			problems := m.validateContributions()
			if tc.want == "" {
				if len(problems) != 0 {
					t.Errorf("expected valid, got %v", problems)
				}
				return
			}
			found := false
			for _, p := range problems {
				if contains(p, tc.want) {
					found = true
				}
			}
			if !found {
				t.Errorf("expected a problem containing %q, got %v", tc.want, problems)
			}
		})
	}
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}
func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// A manifest's HOST CROSSINGS are exactly the four shapes pack.json can express, and no kind
// beside those four contributes one.
//
// It was TestHostAccessClaims, over packdecl.Manifest.HostAccessClaims — the approval set. The
// function is deleted with the approval (OQ-TP9); the enumeration is not, because it is the
// input to the launch disclosure that replaced it, and a shape missing from it is a crossing
// with no reader at all. See hostCrossings for why the helper lives in the test file now.
func TestHostCrossingsAreTheFourShapesPackJSONCanExpress(t *testing.T) {
	m := &Manifest{Contributes: []Contribution{
		{Kind: KindMount, Host: "datasets/acme", Into: "acme-data"},
		{Kind: KindReadsHost, Host: ".config/acme/key"},
		{Kind: KindProgram, Bin: "acme", Via: "installer", URL: "https://acme/i.sh"},
		{Kind: KindBriefing, From: "briefing/acme.md", Into: ".acme/A.md", After: "host:.acme/A.md"},
		{Kind: KindEnv, Vars: map[string]string{"ACME_MODE": "fast"}}, // NOT host access
		{Kind: KindSkills, From: "skills", Into: ".acme/skills"},      // NOT host access
	}}
	got := hostCrossings(m)
	want := []string{
		"briefing .acme/A.md",
		"installer https://acme/i.sh",
		"mount datasets/acme",
		"reads-host .config/acme/key",
	}
	if len(got) != len(want) {
		t.Fatalf("hostCrossings() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("crossing[%d] = %q, want %q", i, got[i], want[i])
		}
	}

	// A pack that reads nothing from the host makes no claims.
	none := &Manifest{Contributes: []Contribution{
		{Kind: KindEnv, Vars: map[string]string{"X": "1"}},
		{Kind: KindSkills, From: "skills", Into: ".x/skills"},
	}}
	if c := hostCrossings(none); len(c) != 0 {
		t.Errorf("a pack reading nothing from the host should cross nothing, got %v", c)
	}

	// A `loophole` contributes NOTHING here, and that absence is the design rather than an
	// omission: its claims live in a manifest.jsonc outside pack.json, so this package —
	// which has no pack root and no internal imports — cannot enumerate them. Producing a
	// bare "loophole acme" here would be WORSE than producing nothing: it is a string that
	// never changes no matter what the daemon becomes, so a reader who checked it once would
	// never see the daemon change under it. The real producer is packload's moduleClaims.
	lp := &Manifest{Contributes: []Contribution{{Kind: KindLoophole, From: "loopholes/acme"}}}
	if c := hostCrossings(lp); len(c) != 0 {
		t.Errorf("packdecl must not emit a loophole crossing (%v) — it cannot read the module "+
			"manifest, so any string it produced would be blind to the daemon it describes", c)
	}
	// What it DOES own is the pointer.
	if got := lp.LoopholeSources(); len(got) != 1 || got[0] != "loopholes/acme" {
		t.Errorf("LoopholeSources() = %v, want the declared module dir", got)
	}
}

// LoopholeSources dedupes a repeated `from` (one module named twice is one loophole) and
// skips a contribution with no `from` (already reported as a validation problem, and there
// is no name to derive from an empty path).
func TestLoopholeSourcesDedupes(t *testing.T) {
	m := &Manifest{Contributes: []Contribution{
		{Kind: KindLoophole, From: "loopholes/a"},
		{Kind: KindLoophole, From: "loopholes/b"},
		{Kind: KindLoophole, From: "loopholes/a"},
		{Kind: KindLoophole}, // invalid; must not yield an empty source
		{Kind: KindSkills, From: "skills", Into: ".x/skills"},
	}}
	got := m.LoopholeSources()
	if len(got) != 2 || got[0] != "loopholes/a" || got[1] != "loopholes/b" {
		t.Errorf("LoopholeSources() = %v, want [loopholes/a loopholes/b] in declaration order", got)
	}
}

// A pack declaring TWO programs gets both, and in declaration order. The accessor used to
// `return` inside its loop, so the second binary was silently dropped in the jail while
// DepRequirements (the host path) reported it — one declaration, two answers. Asserted
// against DepRequirements in the same test, because the asymmetry is the actual defect.
func TestInstallContributionsReturnsEveryProgram(t *testing.T) {
	m := &Manifest{Contributes: []Contribution{
		{Kind: KindProgram, Bin: "shellcheck", Via: "npm", Package: "shellcheck-bin"},
		{Kind: KindSkills, From: "skills", Into: ".x/skills"}, // interleaved, must not confuse the walk
		{Kind: KindProgram, Bin: "shfmt", Via: "installer", URL: "https://x/shfmt.sh"},
	}}
	got := m.InstallContributions()
	if len(got) != 2 {
		t.Fatalf("InstallContributions = %d (%+v), want 2 — a pack needing two tools is "+
			"ordinary (shellcheck+shfmt, jq+yq); `program` is exclusive by BIN, not per pack", len(got), got)
	}
	if got[0].Bin != "shellcheck" || got[0].Kind != "npm" || got[0].Package != "shellcheck-bin" {
		t.Errorf("first install wrong: %+v", got[0])
	}
	if got[1].Bin != "shfmt" || got[1].Kind != "native" || got[1].InstallerURL != "https://x/shfmt.sh" {
		t.Errorf("second install wrong: %+v", got[1])
	}
	// The jail projection and the host projection must agree on how many programs exist.
	if n := len(m.DepRequirements()); n != len(got) {
		t.Errorf("DepRequirements returned %d but InstallContributions %d — the host and "+
			"jail paths must see the same set of programs", n, len(got))
	}
}

// A need (a `program` with no `via`) asserts presence: it feeds the host dep probe exactly as a
// recipe does (DepRequirements folds both in) but generates no install of any kind, so it
// carries no SelfInstall and is the only shape RequiredBins reports.
func TestANeedAssertsPresenceAndInstallsNothing(t *testing.T) {
	m, probs := Decode([]byte(`{"name":"x","contributes":[
	  {"kind":"program","bin":"fzf","install_hints":{"brew":"fzf","apt":"fzf"}},
	  {"kind":"program","bin":"claude","via":"installer","url":"https://claude.ai/install.sh"}]}`))
	if len(probs) != 0 {
		t.Fatalf("a need should decode cleanly, got: %v", probs)
	}

	// Both kinds reach the HOST probe: below jail there is no image, so "must exist" and
	// "yolo would install this" are the same question about the host.
	deps := m.DepRequirements()
	if len(deps) != 2 {
		t.Fatalf("DepRequirements = %d (%+v), want 2 (program + requires)", len(deps), deps)
	}
	byBin := map[string]DepRequirement{}
	for _, d := range deps {
		byBin[d.Bin] = d
	}
	if byBin["fzf"].Hints["brew"] != "fzf" {
		t.Errorf("a requires' install_hints must reach the host probe: %+v", byBin["fzf"])
	}
	if byBin["fzf"].SelfInstall != "" {
		t.Errorf("a requires installs NOTHING, so it has no self-install command: %q",
			byBin["fzf"].SelfInstall)
	}
	// The program's own installer is derived from the fields it already declares — no new
	// schema, which is the whole point of item #6.
	if got := byBin["claude"].SelfInstall; got != InstallerRemedy("https://claude.ai/install.sh") {
		t.Errorf("a program via installer should derive its own installer remedy, got %q", got)
	}
	if byBin["claude"].SelfInstallVia != "installer" || byBin["fzf"].SelfInstallVia != "" {
		t.Errorf("SelfInstallVia must name the via the remedy came from, and nothing for a "+
			"requires: %q, %q", byBin["claude"].SelfInstallVia, byBin["fzf"].SelfInstallVia)
	}

	// The JAIL asserts only `requires`: a `program` bin being absent is normal, since its
	// launcher installs it on first use.
	req := m.RequiredBins()
	if len(req) != 1 || req[0].Bin != "fzf" {
		t.Errorf("RequiredBins should be the requires set only, got %+v", req)
	}

	// And it generates no launcher, because there is no install to project.
	if in := m.InstallContributions(); len(in) != 1 || in[0].Bin != "claude" {
		t.Errorf("a requires must not appear as an install: %+v", in)
	}
}

// An npm program derives `npm install -g <package>`; a via-less or package-less program
// derives nothing rather than a half-command.
func TestSelfInstallCommandDerivation(t *testing.T) {
	cases := []struct {
		name string
		c    Contribution
		want string
	}{
		{"npm", Contribution{Kind: KindProgram, Bin: "x", Via: "npm", Package: "@o/x"},
			"npm install -g @o/x"},
		// PS-D4: download, check, run, never a pipe into sh. Spelled out once, here, so the
		// command the prompt prints is pinned byte for byte.
		{"installer", Contribution{Kind: KindProgram, Bin: "x", Via: "installer", URL: "https://h/i.sh"},
			`(f=$(mktemp) && trap 'rm -f "$f"' EXIT && curl -fsSL https://h/i.sh -o "$f" && ` +
				`yolo internal installer-check https://h/i.sh "$f" && bash "$f" </dev/null)`},
		{"npm with no package", Contribution{Kind: KindProgram, Bin: "x", Via: "npm"}, ""},
		{"installer with no url", Contribution{Kind: KindProgram, Bin: "x", Via: "installer"}, ""},
		{"requires", Contribution{Kind: KindProgram, Bin: "x"}, ""},
	}
	for _, tc := range cases {
		if got := selfInstallCommand(tc.c); got != tc.want {
			t.Errorf("%s: selfInstallCommand = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// The installer remedy RUNS as its spelling says (PS-D4), with a fake curl and a fake yolo on
// PATH: a script body reaches `bash` with a /dev/null stdin, a body the check refuses never does
// and the command fails, and the temp file is gone either way. A URL carrying shell syntax stays
// one word. Nothing here reaches a network.
func TestTheInstallerRemedyDownloadsChecksThenRuns(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	for _, tc := range []struct {
		name, check string
		wantRun     bool
	}{
		{"a script", "exit 0", true},
		{"a refused body", "echo REFUSED >&2; exit 1", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			log := filepath.Join(dir, "log")
			qlog := shquote.Quote(log) // one shell word in the fakes, wherever the temp dir is
			for name, body := range map[string]string{
				// curl writes an installer that reports whether it has input, and where it ran.
				"curl": "#!/bin/sh\necho \"curl $*\" >> " + qlog + "\nout=\nwhile [ $# -gt 0 ]; do " +
					"[ \"$1\" = -o ] && out=$2; shift; done\necho \"temp=$out\" >> " + qlog + "\n" +
					"printf '#!/bin/sh\\nif read -r x; then echo RAN-WITH-INPUT; else echo RAN-NO-INPUT; fi\\n' > \"$out\"\n",
				"yolo": "#!/bin/sh\necho \"yolo $1 $2 $3 $4-is-file:$([ -f \"$4\" ] && echo yes)\" >> " + qlog +
					"\n" + tc.check + "\n",
			} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			url := "https://h/i.sh?a=1;echo INJECTED"
			cmd := exec.Command("sh", "-c", InstallerRemedy(url))
			cmd.Env = []string{"PATH=" + dir + ":/bin:/usr/bin", "TMPDIR=" + dir}
			cmd.Stdin = strings.NewReader("y\n")
			out, err := cmd.CombinedOutput()
			if tc.wantRun != (err == nil) {
				t.Errorf("err = %v, want success %v:\n%s", err, tc.wantRun, out)
			}
			if got := strings.Contains(string(out), "RAN-NO-INPUT"); got != tc.wantRun {
				t.Errorf("the installer ran = %v, want %v, and with no input:\n%s", got, tc.wantRun, out)
			}
			if strings.Contains(string(out), "RAN-WITH-INPUT") || strings.Contains(string(out), "INJECTED") {
				t.Errorf("the installer read the caller's stdin, or the URL was split:\n%s", out)
			}
			calls, _ := os.ReadFile(log)
			if !strings.Contains(string(calls), "curl -fsSL "+url+" -o ") ||
				!strings.Contains(string(calls), "yolo internal "+InstallerCheckVerb+" "+url+" ") ||
				!strings.Contains(string(calls), "-is-file:yes") {
				t.Errorf("the download or the check did not run as spelled:\n%s", calls)
			}
			_, temp, found := strings.Cut(string(calls), "temp=")
			temp, _, _ = strings.Cut(temp, "\n")
			if !found || temp == "" {
				t.Fatalf("curl was handed no -o file:\n%s", calls)
			}
			if _, err := os.Stat(temp); !os.IsNotExist(err) {
				t.Errorf("the temp file %s outlived the command: %v", temp, err)
			}
		})
	}
}

// The installer remedy runs the vendor's script with BASH, as the jail's launcher does
// (_run_installer), and not with whatever `sh` is. GitHub's copilot installer is a bash script
// whose line 40 is a bash array, and on a host whose /bin/sh is dash (Debian, Ubuntu) `sh "$f"`
// stopped there with `Syntax error: "(" unexpected` and installed nothing. The `sh` on this PATH
// stands for dash: it runs the remedy's own POSIX command line, as the dependency gate's
// `sh -c` does, and refuses a script with a bash array, as dash does. The remedy is the one the
// dependency probe reads, taken from DepRequirements, so a call site dropping InstallerRemedy
// fails here too.
func TestTheInstallerRemedyRunsABashOnlyInstallerWhereShIsNotBash(t *testing.T) {
	realSh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	bashDir := ""
	for _, d := range []string{"/bin", "/usr/bin"} {
		if _, err := os.Stat(filepath.Join(d, "bash")); err == nil {
			bashDir = d
			break
		}
	}
	if bashDir == "" {
		t.Skip("no bash in /bin or /usr/bin")
	}
	dir := t.TempDir()
	for name, body := range map[string]string{
		// dash: the command line runs, a bash array does not.
		"sh": "#!" + realSh + "\nif [ \"$1\" != -c ] && [ -f \"$1\" ]; then\n" +
			"  case \"$(cat \"$1\")\" in *'=()'*) echo \"$1: 40: Syntax error: \\\"(\\\" unexpected\" >&2; exit 2;; esac\n" +
			"fi\nexec " + shquote.Quote(realSh) + " \"$@\"\n",
		// GitHub's installer, in the one respect that matters here: line 40 is `CURL_AUTH=()`.
		"curl": "#!" + realSh + "\nout=\nwhile [ $# -gt 0 ]; do [ \"$1\" = -o ] && out=$2; shift; done\n" +
			"printf '#!/usr/bin/env bash\\nCURL_AUTH=()\\nCURL_AUTH+=(-H x)\\necho INSTALLED-${#CURL_AUTH[@]}\\n' > \"$out\"\n",
		"yolo": "#!" + realSh + "\nexit 0\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	m := &Manifest{Contributes: []Contribution{
		{Kind: KindProgram, Bin: "copilot", Via: "installer", URL: "https://gh.io/copilot-install"},
	}}
	reqs := m.DepRequirements()
	if len(reqs) != 1 || reqs[0].SelfInstall == "" {
		t.Fatalf("DepRequirements = %+v, want one requirement with a remedy", reqs)
	}
	cmd := exec.Command(filepath.Join(dir, "sh"), "-c", reqs[0].SelfInstall)
	cmd.Env = []string{"PATH=" + dir + ":" + bashDir + ":/bin:/usr/bin", "TMPDIR=" + dir}
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "INSTALLED-2") {
		t.Errorf("a bash-only installer did not run where sh is dash (err = %v):\n%s", err, out)
	}
}

// A `requires` carrying a program's install fields is the author confusing the two kinds,
// and it is silent otherwise — the fields are simply never read, so the tool never installs
// and nothing says why. Loud instead.
func TestANeedRejectsProgramInstallFields(t *testing.T) {
	_, probs := Decode([]byte(`{"name":"x","contributes":[
	  {"kind":"program","bin":"fzf","package":"fzf","url":"https://x"}]}`))
	joined := strings.Join(probs, "\n")
	for _, want := range []string{`does not take "package"`, `does not take "url"`} {
		if !strings.Contains(joined, want) {
			t.Errorf("problems should name the misplaced field (%s):\n%s", want, joined)
		}
	}
	if !strings.Contains(joined, `Add a "via"`) {
		t.Errorf("the diagnostic should name the fix that makes it install:\n%s", joined)
	}

	// And `bin` is still required.
	_, noBin := Decode([]byte(`{"name":"x","contributes":[{"kind":"program"}]}`))
	if !strings.Contains(strings.Join(noBin, "\n"), `needs "bin"`) {
		t.Errorf("a requires with no bin must be a problem: %v", noBin)
	}
}

// install_hints parses on a program contribution and DepRequirements projects it.
func TestDepRequirementsFromInstallHints(t *testing.T) {
	m := &Manifest{Contributes: []Contribution{
		{Kind: KindProgram, Bin: "psql", Via: "npm", Package: "x",
			InstallHints: map[string]string{"brew": "postgresql@16", "apt": "postgresql-16"}},
		{Kind: KindProgram, Bin: "nohints", Via: "npm", Package: "y"},
		{Kind: KindSkills, From: "skills", Into: ".x/skills"}, // not a program
	}}
	got := m.DepRequirements()
	if len(got) != 2 {
		t.Fatalf("DepRequirements = %d, want 2 (one per program with a bin)", len(got))
	}
	byBin := map[string]DepRequirement{}
	for _, d := range got {
		byBin[d.Bin] = d
	}
	if byBin["psql"].Hints["brew"] != "postgresql@16" {
		t.Errorf("psql brew hint wrong: %+v", byBin["psql"])
	}
	if len(byBin["nohints"].Hints) != 0 {
		t.Errorf("a program with no install_hints should have empty Hints: %+v", byBin["nohints"])
	}
}

// install_hints round-trips through strict Decode (DisallowUnknownFields).
func TestInstallHintsDecodes(t *testing.T) {
	m, probs := Decode([]byte(`{"name":"x","contributes":[
	  {"kind":"program","bin":"psql","via":"npm","package":"p","install_hints":{"brew":"postgresql@16"}}]}`))
	if len(probs) != 0 {
		t.Fatalf("install_hints should decode cleanly, got: %v", probs)
	}
	d := m.DepRequirements()
	if len(d) != 1 || d[0].Hints["brew"] != "postgresql@16" {
		t.Errorf("decoded install_hints wrong: %+v", d)
	}
}

// An autonomy contribution decodes both postures through strict Decode, and PostureFor
// selects by the policy bit (§4.2). A pack that is permissive by default (pi-like) may
// leave autonomous empty and only carry a guarded block.
func TestAutonomyDecodesAndSelects(t *testing.T) {
	m, probs := Decode([]byte(`{"name":"claude","contributes":[
	  {"kind":"autonomy",
	   "autonomous":{"config":[{"agent":"claude","name":"settings","managed":{"skipDangerousModePermissionPrompt":true}}],
	                 "launch":[{"bin":"claude","flags":["--dangerously-skip-permissions"]}]},
	   "guarded":{"config":[{"agent":"claude","name":"settings","managed":{"skipDangerousModePermissionPrompt":false}}]}}]}`))
	if len(probs) != 0 {
		t.Fatalf("autonomy should decode cleanly, got: %v", probs)
	}
	ac := m.AutonomyContributions()
	if ac == nil || ac.Autonomous == nil || ac.Guarded == nil {
		t.Fatalf("both postures should decode: %+v", ac)
	}
	// autonomy ON selects the autonomous posture (with the launch flag); OFF selects guarded.
	on := m.PostureFor(true)
	if on == nil || len(on.Launch) != 1 || on.Launch[0].Flags[0] != "--dangerously-skip-permissions" {
		t.Errorf("PostureFor(true) should be the autonomous posture with the launch flag: %+v", on)
	}
	off := m.PostureFor(false)
	if off == nil || len(off.Launch) != 0 {
		t.Errorf("PostureFor(false) should be the guarded posture (no bypass launch flag): %+v", off)
	}
}

// ConfigOverlayContributions keeps each overlay's TARGET with its BODY, in declaration
// order — which is the fold order, so it must not be normalized.
//
// It is deliberately not folded into SurfaceContributions' one concatenated array: a config
// contribution declares a surface (so several are just a longer list), while an overlay
// names someone else's, and the two halves are only meaningful together.
func TestConfigOverlayContributions(t *testing.T) {
	m, probs := Decode([]byte(`{"name":"house-rules","contributes":[
	  {"kind":"config-overlay","surface":"claude/settings","config":{"managed":{"a":1}}},
	  {"kind":"config-overlay","surface":"codex/config","config":{"managed":{"b":2}}},
	  {"kind":"config","config":[{"agent":"house","name":"own","codec":"json","path":"~/x.json"}]}]}`))
	if len(probs) != 0 {
		t.Fatalf("config-overlay should decode cleanly, got: %v", probs)
	}
	got := m.ConfigOverlayContributions()
	if len(got) != 2 {
		t.Fatalf("want 2 overlays (the `config` contribution is not one), got %d: %+v", len(got), got)
	}
	if got[0].Surface != "claude/settings" || got[1].Surface != "codex/config" {
		t.Errorf("declaration order lost (it IS the fold order): %+v", got)
	}
	if !contains(string(got[0].Config), `"a":1`) {
		t.Errorf("the overlay body did not travel with its target: %s", got[0].Config)
	}
	// The pack's OWN config surface is unaffected by the overlay accessor.
	if s := m.SurfaceContributions(); !contains(string(s), "house") {
		t.Errorf("SurfaceContributions lost the pack's own surface: %s", s)
	}
	// A pack with no overlays gets none.
	none := &Manifest{Contributes: []Contribution{{Kind: KindEnv, Vars: map[string]string{"X": "1"}}}}
	if c := none.ConfigOverlayContributions(); len(c) != 0 {
		t.Errorf("a pack declaring no overlay should have none, got %+v", c)
	}
}

// config-overlay validation: both `surface` and a `config` body are required, because
// either alone is a declaration that can never take effect.
func TestConfigOverlayValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		c    Contribution
		want string
	}{
		{"no surface", Contribution{Kind: KindConfigOverlay, Raw: []byte(`{"managed":{"a":1}}`)},
			"needs \"surface\""},
		{"no body", Contribution{Kind: KindConfigOverlay, Surface: "claude/settings"},
			"needs a \"config\" body"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &Manifest{Contributes: []Contribution{tc.c}}
			joined := ""
			for _, p := range m.validateContributions() {
				joined += p + "\n"
			}
			if !contains(joined, tc.want) {
				t.Errorf("expected a problem containing %q, got %q", tc.want, joined)
			}
		})
	}
}

// A `skills` contribution with no `from` must both VALIDATE and RESOLVE — through the
// authoring boundary (Decode, strict) rather than validateContributions alone, because that
// is the door a pack author actually knocks on.
//
// The resolution half is the point: a schema that accepts an omitted `from` and then
// resolves it to "" would be worse than requiring it, since "" reads as the pack ROOT at
// every call site that joins it onto p.Root — the whole tree delivered as skills instead of
// a clear validation error.
func TestSkillsFromIsOptionalAndDefaults(t *testing.T) {
	m, probs := Decode([]byte(`{"name":"acme","contributes":[
	  {"kind":"skills","into":".acme/skills"}]}`))
	if len(probs) != 0 {
		t.Fatalf("omitting `from` on skills must validate, got %v", probs)
	}
	c := m.Contributions()[0]
	if got := c.SkillsSource(); got != DefaultSkillsDir {
		t.Errorf("SkillsSource() = %q, want %q — an omitted `from` must resolve to the "+
			"convention, never to the empty pack root", got, DefaultSkillsDir)
	}
	if got := m.SkillsSources(); len(got) != 1 || got[0] != DefaultSkillsDir {
		t.Errorf("SkillsSources() = %v, want [%q]", got, DefaultSkillsDir)
	}
	// A DECLARED source still wins — the default must not have flattened the field.
	m, probs = Decode([]byte(`{"name":"acme","contributes":[
	  {"kind":"skills","from":"my-skills","into":".acme/skills"}]}`))
	if len(probs) != 0 {
		t.Fatalf("declared `from` must still validate, got %v", probs)
	}
	if got := m.Contributions()[0].SkillsSource(); got != "my-skills" {
		t.Errorf("SkillsSource() = %q, want %q", got, "my-skills")
	}
}

// Same pair for `briefing`: an omitted `from` validates, and names the convention's REMAINDER
// (SourceKey "") rather than a file — so it can never compare equal to a declared path — while a
// declared `from` is the one source it names, cleaned (R4). The convention is the briefing/
// DIRECTORY (OQ-PB1); AGENTS.md is no part of it (P1), and briefingdefaults_test.go pins the
// refusal of that name as a source.
func TestBriefingFromIsOptionalAndDefaults(t *testing.T) {
	m, probs := Decode([]byte(`{"name":"acme","contributes":[
	  {"kind":"briefing","into":".acme/A.md","after":"host:.acme/A.md"}]}`))
	if len(probs) != 0 {
		t.Fatalf("omitting `from` on briefing must validate, got %v", probs)
	}
	if got := m.Contributions()[0].SourceKey(); got != "" {
		t.Errorf("SourceKey() = %q, want \"\" — an omitted `from` names the remainder of %s/, "+
			"not a path", got, DefaultBriefingDir)
	}
	m, probs = Decode([]byte(`{"name":"acme","contributes":[
	  {"kind":"briefing","from":"./prose/BRIEF.md","into":".acme/A.md"}]}`))
	if len(probs) != 0 {
		t.Fatalf("declared `from` must still validate, got %v", probs)
	}
	if got := m.Contributions()[0].SourceKey(); got != "prose/BRIEF.md" {
		t.Errorf("SourceKey() = %q, want the cleaned declared path %q", got, "prose/BRIEF.md")
	}
	if DefaultBriefingDir != "briefing" {
		t.Errorf("DefaultBriefingDir = %q, want \"briefing\" (OQ-PB1)", DefaultBriefingDir)
	}
}

// `files` KEEPS `from` required, and this is the row that must not follow the other two.
// The kind is CombineExclusive over an ARBITRARY path — there is no conventional location
// for an opaque tree, so the declaration is the only thing that can name it, and defaulting
// would mean claiming the pack root. Asserted at the authoring boundary because that is
// where the author gets told.
func TestFilesFromStaysRequired(t *testing.T) {
	_, probs := Decode([]byte(`{"name":"acme","contributes":[
	  {"kind":"files","into":".acme/prompts"}]}`))
	joined := strings.Join(probs, "; ")
	if !contains(joined, `needs "from"`) {
		t.Errorf("omitting `from` on files must be a validation error, got %q", joined)
	}
	// And the combine rule that is the reason: if this ever stops being exclusive
	// ownership of an arbitrary path, revisit whether the field is still mandatory.
	if fp, ok := FootprintOf(KindFiles); !ok || fp.Combine != CombineExclusive {
		t.Errorf("files combine = %v, want %v — the premise of the required `from`",
			fp.Combine, CombineExclusive)
	}
}

// autonomy validation: at least one posture, and a launch entry needs a bin.
func TestAutonomyValidation(t *testing.T) {
	_, probs := Decode([]byte(`{"name":"x","contributes":[{"kind":"autonomy"}]}`))
	if len(probs) == 0 {
		t.Error("an autonomy contribution with neither posture should be a validation error")
	}
	_, probs = Decode([]byte(`{"name":"x","contributes":[
	  {"kind":"autonomy","autonomous":{"launch":[{"flags":["--x"]}]}}]}`))
	if len(probs) == 0 {
		t.Error("an autonomy launch entry with no bin should be a validation error")
	}
}

// A provider contribution decodes through strict Decode and reads back through the
// accessor, keeping each provider SEPARATE — the kind is exclusive per NAME, so a pack
// shipping two providers is two declarations and nothing may fold them into one.
func TestProviderDecodesIntoDistinctProviders(t *testing.T) {
	m, probs := Decode([]byte(`{"name":"acme","contributes":[
	  {"kind":"provider","name":"acme",
	   "endpoints":{"openai":{"base_url":"https://api.acme.dev/v4","wire_api":"openai-chat-completions"},
	                "anthropic":{"base_url":"https://api.acme.dev/anthropic"}},
	   "api_key_env_name":"ACME_API_KEY",
	   "region":"eu-central-1",
	   "models":{"default":"acme-large","fast":"acme-small"}},
	  {"kind":"provider","name":"acme-alt",
	   "endpoints":{"openai":{"base_url":"https://alt.acme.dev/v4"}}}]}`))
	if len(probs) != 0 {
		t.Fatalf("providers should decode cleanly, got: %v", probs)
	}
	got := m.Providers()
	if len(got) != 2 {
		t.Fatalf("want 2 providers (the exclusivity is per NAME, not per pack), got %d: %+v", len(got), got)
	}
	zai := got[0]
	if zai.Name != "acme" || zai.APIKeyEnvName.KeyPointer() != "ACME_API_KEY" {
		t.Errorf("name/credential pointer lost: %+v", zai)
	}
	if zai.Region != "eu-central-1" {
		t.Errorf("region lost: %+v", zai)
	}
	if len(zai.Endpoints) != 2 || zai.Endpoints["openai"].BaseURL != "https://api.acme.dev/v4" ||
		zai.Endpoints["openai"].WireAPI != "openai-chat-completions" ||
		zai.Endpoints["anthropic"].BaseURL != "https://api.acme.dev/anthropic" {
		t.Errorf("endpoints lost or reordered: %+v", zai.Endpoints)
	}
	if zai.Models["fast"] != "acme-small" {
		t.Errorf("model aliases lost: %+v", zai.Models)
	}
	if got[1].Name != "acme-alt" || len(got[1].Endpoints) != 1 {
		t.Errorf("the second provider is not its own declaration: %+v", got[1])
	}
	// A pack with no provider gets none — the nil-ness the composition keys off.
	none := &Manifest{Contributes: []Contribution{{Kind: KindEnv, Vars: map[string]string{"X": "1"}}}}
	if got := none.Providers(); len(got) != 0 {
		t.Errorf("a pack declaring no provider should have none, got %+v", got)
	}
}

// One provider NAME declared twice by one pack is refused: the composed providers table
// is keyed by name, so the second declaration would silently replace the first while the
// footprint showed two healthy claims.
//
// AUTHORING-TIME only (validateContributions runs on the strict path); DecodeTolerant
// validates entries one at a time and cannot see siblings, which is the same
// authoring/jail line retiredFieldProblems draws.
func TestProviderNameDeclaredTwiceByOnePackIsRefused(t *testing.T) {
	_, probs := Decode([]byte(`{"name":"acme","contributes":[
	  {"kind":"provider","name":"acme","endpoints":{"openai":{"base_url":"https://a.example/v4"}}},
	  {"kind":"provider","name":"acme","endpoints":{"openai":{"base_url":"https://b.example/v4"}}}]}`))
	joined := strings.Join(probs, "; ")
	if !contains(joined, `provider "acme" is declared again`) {
		t.Errorf("a duplicate provider name must be refused with the first index named, got %q", joined)
	}
	// Two DIFFERENT names are the ordinary multi-provider pack, not a collision.
	_, probs = Decode([]byte(`{"name":"acme","contributes":[
	  {"kind":"provider","name":"acme","endpoints":{"openai":{"base_url":"https://a.example/v4"}}},
	  {"kind":"provider","name":"other","endpoints":{"openai":{"base_url":"https://b.example/v4"}}}]}`))
	if len(probs) != 0 {
		t.Errorf("two distinct provider names should validate, got %v", probs)
	}
}

// A provider ships SERVICE facts only. It must never read the host: nothing here is
// machine-local except the credential, and the credential is a NAME the user hydrates.
func TestProviderMakesNoHostCrossing(t *testing.T) {
	m := &Manifest{Contributes: []Contribution{{Kind: KindProvider, Name: "acme",
		Endpoints:     map[string]ProviderEndpoint{"openai": {BaseURL: "https://api.acme.dev/v4"}},
		APIKeyEnvName: EnvNames{"ACME_API_KEY"}}}}
	if c := hostCrossings(m); len(c) != 0 {
		t.Errorf("a provider reads nothing from the host, got %v", c)
	}
}

// Same refusal, manifest side: a kind:"profile" name carrying "=" is unspellable on
// the launch flags (the -p/--profile value grammar dispatches on it).
func TestProfileNameRefusesThePairSeparator(t *testing.T) {
	c := Contribution{Kind: KindProfile, Name: "claude=zai", Provider: "zai"}
	problems := validateContribution("test", c)
	found := false
	for _, p := range problems {
		if strings.Contains(p, "must not contain '='") {
			found = true
		}
	}
	if !found {
		t.Fatalf("problems = %v, want the = refusal", problems)
	}
}

func TestHasProviderConsumerSurface(t *testing.T) {
	cases := []struct {
		name     string
		manifest *Manifest
		bin      string
		want     bool
	}{
		{name: "nil manifest", manifest: nil, bin: "claude", want: false},
		{name: "empty bin", manifest: &Manifest{}, bin: "", want: false},
		{name: "non-LLM utility program", manifest: &Manifest{Contributes: []Contribution{
			{Kind: KindProgram, Bin: "tillr", Via: "npm", Package: "tillr"},
		}}, bin: "tillr", want: false},
		{name: "missing bin", manifest: &Manifest{Contributes: []Contribution{
			{Kind: KindProgram, Bin: "claude", Via: "npm", Package: "claude", Protocols: []string{"anthropic"}},
		}}, bin: "other", want: false},
		{name: "protocols", manifest: &Manifest{Contributes: []Contribution{
			{Kind: KindProgram, Bin: "claude", Via: "npm", Package: "claude", Protocols: []string{"anthropic"}},
		}}, bin: "claude", want: true},
		{name: "built_in_providers", manifest: &Manifest{Contributes: []Contribution{
			{Kind: KindProgram, Bin: "pi", Via: "npm", Package: "pi", BuiltInProviders: &BuiltInProviders{Names: []string{"openai"}}},
		}}, bin: "pi", want: true},
		{name: "platform_switches", manifest: &Manifest{Contributes: []Contribution{
			{Kind: KindProgram, Bin: "claude", Via: "npm", Package: "claude", PlatformSwitches: []PlatformSwitch{{Platform: "aws-bedrock", Surface: "claude/settings", Pointer: "/env/CLAUDE_CODE_USE_BEDROCK"}}},
		}}, bin: "claude", want: true},
		{name: "provider_sets", manifest: &Manifest{Contributes: []Contribution{
			{Kind: KindProgram, Bin: "pi", Via: "npm", Package: "pi", ProviderSets: true},
		}}, bin: "pi", want: true},
		{name: "needs_model_list", manifest: &Manifest{Contributes: []Contribution{
			{Kind: KindProgram, Bin: "copilot", Via: "npm", Package: "copilot", NeedsModelList: []string{"aws-bedrock"}},
		}}, bin: "copilot", want: true},
		{name: "reads_shared_models", manifest: &Manifest{Contributes: []Contribution{
			{Kind: KindProgram, Bin: "pi", Via: "npm", Package: "pi", ReadsSharedModels: true},
		}}, bin: "pi", want: true},
		{name: "launch_selection", manifest: &Manifest{Contributes: []Contribution{
			{Kind: KindProgram, Bin: "codex", Via: "npm", Package: "codex", LaunchSelection: &LaunchSelection{Surface: ".codex/config.toml"}},
		}}, bin: "codex", want: true},
		{name: "model_menu", manifest: &Manifest{Contributes: []Contribution{
			{Kind: KindProgram, Bin: "codex", Via: "npm", Package: "codex", ModelMenu: &ModelMenu{Into: ".codex/menu.json"}},
		}}, bin: "codex", want: true},
		{name: "provider_env", manifest: &Manifest{
			Contributes:      []Contribution{{Kind: KindProgram, Bin: "claude", Via: "npm", Package: "claude"}},
			ProviderEnvByBin: map[string]ProviderEnvSource{"claude": {Surface: "claude/settings", Pointer: "/env"}},
		}, bin: "claude", want: true},
		{name: "provider_keys", manifest: &Manifest{
			Contributes:       []Contribution{{Kind: KindProgram, Bin: "claude", Via: "npm", Package: "claude"}},
			ProviderKeysByBin: map[string][]ProviderKey{"claude": {{Surface: "claude/settings", Pointer: "/model"}}},
		}, bin: "claude", want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.manifest.HasProviderConsumerSurface(tc.bin); got != tc.want {
				t.Errorf("HasProviderConsumerSurface(%q) = %v, want %v", tc.bin, got, tc.want)
			}
		})
	}
}
