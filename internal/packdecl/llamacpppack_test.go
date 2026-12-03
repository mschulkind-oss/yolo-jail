package packdecl

// llamacpppack_test.go pins the SHIPPED `llamacpp` manifest — local inference as a MODE
// (docs/reference/providers.md#oq-lm1, OQ-LM1: a provider and the profile over it,
// never a parallel `llm_endpoints` key).
//
// It reads packs/llamacpp/pack.json through the production decoder, the way
// agentupdateswiring_test.go reads the tree it is about, because every assertion below is
// a fact an AGENT acts on and none of them is spelled in Go:
//
//   - the anthropic endpoint is the whole of claude's delivery (claude's env derive reads
//     `endpoints.anthropic` or the shorthand, nothing else). Drop it and the flagship
//     agent silently gets no local model at all.
//   - the openai endpoint's `openai-chat-completions` is what makes codex emit NO entry —
//     the honest degradation, since codex speaks `responses` only. Re-spelling it
//     `openai-responses` would produce a config that boots green and fails at the first
//     turn against a stock llama-server.
//   - the ABSENT api_key_env_name is OQ-LM2's ruling made real: the credential pre-flight
//     follows catalog membership, so naming a variable here would REFUSE every launch that
//     selects this pack without one — for a server that skips key validation entirely.
//
// It is not a schema test. The schema has its own cells; this is about the values.

import (
	"os"
	"path/filepath"
	"testing"
)

func llamacppManifest(t *testing.T) *Manifest {
	t.Helper()
	name := ManifestName
	data, err := os.ReadFile(filepath.Join(packsRepoRoot(t), "packs", "llamacpp", name))
	if err != nil {
		name = ManifestTOMLName
		if data, err = os.ReadFile(filepath.Join(packsRepoRoot(t), "packs", "llamacpp", name)); err != nil {
			t.Fatal(err)
		}
	}
	m, problems := decodeManifestNamed(name, data)
	if len(problems) > 0 {
		t.Fatalf("the shipped manifest does not decode clean: %v", problems)
	}
	return m
}

// The mode is a BUNDLE: one provider carrying both protocols, and one profile selecting
// it. Either half alone is a switch that can half-land, which is the failure OQ-LM1 cites.
func TestLlamacppShipsOneProviderAndNoProfileOverIt(t *testing.T) {
	m := llamacppManifest(t)
	providers := m.Providers()
	if len(providers) != 1 || providers[0].Name != "llamacpp" {
		t.Fatalf("providers = %+v, want exactly one named llamacpp", providers)
	}
	p := providers[0]

	for _, tc := range []struct{ protocol, baseURL, wireAPI string }{
		// The origin, NOT .../v1: Claude Code appends its own path segments, and
		// llama-server serves the Anthropic Messages API natively (llama.cpp PR #17570),
		// which is why this pack needs no wire-bridge `needs` entry.
		{"anthropic", "http://localhost:8080", ""},
		{"openai", "http://localhost:8080/v1", "openai-chat-completions"},
	} {
		ep, ok := p.Endpoints[tc.protocol]
		if !ok {
			t.Errorf("no %q endpoint — the agents reading it get no local model", tc.protocol)
			continue
		}
		if ep.BaseURL != tc.baseURL {
			t.Errorf("%s base_url = %q, want %q", tc.protocol, ep.BaseURL, tc.baseURL)
		}
		if ep.WireAPI != tc.wireAPI {
			t.Errorf("%s wire_api = %q, want %q", tc.protocol, ep.WireAPI, tc.wireAPI)
		}
	}
	if len(p.Endpoints) != 2 {
		t.Errorf("endpoints = %v, want exactly the two protocols an agent here speaks", p.Endpoints)
	}

	// The provider is selectable by its own name (OQ-RC3), so the pack ships no profile over it.
	if profiles := m.Profiles(); len(profiles) != 0 {
		t.Fatalf("profiles = %+v, want none: a profile named for its provider is the provider's own name", profiles)
	}
}

// OQ-LM2, the half that is a REFUSAL rather than a value: a local endpoint names no
// credential variable, so the launch's credential pre-flight requires nothing of it. The
// hosted case is served by the user adding `api_key_env_name` in their own config.
func TestLlamacppNamesNoCredentialVariable(t *testing.T) {
	if got := llamacppManifest(t).Providers()[0].APIKeyEnvName; len(got) != 0 {
		t.Errorf("api_key_env_name = %q — a keyless llama-server would now refuse every "+
			"launch that could not deliver that variable", got)
	}
}

// The options are the profile surface, and a profile naming an option the provider does
// not declare is refused — so this list is exactly what a user may tune. `api_timeout_ms`
// is DECLARED WITH A NULL: settable, with no default, because the right ceiling for local
// inference is the user's hardware and guessing one here would be a fact nobody measured.
//
// The six `supports_*`/`max_tokens_field` entries are this provider's COMPAT FACTS — what
// llama-server does and does not support, stated by the provider so no agent's derive has
// to detect it (roadmap 📦 row 2, ruled 2026-09-18: declare, don't detect). They are
// asserted HERE, against the shipped manifest, because the values are the load-bearing
// half: packs/pi/derive.lua translates whatever it is given, so a wrong value here is a
// wrong request against every local server, and a MISSING one is a capability pi silently
// keeps enabled. Transcribed from the block pi's own built-in llama.cpp provider generates
// (pi-coding-agent/dist/extensions/llama/provider.js, toPiModel; verified at the installed
// 0.85.1, 2026-09-18), which is pi's authoritative statement about llama-server.
//
// ⚠ `supports_usage_in_streaming` is the ONE that is "true", and it is the one flag
// docs/research/local-model-endpoints.md's example JSON has stale — its 2026-09-02
// re-verification records the false→true flip between pi 0.82.1 and 0.84.4, and 0.85.1
// still says true. A reader "fixing" it to false by copying that example would be
// reinstating a measured-wrong value.
func TestLlamacppDeclaresTheOptionsAProfileMayTune(t *testing.T) {
	opts := llamacppManifest(t).Providers()[0].Options
	for name, want := range map[string]OptionDefault{
		"model":          {Defaulted: true, Value: "default"},
		"context_window": {Defaulted: true, Value: "32768"},
		"max_tokens":     {Defaulted: true, Value: "8192"},
		"api_timeout_ms": {}, // declared, no default

		"supports_store":              {Defaulted: true, Value: "false"},
		"supports_developer_role":     {Defaulted: true, Value: "false"},
		"supports_reasoning_effort":   {Defaulted: true, Value: "false"},
		"supports_usage_in_streaming": {Defaulted: true, Value: "true"},
		"supports_strict_mode":        {Defaulted: true, Value: "false"},
		"max_tokens_field":            {Defaulted: true, Value: "max_tokens"},

		// claude's attribution header, off for this server (OQ-BR8 moved it here from a
		// profile-gated env): claude's derive reads it.
		"attribution_header": {Defaulted: true, Value: "false"},

		// claude's start-model opt-in (docs/design/model-lists-and-pickers.md MM-D3), declared
		// with no default so a profile over llama.cpp may set it.
		"pin_model": {},
	} {
		got, ok := opts[name]
		if !ok {
			t.Errorf("option %q is not declared — a profile setting it would be refused", name)
			continue
		}
		if got != want {
			t.Errorf("option %q = %+v, want %+v", name, got, want)
		}
	}
	if len(opts) != 12 {
		t.Errorf("options = %v, want only the twelve a derive reads", opts)
	}
	// One alias, and `default` is the name every derive falls back to when a profile
	// states no `model`. The id is what `llama-server --alias` must report.
	if models := llamacppManifest(t).Providers()[0].Models; len(models) != 1 || models["default"] != "llama" {
		t.Errorf("models = %v, want one `default` alias naming the server's --alias", models)
	}
}

// The env half of the bundle (OQ-LM1: a mode is credential, env and model ids TOGETHER).
// Turning claude's attribution header off is the prompt-cache fix for this pairing
// specifically: Claude Code prepends an attribution block to the system prompt, llama.cpp then
// fails prefix reuse and reprocesses the whole prompt every turn. Verified in the SHIPPED
// implementation rather than from the blog post that first reported it — claude 2.1.274
// reads `process.env.CLAUDE_CODE_ATTRIBUTION_HEADER` and returns the empty block when it
// is set falsey.
//
// A PROVIDER OPTION, since OQ-BR8 (docs/reference/providers.md): the header
// is a fact about the server, so the provider declares `attribution_header: "false"` and
// claude's derive turns it into CLAUDE_CODE_ATTRIBUTION_HEADER=0 (pinned end to end in
// internal/packload's providerfacts_test.go). It was an env gated on the profile's NAME, which
// a second profile over llamacpp lost. The pack ships no env at all now: an ungated one would
// reach every process in the jail, and a gated one would key on a name again.
func TestLlamacppDeclaresTheAttributionHeaderAsAProviderOption(t *testing.T) {
	m := llamacppManifest(t)
	if got := m.EnvContributions(); len(got) != 0 {
		t.Errorf("ungated env = %v, want none — a pack env fold reaches every process in "+
			"the jail, selected profile or not", got)
	}
	if gated := m.GatedEnvContributions(); len(gated) != 0 {
		t.Errorf("gated env = %+v, want none — the header is the provider's option", gated)
	}
	opts := m.Providers()[0].Options
	if d, ok := opts["attribution_header"]; !ok || !d.Defaulted || d.Value != "false" {
		t.Errorf("options.attribution_header = %+v, want the declared default \"false\" — without "+
			"it llama.cpp reprocesses the entire prompt on every turn", d)
	}
}

// packsRepoRoot walks up for the directory holding go.mod.
func packsRepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod above the working directory")
		}
		dir = parent
	}
}
