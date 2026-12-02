package cli

// applyhostcensus_test.go is the STRUCTURAL gate behind gap G1: every contribution kind a
// pack declares must appear in `yolo host apply` output — as rendered, as refused, or as
// honored-but-unbuilt — and never be silently absent.
//
// The bug this prevents is subtle enough to be worth spelling out. `render.HostFields()`
// declares which kinds a host target honors; `entrypoint.RenderHostPack` renders the config
// SURFACES. Those are two different lists, and nothing tied them together: `skills` and
// `briefing` were in the honored set (they are prose kinds that "port") but no code rendered
// them, so they produced no output line at all — not even a refusal. `refusalReasons` could
// not catch them, because the census says they DO apply.
//
// So the fix is not "add two refusal strings" (that is the symptom); it is this test. It
// asserts the invariant over the WHOLE kind set, so the next kind added to HostFields()
// without a renderer fails here instead of vanishing in front of a user.

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

// TestApplyHostAccountsForEveryDeclaredKind builds a pack declaring one contribution of
// every kind in the closed set, runs `yolo host apply` in its default observe posture, and
// requires each kind to be named in the output.
func TestApplyHostAccountsForEveryDeclaredKind(t *testing.T) {
	home := t.TempDir()
	packDir := filepath.Join(t.TempDir(), "census")
	writeCensusPack(t, packDir)

	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// `own` declared: the unset key is `none` since the `assert` retirement (OQ-CO14), under
	// which the host composes no config surface, so the config-overlay and config-list kinds
	// would have no surface of their own to be accounted against. The census asks about the
	// kinds, not the contract, so it runs under the one value that renders.
	cfg := `{"host_management":"own","packs":[{"source":"file://` + packDir + `","name":"census"}]}`
	if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	// A real $HOME is never touched: both the home and the config live under t.TempDir().
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))

	// THE CENSUS IS OVER THE FULL REPORT, which since §4.5's split is the --verbose view: the
	// default view states run facts as COUNTS, and a count cannot name the kind that produced
	// it. The invariant is unchanged — nothing a pack declares is silently absent — and P5's
	// "appearing once is appearing" is what the default view keeps for the kinds that do not
	// apply here, which it still names in one line.
	verboseReport(t)

	var out, errw bytes.Buffer
	// Observe posture (write=false) — this test is about the census, not about writing.
	if rc := applyHost(&out, &errw, false, false, nil); rc != 0 {
		t.Fatalf("host apply rc = %d\nstdout:\n%s\nstderr:\n%s", rc, out.String(), errw.String())
	}
	report := out.String() + errw.String()

	for _, kind := range packdecl.KnownKinds() {
		if !strings.Contains(report, string(kind)) {
			t.Errorf("kind %q declared by the pack produced NO line in `yolo host apply` "+
				"output — it must be rendered, refused, or named as unimplemented, never "+
				"silently skipped (gap G1). Full output:\n%s", kind, report)
		}
	}
}

// writeCensusPack writes a pack.toml declaring one contribution per known kind, plus the
// minimal tree those contributions point at. It is deliberately built from
// packdecl.KnownKinds() rather than a hand-written list, so a new kind joins the census
// automatically instead of being quietly untested.
func writeCensusPack(t *testing.T, dir string) {
	t.Helper()
	for _, sub := range []string{"skills/censusskill", "files", "prompts",
		// A `loophole` contribution POINTS AT a module dir holding a manifest.jsonc, and a
		// `from` naming a dir the pack does not contain is refused BY NAME — so the census
		// pack has to actually ship one, unlike the kinds whose bodies are self-contained.
		"loopholes/censushole"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(rel, content string) {
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "briefing"), 0o755); err != nil {
		t.Fatal(err)
	}
	write("briefing/prose.md", "# census pack\n\nprose\n")
	write("skills/censusskill/SKILL.md", "---\nname: censusskill\ndescription: d\n---\nbody\n")
	write("files/marker.txt", "marker\n")
	// The loophole module the `loophole` contribution names. `name` MUST equal the
	// directory basename (the schema enforces the agreement), and every crossing declared
	// here becomes its own approval claim — so this manifest deliberately declares none:
	// the census asks whether the KIND produces an output line, not what its claims read
	// like, and a host daemon in a fixture would be a claim a test approves on nobody's
	// behalf.
	write("loopholes/censushole/manifest.jsonc",
		"{\n  \"name\": \"censushole\",\n  \"description\": \"census\",\n"+
			"  \"transport\": \"none\"\n}\n")

	// One contribution per kind. The bodies are minimal-but-valid: what matters is that
	// each kind is DECLARED, so `yolo host apply` has to account for it.
	byKind := map[packdecl.Kind]string{
		packdecl.KindProgram:  `{"kind":"program","bin":"censusbin","via":"npm","package":"census-pkg"}`,
		packdecl.KindSkills:   `{"kind":"skills","from":"skills","into":".census/skills"}`,
		packdecl.KindBriefing: `{"kind":"briefing","from":"briefing/prose.md","into":".census/AGENTS.md"}`,
		packdecl.KindFiles:    `{"kind":"files","from":"files","into":".census/files"}`,
		packdecl.KindConfig: `{"kind":"config","config":[{"agent":"census","name":"settings",` +
			`"codec":"json","path":"~/.census/settings.json","mode":"rmw",` +
			`"managed":{"censusKey":"censusValue"}}]}`,
		packdecl.KindConfigOverlay: `{"kind":"config-overlay","surface":"census/settings",` +
			`"config":{"managed":{"overlaidKey":true}}}`,
		// config-list targets the census pack's OWN surface (a pack may append to a surface
		// it owns, as it may overlay one), so the owner is always selected and the kind is
		// never merely an orphan line. The surface is rmw, which does not capture a list path
		// per entry until the engine's rmw step lands — so the line this kind produces may be
		// the `refused: config-list …` row, and the census counts a refusal as accounted for.
		packdecl.KindConfigList: `{"kind":"config-list","surface":"census/settings",` +
			`"path":"/censusList","add":["censusEntry"]}`,
		packdecl.KindState:     `{"kind":"state","at":".census/state","scope":"workspace"}`,
		packdecl.KindReadsHost: `{"kind":"reads-host","host":".census/hostfile","into":"hostfile"}`,
		packdecl.KindMount:     `{"kind":"mount","host":".census/hostdir","into":"census-hostdir"}`,
		packdecl.KindEnv:       `{"kind":"env","vars":{"CENSUS_VAR":"1"}}`,
		packdecl.KindHook:      `{"kind":"hook","hook":"per_jail_history","from":".census/history"}`,
		packdecl.KindAutonomy: `{"kind":"autonomy","autonomous":{"launch":[{"bin":"censusbin",` +
			`"flags":["--yolo"]}]},"guarded":{"launch":[{"bin":"censusbin"}]}}`,
		packdecl.KindInstructions: `{"kind":"instructions","agent":"censusbin","bin":"censusbin",` +
			`"reads":["AGENTS.md"],"ignore":{"launch":{"flags":["--no-context"]}}}`,
		packdecl.KindProvider: `{"kind":"provider","name":"census",` +
			`"endpoints":{"openai":{"base_url":"https://census.example/v4","wire_api":"openai-chat-completions"}},` +
			`"api_key_env_name":"CENSUS_API_KEY"}`,
		// models shapes the census provider's list above, the provider this pack ships.
		packdecl.KindModels: `{"kind":"models","provider":"census",` +
			`"add":[{"id":"census-model","vendor":"census"}]}`,
		packdecl.KindLoophole: `{"kind":"loophole","from":"loopholes/censushole"}`,
		// adapter declares a protocol PAIR and the address that serves it, and nothing
		// about who runs it — so a fixture needs no daemon and no sibling service. The
		// `to` protocol is deliberately not one the provider above offers: the pair is
		// the kind's identity, and an adaptation of a wire nobody declares is still a
		// declaration this command has to account for.
		packdecl.KindAdapter: `{"kind":"adapter",` +
			`"adapts":{"from":"openai","to":"censuswire"},` +
			`"address":"http://127.0.0.1:19999"}`,
		// service is the anti-loophole (wire-bridge.md §2.1): nothing here crosses, so
		// the census only asks that the KIND be accounted for in the output, which the
		// daemon claim in the footprint provides.
		packdecl.KindService: `{"kind":"service","name":"censussvc",` +
			`"jail_daemon":{"cmd":["yolo-jaild","censussvc"]},` +
			`"endpoint":"censussvc.endpoint"}`,
		packdecl.KindBlockedTool: `{"kind":"blocked-tool","bin":"censusblocked",` +
			`"message":"blocked for the census","suggestion":"try censusalt",` +
			`"replacement":"censusalt","flags":["-r"]}`,
		packdecl.KindIntercept: `{"kind":"intercept","bin":"censusintercepted",` +
			`"forward":["censusforwarder","--"]}`,
		// profile is a SELECTION since OQ-PT8 — name plus provider, and the provider entry
		// above ships that name. Its old config/launch/env body lives in gated
		// contributions of the kinds that own those channels, so a minimal selection is
		// the whole kind now.
		packdecl.KindProfile: `{"kind":"profile","name":"census","provider":"census"}`,
		// mcp is one server entry composed into mcp_servers; its `~/` word is joined to the home.
		packdecl.KindMCP: `{"kind":"mcp","name":"censusmcp","bin":"censusbin",` +
			`"config":{"command":"/bin/sh","args":["~/.census/files/marker.txt"]}}`,
		packdecl.KindMCPAuth: `{"kind":"mcp-auth","store":".census/auth.json","format":"json",` +
			`"empty_store":"delete","lock":{"protocol":"none"}}`,
		packdecl.KindDirectory: `{"kind":"directory","at":".census","entries":{"settings.json":"yours"}}`,
	}

	var entries []string
	for _, k := range packdecl.KnownKinds() {
		if k == packdecl.KindMCPSignInBundle {
			continue
		} // TOML-only, appended typed below.
		body, ok := byKind[k]
		if !ok {
			t.Fatalf("kind %q has no census contribution — add one to writeCensusPack so "+
				"the new kind is covered by the no-silent-skip invariant", k)
		}
		entries = append(entries, body)
	}
	// A `program` with no recipe — a NEED, which was the `requires` kind — is the second shape
	// of `program`, so it is declared beside the recipe, not under a kind of its own.
	entries = append(entries, `{"kind":"program","bin":"censusreq",`+
		`"install_hints":{"brew":"census-req","apt":"census-req"}}`)
	manifest, problems := packdecl.Decode([]byte(`{"name":"census","contributes":[` + strings.Join(entries, ",") + `]}`))
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	manifest.SkillsTier = "namespaced"
	manifest.Contributes = append(manifest.Contributes, packdecl.Contribution{Kind: packdecl.KindMCPSignInBundle, MCPSignInBundle: &packdecl.MCPSignInBundle{Bundle: "skills/native", Format: "claude-plugin", Origin: "https://example.invalid/native", Revision: "0123456789abcdef0123456789abcdef01234567", License: "skills/native/LICENSE"}})
	if err := os.MkdirAll(filepath.Join(dir, "skills/native/.claude-plugin"), 0755); err != nil {
		t.Fatal(err)
	}
	write("skills/native/.claude-plugin/plugin.json", `{"name":"native"}`)
	write("skills/native/LICENSE", "MIT License")
	body, err := packdecl.EncodeTOML(manifest)
	if err != nil {
		t.Fatal(err)
	}
	write("pack.toml", string(body))
}
