package run

// wirebridgepack_test.go pins the shipped wire-bridge pack and the cerebras
// need that stages it (docs/reference/wire-bridge.md §3, §5) at the tier the
// launch actually runs: the staged set, the composed argv, and the two env
// vars a bridged launch carries. packload.ResolveNeeds' closure and
// wirebridged's boot decision have their own tables; what only this file can
// prove is that a launch joins the pack, starts its daemon, and registers the
// endpoint with the witness — and that a launch without one half never fakes
// the other.

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/copilotauth"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/wirebridged"
	officialpacks "github.com/mschulkind-oss/yolo-jail/packs"
)

func seedTestCopilotLogin(t *testing.T) {
	t.Helper()
	statePath := copilotauth.DefaultStatePath()
	if err := os.MkdirAll(filepath.Dir(statePath), 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(copilotauth.State{
		Version:          copilotauth.StateVersion,
		GitHubToken:      "ghu_test_host_login",
		CopilotToken:     "tid=test;exp=1900000000;proxy-ep=proxy.individual.githubcopilot.com",
		CopilotExpiresAt: 1900000000,
		APIBaseURL:       "https://api.individual.githubcopilot.com",
		Generation:       1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

// bridgedLaunch is the acceptance story's pack set: claude and cerebras
// configured, the bridge joined the way the closure joins it — appended to the
// selected set exactly as packs.go appends ResolveNeeds' additions. Cerebras
// installs no CLI, so `-p cerebras` reaches the derive through the global
// profile table.
func bridgedLaunch(t *testing.T, profile string) assembled {
	packs := []*packload.Pack{
		officialPack(t, "claude"), officialPack(t, "cerebras"), officialPack(t, "wire-bridge"),
	}
	return zaiLaunchAssembled(t, packs, bareConfig(), cerebrasKey(),
		func(o *Options) { o.ProfileName = profile })
}

// TestBridgedLaunchComposesTheWholeStory: one argv carries all four facts the
// design's done-looks-like names — claude routed at the bridge's loopback URL,
// auto-compact sized to the declared 64K window (and the bare model id: a 64K
// context never earns the [1m] suffix), the bridge daemon in the supervisor's
// payload, and the endpoint file registered for the reachability witness.
// Delete any one production call site — the derive's endpoint read, the
// service composition, the witness emission — and its quarter of this test
// goes red.
func TestBridgedLaunchComposesTheWholeStory(t *testing.T) {
	la := bridgedLaunch(t, "cerebras")

	// The provider half crosses in yolo-user-env.sh's channel section now (per-entry
	// delivery), so the routing/window/alias facts are asserted on the rendered file
	// — the bytes the jail actually sources — not the argv.
	if v := la.channelEnv(t, "ANTHROPIC_BASE_URL"); len(v) != 1 ||
		v[0] != "ANTHROPIC_BASE_URL=http://127.0.0.1:8214" {
		t.Errorf("claude must be routed at the bridge's loopback URL: %q", v)
	}
	if v := la.channelEnv(t, "CLAUDE_CODE_AUTO_COMPACT_WINDOW"); len(v) != 1 ||
		v[0] != "CLAUDE_CODE_AUTO_COMPACT_WINDOW=65536" {
		t.Errorf("auto-compact = %q, want the manifest's 65536 — the free-tier window "+
			"the bridged launch makes live (WB-D8)", v)
	}
	if v := la.channelEnv(t, "ANTHROPIC_DEFAULT_OPUS_MODEL"); len(v) != 1 ||
		v[0] != "ANTHROPIC_DEFAULT_OPUS_MODEL=qwen-3.8-27b" {
		t.Errorf("opus alias = %q, want the bare wire-true id — a 64K context never "+
			"gets claude's [1m] suffix", v)
	}
	if v := envArgValues(la.argv, "YOLO_JAIL_DAEMONS"); len(v) != 1 ||
		!strings.Contains(v[0], `"wire-bridge"`) {
		t.Errorf("the bridge daemon must join the supervisor's payload: %q", v)
	}
	if v := envArgValues(la.argv, "YOLO_SERVICE_WIRE_BRIDGE_ENDPOINT"); len(v) != 1 ||
		v[0] != "YOLO_SERVICE_WIRE_BRIDGE_ENDPOINT=/run/yolo-services/wire-bridge.endpoint" {
		t.Errorf("the witness registration must name the manifest's endpoint file: %q", v)
	}
	if v := envArgValues(la.argv, paths.JailDaemonReadyNamesEnv); len(v) != 1 ||
		v[0] != paths.JailDaemonReadyNamesEnv+"=wire-bridge" {
		t.Errorf("the endpoint-publishing daemon must be a boot readiness dependency: %q", v)
	}
}

// TestBridgeStagedButUnroutedIdlesAndEmitsNothing: the selection-lazy half
// (§3.4). The bridge is staged and the daemon STILL joins the payload —
// supervise runs it — but nothing routes at it: claude's active profile rides
// zai, whose anthropic endpoint is z.ai's own, not this jail's loopback. The
// daemon will idle healthy in-jail, so no endpoint is registered: the variable
// would name a file an idle daemon never publishes, and the witness would
// refuse the launch as an unpublished service — the exact contradiction §5's
// WARNING exists to prevent. (The serve decision keys on the selection table,
// not on the agent's name — a copilot-profiled cerebras launch serves just as
// a claude one does; "routed at a bridged provider" is the predicate.)
func TestBridgeStagedButUnroutedIdlesAndEmitsNothing(t *testing.T) {
	packs := []*packload.Pack{
		officialPack(t, "claude"), officialPack(t, "zai"), officialPack(t, "wire-bridge"),
	}
	la := zaiLaunchAssembled(t, packs, bareConfig(), hydratedKey(),
		func(o *Options) { o.ProfileName = "zai" })

	if v := envArgValues(la.argv, "YOLO_JAIL_DAEMONS"); len(v) != 1 ||
		!strings.Contains(v[0], `"wire-bridge"`) {
		t.Errorf("a staged bridge runs its daemon even when it will idle: %q", v)
	}
	if v := envArgValues(la.argv, "YOLO_SERVICE_WIRE_BRIDGE_ENDPOINT"); len(v) != 0 {
		t.Errorf("an unrouted bridge must not register an endpoint with the witness: %q", v)
	}
	if v := envArgValues(la.argv, paths.JailDaemonReadyNamesEnv); len(v) != 0 {
		t.Errorf("an idle bridge must not become a boot readiness dependency: %q", v)
	}
	if v := la.channelEnv(t, "ANTHROPIC_BASE_URL"); len(v) != 1 ||
		v[0] != "ANTHROPIC_BASE_URL=https://api.z.ai/api/anthropic" {
		t.Errorf("claude riding zai must keep z.ai's own route: %q", v)
	}
}

// TestAnActiveSetWhosePrimaryRoutesAtTheBridgeRegistersIt: an ACTIVE SET (the ordered list of
// profiles one agent runs on, docs/reference/providers.md) crosses YOLO_USE_PROFILES as a
// JSON list, and the daemon reads a list as its first entry, the PRIMARY (AP-D9: an agent has one
// route, resolved from its primary). The witness registration must read the same entry. It used to
// read a list as no selection at all, so a launch whose only bridged selection was a set's primary
// started a bridge that served while registering neither the endpoint the witness checks nor the
// readiness wait.
//
// Only a set-capable agent (one whose pack declares provider_sets: pi, opencode) carries a list.
// claude's bare list is narrowed to its first entry before it crosses (config.FoldProfiles,
// OQ-AP3), and a named list for claude is refused (packload.ProfileSetProblems, AP-D2), so claude
// always crossed as a string the old reading took. Each row keeps every OTHER agent's selection
// off the bridge, so the set's primary is the one fact that decides.
func TestAnActiveSetWhosePrimaryRoutesAtTheBridgeRegistersIt(t *testing.T) {
	cases := []struct {
		name     string
		packs    []string
		profiles map[string]string
	}{
		{"pi's via primary", []string{"pi", "codex-auth", "bedrock", "zai", "wire-bridge"},
			map[string]string{"pi": "bedrock-bridge,zai"}},
		{"opencode's via primary", []string{"opencode", "codex-auth", "bedrock", "zai", "wire-bridge"},
			map[string]string{"opencode": "bedrock-bridge,zai"}},
		{"pi's bridged primary beside claude on zai",
			[]string{"claude", "pi", "cerebras", "zai", "wire-bridge", "bedrock", "codex-auth"},
			map[string]string{"claude": "zai", "pi": "cerebras,zai"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var packs []*packload.Pack
			for _, name := range tc.packs {
				packs = append(packs, officialPack(t, name))
			}
			cfg := bareConfig()
			withBedrockRegion(cfg)
			la := zaiLaunchAssembled(t, packs, cfg,
				userEnvWith(map[string]string{"ZAI_API_KEY": "tok-9", "CEREBRAS_API_KEY": "csk-test"}),
				func(o *Options) { o.UseProfiles = tc.profiles })

			if v := la.channelEnv(t, "YOLO_USE_PROFILES"); len(v) != 1 || !strings.Contains(v[0], `",`) {
				t.Fatalf("fixture: the channel must carry the set as a list, or this checks nothing: %q", v)
			}
			// The daemon's half, over exactly the tables that crossed: it serves this launch.
			crossed := entrypoint.NewEnv(la.in.envChannel(la.o).wireTableValues())
			if !wirebridged.WillServe(crossed.LoadProviders(), crossed.LoadUseProfiles(), crossed.LoadProfiles()) {
				t.Fatal("fixture: the bridge, reading what crossed, idles, so the registration below has nothing to agree with")
			}
			if v := envArgValues(la.argv, "YOLO_SERVICE_WIRE_BRIDGE_ENDPOINT"); len(v) != 1 ||
				v[0] != "YOLO_SERVICE_WIRE_BRIDGE_ENDPOINT=/run/yolo-services/wire-bridge.endpoint" {
				t.Errorf("a set whose primary routes at the bridge must register its endpoint with "+
					"the witness: %q", v)
			}
			if v := envArgValues(la.argv, paths.JailDaemonReadyNamesEnv); len(v) != 1 ||
				v[0] != paths.JailDaemonReadyNamesEnv+"=wire-bridge" {
				t.Errorf("a set whose primary routes at the bridge must wait for its readiness: %q", v)
			}
		})
	}
}

// TestPlainBedrockCarriesTheClientlessAgentsThroughTheBridge is the launch tier of the carrier
// (docs/design/wire-bridge-gateway.md WG-I44; docs/reference/providers.md OQ-BR1: `-p bedrock` reaches an
// agent "through its own Bedrock client where it has one, and through the wire bridge where it has
// none"). On plain `-p bedrock`, claude keeps its own Bedrock client, copilot is routed at the
// bridge's adapter and oh-omp at its via route, the profile line says so with no warning, and the
// launch registers the bridge with the witness and the boot's readiness wait, which the daemon,
// reading the tables that crossed, agrees with. Before the carrier, copilot and oh-omp composed
// nothing, the line warned that the selection reached nothing for them, and the bridge idled.
func TestPlainBedrockCarriesTheClientlessAgentsThroughTheBridge(t *testing.T) {
	packs := []*packload.Pack{officialPack(t, "claude"), officialPack(t, "copilot"), officialPack(t, "omp"),
		officialPack(t, "bedrock"), officialPack(t, "aws-auth"), officialPack(t, "wire-bridge")}
	cfg := bareConfig()
	withBedrockRegion(cfg)
	la := zaiLaunchAssembled(t, packs, cfg,
		userEnvWith(map[string]string{"AWS_ACCESS_KEY_ID": "AKIDTEST", "AWS_SECRET_ACCESS_KEY": "secret"}),
		func(o *Options) { o.ProfileName = "bedrock" })

	// The bridge signs a carried agent's requests with the credential that agent's own env file
	// holds, so the credential gate must deliver copilot the AWS keys as it does claude.
	if _, agents := deliveredFiles(t, la.in.envChannel(la.o)); !strings.Contains(agents["copilot"], "AWS_ACCESS_KEY_ID") {
		t.Errorf("copilot's env file, which the bridge signs its requests from, carries no AWS key:\n%s", agents["copilot"])
	}
	if v := la.channelEnv(t, "COPILOT_PROVIDER_BASE_URL"); len(v) != 1 ||
		v[0] != "COPILOT_PROVIDER_BASE_URL=http://127.0.0.1:8214" {
		t.Errorf("copilot on -p bedrock must be routed at the bridge's adapter: %q", v)
	}
	if v := la.channelEnv(t, "CLAUDE_CODE_USE_BEDROCK", "ANTHROPIC_BASE_URL"); len(v) != 1 ||
		v[0] != "CLAUDE_CODE_USE_BEDROCK=1" {
		t.Errorf("claude on -p bedrock must keep its own Bedrock client and no bridge address: %q", v)
	}
	crossed := entrypoint.NewEnv(la.in.envChannel(la.o).wireTableValues())
	if via := packload.ViaURLFor(crossed.LoadProfiles()["bedrock"], "oh-omp"); via != "http://127.0.0.1:8216/agent/oh-omp" {
		t.Errorf("oh-omp's via URL from the tables that crossed = %q, want its route on the bridge", via)
	}
	if !wirebridged.WillServe(crossed.LoadProviders(), crossed.LoadUseProfiles(), crossed.LoadProfiles()) {
		t.Error("the bridge, reading what crossed, idles on -p bedrock beside copilot and oh-omp")
	}
	if v := envArgValues(la.argv, "YOLO_SERVICE_WIRE_BRIDGE_ENDPOINT"); len(v) != 1 ||
		v[0] != "YOLO_SERVICE_WIRE_BRIDGE_ENDPOINT=/run/yolo-services/wire-bridge.endpoint" {
		t.Errorf("a bridge that carries copilot must register its endpoint with the witness: %q", v)
	}
	if v := envArgValues(la.argv, paths.JailDaemonReadyNamesEnv); len(v) != 1 ||
		v[0] != paths.JailDaemonReadyNamesEnv+"=wire-bridge" {
		t.Errorf("a bridge that carries copilot must be a boot readiness dependency: %q", v)
	}
	line := profileLineChannel(t, packs, map[string]string{"claude": "bedrock", "copilot": "bedrock",
		"oh-omp": "bedrock"}, emptyEnv())
	for _, want := range []string{
		`copilot → provider "bedrock", through pack "wire-bridge", which carries an agent with no "aws-bedrock" client of its own`,
		`oh-omp → provider "bedrock", through pack "wire-bridge", which carries an agent with no "aws-bedrock" client of its own`,
		`claude → provider "bedrock", through claude's own "aws-bedrock" client`,
	} {
		if !strings.Contains(line, want) {
			t.Errorf("the profile line must say %q:\n%s", want, line)
		}
	}
	if strings.Contains(line, "reaches nothing") {
		t.Errorf("the profile line warns a carried agent reaches nothing:\n%s", line)
	}
}

// TestLaunchWithoutTheBridgeRefusesThePairing: claude and cerebras, NO bridge pack.
//
// THIS TEST'S SUBJECT INVERTED, and the inversion is the point of protocol resolution.
// It used to assert a DEAD URL: the derive composed `http://127.0.0.1:8214` whether or
// not a bridge was staged, because the URL was a literal in cerebras's own manifest and
// the derive "cannot see the pack set". A launch therefore started, pointed claude at a
// loopback port nothing was listening on, and failed at the first request.
//
// The address belongs to the adapter now, so with no adapter selected there is no
// address — and the pairing is refused instead of composed. The refusal is the whole
// remedy the old dead URL could not offer.
func TestLaunchWithoutTheBridgeRefusesThePairing(t *testing.T) {
	packs := []*packload.Pack{officialPack(t, "claude"), officialPack(t, "cerebras")}
	home := t.TempDir()
	t.Setenv("HOME", home)
	emptyLoopholeDirs(t)
	o := goldenOptions("/ws", home)
	o.ProfileName = "cerebras"

	_, err := o.composePackChannel(bareConfig(), packs, hydrate(cerebrasKey()))
	if err == nil {
		t.Fatal("claude beside cerebras with no adapter must REFUSE: there is no address " +
			"for the wire claude speaks, and composing one anyway is the dead URL this " +
			"replaced")
	}
	for _, want := range []string{
		`provider "cerebras"`, `claude cannot use`,
		// OUTCOME 3: the refusal names the pack to add, which is the discoverable half —
		// and it stops there. The resolver never joins the pack itself, because choosing a
		// provider must not decide what runs in your jail (OQ-PR3).
		`Pack "wire-bridge" translates`, "yolo pack add wire-bridge",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal must name both sides; %q missing from:\n%v", want, err)
		}
	}
}

// TestStagePacksJoinsTheBridgeForCerebrasAndClaude: the REAL need — the
// embedded cerebras pack's own manifest, not a fixture — resolved through the
// actual selection path, joined and disclosed (WB-D12). needspack_test.go
// pins the closure mechanism on a fixture; this pins the shipped
// declaration's live condition against the real embedded universe.
func TestStagePacksJoinsTheBridgeForCerebrasAndClaude(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `["claude", "cerebras"]`)

	var errBuf launchStreamBuffer
	o := &Options{Workspace: t.TempDir(), Stdout: discardBuf(), Stderr: &errBuf}
	_, loaded, _, err := o.stagePacks("yolo-test-bridge-joined")
	if err != nil {
		t.Fatalf("stagePacks: %v", err)
	}

	joined := false
	var names []string
	for _, p := range loaded {
		names = append(names, p.Name)
		if p.Name == "wire-bridge" {
			joined = true
		}
	}
	if !joined {
		t.Fatalf("cerebras's live need did not join wire-bridge: loaded = %v", names)
	}
	if got := errBuf.String(); !strings.Contains(got, "+ wire-bridge (needed by claude)") {
		t.Errorf("the launch stderr must disclose Claude's selected bridge dependency:\n%s", got)
	}
}

// TestStagePacksKeepsTheBridgeOutWithoutAConsumer: the same shipped need with
// its condition unmet — no selected pack installs a bin whose derive reads the
// bridged anthropic endpoint (claude or copilot) — so nothing joins, and the
// control half of WB-D12: no cause line either.
func TestStagePacksKeepsTheBridgeOutWithoutAConsumer(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `["pi", "cerebras"]`)

	var errBuf launchStreamBuffer
	o := &Options{Workspace: t.TempDir(), Stdout: discardBuf(), Stderr: &errBuf}
	_, loaded, _, err := o.stagePacks("yolo-test-bridge-unmet")
	if err != nil {
		t.Fatalf("stagePacks: %v", err)
	}
	for _, p := range loaded {
		if p.Name == "wire-bridge" {
			t.Errorf("a need whose condition nothing satisfies must not join wire-bridge")
		}
	}
	if got := errBuf.String(); strings.Contains(got, "+ wire-bridge") {
		t.Errorf("an unmet condition must print no cause line:\n%s", got)
	}
}

// TestStagePacksJoinsTheBridgeForCopilot: the OTHER consumer bin. copilot's
// derive prefers the anthropic endpoint of any provider declaring one (D-3),
// so once cerebras declares the bridge's URL, a copilot-only launch is exactly
// as much a bridge launch as a claude one — and the need's when_bins names the
// copilot bin so the URL is never dead for it. The daemon runs, the witness is
// registered, and the cause line names the bin that triggered it.
func TestStagePacksJoinsTheBridgeForCopilot(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `["copilot", "cerebras"]`)

	var errBuf launchStreamBuffer
	o := &Options{Workspace: t.TempDir(), Stdout: discardBuf(), Stderr: &errBuf}
	_, loaded, _, err := o.stagePacks("yolo-test-bridge-copilot")
	if err != nil {
		t.Fatalf("stagePacks: %v", err)
	}
	joined := false
	for _, p := range loaded {
		if p.Name == "wire-bridge" {
			joined = true
		}
	}
	if !joined {
		t.Fatal("copilot selected must join wire-bridge — copilot's derive composes the bridged URL (D-3)")
	}
	if got := errBuf.String(); !strings.Contains(got, "+ wire-bridge (needed by cerebras: copilot selected)") {
		t.Errorf("the cause line must name the triggering bin:\n%s", got)
	}

	// And the argv half: with the closure's pack staged and copilot's profile
	// active, the daemon is composed AND the witness is registered — the launch
	// decided it will serve, though claude was never selected.
	packs := []*packload.Pack{
		officialPack(t, "copilot"), officialPack(t, "cerebras"), officialPack(t, "wire-bridge"),
	}
	argv := zaiLaunch(t, packs, bareConfig(), cerebrasKey(),
		func(o *Options) { o.ProfileName = "cerebras" })
	if v := envArgValues(argv, "YOLO_SERVICE_WIRE_BRIDGE_ENDPOINT"); len(v) != 1 {
		t.Errorf("a copilot-routed bridged launch must register the endpoint with the "+
			"witness: %q", v)
	}
}

// TestStagePacksJoinsTheBridgeForBedrockWithCopilotAndOmp pins BR-D27
// (docs/reference/providers.md): packs/bedrock declares a conditional need on wire-bridge
// when copilot or oh-omp is selected, so `packs = ["copilot", "bedrock"]` and
// `packs = ["omp", "bedrock"]` join wire-bridge and reach Bedrock on plain `-p bedrock` without
// listing wire-bridge, while native-client agents (codex, opencode, pi) and bedrock alone do not
// join wire-bridge, and copilot/omp without bedrock join none of them.
func TestStagePacksJoinsTheBridgeForBedrockWithCopilotAndOmp(t *testing.T) {
	for _, tc := range []struct {
		pack       string
		bin        string
		checkRoute func(t *testing.T, la assembled, crossed *entrypoint.Env)
	}{
		{
			pack: "copilot",
			bin:  "copilot",
			checkRoute: func(t *testing.T, la assembled, _ *entrypoint.Env) {
				if v := la.channelEnv(t, "COPILOT_PROVIDER_BASE_URL"); len(v) != 1 ||
					v[0] != "COPILOT_PROVIDER_BASE_URL=http://127.0.0.1:8214" {
					t.Errorf("copilot on plain -p bedrock must route at the bridge adapter: %q", v)
				}
			},
		},
		{
			pack: "omp",
			bin:  "oh-omp",
			checkRoute: func(t *testing.T, _ assembled, crossed *entrypoint.Env) {
				if via := packload.ViaURLFor(crossed.LoadProfiles()["bedrock"], "oh-omp"); via != "http://127.0.0.1:8216/agent/oh-omp" {
					t.Errorf("oh-omp via URL on plain -p bedrock = %q, want its route on the bridge", via)
				}
			},
		},
	} {
		t.Run(tc.pack+"+bedrock", func(t *testing.T) {
			home := packHome(t)
			writeUserPacks(t, home, `["`+tc.pack+`", "bedrock"]`)

			var errBuf launchStreamBuffer
			o := &Options{Workspace: t.TempDir(), Stdout: discardBuf(), Stderr: &errBuf}
			_, loaded, _, err := o.stagePacks("yolo-test-bedrock-bridge-" + tc.pack)
			if err != nil {
				t.Fatalf("stagePacks: %v", err)
			}
			joined := false
			for _, p := range loaded {
				if p.Name == "wire-bridge" {
					joined = true
				}
			}
			if !joined {
				t.Fatalf("packs = [%q, bedrock] did not join wire-bridge", tc.pack)
			}
			wantCause := "+ wire-bridge (needed by bedrock: " + tc.bin + " selected)"
			if got := errBuf.String(); !strings.Contains(got, wantCause) {
				t.Errorf("stderr missing %q:\n%s", wantCause, got)
			}

			cfg := bareConfig()
			withBedrockRegion(cfg)
			la := zaiLaunchAssembled(t, loaded, cfg,
				userEnvWith(map[string]string{"AWS_ACCESS_KEY_ID": "AKIDTEST", "AWS_SECRET_ACCESS_KEY": "secret"}),
				func(o *Options) { o.ProfileName = "bedrock" })
			crossed := entrypoint.NewEnv(la.in.envChannel(la.o).wireTableValues())
			tc.checkRoute(t, la, crossed)
			if !wirebridged.WillServe(crossed.LoadProviders(), crossed.LoadUseProfiles(), crossed.LoadProfiles()) {
				t.Errorf("wire-bridge idles on plain -p bedrock for %s", tc.pack)
			}
			if v := envArgValues(la.argv, "YOLO_SERVICE_WIRE_BRIDGE_ENDPOINT"); len(v) != 1 {
				t.Errorf("plain -p bedrock for %s must register wire-bridge with the witness: %q", tc.pack, v)
			}
		})
	}

	for _, tc := range []struct {
		name      string
		packsJSON string
		forbid    []string
	}{
		{"codex+bedrock", `["codex", "bedrock"]`, []string{"wire-bridge"}},
		{"opencode+bedrock", `["opencode", "bedrock"]`, []string{"wire-bridge"}},
		{"pi+bedrock", `["pi", "bedrock"]`, []string{"wire-bridge"}},
		{"bedrock-alone", `["bedrock"]`, []string{"wire-bridge"}},
		{"copilot-alone", `["copilot"]`, []string{"bedrock", "aws-auth", "wire-bridge"}},
		{"omp-alone", `["omp"]`, []string{"bedrock", "aws-auth", "wire-bridge"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := packHome(t)
			writeUserPacks(t, home, tc.packsJSON)

			var errBuf launchStreamBuffer
			o := &Options{Workspace: t.TempDir(), Stdout: discardBuf(), Stderr: &errBuf}
			_, loaded, _, err := o.stagePacks("yolo-test-bedrock-nobridge-" + tc.name)
			if err != nil {
				t.Fatalf("stagePacks: %v", err)
			}
			for _, p := range loaded {
				for _, bad := range tc.forbid {
					if p.Name == bad {
						t.Errorf("packs = %s must not join %q", tc.packsJSON, bad)
					}
				}
			}
			if got := errBuf.String(); strings.Contains(got, "+ wire-bridge") {
				t.Errorf("packs = %s must print no wire-bridge cause line:\n%s", tc.packsJSON, got)
			}
		})
	}
}

// TestShippedWireBridgePackIsServiceOnly: the pack's whole manifest is ONE
// service contribution — the first kind:service instance, no grants, no
// provider facts of its own (the provider half lives on cerebras). Pinned
// against the embedded pack, so a manifest edit that grows the claim answers
// here.
func TestShippedWireBridgePackIsServiceOnly(t *testing.T) {
	p := officialPack(t, "wire-bridge")
	svcs := p.Decl.Services()
	if len(svcs) != 1 || svcs[0].Name != "wire-bridge" {
		t.Fatalf("services = %+v, want exactly one named wire-bridge", svcs)
	}
	if svcs[0].JailDaemon == nil || strings.Join(svcs[0].JailDaemon.Cmd, " ") != "yolo-jaild wire-bridge" {
		t.Errorf("jail_daemon = %+v, want [yolo-jaild wire-bridge]", svcs[0].JailDaemon)
	}
	if svcs[0].JailDaemon.Restart != "on-failure" {
		t.Errorf("restart = %q, want the manifest's on-failure", svcs[0].JailDaemon.Restart)
	}
	if svcs[0].Endpoint != "wire-bridge.endpoint" {
		t.Errorf("endpoint = %q, want the bare file name the daemon publishes", svcs[0].Endpoint)
	}
	if len(p.Decl.InstallContributions()) != 0 || len(p.Decl.HostFileContributions()) != 0 ||
		len(p.Decl.HostMountContributions()) != 0 {
		t.Errorf("the bridge pack ships a grant — a service holds none (wire-bridge.md §2.1)")
	}
}

// TestAUserMovesTheBridgesAddress pins the CALL SITE of the adapter address override
// (protocol-resolution.md), not the composer that honors it: the launch must READ the
// user's `adapters` table, and deleting that read from composedProviders leaves this
// test as the only thing that notices.
//
// WHY IT IS CONFIGURABLE AT ALL, and the reason is measured rather than hypothetical: in a
// container `127.0.0.1` is the jail's own private loopback, so a collision is only possible
// with another baked service. On `macos-user` there is no container and no network
// namespace, so the bridge's ports are HOST ports and collide with whatever the user is
// already running. What moves is the ADDRESS; the conversion stays the pack's claim.
func TestAUserMovesTheBridgesAddress(t *testing.T) {
	home := packHome(t)
	writeUserConfig(t, home, `{"adapters": {"openai->anthropic": {"address": "http://127.0.0.1:9214"}}}`)
	emptyLoopholeDirs(t)
	packs := []*packload.Pack{
		officialPack(t, "claude"), officialPack(t, "cerebras"), officialPack(t, "wire-bridge"),
	}
	o := goldenOptions("/ws", home)
	o.ProfileName = "cerebras"

	c, err := o.composePackChannel(bareConfig(), packs, hydrate(cerebrasKey()))
	if err != nil {
		t.Fatal(err)
	}
	var got string
	for _, v := range c.scope.Agent("claude").Shape {
		if v.Key == "ANTHROPIC_BASE_URL" {
			got = v.Value
		}
	}
	if got != "http://127.0.0.1:9214" {
		t.Errorf("ANTHROPIC_BASE_URL = %q, want the user's moved address — the launch must "+
			"read `adapters` from the user config, not only the pack's declared default", got)
	}
}

// TestASelectedHTTPFrontJoinsTheBootReadinessNamesOnce (slice 3.4): a selected HTTP front is a
// required readiness dependency beside a serving bridge, and both cross in ONE
// YOLO_JAIL_DAEMON_READY_NAMES value (a second -e for the same variable would silently replace
// the first). Beside an idle bridge, the front alone is named. The front's daemon joins the
// supervisor's payload either way.
func TestASelectedHTTPFrontJoinsTheBootReadinessNamesOnce(t *testing.T) {
	front := loopholes.CoreCallBrokerHTTPFrontDaemon("tasks", hostServiceEndpointPath("tasks"))
	for _, tc := range []struct {
		name string
		la   func(t *testing.T) assembled
		want string
	}{
		{"serving bridge", func(t *testing.T) assembled { return bridgedLaunch(t, "cerebras") }, "wire-bridge,http-front-tasks"},
		{"idle bridge", func(t *testing.T) assembled {
			packs := []*packload.Pack{officialPack(t, "claude"), officialPack(t, "zai"), officialPack(t, "wire-bridge")}
			return zaiLaunchAssembled(t, packs, bareConfig(), hydratedKey(), func(o *Options) { o.ProfileName = "zai" })
		}, "http-front-tasks"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			la := tc.la(t)
			la.in.jailDaemons = append(la.in.jailDaemons, front)
			argv := la.o.assembleRunCmd(la.in)
			if v := envArgValues(argv, paths.JailDaemonReadyNamesEnv); len(v) != 1 || v[0] != paths.JailDaemonReadyNamesEnv+"="+tc.want {
				t.Errorf("ready names = %q, want exactly one %s=%s", v, paths.JailDaemonReadyNamesEnv, tc.want)
			}
			if v := envArgValues(argv, "YOLO_JAIL_DAEMONS"); len(v) != 1 || !strings.Contains(v[0], `"http-front-tasks"`) ||
				!strings.Contains(v[0], `"call-broker-http-front"`) {
				t.Errorf("the front's daemon must join the supervisor's payload: %q", v)
			}
		})
	}
}

func TestPiAndCopilotAuthJoinsWireBridgeAndRegistersWitness(t *testing.T) {
	loaded, problems := packload.MaterializeEmbedded(officialpacks.FS, t.TempDir())
	if len(problems) != 0 {
		t.Fatalf("materializing official packs: %v", problems)
	}
	byName := map[string]*packload.Pack{}
	for _, p := range loaded {
		byName[p.Name] = p
	}
	lookup := func(name string) (*packload.Pack, bool) {
		p, ok := byName[name]
		return p, ok
	}
	added, _, err := packload.ResolveNeeds([]*packload.Pack{byName["pi"], byName["copilot-auth"]}, lookup)
	if err != nil {
		t.Fatalf("ResolveNeeds(pi, copilot-auth): %v", err)
	}
	var hasBridge bool
	for _, p := range added {
		if p.Name == wirebridged.ServiceName {
			hasBridge = true
		}
	}
	if !hasBridge {
		t.Fatalf("packs=[pi, copilot-auth] did not join wire-bridge: %v", added)
	}

	copilotOnly, _, err := packload.ResolveNeeds([]*packload.Pack{byName["copilot"]}, lookup)
	if err != nil {
		t.Fatalf("ResolveNeeds(copilot): %v", err)
	}
	for _, p := range copilotOnly {
		if p.Name == wirebridged.ServiceName {
			t.Fatalf("packs=[copilot] alone must not join wire-bridge")
		}
	}

	packs := append([]*packload.Pack{byName["pi"], byName["copilot-auth"]}, added...)
	la := zaiLaunchAssembled(t, packs, bareConfig(), nil, func(*Options) {
		seedTestCopilotLogin(t)
		loopholes.SetPackModules(packLoopholeModules(packs))
	})
	if v := envArgValues(la.argv, "YOLO_JAIL_DAEMONS"); len(v) != 1 || !strings.Contains(v[0], `"wire-bridge"`) {
		t.Errorf("YOLO_JAIL_DAEMONS missing wire-bridge: %q", v)
	}
	if v := envArgValues(la.argv, "YOLO_SERVICE_WIRE_BRIDGE_ENDPOINT"); len(v) != 1 ||
		v[0] != "YOLO_SERVICE_WIRE_BRIDGE_ENDPOINT=/run/yolo-services/wire-bridge.endpoint" {
		t.Errorf("YOLO_SERVICE_WIRE_BRIDGE_ENDPOINT = %q", v)
	}
	if v := envArgValues(la.argv, paths.JailDaemonReadyNamesEnv); len(v) != 1 ||
		v[0] != paths.JailDaemonReadyNamesEnv+"=wire-bridge" {
		t.Errorf("YOLO_JAIL_DAEMON_READY_NAMES = %q, want wire-bridge", v)
	}
	if v := envArgValues(la.argv, wirebridged.CopilotBridgeURLEnv); len(v) != 1 ||
		v[0] != wirebridged.CopilotBridgeURLEnv+"=http://"+wirebridged.DefaultViaListenAddr+wirebridged.CopilotRoutePrefix {
		t.Errorf("%s = %q", wirebridged.CopilotBridgeURLEnv, v)
	}
	if v := la.channelEnv(t, "YOLO_SERVICE_WIRE_BRIDGE_TOKEN"); len(v) != 1 {
		t.Errorf("YOLO_SERVICE_WIRE_BRIDGE_TOKEN missing from channel: %q", v)
	}
}

// TestCopilotBridgeURLWithheldWhenHostCopilotAuthNotLoggedIn pins YOLO-JAIL-16:
// when host copilot-auth has no login yet, launching with packs=[pi, copilot-auth]
// must NOT export YOLO_PI_COPILOT_BRIDGE_URL (so pi keeps using auth.json instead
// of breaking existing logins) and must print a one-line notice naming the next step.
func TestCopilotBridgeURLWithheldWhenHostCopilotAuthNotLoggedIn(t *testing.T) {
	packs := []*packload.Pack{
		officialPack(t, "pi"),
		officialPack(t, "copilot-auth"),
		officialPack(t, "wire-bridge"),
	}
	for _, tc := range []struct {
		name       string
		seedLegacy bool
		wantSubstr []string
	}{
		{
			name:       "with legacy auth.json",
			seedLegacy: true,
			wantSubstr: []string{"copilot-auth: not logged in on the host", "auth.json", "yolo copilot-auth import"},
		},
		{
			name:       "without legacy auth.json",
			seedLegacy: false,
			wantSubstr: []string{"copilot-auth: not logged in on the host", "yolo copilot-auth login"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stderr bytes.Buffer
			la := zaiLaunchAssembled(t, packs, bareConfig(), nil, func(o *Options) {
				o.Stderr = &stderr
				loopholes.SetPackModules(packLoopholeModules(packs))
				if tc.seedLegacy {
					sharedDir := filepath.Join(paths.GlobalHome(), ".pi-shared-credentials")
					if err := os.MkdirAll(sharedDir, 0o700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(sharedDir, "auth.json"),
						[]byte(`{"github-copilot":{"type":"oauth","refresh":"ghu_legacy_ok"}}`), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			})
			if v := envArgValues(la.argv, wirebridged.CopilotBridgeURLEnv); len(v) != 0 {
				t.Errorf("%s must be withheld when host copilot-auth is not logged in, got %q",
					wirebridged.CopilotBridgeURLEnv, v)
			}
			for _, want := range tc.wantSubstr {
				if !strings.Contains(stderr.String(), want) {
					t.Errorf("launch stderr missing %q:\n%s", want, stderr.String())
				}
			}
		})
	}
}
