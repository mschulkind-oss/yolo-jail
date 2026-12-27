package config

import (
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

// Unit tests for ValidateConfig's cache_relocations rules, the ones that touch
// the filesystem.

// validateCache runs ValidateConfig over a config containing only
// cache_relocations and returns just the cache_relocations errors.
func validateCache(t *testing.T, workspace, body string) []string {
	t.Helper()
	// Pin the host case explicitly. The target-parent probe is host-only (see
	// validateCacheRelocations), and this project is developed from inside its
	// own jail, where YOLO_VERSION is set — without this the suite would assert
	// host behavior while running as if in a jail.
	t.Setenv("YOLO_VERSION", "")
	errs, _ := ValidateConfig(decode(t, `{"cache_relocations": `+body+`}`), workspace, nil)
	var out []string
	for _, e := range errs {
		if strings.HasPrefix(e, "config.cache_relocations") {
			out = append(out, e)
		}
	}
	return out
}

func TestValidateCacheRelocationsKnownKey(t *testing.T) {
	// Without the knownTopLevelConfigKeys entry every config carrying the key
	// would fail with "unknown key".
	errs, _ := ValidateConfig(decode(t, `{"cache_relocations": {}}`), t.TempDir(), nil)
	for _, e := range errs {
		if strings.Contains(e, "unknown key") {
			t.Errorf("unexpected error: %s", e)
		}
	}
}

func TestValidateCacheRelocationsBadSubdirs(t *testing.T) {
	ws := t.TempDir()
	parent := filepath.Join(ws, "data")
	if err := os.MkdirAll(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(parent, "hf")
	for _, key := range []string{"../etc", "a/b", ".", "..", ""} {
		errs := validateCache(t, ws, `{"`+key+`": "`+target+`"}`)
		if len(errs) != 1 || !strings.Contains(errs[0], "invalid cache folder name") {
			t.Errorf("subdir %q: errors = %v, want one 'invalid cache folder name'", key, errs)
		}
	}
}

func TestValidateCacheRelocationsTargetRules(t *testing.T) {
	ws := t.TempDir()
	parent := filepath.Join(ws, "data")
	if err := os.MkdirAll(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	hf := filepath.Join(parent, "hf")

	cases := []struct {
		name string
		body string
		want string
	}{
		{"relative target", `{"huggingface": "data/hf"}`, "must be an absolute path"},
		{"non-string target", `{"huggingface": 7}`, "expected an absolute host path, written as a string"},
		{"not an object", `["huggingface"]`, "expected a table that maps"},
		{
			"duplicate targets",
			`{"huggingface": "` + hf + `", "uv": "` + hf + `/"}`,
			"is already used by the cache folder",
		},
		{
			"missing target parent",
			`{"huggingface": "` + filepath.Join(ws, "typo", "hf") + `"}`,
			"the folder that holds the target does not exist",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			errs := validateCache(t, ws, tc.body)
			if len(errs) != 1 || !strings.Contains(errs[0], tc.want) {
				t.Errorf("errors = %v, want one containing %q", errs, tc.want)
			}
		})
	}
}

// A missing FINAL segment is fine — storage.EnsureCacheRelocations creates it.
// Only a missing parent is an error (a missing parent means a typo).
func TestValidateCacheRelocationsMissingFinalSegmentIsOK(t *testing.T) {
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	errs := validateCache(t, ws, `{"huggingface": "`+filepath.Join(ws, "data", "hf")+`"}`)
	if len(errs) != 0 {
		t.Errorf("errors = %v, want none", errs)
	}
}

func TestValidateCacheRelocationsRejectsWorkspaceScope(t *testing.T) {
	ws := t.TempDir()
	target := filepath.Join(ws, "hf")
	write(t, filepath.Join(ws, WorkspaceConfigName),
		`{"cache_relocations": {"huggingface": "`+target+`"}}`)

	// ValidateConfig sees only the merged map, so the workspace-scope error can
	// only come from the re-read of the workspace config.
	errs := validateCache(t, ws, `{"huggingface": "`+target+`"}`)
	if len(errs) != 1 {
		t.Fatalf("errors = %v, want exactly one", errs)
	}
	for _, want := range []string{"only your own config can set this", paths.UserConfigDisplayPath()} {
		if !strings.Contains(errs[0], want) {
			t.Errorf("error %q does not name %q", errs[0], want)
		}
	}
}

func TestValidateCacheRelocationsWorkspaceLocalScopeAlsoRejected(t *testing.T) {
	ws := t.TempDir()
	target := filepath.Join(ws, "hf")
	write(t, filepath.Join(ws, WorkspaceLocalConfigName),
		`{"cache_relocations": {"huggingface": "`+target+`"}}`)

	errs := validateCache(t, ws, `{"huggingface": "`+target+`"}`)
	if len(errs) != 1 || !strings.Contains(errs[0], "only your own config can set this") {
		t.Errorf("errors = %v, want one 'only your own config can set this'", errs)
	}
}

// Regression: a valid HOST relocation must not brick jails. In a jail the
// merged config is the host-written snapshot (or the read-only-mounted host user
// config), so it carries the host's targets — paths deliberately absent from the
// jail's mount namespace. Stat'ing them there turned every nested `yolo` run and
// every in-jail `yolo check` into "Invalid jail config". The shape and scope
// rules must still fire; only the filesystem probe is host-only.
func TestValidateCacheRelocationsSkipsTargetParentInJail(t *testing.T) {
	ws := t.TempDir()
	// Use a path under a fresh temp dir: the target's parent must not exist on
	// the host for the missing-parent probe to fire. The old hardcoded
	// /data/relocated/yolo-jail/cache/huggingface path exists on dev machines
	// with cache_relocations configured, making this test host-dependent.
	hostOnly := filepath.Join(t.TempDir(), "nonexistent-parent", "huggingface")
	body := `{"huggingface": "` + hostOnly + `"}`

	if errs := validateCache(t, ws, body); len(errs) != 1 ||
		!strings.Contains(errs[0], "the folder that holds the target does not exist") {
		t.Fatalf("host: errors = %v, want the missing-parent error (typo protection)", errs)
	}

	// validateCache pins YOLO_VERSION=""; set it back to model a jail.
	t.Setenv("YOLO_VERSION", "9.9.9-test")
	errs, _ := ValidateConfig(decode(t, `{"cache_relocations": `+body+`}`), ws, nil)
	for _, e := range errs {
		if strings.HasPrefix(e, "config.cache_relocations") {
			t.Errorf("in jail: unexpected error %q — a valid host config must not brick nested jails", e)
		}
	}

	// Shape errors still fire in a jail: only the fs probe is gated.
	errs, _ = ValidateConfig(decode(t, `{"cache_relocations": {"../etc": "`+hostOnly+`"}}`), ws, nil)
	found := false
	for _, e := range errs {
		if strings.HasPrefix(e, "config.cache_relocations") {
			found = true
		}
	}
	if !found {
		t.Errorf("in jail: bad subdir accepted; shape rules must apply everywhere")
	}
}

// User scope only: no workspace file, valid entry -> clean.
func TestValidateCacheRelocationsUserScopeClean(t *testing.T) {
	ws := t.TempDir()
	target := filepath.Join(ws, "hf")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if errs := validateCache(t, ws, `{"huggingface": "`+target+`"}`); len(errs) != 0 {
		t.Errorf("errors = %v, want none", errs)
	}
}

// repo_path was retired (2026-07-23). It is still a KNOWN key (so an existing
// config does not hard-error on upgrade), but the resolver no longer reads it —
// so its presence must yield a deprecation WARNING, never an error.
func TestValidateRepoPathRetiredIsWarnNotError(t *testing.T) {
	errs, warns := ValidateConfig(decode(t, `{"repo_path": "/home/matt/code/yolo-jail"}`), t.TempDir(), nil)
	for _, e := range errs {
		if strings.Contains(e, "repo_path") {
			t.Errorf("repo_path produced an error, want warning only: %q", e)
		}
	}
	found := false
	for _, w := range warns {
		if strings.HasPrefix(w, "config.repo_path:") {
			found = true
		}
	}
	if !found {
		t.Errorf("expected a config.repo_path deprecation warning, got warns=%v", warns)
	}
}

// A non-string repo_path is still a type error (guards the value shape even for
// a retired key, so a malformed config is not silently accepted).
func TestValidateRepoPathNonStringStillErrors(t *testing.T) {
	errs, _ := ValidateConfig(decode(t, `{"repo_path": 42}`), t.TempDir(), nil)
	found := false
	for _, e := range errs {
		if strings.Contains(e, "config.repo_path: expected a string path") {
			found = true
		}
	}
	if !found {
		t.Errorf("expected a repo_path type error, got errs=%v", errs)
	}
}

// host_claude_files and host_pi_files were RETIRED (2026-07-23): the host-file
// set is yolo-declared and non-widenable, so a workspace config can no longer
// widen which host files cross the credential boundary. Both keys are dropped
// from knownTopLevelConfigKeys and now hard-error as unknown keys, exactly like
// the retired `docker` runtime — "pretend they never existed" (plan §10.4 D4).
//
// WHERE the set is declared has moved twice and the boundary has not. It was
// `internal/agents.AgentSpec.HostFiles`, a fixed per-agent Go constant; it is now
// each pack's `reads-host` contribution, gated on the pack's content ORIGIN —
// embedded packs ship with yolo and carry its authority, a fetched pack is refused
// outright (packload.HonoredHostFiles, run/packhostgrants.go). Config reads into
// neither, which is the property this test pins.
func TestRetiredHostFilesKeysAreUnknown(t *testing.T) {
	for _, key := range []string{"host_pi_files", "host_claude_files"} {
		errs, _ := ValidateConfig(decode(t, `{"`+key+`": ["settings.json"]}`), t.TempDir(), nil)
		want := "config." + key + ": unknown key"
		found := false
		for _, e := range errs {
			if e == want {
				found = true
			}
		}
		if !found {
			t.Errorf("key %q: want %q in errs, got %v", key, want, errs)
		}
	}
}

// agentsErrs runs ValidateConfig over a config carrying only `agents`, on the HOST
// (YOLO_VERSION cleared), and returns just the config.agents errors.
func agentsErrs(t *testing.T, body string) []string {
	t.Helper()
	t.Setenv("YOLO_VERSION", "")
	errs, _ := ValidateConfig(decode(t, `{"agents": `+body+`}`), t.TempDir(), nil)
	return withPrefix(errs, "config.agents")
}

// agentsInJail is agentsErrs' in-jail twin, returning (errors, warnings).
func agentsInJail(t *testing.T, body string) ([]string, []string) {
	t.Helper()
	t.Setenv("YOLO_VERSION", "test")
	errs, warns := ValidateConfig(decode(t, `{"agents": `+body+`}`), t.TempDir(), nil)
	return withPrefix(errs, "config.agents"), withPrefix(warns, "config.agents")
}

func withPrefix(msgs []string, prefix string) []string {
	var out []string
	for _, m := range msgs {
		if strings.HasPrefix(m, prefix) {
			out = append(out, m)
		}
	}
	return out
}

// The `agents` key is DELETED, so a config carrying it must be REJECTED on the host —
// not ignored, and not quietly accepted. Ignoring it would be the worst outcome
// available: the user asked for claude, yolo silently gives them nothing, and
// nothing in the jail can explain why.
// Every shape the key ever took — a valid list, an empty one, null, a bare string, a
// list naming the long-retired `gemini` — must land on the IDENTICAL verdict, because
// the key is gone and its CONTENTS are no longer a question yolo answers. Asserting
// byte-equality across shapes rather than merely "each is rejected" is what pins that:
// a reintroduced per-shape branch (a different message for `[]`, say, or the old
// unknown-agent typo check firing on `["gemini"]`) would otherwise pass unnoticed.
func TestValidateAgentsKeyIsRejected(t *testing.T) {
	shapes := []string{`["claude"]`, `[]`, `null`, `"claude"`, `["gemini"]`}
	var first []string
	for i, body := range shapes {
		errs := agentsErrs(t, body)
		if len(errs) == 0 {
			t.Errorf("agents=%s: want a rejection, got none", body)
			continue
		}
		if i == 0 {
			first = errs
			continue
		}
		if strings.Join(errs, "\n") != strings.Join(first, "\n") {
			t.Errorf("agents=%s produced a shape-specific verdict:\n got %v\nwant %v",
				body, errs, first)
		}
	}
}

// INSIDE a jail the same key is a WARNING, not an error, and this is the regression for
// a real wedge: LoadConfig prefers the host-generated, gitignored config snapshot in a
// jail, so a snapshot still carrying `agents` made every nested launch refuse to start
// over a key the in-jail user cannot fix at its source. Worse, `yolo check` — the command
// the error text tells you to run — merges the user and workspace files directly and
// never reads the snapshot, so it reported that same config "semantically valid".
// Reproduced by hand before the fix: `yolo --dry-run -- true` printed "Invalid jail
// config" while `yolo check --no-build` passed on the identical fixture.
//
// It must still be REPORTED in-jail. Dropping it entirely would hide a real stale
// snapshot; the warning names the host config as the place to remove it.
func TestValidateAgentsIsAWarningInJail(t *testing.T) {
	errs, warns := agentsInJail(t, `["claude"]`)
	if len(errs) != 0 {
		t.Errorf("in a jail the key must not be a hard error — the config is the "+
			"host-written snapshot, so this refuses every nested launch: %v", errs)
	}
	if len(warns) != 1 {
		t.Fatalf("want exactly one config.agents warning in a jail, got %d: %v",
			len(warns), warns)
	}
	if !strings.Contains(warns[0], "no longer reads this key") || !strings.Contains(warns[0], "on the host") {
		t.Errorf("the in-jail warning must say the key is removed AND that the fix is on "+
			"the host (the snapshot is generated, not authored): %q", warns[0])
	}
}

// A retired key earns a RETIREMENT message, not a bare "unknown key": "unknown"
// reads like a typo and sends the reader hunting for the correct spelling of
// something that no longer exists. Same treatment `docker` gets in validateRuntime
// and `env` gets in validateEnvSources — and the message must point at what
// replaced it, which is `packs`.
func TestValidateAgentsRetirementMessageNamesPacks(t *testing.T) {
	errs := agentsErrs(t, `["claude"]`)
	var retirement string
	for _, e := range errs {
		if strings.Contains(e, "no longer reads this key") {
			retirement = e
		}
	}
	if retirement == "" {
		t.Fatalf("no REMOVED message among %v", errs)
	}
	for _, want := range []string{"packs", "pack"} {
		if !strings.Contains(retirement, want) {
			t.Errorf("retirement message %q does not mention %q", retirement, want)
		}
	}
}

// `agents` stays IN knownTopLevelConfigKeys even though the key is deleted, so the
// user gets ONE targeted error instead of two reports of the same problem.
//
// Dropping it from the set also produced a generic "config.agents: unknown key"
// alongside the retirement message — verified by hand, `yolo check` printed both
// lines. The retirement message already says the key is gone AND what to do
// instead, so the bare one adds nothing and makes the output look like two
// separate mistakes. This is the same reason `repo_path` stays listed.
//
// The key is still a hard ERROR, not a warning: it is deleted, not merely
// deprecated, so a config naming it cannot be honored.
func TestValidateAgentsRetiredIsTheOnlyError(t *testing.T) {
	if _, known := knownTopLevelConfigKeys["agents"]; !known {
		t.Error("`agents` must stay in knownTopLevelConfigKeys so the retirement " +
			"message is the ONLY error — otherwise the generic unknown-key error " +
			"duplicates it")
	}
	errs := agentsErrs(t, `["claude"]`)
	if len(errs) != 1 {
		t.Errorf("want exactly one config.agents error, got %d: %v", len(errs), errs)
	}
	for _, e := range errs {
		if e == "config.agents: unknown key" {
			t.Errorf("the bare unknown-key error duplicates the retirement message: %v", errs)
		}
	}
}

// A config with NO `agents` key must stay clean. The obvious regression if the
// retirement check ever conflates "absent" with "nil".
func TestValidateAgentsAbsentIsClean(t *testing.T) {
	t.Setenv("YOLO_VERSION", "")
	errs, _ := ValidateConfig(decode(t, `{}`), t.TempDir(), nil)
	for _, e := range errs {
		if strings.HasPrefix(e, "config.agents") {
			t.Errorf("unexpected error on a config without the key: %s", e)
		}
	}
}

// SelectedAgents is a shim that returns the EMPTY set now that there is no key to read.
// The load-bearing assertion is EMPTINESS, and that it holds for EVERY input — including
// a config that still names agents, which must not be honored just because it parses.
//
// The non-nil check is kept but is no longer load-bearing, and this comment says so on
// purpose: it used to guard ResolveAgents' nil -> DefaultAgents fallback, which is gone,
// along with the YOLO_AGENTS env var nil could have been serialized into as `null`. Left
// as a cheap shape pin, not as a hazard guard — a reader who finds it should not conclude
// the old fallback is still out there.
func TestSelectedAgentsIsEmptyAndNonNil(t *testing.T) {
	for _, src := range []string{`{}`, `{"agents": ["claude"]}`, `{"agents": []}`} {
		got := SelectedAgents(decode(t, src))
		if len(got) != 0 {
			t.Errorf("SelectedAgents(%s) = %v, want empty — a config naming agents must "+
				"not be honored", src, got)
		}
		if got == nil {
			t.Errorf("SelectedAgents(%s) returned nil, want a non-nil empty slice", src)
		}
	}
}

// The `agents` key was overrideListKeys' only member, and its replace-wholesale
// merge is what let a repo-committed, agent-editable workspace config decide agent
// selection — and through it which host files mounted (the hole validateAgentsScope
// existed to plug). With the key gone the exception has no members, so EVERY list
// key union-merges, and the mechanism went with it rather than sitting inert waiting
// to reopen that class of hole for whatever key got added next.
//
// This drives EVERY top-level key rather than a hand-picked pair, because the claim is
// universal and a two-key version does not pin it: `packages` and `mcp_presets` union
// both before and after the removal, so a resurrected override-list carrying some OTHER
// key would leave such a test green. Any key excluded from the union is a
// replace-wholesale exception, which is what must not exist.
func TestMergeConfigUnionsEveryListKey(t *testing.T) {
	for key := range knownTopLevelConfigKeys {
		base := decode(t, `{"`+key+`": ["a"]}`)
		over := decode(t, `{"`+key+`": ["b"]}`)
		v, _ := MergeConfig(base, over).Get(key)
		got, _ := v.([]any)
		if len(got) != 2 || got[0] != "a" || got[1] != "b" {
			t.Errorf("%s = %v, want [a b] — a list key that does not union is a "+
				"replace-wholesale exception, and overrideListKeys was deleted so that "+
				"no such exception exists", key, got)
		}
	}
}

// ResolveConfinement is the residue slice 9 retires (setupsretired.go refuses the key itself): it
// never fails, and an unknown or absent value reads as the jail notch, never the host.
func TestResolveConfinementNeverReachesTheHostByAccident(t *testing.T) {
	for in, want := range map[string]Confinement{
		`{"confinement":"guest"}`:   ConfinementGuest,
		`{"confinement":"host"}`:    ConfinementHost,
		`{"confinement":"sandbox"}`: ConfinementJail,
		`{}`:                        ConfinementJail,
	} {
		if got := ResolveConfinement(decode(t, in)); got != want {
			t.Errorf("ResolveConfinement(%s) = %q, want %q", in, got, want)
		}
	}
}

func TestValidateProviders(t *testing.T) {
	hostScope(t)
	valid := `{"providers": {
		"glm": {
			"endpoints": {
				"openai": {"base_url": "https://open.bigmodel.cn/api/paas/v4", "wire_api": "openai-chat-completions"}
			},
			"api_key_env_name": "GLM_API_KEY",
			"models": {"default": "glm-4-plus", "fast": "glm-4-flash"},
			"capabilities": ["code_editing"]
		},
		"bedrock": {
			"wire_api": "anthropic",
			"region": "us-east-1",
			"models": {"default": "us.anthropic.claude-opus-5[1m]"}
		},
		"zai": {
			"api_key_env_name": "ZAI_API_KEY",
			"endpoints": {
				"anthropic": {"base_url": "https://api.z.ai/api/anthropic"},
				"openai": {"base_url": "https://api.z.ai/api/paas/v4", "wire_api": "openai-chat-completions"}
			}
		},
		"named_only": {},
		"disabled_provider": null
	}}`
	errs, _ := ValidateConfig(decode(t, valid), t.TempDir(), nil)
	for _, e := range errs {
		if strings.HasPrefix(e, "config.providers") {
			t.Errorf("valid providers should pass validation, got error: %s", e)
		}
	}

	invalid := `{"providers": {
		"bad": {
			"endpoints": {"openai": {"base_url": 123}},
			"api_key_env_name": "123-bad-name",
			"models": "not-an-object",
			"unknown_key": "xyz"
		}
	}}`
	errs, _ = ValidateConfig(decode(t, invalid), t.TempDir(), nil)
	var provErrs []string
	for _, e := range errs {
		if strings.HasPrefix(e, "config.providers") {
			provErrs = append(provErrs, e)
		}
	}
	if len(provErrs) < 3 {
		t.Errorf("expected multiple provider validation errors, got: %v", provErrs)
	}
	named := false
	for _, e := range provErrs {
		// The message names the key it is about, not the one it replaced — a user
		// who wrote the new spelling must be able to find their own line in the error.
		if strings.Contains(e, ".api_key_env_name: invalid env var name") {
			named = true
		}
	}
	if !named {
		t.Errorf("expected an api_key_env_name error naming the new key, got: %v", provErrs)
	}
}

// OQ-CN1 (docs/reference/providers.md): a user's provider entry may list its
// credential variables, by the same rule a pack manifest follows (packdecl.EnvNames) — a
// non-empty list of valid, distinct names.
func TestValidateProviderCredentialVariableList(t *testing.T) {
	ok := `{"providers": {"routes": {"api_key_env_name": ["ROUTE_BEARER", "ROUTE_ID"]}}}`
	errs, _ := ValidateConfig(decode(t, ok), t.TempDir(), nil)
	for _, e := range errs {
		if strings.Contains(e, "api_key_env_name") {
			t.Errorf("a list of valid names must pass, got: %s", e)
		}
	}
	for _, bad := range []string{`[]`, `["OK", 3]`, `["BAD-NAME"]`, `["DUP", "DUP"]`} {
		body := `{"providers": {"routes": {"api_key_env_name": ` + bad + `}}}`
		errs, _ := ValidateConfig(decode(t, body), t.TempDir(), nil)
		found := false
		for _, e := range errs {
			if strings.Contains(e, "config.providers.routes.api_key_env_name") {
				found = true
			}
		}
		if !found {
			t.Errorf("api_key_env_name %s must be refused, got: %v", bad, errs)
		}
	}
}

// model_options is now the INTERNAL normalized form, so the user-facing spelling under test is
// the object form of a `models.<alias>` value. Core checks the closed field set, the required
// wire `id`, and each fact's JSON type; what a fact means stays the derive's business.
func TestValidateProviderModelObjects(t *testing.T) {
	valid := []string{
		`{"kilo": {"models": {"default": "deepseek-v4.1-flash"}}}`, // the string shorthand
		`{"kilo": {"models": {"default": null}}}`,                  // null deletes the alias
		`{"kilo": {"models": {"default": {"id": "deepseek-v4.1-flash"}}}}`,
		`{"kilo": {"models": {"default": {"id": "deepseek-v4.1-flash", "name": "DeepSeek V4.1 Flash", "reasoning": true, "input": ["text", "image"], "cost": {"input": 0.3, "output": 1.2, "cache_read": 0.006, "cache_write": 0}, "context_window": 1048576, "max_tokens": 384000}}}}`,
		`{"kilo": {"models": {"fast": "glm-5.3-flash", "smart": {"id": "glm-5.3", "reasoning": false}}}}`,
		// The maker (docs/reference/providers.md OQ-BR9): one lowercase token, open vocabulary.
		`{"bedrock": {"models": {"kimi": {"id": "moonshotai.kimi-k3", "vendor": "moonshotai"}}}}`,
		`{"bedrock": {"models": {"x": {"id": "m", "vendor": "z.ai"}}}}`,
		// `description`, the second line claude's picker shows (docs/design/
		// model-lists-and-pickers.md §7.3): a pack's `models` entry carries one, and a user's
		// own entry must be able to say what a pack's can.
		`{"kilo": {"models": {"smart": {"id": "glm-5.3", "description": "Balanced"}}}}`,
		// The pi model-list pair (docs/reference/providers.md §"Per-model OpenRouter routing"):
		// `base` is a catalog id, `openrouter_routing` an object sent verbatim to OpenRouter.
		`{"openrouter": {"models": {"floor": {"id": "deepseek/deepseek-v4.1-flash:floor", "base": "deepseek/deepseek-v4.1-flash", "openrouter_routing": {"order": ["streamlake", "morph"], "allow_fallbacks": false}}}}}`,
		`{"openrouter": {"models": {"plain": {"id": "x", "openrouter_routing": {}}}}}`,
		// `wire_id`, the id a row SENDS where its `id` is a client spelling, so one provider
		// carries a model at two windows: the full-window alias and a narrowed twin naming the
		// same wire id (the downstream handoff's fix 14).
		`{"openrouter": {"models": {"floor": {"id": "deepseek/deepseek-v4.1-flash:floor"}, "floor-200k": {"id": "deepseek/deepseek-v4.1-flash:floor@200k", "wire_id": "deepseek/deepseek-v4.1-flash:floor", "context_window": 204800}}}}`,
		`{"openrouter": {"models": {"x": {"id": "m", "wire_id": null}}}}`,
		// The readable rows (RC-D29): keyed by the id they send, with no `id`, beside a provider's
		// `every_model`, a twin and a compaction window, and an empty row the catalog fills (C7).
		`{"bedrock": {"every_model": {"context": 200000, "price": {"input": 1, "output": 2}}, "models": {"global.anthropic.claude-opus-5-5": {"name": "Opus 5.5", "compact_at": 150000}, "opus-200k": {"twin_of": "global.anthropic.claude-opus-5-5", "context": 200000}, "zai.glm-5": {}, "legacy": "wire-x"}}}`,
	}
	for _, body := range valid {
		if errs := providerErrors(t, body); len(errs) != 0 {
			t.Errorf("valid models %s: unexpected errors %v", body, errs)
		}
	}

	invalid := []struct{ body, want string }{
		{`{"kilo": {"models": {"default": 5}}}`, ".models.default: expected a model id string or an object"},
		// A row without `id` is a readable row only when it spells no legacy-only key (RC-D29); one
		// that writes `context_window`, `input` or `cost` is a legacy row missing its wire id.
		{`{"kilo": {"models": {"default": {"context_window": 1000}}}}`, ".models.default.id: required"},
		{`{"kilo": {"models": {"default": {"reasoning": true, "foo": 1}}}}`, "providers.kilo.models.default.foo"},
		{`{"kilo": {"every_model": {"context": "big"}}}`, "providers.kilo"},
		{`{"kilo": {"models": {"default": {"id": ""}}}}`, ".models.default.id: expected a non-empty string"},
		{`{"kilo": {"models": {"default": {"id": "m", "foo": 1}}}}`, ".models.default.foo: unknown key"},
		{`{"kilo": {"models": {"default": {"id": "m", "reasoning": "true"}}}}`, ".models.default.reasoning: expected true or false"},
		{`{"kilo": {"models": {"default": {"id": "m", "input": "text"}}}}`, ".models.default.input: expected an array"},
		{`{"kilo": {"models": {"default": {"id": "m", "input": ["audio"]}}}}`, ".models.default.input: expected \"text\" or \"image\""},
		{`{"kilo": {"models": {"default": {"id": "m", "cost": {"input": 1}}}}}`, ".models.default.cost.output: required"},
		{`{"kilo": {"models": {"default": {"id": "m", "cost": {"input": 1, "output": 2, "cache_read": 3, "cache_write": 4, "cacheRead": 5}}}}}`, ".models.default.cost.cacheRead: unknown key"},
		{`{"kilo": {"models": {"default": {"id": "m", "context_window": -1}}}}`, ".models.default.context_window: expected a positive number"},
		{`{"bedrock": {"models": {"x": {"id": "m", "vendor": "OpenAI"}}}}`, ".models.x.vendor: expected the model's maker as one lowercase token"},
		{`{"bedrock": {"models": {"x": {"id": "m", "vendor": ""}}}}`, ".models.x.vendor: expected the model's maker"},
		{`{"bedrock": {"models": {"x": {"id": "m", "vendor": "open ai"}}}}`, ".models.x.vendor: expected the model's maker"},
		{`{"bedrock": {"models": {"x": {"id": "m", "vendor": 7}}}}`, ".models.x.vendor: expected the model's maker"},
		{`{"kilo": {"models": {"default": {"id": "m", "description": ""}}}}`, ".models.default.description: expected a non-empty string"},
		{`{"kilo": {"models": {"default": {"id": "m", "base": 5}}}}`, ".models.default.base: expected a non-empty model id string"},
		{`{"kilo": {"models": {"default": {"id": "m", "base": ""}}}}`, ".models.default.base: expected a non-empty model id string"},
		{`{"kilo": {"models": {"default": {"id": "m", "openrouter_routing": []}}}}`, ".models.default.openrouter_routing: expected an object"},
		{`{"kilo": {"models": {"default": {"id": "m", "openrouter_routing": "order"}}}}`, ".models.default.openrouter_routing: expected an object"},
		{`{"kilo": {"models": {"default": {"id": "m", "wire_id": ""}}}}`, ".models.default.wire_id: expected a non-empty model id string"},
		{`{"kilo": {"models": {"default": {"id": "m", "wire_id": 5}}}}`, ".models.default.wire_id: expected a non-empty model id string"},
		// pi's own spelling names yolo's, and `variants` names the one-alias-per-variant form.
		{`{"kilo": {"models": {"default": {"id": "m", "wireId": "w"}}}}`, ".models.default.wireId: unknown key — the wire id is spelled `wire_id`"},
		{`{"kilo": {"models": {"default": {"id": "m", "variants": {}}}}}`, ".models.default.variants: unknown key — declare each variant as its own alias"},
	}
	for _, tc := range invalid {
		errs := providerErrors(t, tc.body)
		found := false
		for _, e := range errs {
			if strings.Contains(e, tc.want) {
				found = true
			}
		}
		if !found {
			t.Errorf("models %s: want an error containing %q, got %v", tc.body, tc.want, errs)
		}
	}
}

// providerErrors runs ValidateConfig over a providers block and returns only the
// config.providers.* diagnostics.
func providerErrors(t *testing.T, body string) []string {
	t.Helper()
	t.Setenv("YOLO_VERSION", "") // the host view: the retirement checks differ in-jail
	errs, _ := ValidateConfig(decode(t, `{"providers": `+body+`}`), t.TempDir(), nil)
	var out []string
	for _, e := range errs {
		if strings.HasPrefix(e, "config.providers") {
			out = append(out, e)
		}
	}
	return out
}

// wire_api is yolo's CANONICAL protocol name (docs/reference/providers.md — canonical vocabulary, OQ-PT1):
// the derives translate it into each agent's own spelling, and a name outside the set
// translates to nothing, so it would reach every consumer as no protocol — silently, from
// a jail that booted green. The vocabulary is closed for the reason Rule 4 closes any
// fixed syntactic slot (docs/reference/providers.md#how-the-table-composes), and the set itself is
// packdecl's — the layer a manifest declares the same field in.
func TestValidateProvidersWireAPIIsAClosedEnum(t *testing.T) {
	for _, api := range packdecl.KnownWireAPIs() {
		errs := providerErrors(t, `{"glm": {"wire_api": "`+api+`"}}`)
		if len(errs) != 0 {
			t.Errorf("wire_api %q is in the vocabulary, got error: %v", api, errs)
		}
	}
	errs := providerErrors(t, `{"glm": {"wire_api": "totally-not-a-wire-api"}}`)
	if len(errs) != 1 {
		t.Fatalf("want exactly one wire_api error, got: %v", errs)
	}
	for _, api := range packdecl.KnownWireAPIs() {
		if !strings.Contains(errs[0], api) {
			t.Errorf("the error must name the vocabulary it wants, missing %q: %s", api, errs[0])
		}
	}
	if errs := providerErrors(t, `{"glm": {"wire_api": 4}}`); len(errs) != 1 {
		t.Errorf("a non-string wire_api is still one error, got: %v", errs)
	}
}

// TestWireAPIEnumIsPackdeclsSet pins the ONE-SET claim from the config side:
// validateWireAPI asks packdecl for the enum (KnownWireAPIs), so a wire_api a manifest
// may declare is exactly the wire_api a user may write — the two validators cannot
// disagree about what a provider is. The sweep fails the day a fifth value reaches one
// layer without the other, which each layer's own closed-enum test above would survive:
// both would still be self-consistent, and a manifest would validate for an author whose
// config the same value refused.
func TestWireAPIEnumIsPackdeclsSet(t *testing.T) {
	probes := append(append([]string{}, packdecl.KnownWireAPIs()...),
		"", "openai-chatt", "Anthropic", "chat",
		// The spellings OQ-PT1 retired: unknown now, exactly as a value this build never
		// knew would be.
		"openai-chat", "openai-completions", "responses")
	for _, v := range probes {
		t.Run("value="+v, func(t *testing.T) {
			errs := providerErrors(t, `{"glm": {"wire_api": "`+v+`"}}`)
			accepted := len(errs) == 0
			if accepted != packdecl.KnownWireAPI(v) {
				t.Errorf("config accepts wire_api %q = %v, packdecl.KnownWireAPI = %v — the "+
					"enum has drifted between the config layer and the manifest layer", v, accepted,
					packdecl.KnownWireAPI(v))
			}
		})
	}
}

// `https://user:tok@host/v1` is a credential in a git-tracked config file, and this rule
// is the check (docs/reference/providers.md#principles): a base_url routes an ADDRESS, and the
// credential travels by NAME through api_key_env_name.
//
// Asked of `endpoints.<protocol>.base_url`, which is the only address spelling a user has
// since protocol-resolution.md deleted the bare one. The rule did not change with the
// field: an address is an address wherever it is written.
func TestValidateProvidersBaseURLMustBeAnAddress(t *testing.T) {
	for _, u := range []string{
		"http://host.example/v1",
		"https://host.example/v1",
		"https://open.bigmodel.cn/api/paas/v4",
	} {
		if errs := providerErrors(t, `{"glm": {"endpoints": {"openai": {"base_url": "`+u+`"}}}}`); len(errs) != 0 {
			t.Errorf("base_url %q is a usable address, got error: %v", u, errs)
		}
	}
	for _, u := range []string{
		"ftp://host.example/v1",            // not a wire protocol yolo can speak
		"file:///etc/hosts",                // a fact about this machine, not a service
		"host.example/v1",                  // no scheme at all
		"https://user:tok@host.example/v1", // the credential the rule exists for
		"https://user@host.example/v1",     // userinfo without a password counts too
	} {
		errs := providerErrors(t, `{"glm": {"endpoints": {"openai": {"base_url": "`+u+`"}}}}`)
		if len(errs) != 1 {
			t.Errorf("base_url %q should be refused once, got: %v", u, errs)
			continue
		}
		if strings.Contains(errs[0], "expected a string") {
			t.Errorf("the refusal should say WHY, not the type: %s", errs[0])
		}
	}
}

// The §5 endpoint map: per-protocol objects whose contents are schema like any other.
func TestValidateProvidersEndpoints(t *testing.T) {
	valid := `{"zai": {"endpoints": {
		"anthropic": {"base_url": "https://api.z.ai/api/anthropic"},
		"openai": {"base_url": "https://api.z.ai/api/paas/v4", "wire_api": "openai-chat-completions"}
	}}}`
	if errs := providerErrors(t, valid); len(errs) != 0 {
		t.Errorf("valid endpoints should pass, got: %v", errs)
	}

	for _, body := range []string{
		// Not a map of objects.
		`{"zai": {"endpoints": "https://api.z.ai/api/paas/v4"}}`,
		`{"zai": {"endpoints": {"openai": "https://api.z.ai/api/paas/v4"}}}`,
		// The URL rule and the wire vocabulary hold one level down too.
		`{"zai": {"endpoints": {"openai": {"base_url": "https://u:pw@api.z.ai/v4"}}}}`,
		`{"zai": {"endpoints": {"openai": {"base_url": 4}}}}`,
		`{"zai": {"endpoints": {"openai": {"base_url": "https://api.z.ai/v4", "wire_api": "chat"}}}}`,
		// An unknown key inside an endpoint is refused, not inherited.
		`{"zai": {"endpoints": {"openai": {"base_url": "https://api.z.ai/v4", "models": {}}}}}`,
	} {
		if errs := providerErrors(t, body); len(errs) == 0 {
			t.Errorf("expected a refusal for %s", body)
		}
	}
}

// OQ-CS8 deleted the env_shape vocabulary whole (2026-09-02): the provider→environment
// binding lives in the agent pack's derive.lua now, so a user `env_shape` key is an
// ordinary unknown key — the same refusal every other retired spelling gets, pinned
// here so the retirement cannot silently re-admit it.
func TestValidateProvidersEnvShapeIsRetired(t *testing.T) {
	errs := providerErrors(t, `{"bedrock": {"env_shape": {"anthropic": {"AWS_REGION": "{region}"}}}}`)
	if len(errs) == 0 {
		t.Error("`env_shape` was deleted with its vocabulary (OQ-CS8); a config carrying it " +
			"must be refused as an unknown key")
	}
}

// THE SINGLE-PROTOCOL SHORTHAND IS REMOVED (protocol-resolution.md), and the refusal
// names the explicit spelling — the shape `journal` and `host_processes` already use for a
// retired key.
//
// This REPLACES the old coexistence test (base_url beside endpoints was OQ-PT2's ambiguity)
// rather than sitting beside it: the pair is unrepresentable once one half is gone, and the
// shorthand carried the same ambiguity ALONE — pi read a bare URL as its openai endpoint,
// claude as its anthropic one, so one line pointed two agents at two different services.
func TestValidateProvidersShorthandIsRemoved(t *testing.T) {
	for _, body := range []string{
		`{"glm": {"base_url": "https://api.z.ai/api/paas/v4"}}`,
		// Beside `endpoints` too — the old coexistence case, which now earns the same one
		// message rather than a second one about the pair.
		`{"glm": {"base_url": "https://api.z.ai/api/paas/v4",
		  "endpoints": {"openai": {"base_url": "https://api.z.ai/api/paas/v4"}}}}`,
		// A malformed value earns the removal message and NOT a type error: telling
		// someone their deleted key has the wrong shape is two contradictory instructions
		// about one line.
		`{"glm": {"base_url": 123}}`,
	} {
		errs := providerErrors(t, body)
		if len(errs) != 1 {
			t.Fatalf("want exactly one message for a removed key, got: %v", errs)
		}
		if !strings.Contains(errs[0], "no longer reads this key") {
			t.Errorf("the refusal must say the key is removed: %s", errs[0])
		}
		for _, want := range []string{
			"endpoints.anthropic.base_url", "endpoints.openai.base_url",
		} {
			if !strings.Contains(errs[0], want) {
				t.Errorf("the refusal must name the explicit spelling %q: %s", want, errs[0])
			}
		}
		if strings.Contains(errs[0], "expected a string") {
			t.Errorf("a removed key must not also be type-checked: %s", errs[0])
		}
	}
}

// A WORKSPACE config carrying the shorthand gets the REMOVAL message and not the
// user-scope one. Two contradictory instructions about one line is the failure mode, and
// the scope rule is unchanged for the spelling that still exists.
func TestTheRemovedShorthandIsNotAlsoAScopeError(t *testing.T) {
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "yolo-jail.jsonc"),
		[]byte(`{"providers": {"glm": {"base_url": "https://api.z.ai/api/paas/v4"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("YOLO_VERSION", "")
	errs, _ := ValidateConfig(decode(t,
		`{"providers": {"glm": {"base_url": "https://api.z.ai/api/paas/v4"}}}`), ws, nil)
	var provErrs []string
	for _, e := range errs {
		if strings.HasPrefix(e, "config.providers") {
			provErrs = append(provErrs, e)
		}
	}
	if len(provErrs) != 1 || !strings.Contains(provErrs[0], "no longer reads this key") {
		t.Errorf("a removed key in a workspace config earns ONE message, the removal: %v", provErrs)
	}
}

// ...and the other half of rule 1: a provider that is a NAME only — the thing a
// requires_provider assertion or a profile selection points at — is not an error.
func TestValidateProvidersWithNoAddressIsLegal(t *testing.T) {
	if errs := providerErrors(t, `{"bedrock": {"region": "us-east-1"}}`); len(errs) != 0 {
		t.Errorf("a provider that exists to be named is legal, got: %v", errs)
	}
}

// `options` is the profile surface a provider DECLARES (docs/reference/providers.md
// §5.2, OQ-CS4): a flat map of option name to default, with null meaning *declared, no
// default* rather than delete (that doc's §"How the table composes", the options-map
// carve-out). It is a config key as well as a manifest field — a user may declare a
// provider of their own, or add an option to one a pack ships — and until it was in
// knownProviderKeys the reference documented a key this layer refused.
func TestValidateProvidersOptionsIsADeclaredSurface(t *testing.T) {
	if _, listed := knownProviderKeys["options"]; !listed {
		t.Fatal("`options` must be in knownProviderKeys — the reference documents it, and " +
			"the generic unknown-key error is what a documented key must never earn")
	}
	errs := providerErrors(t, `{"zai": {
		"endpoints": {"anthropic": {"base_url": "https://api.z.ai/api/anthropic"}},
		"options": {"model": "default", "thinking": null}}}`)
	if len(errs) != 0 {
		t.Errorf("a declared options block passes validation, got: %v", errs)
	}
}

// The census is the option NAME set, and the values are free — what `model` means is the
// derive's business, and core validates no value (docs/reference/providers.md §"Profiles
// and options"). So the only shape a value can have is string or null, and anything else
// is an author's typo that must not silently become "declared, no default".
func TestValidateProvidersOptionsRefusesANonScalarValue(t *testing.T) {
	for name, value := range map[string]string{
		"number": `{"model": 3}`,
		"bool":   `{"model": true}`,
		"object": `{"model": {"alias": "glm-5.3[1m]"}}`,
		"array":  `{"model": ["glm-5.3[1m]"]}`,
	} {
		errs := providerErrors(t, `{"zai": {"options": `+value+`}}`)
		found := ""
		for _, e := range errs {
			if strings.HasPrefix(e, "config.providers.zai.options.model") {
				found = e
			}
		}
		if found == "" {
			t.Errorf("%s: a non-scalar option value must be refused, got %v", name, errs)
			continue
		}
		if !strings.Contains(found, "expected a string, or null") {
			t.Errorf("%s: the refusal should say what a value may be, got %q", name, found)
		}
		if !strings.Contains(found, "no default value") {
			t.Errorf("%s: the refusal should correct the null reading a reader will assume, got %q", name, found)
		}
	}
}

// An empty option name declares a key no profile can spell, and the census refusal
// downstream would quote it — packdecl refuses the same emptiness in a manifest
// (validateContributions), so the config layer refuses it here.
func TestValidateProvidersOptionsRefusesAnEmptyName(t *testing.T) {
	errs := providerErrors(t, `{"zai": {"options": {"": "default"}}}`)
	found := false
	for _, e := range errs {
		if strings.Contains(e, ".options: an option name cannot be empty") {
			found = true
		}
	}
	if !found {
		t.Errorf("an empty option name must be refused, got %v", errs)
	}
}

// The old credential-pointer spelling gets NO special handling: it was renamed on
// 2026-09-01, never shipped in a release under the old name, and the maintainer's call was
// that it does not earn a deprecation path. So it is an ordinary unknown key — which is
// still a refusal, just a generic one. `agent_profiles` keeps its by-name message because
// that spelling IS out there, in every host-generated jail snapshot.
func TestValidateProvidersAPIKeyEnvIsAnOrdinaryUnknownKey(t *testing.T) {
	t.Setenv("YOLO_VERSION", "") // the host view
	if _, listed := knownProviderKeys["api_key_env"]; listed {
		t.Error("`api_key_env` must NOT be in knownProviderKeys — listing it would make the " +
			"old spelling silently legal now that nothing refuses it by name")
	}
	errs, warns := ValidateConfig(decode(t,
		`{"providers": {"zai": {"api_key_env": "ZAI_API_KEY"}}}`), t.TempDir(), nil)
	if len(errs) != 1 {
		t.Fatalf("want exactly one unknown-key error, got %d: %v", len(errs), errs)
	}
	if !strings.Contains(errs[0], "api_key_env") {
		t.Errorf("the unknown-key error must name the key: %v", errs)
	}
	// The distinguishing assertion: no rename machinery is left behind. If someone
	// reinstates a by-name message, this is the test that says the ruling was reversed.
	if strings.Contains(errs[0], "now calls this key") {
		t.Errorf("the by-name rename message was removed on purpose: %v", errs)
	}
	if len(warns) != 0 {
		t.Errorf("no warning either, on any notch: %v", warns)
	}
}

// In-jail is the SAME answer, and that is the change: the retired-key convention
// downgrades to a warning because a snapshot can legitimately carry an old spelling, and
// this key has no such history to protect.
func TestValidateProvidersAPIKeyEnvErrorsInJailToo(t *testing.T) {
	t.Setenv("YOLO_VERSION", "0.0.0-dev") // in-jail
	errs, _ := ValidateConfig(decode(t,
		`{"providers": {"zai": {"api_key_env": "ZAI_API_KEY"}}}`), t.TempDir(), nil)
	if len(errs) != 1 {
		t.Fatalf("want the same unknown-key error in-jail, got %d: %v", len(errs), errs)
	}
}

// The removal must not conflate "absent" with "present" — the twin of
// TestValidateAgentProfilesAbsentIsClean.
func TestValidateProvidersAPIKeyEnvAbsentIsClean(t *testing.T) {
	errs, _ := ValidateConfig(decode(t,
		`{"providers": {"zai": {"base_url": "https://api.z.ai/api/paas/v4"}}}`), t.TempDir(), nil)
	for _, e := range errs {
		if strings.Contains(e, "api_key_env") {
			t.Errorf("a provider with no credential pointer must not error, got: %s", e)
		}
	}
}

func TestValidateProfileKeyShape(t *testing.T) {
	valid := `{"profile": {"claude": "bedrock", "pi": "glm", "codex": "default"}}`
	errs, _ := ValidateConfig(decode(t, valid), t.TempDir(), nil)
	for _, e := range errs {
		if strings.HasPrefix(e, "config.profile") {
			t.Errorf("valid profile should pass validation, got: %s", e)
		}
	}

	invalid := `{"profile": {"pi": 123}}`
	errs, _ = ValidateConfig(decode(t, invalid), t.TempDir(), nil)
	found := false
	for _, e := range errs {
		if strings.Contains(e, "config.profile.pi") {
			found = true
		}
	}
	if !found {
		t.Errorf("expected validation error for non-string profile, got: %v", errs)
	}
}

// The old spelling is refused BY NAME — and that refusal is the ONLY error it
// produces, so the key must stay in knownTopLevelConfigKeys (the generic
// unknown-key error would duplicate it). The agents-retirement twins.
func TestValidateAgentProfilesRetiredIsTheOnlyError(t *testing.T) {
	t.Setenv("YOLO_VERSION", "") // the host view: in-jail the retirement downgrades to a warning
	if _, known := knownTopLevelConfigKeys["agent_profiles"]; !known {
		t.Error("`agent_profiles` must stay in knownTopLevelConfigKeys so the retirement " +
			"message is the ONLY error — otherwise the generic unknown-key error " +
			"duplicates it")
	}
	errs, _ := ValidateConfig(decode(t, `{"agent_profiles": {"claude": "bedrock"}}`), t.TempDir(), nil)
	if len(errs) != 1 {
		t.Errorf("want exactly one config.agent_profiles error, got %d: %v", len(errs), errs)
	}
	for _, e := range errs {
		if e == "config.agent_profiles: unknown key" {
			t.Errorf("the bare unknown-key error duplicates the retirement message: %v", errs)
		}
		if !strings.Contains(e, "yolo now calls this key `profile`") {
			t.Errorf("the retirement message must name the replacement spelling: %v", errs)
		}
	}
}

// A config with NO `agent_profiles` key must stay clean — the regression if the
// retirement check ever conflates "absent" with "present".
func TestValidateAgentProfilesAbsentIsClean(t *testing.T) {
	errs, _ := ValidateConfig(decode(t, `{}`), t.TempDir(), nil)
	for _, e := range errs {
		if strings.HasPrefix(e, "config.agent_profiles") {
			t.Errorf("absent retired key must not error, got: %s", e)
		}
	}
}

func TestValidateRequiredCapabilities(t *testing.T) {
	valid := `{"required_capabilities": ["code_editing", "web_search"]}`
	errs, _ := ValidateConfig(decode(t, valid), t.TempDir(), nil)
	for _, e := range errs {
		if strings.HasPrefix(e, "config.required_capabilities") {
			t.Errorf("valid required_capabilities should pass, got: %s", e)
		}
	}

	invalid := `{"required_capabilities": "not-a-list"}`
	errs, _ = ValidateConfig(decode(t, invalid), t.TempDir(), nil)
	found := false
	for _, e := range errs {
		if strings.HasPrefix(e, "config.required_capabilities") {
			found = true
		}
	}
	if !found {
		t.Errorf("expected error for non-list required_capabilities, got: %v", errs)
	}
}

func TestValidateMCPServersProvidesCollision(t *testing.T) {
	valid := `{"mcp_servers": {
		"tavily": {"command": "npx", "provides": "web_search"},
		"github": {"command": "npx", "provides": "git_issues"}
	}}`
	errs, _ := ValidateConfig(decode(t, valid), t.TempDir(), nil)
	for _, e := range errs {
		if strings.HasPrefix(e, "config.mcp_servers") {
			t.Errorf("valid mcp_servers should pass, got: %s", e)
		}
	}

	collision := `{"mcp_servers": {
		"tavily": {"command": "npx", "provides": "web_search"},
		"brave": {"command": "npx", "provides": "web_search"}
	}}`
	errs, _ = ValidateConfig(decode(t, collision), t.TempDir(), nil)
	found := false
	for _, e := range errs {
		if strings.Contains(e, "multiple servers declare provides \"web_search\"") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected multiple provides collision error, got: %v", errs)
	}
}

// TestBlockedToolsNamesMustBeBare: a blocked tool's name is a FILENAME in the generated
// block dir (filepath.Join(BlockDir, name)), and blocked_tools reaches the entrypoint from
// the assembled config whose workspace half is agent-editable — so a name carrying ".."
// would write an executable outside the anchor into the jail's persistent home. Both the
// string and object spellings refuse it here, at the config gate, before any writer runs.
func TestBlockedToolsNamesMustBeBare(t *testing.T) {
	cfg := jsonx.NewOrderedMap()
	security := jsonx.NewOrderedMap()
	obj := jsonx.NewOrderedMap()
	obj.Set("name", "sub/../../pwn")
	security.Set("blocked_tools", []any{"../../.bashrc", obj})
	cfg.Set("security", security)

	var errs []string
	validateSecurity(cfg, &errs)
	if len(errs) != 2 {
		t.Fatalf("errs = %v, want one refusal per spelling", errs)
	}
	for _, e := range errs {
		if !strings.Contains(e, "bare tool name") {
			t.Errorf("refusal should name the rule: %s", e)
		}
	}
}

type recordingLoopholeResolver struct {
	called bool
}

func (r *recordingLoopholeResolver) Known() (map[string]LoopholeInfo, bool) {
	r.called = true
	return map[string]LoopholeInfo{}, true
}

func TestValidateConfigSealedBuildSkipsPackProbingAndWithheldValidators(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_VERSION", "")

	ws := t.TempDir()
	// Put an unresolvable pack and broken seal-withheld keys in user config so any
	// pack-probing or seal-withheld validator would either call resolver.Known() or
	// report errors/warnings.
	write(t, paths.UserConfigPath(), `
packs = ["no-such-unrelated-pack"]
profile = { unknown_cli = "default" }
mounts = [123]
host_files = 123
writable_home_dirs = ["relative-dir"]

[loopholes]
unknown_loophole = true

[local_clones.broken]
path = "/nonexistent/local/clone"

[provisioners]
host = ["nix"]
[provisioners.per_package]
foo = ["nix"]
`)

	cfg := decode(t, `{
		"packs": ["no-such-unrelated-pack"],
		"profile": {"unknown_cli": "default"},
		"mounts": [123],
		"host_files": 123,
		"writable_home_dirs": ["relative-dir"],
		"loopholes": {"unknown_loophole": true},
		"local_clones": {"broken": {"path": "/nonexistent/local/clone"}},
		"provisioners": {"host": ["nix"], "per_package": {"foo": ["nix"]}}
	}`)

	rec := &recordingLoopholeResolver{}
	errs, warns := ValidateConfigWithOptions(cfg, ws, rec, ValidationOptions{SealedBuild: true})
	if rec.called {
		t.Fatal("SealedBuild: true called resolver.Known()")
	}
	if len(errs) != 0 || len(warns) != 0 {
		t.Fatalf("SealedBuild: true reported unexpected findings: errs=%v warns=%v", errs, warns)
	}

	// Control: normal validation (SealedBuild: false) probes the resolver and reports findings.
	recNormal := &recordingLoopholeResolver{}
	normalErrs, normalWarns := ValidateConfig(cfg, ws, recNormal)
	if !recNormal.called {
		t.Fatal("control ValidateConfig did not call resolver.Known()")
	}
	if len(normalErrs) == 0 && len(normalWarns) == 0 {
		t.Fatal("control ValidateConfig produced no findings for broken pack/withheld config")
	}
}

func TestValidateConfigSealedBuildKeepsCoreConfigValidation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_VERSION", "")

	ws := t.TempDir()
	cfg := decode(t, `{
		"bogus_top_key": 1,
		"packages": "not-a-list",
		"setups": "not-a-table",
		"resources": {"memory": "not-a-size"},
		"resource_groups": "not-a-table",
		"security": {"blocked_tools": ["../../bad"]},
		"network": {"mode": "bogus"},
		"perf_logging": "not-a-bool"
	}`)

	errs, _ := ValidateConfigWithOptions(cfg, ws, nil, ValidationOptions{SealedBuild: true})
	wants := []string{
		"config.bogus_top_key:",
		"config.packages:",
		"config.setups:",
		"config.resources.",
		"resource_groups must be a table",
		"config.security.",
		"config.network.",
		"config.perf_logging:",
	}
	for _, want := range wants {
		found := false
		for _, e := range errs {
			if strings.Contains(e, want) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("SealedBuild: true missed core error %q; got errs=%v", want, errs)
		}
	}
}

func TestValidateEphemeralStorageAndSize(t *testing.T) {
	ws := t.TempDir()
	for _, valid := range []string{
		`{"ephemeral_storage": "volume"}`,
		`{"ephemeral_storage": "tmpfs"}`,
		`{"ephemeral_storage": "auto"}`,
		`{"ephemeral_storage": "auto", "ephemeral_storage_size": "8g"}`,
		`{"ephemeral_storage": "tmpfs", "ephemeral_storage_size": "512m"}`,
	} {
		errs, _ := ValidateConfig(decode(t, valid), ws, nil)
		if len(errs) > 0 {
			t.Errorf("ValidateConfig(%s) unexpected errs: %v", valid, errs)
		}
	}

	for _, tc := range []struct {
		body string
		want string
	}{
		{`{"ephemeral_storage": "ramdisk"}`, "config.ephemeral_storage:"},
		{`{"ephemeral_storage": 123}`, "config.ephemeral_storage:"},
		{`{"ephemeral_storage_size": "not-a-size"}`, "config.ephemeral_storage_size:"},
		{`{"ephemeral_storage_size": 8}`, "config.ephemeral_storage_size:"},
		{`{"ephemeral_storage_size": "-4g"}`, "config.ephemeral_storage_size:"},
	} {
		errs, _ := ValidateConfig(decode(t, tc.body), ws, nil)
		found := false
		for _, e := range errs {
			if strings.Contains(e, tc.want) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("ValidateConfig(%s) errs=%v, want %q", tc.body, errs, tc.want)
		}
	}
}

// TestValidateStoresUserScopeAndByteSizes pins the user-scope-only [stores] table
// (SB-D2, OQ-SB1): a workspace or workspace-local value is refused in TOML (at parse time,
// as LoadConfig does for every user-scope-only TOML key) and in legacy JSONC (by
// ValidateConfig), and a user value must be a positive byte size or an integer byte count.
func TestValidateStoresUserScopeAndByteSizes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("YOLO_VERSION", "")

	const jsonc = `{"stores":{"headroom_floor":"10 GiB","budgets":{"cache.uv":"5 GiB"}}}`
	const toml = "[stores]\nheadroom_floor = \"10 GiB\"\n\n[stores.budgets]\n\"cache.uv\" = \"5 GiB\"\n"
	for _, name := range []string{WorkspaceTOMLConfigName, WorkspaceLocalTOMLConfigName} {
		ws := t.TempDir()
		write(t, filepath.Join(ws, name), toml)
		_, err := LoadConfig(ws, false, nil)
		if err == nil || !strings.Contains(err.Error(), "config.stores: only your own config can set this") || !strings.Contains(err.Error(), "--user") {
			t.Errorf("TOML workspace file %s: LoadConfig error = %v, want the user-scope refusal for stores", name, err)
		}
	}
	for _, name := range []string{WorkspaceConfigName, WorkspaceLocalConfigName} {
		ws := t.TempDir()
		write(t, filepath.Join(ws, name), jsonc)
		errs, _ := ValidateConfig(decode(t, jsonc), ws, nil)
		if joined := strings.Join(errs, "\n"); !strings.Contains(joined, "config.stores: only your own config can set this") || !strings.Contains(joined, "--user") {
			t.Errorf("JSONC workspace file %s: errors = %v, want the user-scope refusal for stores", name, errs)
		}
	}

	// The refusal names the stores key the workspace actually sets, not headroom_floor by default.
	const budgetsOnly = `{"stores":{"budgets":{"cache.uv":"5 GiB"}}}`
	wsBudgets := t.TempDir()
	write(t, filepath.Join(wsBudgets, WorkspaceConfigName), budgetsOnly)
	if errs, _ := ValidateConfig(decode(t, budgetsOnly), wsBudgets, nil); !strings.Contains(strings.Join(errs, "\n"), "`yolo config set stores.budgets.<store> '\"5 GiB\"' --user`") {
		t.Errorf("workspace budgets-only refusal = %v, want it to name stores.budgets", errs)
	}
	const floorOnly = `{"stores":{"headroom_floor":"10 GiB"}}`
	wsFloor := t.TempDir()
	write(t, filepath.Join(wsFloor, WorkspaceConfigName), floorOnly)
	if errs, _ := ValidateConfig(decode(t, floorOnly), wsFloor, nil); !strings.Contains(strings.Join(errs, "\n"), "`yolo config set stores.headroom_floor '\"10 GiB\"' --user`") {
		t.Errorf("workspace headroom_floor refusal = %v, want the quoted yolo config set --user command", errs)
	}

	if !WorkspaceUserScopeOnlyKey("stores") {
		t.Fatal("stores must be a user-scope-only key")
	}
	if errs, _ := ValidateConfig(decode(t, jsonc), t.TempDir(), nil); len(errs) != 0 {
		t.Errorf("valid user-scope [stores] errors = %v", errs)
	}
	for _, bad := range []string{
		`{"stores":{"headroom_floor":"0"}}`,
		`{"stores":{"headroom_floor":"bogus"}}`,
		`{"stores":{"budgets":{"cache.uv":"-1 GiB"}}}`,
		`{"stores":{"budgets":{"cache.uv":"0"}}}`,
		`{"stores":"yes"}`,
	} {
		errs, _ := ValidateConfig(decode(t, bad), t.TempDir(), nil)
		if len(errs) == 0 {
			t.Errorf("ValidateConfig(%s) accepted an invalid [stores] value", bad)
		}
	}
	for _, good := range []string{`{"stores":{"headroom_floor":"500 MB"}}`, `{"stores":{"budgets":{"alias.pants-lmdb-store":1073741824}}}`} {
		if errs, _ := ValidateConfig(decode(t, good), t.TempDir(), nil); len(errs) != 0 {
			t.Errorf("ValidateConfig(%s) errors = %v, want none", good, errs)
		}
	}
}
