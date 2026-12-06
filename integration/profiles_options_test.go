package integration

// profiles_options_test.go is the container tier of the profiles/options step
// (docs/reference/providers.md — Profiles and options, OQ-CS4/5/6/7). Four things only a running
// container can say:
//
//  1. the launch is ACCEPTED with a user-declared profile over a shipped provider pack —
//     packs/zai declares a `model` option, so the census DOES run here, and `model` is a
//     declared option rather than a free string;
//  2. YOLO_PROFILES actually CROSSED. The variable is written by the launcher onto the
//     container argv and parsed by the entrypoint, and the two halves deploy on different
//     cadences — a unit tier can pin each side, only a launch can pin them together;
//  3. an undeclared profile NAME in the `profile` key refuses the LAUNCH, naming it — the
//     OQ-CS6 reversal, whose unit-tier twin composes a channel directly and would stay
//     green if the check were wired nowhere at all;
//  4. the option an active profile states becomes the AGENT'S OWN selection key — pi's
//     defaultModel carries the id under the alias the profile's `model` names, read out
//     of the file pi reads. This is the end-to-end half of what
//     internal/entrypoint/pioencodeselection_test.go pins at the boot loop, and codex's
//     half of the same launch asserts the negative: a profile whose provider codex cannot
//     speak writes nothing selection-shaped there, even with the option resolved
//     (codex_selection_test.go owns the codex-only cases; docs/reference/providers.md
//     §3.3 is the fact about the world that makes it so).

import (
	"regexp"
	"strings"
	"testing"
)

// A user `profiles` entry naming a shipped provider's pack launches, and the resolved
// table reaches the jail whole: the user's own entry with its option verbatim, beside the
// pack's own shipped profile. The table is the whole DECLARED set — not just the names
// this launch activates — because the activation decision belongs to the surface that
// reads it (YOLO_USE_PROFILES), not to the table.
func TestUserProfilesEntryLaunchesAndTheTableCrosses(t *testing.T) {
	requireJail(t)

	dir := writeProject(t, `{}`)
	packHome(t, `{"packs": ["claude", "zai"], `+
		`"profiles": {"zai-fast": {"provider": "zai", "model": "glm-5.3-flash"}}}`)
	// zai ships api_key_env_name = ZAI_API_KEY, and the selected-pack credential pre-flight
	// refuses a launch whose environment cannot deliver it — the same provision
	// TestProvidersRenderInTheAgentsOwnVocabulary makes. That refusal is correct behaviour;
	// it is just not the thing this test is about.
	t.Setenv("ZAI_API_KEY", "integration-probe-not-a-real-key")

	r := runYolo(t, dir, `env | grep -E '^YOLO_PROFILES='`)
	if r.rc != 0 {
		t.Fatalf("a user-declared profile over the shipped zai pack must launch: rc %d\n%s",
			r.rc, r.combined())
	}
	for _, want := range []string{
		// The brief's own entry, resolved: `model` is one of the options zai's `options`
		// declares, the census passes, and the profile's own value stays on top of the
		// declared default rather than being re-spelled by it.
		// ⚠ These are EXACT shapes on purpose — the comment above says "every option zai
		// carries", so a new option must break this test rather than slip past it. It has,
		// twice: `3d9b1aa2` gave zai the full env block Z.AI recommends, adding
		// api_timeout_ms and context_window, and `f7b14308` replaced zai's alias vocabulary
		// (default/fast/haiku/sonnet) with an identity map of the wire-true ids and moved
		// the `model` default with it. Neither commit updated these fragments. The values
		// below are read off packs/zai's `options` block, so read it before changing them.
		`"zai-fast": {"provider": "zai", "api_timeout_ms": "3000000", "context_window": "1000000", "model": "glm-5.3-flash"}`,
		// The pack's own shipped profile, resolving to its provider and the declared
		// default of every option zai carries.
		`"zai": {"provider": "zai", "api_timeout_ms": "3000000", "context_window": "1000000", "model": "glm-5.3"}`,
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("YOLO_PROFILES should carry %s, got:\n%s", want, r.stdout)
		}
	}
}

// A `profile` key name nothing declares refuses the launch, and the refusal names the name
// and what IS declared — the OQ-CS6 reversal end to end. A typo'd profile used to select
// nothing and print a transparency line; now the launch stops, because a silently inert
// selector is indistinguishable from a working one.
func TestUndeclaredProfileNameRefusesTheLaunch(t *testing.T) {
	requireJail(t)

	dir := writeProject(t, `{}`)
	// claude and bedrock keep the declared set to the profile this fixture intends to report;
	// no profile is selected, so no credential pre-flight can produce a second refusal.
	packHome(t, `{"packs": ["bedrock", "claude"], "profile": {"claude": "zai-fst"}}`)

	r := runYolo(t, dir, "true")
	if r.rc == 0 {
		t.Fatalf("a profile name nothing declares must refuse the launch, not select nothing:\n%s",
			r.combined())
	}
	// The declared list also names every provider a selected pack makes selectable by name
	// (anthropic, from claude-auth), so the assertion is that bedrock is among them.
	for _, want := range []string{`zai-fst`, `Profiles that exist: `, `bedrock`} {
		if !strings.Contains(r.combined(), want) {
			t.Errorf("the refusal should name %q:\n%s", want, r.combined())
		}
	}
}

// The option half, end to end: a profile that states an option value which is an ALIAS puts
// the id that alias names into pi's defaultModel — read out of the file pi itself reads,
// which is the only place the whole chain (user config → ResolveProfiles → YOLO_PROFILES →
// the entrypoint's ctx.profile → packs/pi/derive.lua) can be seen agreeing. The unit tiers
// pin each link; only a launch proves the links are joined.
//
// ⚠ THE PROVIDER HERE MUST DECLARE A NON-IDENTITY ALIAS, and that is why this test measures
// against packs/cerebras rather than packs/zai. It used to use zai's `fast` → glm-5.3-flash,
// and `f7b14308` replaced zai's whole alias vocabulary with an identity map of wire-true ids
// (glm-5.3 → glm-5.3, …). Against an identity map this test cannot fail: deleting the
// alias-lowering entirely would leave defaultModel reading the same string either way, and a
// test that passes with its subject deleted is not a test. cerebras still declares
// `models: {default: qwen-3.8-27b}`, so the resolved id and the alias are different strings
// and the lowering is observable. If cerebras's map ever becomes identity too, move this
// test to whichever provider still has an alias — do NOT settle for the identity spelling.
//
// ⚠ AND THE PROVIDER MUST BE ONE PI HAS NONE OF ITS OWN FOR, which is why pi's half now runs on
// llamacpp (`models: {default: llama}`, the user-config row codexProbeProvider declares). cerebras
// is one of pi's own providers since docs/reference/providers.md#bi-oq-3 (2026-10-05):
// pi runs it on its own list and takes a profile's `model` as its own id, so the alias `default`
// lowers to nothing there, which is the ruling and not this test's subject.
//
// The same launch selects the cerebras profile at codex's CLI name, where the answer is the
// negative one: cerebras speaks chat completions and codex speaks responses, so no catalog
// row exists for the selection to name and the derive writes nothing selection-shaped — an
// option resolving cleanly on one agent does not revive a provider another cannot reach.
func TestProfileOptionSelectsTheAliasInTheAgentsOwnFile(t *testing.T) {
	requireJail(t)

	// The key rides [env.secrets], the channel the credential gate delivers into the agent's own
	// env file: the shell yolo is launched from reaches no jail's agent (docs/reference/providers.md BR-D2),
	// and the pre-flight refuses a key left only there for an agent nothing relays it to. The
	// shell's own copy is blanked, so the launch cannot lean on it.
	t.Setenv("CEREBRAS_API_KEY", "")

	// The codex-speakable neighbour is the vacuity guard (codex_selection_test.go): with
	// llamacpp cataloged in the same render, "codex wrote nothing" cannot be mistaken for
	// "the provider table never reached codex's derive". It rides in the USER config with
	// the packs, because a provider address is user-scope only — see codexProbeProvider.
	dir := writeProject(t, `{}`)
	// The llamacpp table is codexProbeProvider's, spelled in TOML: only TOML has the private set
	// the cerebras key must live in (docs/reference/providers.md#the-two-env-sets-public-and-private), and there a variant is selected as
	// <provider>/<variant>.
	writeUserTOML(t, `packs = ["pi", "codex", "cerebras"]

[providers.llamacpp]
endpoints = { openai = { base_url = "http://127.0.0.1:8080/v1" } }
models = { default = "llama" }

[providers.llamacpp.variants.ll-alias]
model = "default"

[providers.cerebras.variants.cb-alias]
model = "default"

[env.secrets]
set = { CEREBRAS_API_KEY = "integration-probe-not-a-real-key" }
`)

	// runCommand rather than runYolo: the flag goes BEFORE the `--` that starts the
	// container command, which runYolo's shape does not allow. Both CLIs in one flag, the
	// spelling a user types.
	r := runCommand(t, dir, append(jailRunArgs(),
		"-p", "pi=llamacpp/ll-alias,codex=cerebras/cb-alias", "--", "true"))
	if r.rc != 0 {
		t.Fatalf("profiled three-pack launch failed: rc %d\n%s", r.rc, r.combined())
	}

	piSettings := readPioencodeSurface(t, dir, "pi", "agent", "settings.json")
	if piSettings.provider != "llamacpp" {
		t.Errorf("pi settings.json defaultProvider = %q, want the provider the profile "+
			"selects", piSettings.provider)
	}
	// The alias, not the alias's name: `default` is what the profile states and
	// `llama` is what llamacpp's `models` map says it means. Reading back the alias
	// name here would mean the lowering never ran.
	//
	// ⚠ NO `[1m]` SUFFIX ON A PI ID, and that is an assertion rather than an omission.
	// `8e901423` found the suffixed spelling is a 400 on both z.ai routes and that pi and
	// opencode carry no `[1m]` handling at all, so the suffix is appended by packs/claude's
	// derive alone, for the ids CLAUDE emits.
	if piSettings.model != "llama" {
		t.Errorf("pi settings.json defaultModel = %q, want llama — the wire-true id "+
			"under the alias the profile's `model` option names, never the alias name "+
			"itself and never a claude-only suffixed spelling",
			piSettings.model)
	}
	// The vacuity guard reads the file the catalog lands in: pi's providers table is
	// yolo's computed models.json, not settings.json, which holds only the selection pair
	// (packs/pi declares the two surfaces separately).
	piModels := readPioencodeSurface(t, dir, "pi", "agent", "models.json")
	requireCataloged(t, piModels.raw, "providers", "llamacpp", "pi models.json")

	config := string(renderedSurface(t, dir, "codex", "config.toml"))
	if m := codexModelProviderAssign.FindStringSubmatch(config); m != nil {
		t.Errorf("codex config.toml carries model_provider = %q for a provider codex "+
			"cannot reach, though the same profile resolved cleanly for pi — the option "+
			"half does not lift the catalog's gate", m[1])
	}
	if m := codexModelAssign.FindStringSubmatch(config); m != nil {
		t.Errorf("codex config.toml carries model = %q beside a model_provider that must "+
			"not exist", m[1])
	}
	for _, row := range codexProviderRow.FindAllStringSubmatch(config, -1) {
		if row[1] == "cerebras" {
			t.Errorf("codex config.toml carries a model_providers.cerebras row, which the " +
				"catalog half drops for an unspeakable protocol")
		}
	}
	if !regexp.MustCompile(`(?m)^\[model_providers\.llamacpp\]`).MatchString(config) {
		t.Fatalf("codex config.toml has no model_providers.llamacpp row — the composed "+
			"table never reached codex's derive, so the absences above prove nothing:\n%s",
			config)
	}
}
