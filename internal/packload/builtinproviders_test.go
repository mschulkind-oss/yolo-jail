package packload

// builtinproviders_test.go pins core's three readings of `built_in_providers`
// (docs/design/pi-codex-provider-shadowing.md OQ-3, ruled 2026-10-05: yolo writes no model entry
// over any provider an agent has built in, and the agent uses its own list): the per-agent view
// every derive's ctx carries (BuiltInProvidersFor), the launch's profile line (profileReach), and
// the agent environment (AgentEnv, through the credential gate every vehicle delivers from).

import (
	"errors"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/luahook"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// THE VIEW IS THE AGENT'S OWN PACK'S, read by bin ownership: a declared name maps to itself, a
// plan maps a yolo provider to the agent's own provider for it, with the key that provider reads,
// and an agent whose pack declares nothing (claude) has no view, which every derive reads as the
// world before the ruling.
func TestBuiltInProvidersForReadsTheAgentsOwnPack(t *testing.T) {
	packs := embeddedNamed(t, "pi", "opencode", "omp", "claude")
	for _, tc := range []struct {
		agent, provider string
		want            luahook.BuiltInProvider
	}{
		{"pi", "zai", luahook.BuiltInProvider{ID: "zai"}},
		{"pi", "openai-codex", luahook.BuiltInProvider{ID: "openai-codex", YoloList: true}},
		{"oh-omp", "kilo", luahook.BuiltInProvider{ID: "kilo"}},
		{"opencode", "zai", luahook.BuiltInProvider{ID: "zai-coding-plan", APIKeyEnvName: "ZHIPU_API_KEY"}},
		{"opencode", "openai-codex", luahook.BuiltInProvider{ID: "openai", YoloList: true}},
		{"oh-omp", "openai-codex", luahook.BuiltInProvider{ID: "openai-codex"}},
	} {
		got, ok := BuiltInProviderFor(packs, tc.agent, tc.provider)
		if !ok || got != tc.want {
			t.Errorf("%s's own provider for %s = %+v (built in %v), want %+v", tc.agent, tc.provider, got, ok, tc.want)
		}
	}
	for _, tc := range []struct{ agent, provider string }{
		{"pi", "kilo"}, {"pi", "llamacpp"}, {"opencode", "llamacpp"}, {"claude", "zai"}, {"nobody", "zai"},
	} {
		if got, ok := BuiltInProviderFor(packs, tc.agent, tc.provider); ok {
			t.Errorf("%s has %s built in (%+v), want not", tc.agent, tc.provider, got)
		}
	}
	if BuiltInProvidersFor(packs, "claude") != nil {
		t.Error("claude's pack declares no built_in_providers, so it has no view")
	}
}

// THE PROFILE LINE SAYS THE AGENT REACHES IT THROUGH ITS OWN CLIENT, naming the agent's own id for
// the plan, where it used to name the provider's endpoint, which the agent no longer uses. claude
// declares no built-in providers, so it still reaches zai on its anthropic endpoint.
func TestTheProfileLineSaysAnAgentReachesItsOwnProvider(t *testing.T) {
	d := disclose(t, []string{"pi", "opencode", "omp", "claude", "zai"},
		map[string]string{"pi": "zai", "opencode": "zai", "oh-omp": "zai", "claude": "zai"}, nil)
	for agent, own := range map[string]string{"pi": "zai", "opencode": "zai-coding-plan", "oh-omp": "zai"} {
		r := reachOf(t, d, agent)
		if want := `through its own "` + own + `" client, with its own model list`; r.Route != want || len(r.Warnings) != 0 {
			t.Errorf("%s on zai: %+v, want route %q and no warning", agent, r, want)
		}
	}
	if r := reachOf(t, d, "claude"); r.Route != `on its "anthropic" endpoint` {
		t.Errorf("claude on zai: %+v, want its anthropic endpoint", r)
	}
	if !strings.Contains(d.Line(), `opencode → provider "zai", through its own "zai-coding-plan" client`) {
		t.Errorf("the line must say opencode reaches zai through its own coding-plan client: %s", d.Line())
	}
}

// A PROFILE ON AN UNSERVED BUILT-IN PROVIDER (built_in_providers.unserved; PR-D2 / OQ-PR7)
// REFUSES AT STARTUP in refuseUnspeakableProvider (naming the agent, provider, why, and the next
// step), AND profileReach reports it as unreached. No shipped pack declares one, so the agent is
// a fixture's.
func TestAProfileOnAnUnservedBuiltInProviderRefusesAtStartup(t *testing.T) {
	acme := writePack(t, "acme", "acme", `{"name": "acme", "contributes": [
	  {"kind": "program", "bin": "acme", "via": "npm", "package": "@acme/acme", "protocols": ["openai"],
	   "built_in_providers": {"names": ["zai"], "unserved": ["zai"]}}]}`)
	packs := append([]*Pack{acme}, embeddedNamed(t, "zai")...)
	table := map[string]string{"acme": "zai"}
	providers, resolved, _ := launchSelection(t, packs, nil, nil, table)

	// Startup refusal through AgentEnv / refuseUnspeakableProvider (even though zai IS in the table).
	_, err := AgentEnv(packs, providers, nil, "acme", "zai", func(string) (string, bool) { return "", false },
		WithResolvedProfiles(resolved))
	var ue *UnservedBuiltInProviderError
	if !errors.As(err, &ue) || ue.Agent != "acme" || ue.Profile != "zai" || ue.Provider != "zai" {
		t.Fatalf("AgentEnv on unserved built-in provider = %v, want *UnservedBuiltInProviderError", err)
	}
	for _, want := range []string{
		`Profile "zai" uses provider "zai" for acme`,
		`built-in "zai" provider serves a different plan`,
		`does not shadow built-in providers`,
		"`-p acme=<name>`",
		"`-p acme=`",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("startup refusal lacks %q:\n%v", want, err)
		}
	}

	// profileReach also reports it as unreached when called directly.
	d := ProfileDisclosures(ProfileDisclosureInput{Table: table, Packs: packs,
		Resolved: resolved, Providers: providers})
	r := reachOf(t, d[0], "acme")
	if r.Route != "" || len(r.Lines()) != 1 {
		t.Fatalf("acme on zai: %+v, want no route and one warning", r)
	}
	for _, want := range []string{
		`profile "zai" reaches nothing for acme`,
		`acme has a provider of its own named "zai" for another plan and none for this profile's`,
		"yolo writes no model entry over a provider an agent has built in",
		"Select a profile whose provider acme reaches (`-p acme=<name>`), or none for acme",
	} {
		if !strings.Contains(r.Lines()[0], want) {
			t.Errorf("the warning lacks %q:\n%s", want, r.Lines()[0])
		}
	}
	if !strings.Contains(d[0].Line(), `acme → provider "zai", which it cannot use here (below)`) {
		t.Errorf("the line must say acme cannot use zai: %s", d[0].Line())
	}
}

// A TABLE-ABSENT BUILT-IN PROVIDER PASSES THE GATE AND DISCLOSES ITS CREDENTIAL GAP (OQ-PR1 /
// PR-D1 / OQ-PR4): pi has `groq` in built_in_providers.names, and no selected pack declares
// providers.groq. A declared profile selecting groq for pi passes AgentEnv (refuseUnspeakableProvider),
// and profileReach prints pi's own client route plus the no-credential notice; claude, which does
// not have groq built in, is still refused by MissingProviderError.
func TestATableAbsentBuiltInProviderPassesGateAndDisclosesCredentialGap(t *testing.T) {
	packs := embeddedNamed(t, "pi", "claude")
	userProfiles := map[string]UserProfile{"mygroq": {Provider: "groq"}}
	providers, err := ComposeProviders(nil, packs)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := ResolveProfiles(packs, withShippedProviderProfiles(userProfiles, providers), providers)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := AgentEnv(packs, providers, nil, "pi", "mygroq", func(string) (string, bool) { return "", false },
		WithResolvedProfiles(resolved)); err != nil {
		t.Fatalf("pi on table-absent built-in groq must pass gate (PR-D1), got: %v", err)
	}
	_, claudeErr := AgentEnv(packs, providers, nil, "claude", "mygroq", func(string) (string, bool) { return "", false },
		WithResolvedProfiles(resolved))
	var mp *MissingProviderError
	if !errors.As(claudeErr, &mp) || mp.Provider != "groq" {
		t.Fatalf("claude on table-absent groq = %v, want *MissingProviderError", claudeErr)
	}

	d := ProfileDisclosures(ProfileDisclosureInput{
		Table:     map[string]string{"pi": "mygroq"},
		Packs:     packs,
		Resolved:  resolved,
		Providers: providers,
	})
	r := reachOf(t, d[0], "pi")
	if want := `through its own "groq" client, with its own model list`; r.Route != want || r.Unreached != "" {
		t.Errorf("pi on groq: route=%q unreached=%q, want route %q", r.Route, r.Unreached, want)
	}
	if len(r.Warnings) != 1 {
		t.Fatalf("pi on table-absent groq: warnings=%v, want one OQ-PR4 no-credential notice", r.Warnings)
	}
	for _, want := range []string{
		`routes pi to its built-in "groq" client`,
		"nothing this launch configures delivers a credential to it",
		"first request will fail",
	} {
		if !strings.Contains(r.Warnings[0], want) {
			t.Errorf("no-credential notice lacks %q:\n%s", want, r.Warnings[0])
		}
	}
}

// THE AGENT ENVIRONMENT ON A BUILT-IN PROVIDER, through the credential gate every vehicle delivers
// from: opencode's own zai-coding-plan reads ZHIPU_API_KEY, so zai's key reaches opencode under
// that name too; and no tier variable names a model from yolo's list for an agent on its own
// provider, so pi on zai composes none and removes the ones another provider of the table names,
// while claude, which declares no built-in providers, keeps zai's tier.
func TestTheGateRelaysThePlansKeyAndNoTierOnABuiltInProvider(t *testing.T) {
	packs := embeddedNamed(t, "pi", "opencode", "claude", "zai", "llamacpp")
	providers := compose(t, userProviders(t, `{"zai": {"models": {"fast": "glm-5.3-flash"}}}`), packs)
	resolved, err := ResolveProfiles(packs, withShippedProviderProfiles(nil, providers), providers)
	if err != nil {
		t.Fatal(err)
	}
	sources := jsonx.NewOrderedMap()
	sources.Set("ZAI_API_KEY", "tok-zai")
	scope, err := ScopeCredentials(ScopeInput{Packs: packs, Providers: providers, Resolved: resolved,
		EnvSources: sources, Profiles: map[string]string{"opencode": "zai", "pi": "zai", "claude": "zai"}})
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := scope.DeliveredTo("opencode", "ZHIPU_API_KEY"); !ok || v != "tok-zai" {
		t.Errorf("opencode on zai carries ZHIPU_API_KEY = %q (%v), want zai's key under the name its "+
			"own zai-coding-plan reads", v, ok)
	}
	if v, ok := scope.DeliveredTo("pi", "ZHIPU_API_KEY"); ok {
		t.Errorf("pi, whose own zai reads ZAI_API_KEY, was handed ZHIPU_API_KEY = %q", v)
	}
	for _, agent := range []string{"pi", "opencode"} {
		roles := roleVars(scope.Agent(agent).Shape)
		if strings.Contains(roles, "=") {
			t.Errorf("%s on its own zai carries a tier naming yolo's list: %q", agent, roles)
		}
		if !strings.Contains(roles, "-YOLO_MODEL_FAST") {
			t.Errorf("%s on its own zai keeps another agent's fast tier: %q, want it removed", agent, roles)
		}
	}
	if roles := roleVars(scope.Agent("claude").Shape); !strings.Contains(roles, "YOLO_MODEL_FAST=zai/glm-5.3-flash") {
		t.Errorf("claude on zai, which declares no built-in providers, lost zai's tier: %q", roles)
	}
}

// THE SUBSCRIPTION'S LIST STAYS YOLO'S WHERE THE AGENT'S PACK RENDERS IT (`yolo_lists`;
// docs/design/model-lists-and-pickers.md ML-D1): pi and opencode run openai-codex on their own
// client, but on the one list packs/codex-auth declares (pi's extension registers it, opencode's
// derive writes it as its own `openai` row's models and whitelist). So a child on the subscription
// is still handed the list's tiers, and the profile line still names the endpoint that list rides
// on. omp runs openai-codex on its own list too, so it alone keeps the built-in answer.
func TestTheCodexListStaysYolosForAnAgentThatRendersIt(t *testing.T) {
	names := []string{"pi", "opencode", "omp", "codex-auth"}
	packs := embeddedNamed(t, names...)
	for _, tc := range []struct {
		agent    string
		yoloList bool
	}{{"pi", true}, {"opencode", true}, {"oh-omp", false}} {
		own, ok := BuiltInProviderFor(packs, tc.agent, "openai-codex")
		if !ok || own.YoloList != tc.yoloList {
			t.Errorf("%s's own openai-codex = %+v (built in %v), want built in with YoloList %v",
				tc.agent, own, ok, tc.yoloList)
		}
	}

	providers := compose(t, userProviders(t, `{"openai-codex": {"models": {"fast": "gpt-6-luna"}}}`), packs)
	resolved, err := ResolveProfiles(packs, withShippedProviderProfiles(nil, providers), providers)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := ScopeCredentials(ScopeInput{Packs: packs, Providers: providers, Resolved: resolved,
		EnvSources: jsonx.NewOrderedMap(), Profiles: map[string]string{"pi": "codex", "opencode": "codex"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, agent := range []string{"pi", "opencode"} {
		if roles := roleVars(scope.Agent(agent).Shape); !strings.Contains(roles, "YOLO_MODEL_FAST=openai-codex/gpt-6-luna") {
			t.Errorf("%s on the subscription lost the fast tier of the list it runs: %q", agent, roles)
		}
	}

	d := disclose(t, names, map[string]string{"pi": "codex", "opencode": "codex", "oh-omp": "codex"}, nil)
	for _, agent := range []string{"pi", "opencode"} {
		if r := reachOf(t, d, agent); r.Route != `on its "openai-responses" endpoint` || len(r.Warnings) != 0 {
			t.Errorf("%s on codex: %+v, want the openai-responses endpoint yolo's list rides on", agent, r)
		}
	}
	if r := reachOf(t, d, "oh-omp"); r.Route != `through its own "openai-codex" client, with its own model list` {
		t.Errorf("omp on codex: %+v, want its own client and list", r)
	}
}

// A RE-POINTED KEY STILL REACHES THE AGENT'S OWN CLIENT: the agent's own provider reads the
// variable the shipped provider declares (packs/openrouter's OPENROUTER_API_KEY), and with no row
// written there is no `${OR_KEY}` reference left to carry the user's own name. So the key is
// relayed under the name the agent's own client reads, and to no agent that has the provider
// catalogued (claude declares no built-in providers).
func TestARepointedKeyReachesTheAgentsOwnClient(t *testing.T) {
	packs := embeddedNamed(t, "pi", "opencode", "omp", "openrouter")
	providers := compose(t, userProviders(t, `{"openrouter": {"api_key_env_name": "OR_KEY"}}`), packs)
	resolved, err := ResolveProfiles(packs, withShippedProviderProfiles(nil, providers), providers)
	if err != nil {
		t.Fatal(err)
	}
	sources := jsonx.NewOrderedMap()
	sources.Set("OR_KEY", "tok")
	scope, err := ScopeCredentials(ScopeInput{Packs: packs, Providers: providers, Resolved: resolved,
		EnvSources: sources, Profiles: map[string]string{"pi": "openrouter", "opencode": "openrouter",
			"oh-omp": "openrouter"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, agent := range []string{"pi", "opencode", "oh-omp"} {
		if v, ok := scope.DeliveredTo(agent, "OPENROUTER_API_KEY"); !ok || v != "tok" {
			t.Errorf("%s on openrouter with its key re-pointed at OR_KEY carries OPENROUTER_API_KEY = "+
				"%q (%v), want the key under the name its own client reads", agent, v, ok)
		}
	}
}

// A KEY ONLY A ROW COULD CARRY IS SAID TO REACH NOTHING: a literal `options.api_key` on a provider
// the agent has built in reached the agent only through the row the derive no longer writes, and
// no variable carries it to the agent's own client, so the profile line warns and names the fix.
func TestALiteralKeyOnABuiltInProviderWarns(t *testing.T) {
	packs := embeddedNamed(t, "pi", "openrouter")
	user := userProviders(t, `{"openrouter": {"api_key_env_name": null, "options": {"api_key": "sk-lit"}}}`)
	table := map[string]string{"pi": "openrouter"}
	providers, resolved, _ := launchSelection(t, packs, user, nil, table)
	d := ProfileDisclosures(ProfileDisclosureInput{Table: table, Packs: packs,
		Resolved: resolved, Providers: providers})
	r := reachOf(t, d[0], "pi")
	if len(r.Warnings) != 1 {
		t.Fatalf("pi on openrouter with only a literal key: %+v, want one warning", r)
	}
	for _, want := range []string{"reaches no client", "OPENROUTER_API_KEY", "api_key_env_name"} {
		if !strings.Contains(r.Warnings[0], want) {
			t.Errorf("the warning lacks %q:\n%s", want, r.Warnings[0])
		}
	}
}
