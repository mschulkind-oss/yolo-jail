package packload

import "testing"

// whenMountPack declares one ungated, one profile-gated and one jail-only when_mount env for
// key K's neighbours, each keyed on the mount "seed/x".
func whenMountPack(t *testing.T) *Pack {
	t.Helper()
	return &Pack{Name: "acme", Decl: declFrom(t, `{"contributes":[
	  {"kind":"program","bin":"agent","via":"npm","package":"test-agent","protocols":["openai"]},
	  {"kind":"provider","name":"provider"},
	  {"kind":"env","vars":{"PLAIN":"plain"}},
	  {"kind":"env","vars":{"WM":"cond"},"when_mount":"seed/x"},
	  {"kind":"env","profile":"p","vars":{"GWM":"gated"},"when_mount":"seed/x"},
	  {"kind":"env","jail_only":true,"vars":{"JWM":"jail"},"when_mount":"seed/x"}
	]}`)}
}

// foldKeys reads the key → value a fold exports (the last entry of a key wins, as composeEnv keeps).
func foldKeys(fold []EnvFoldEntry) map[string]string {
	out := map[string]string{}
	for _, e := range fold {
		out[e.Key] = e.Value
	}
	return out
}

// scopeFor composes the launch's credential scope over one pack with the given delivery fact.
func scopeFor(t *testing.T, p *Pack, atHost bool, delivered []string) *CredentialScope {
	t.Helper()
	providers, err := ComposeProviders(nil, []*Pack{p})
	if err != nil {
		t.Fatal(err)
	}
	scope, err := ScopeCredentials(ScopeInput{
		Packs: []*Pack{p}, AtHost: atHost, DeliveredInto: delivered,
		Profiles:  map[string]string{"agent": "p"},
		Resolved:  map[string]ResolvedProfile{"p": {Provider: "provider"}},
		Providers: providers,
	})
	if err != nil {
		t.Fatal(err)
	}
	return scope
}

// TestWhenMountEnvExportsOnlyWhereItsMountCrossed pins the exact-`into` gate through the real
// ScopeCredentials call a launch makes: a when_mount env is exported only when its mount was
// delivered, never at the host, and never for a different `into`.
func TestWhenMountEnvExportsOnlyWhereItsMountCrossed(t *testing.T) {
	cases := []struct {
		name      string
		atHost    bool
		delivered []string
		wantWM    bool
	}{
		{"delivered", false, []string{"seed/x"}, true},
		{"no delivery fact", false, nil, false},
		{"other mount delivered", false, []string{"seed/other"}, false},
		{"host withholds even when delivered", true, []string{"seed/x"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			scope := scopeFor(t, whenMountPack(t), c.atHost, c.delivered)
			fold := foldKeys(scope.FoldFor("agent"))
			if _, ok := fold["WM"]; ok != c.wantWM {
				t.Errorf("shared-or-agent fold WM present=%v, want %v: %v", ok, c.wantWM, fold)
			}
			if _, ok := scope.EnvFor("agent").Value("WM"); ok != c.wantWM {
				t.Errorf("composed env WM delivered=%v, want %v", ok, c.wantWM)
			}
			if fold["PLAIN"] != "plain" {
				t.Errorf("ungated PLAIN = %q, want plain", fold["PLAIN"])
			}
			if _, ok := fold["JWM"]; ok && c.atHost {
				t.Errorf("jail_only when_mount exported at the host: %v", fold)
			}
		})
	}
}

// TestGatedWhenMountEnvFollowsTheSameDeliveryFact: a profile-gated and a platform-gated when_mount
// env is exported only when its mount crossed, exactly as an ungated one is.
func TestGatedWhenMountEnvFollowsTheSameDeliveryFact(t *testing.T) {
	p := whenMountPack(t)
	scope := scopeFor(t, p, false, []string{"seed/x"})
	if got := foldKeys(scope.FoldFor("agent"))["GWM"]; got != "gated" {
		t.Errorf("profile-gated delivered GWM = %q, want gated", got)
	}
	withheld := scopeFor(t, p, false, nil)
	if _, ok := foldKeys(withheld.FoldFor("agent"))["GWM"]; ok {
		t.Errorf("profile-gated GWM exported with its mount withheld")
	}

	platform := &Pack{Name: "acme", Decl: declFrom(t, `{"contributes":[
	  {"kind":"program","bin":"agent","via":"npm","package":"test-agent","protocols":["openai"]},
	  {"kind":"env","platform":"test-platform","vars":{"PWM":"platform"},"when_mount":"seed/x"}
	]}`)}
	sel := GateSelection{
		Profiles:  map[string]string{"agent": "p"},
		Platforms: map[string]string{"agent": "test-platform"},
	}
	has := func(fold []EnvFoldEntry) bool {
		for _, e := range fold {
			if e.Key == "PWM" {
				return true
			}
		}
		return false
	}
	if !has(envFold([]*Pack{platform}, sel, "agent", false, map[string]bool{"seed/x": true})) {
		t.Errorf("platform-gated when_mount env withheld although its mount crossed")
	}
	if has(envFold([]*Pack{platform}, sel, "agent", false, nil)) {
		t.Errorf("platform-gated when_mount env exported with its mount withheld")
	}
	if has(envFold([]*Pack{platform}, sel, "agent", true, map[string]bool{"seed/x": true})) {
		t.Errorf("platform-gated when_mount env exported at the host")
	}
}

// TestLaterWinsSurvivesAWithheldWhenMountAssignment: a withheld when_mount assignment leaves the
// earlier unconditional value of its key in place, and a delivered one wins as the later entry.
func TestLaterWinsSurvivesAWithheldWhenMountAssignment(t *testing.T) {
	p := &Pack{Name: "acme", Decl: declFrom(t, `{"contributes":[
	  {"kind":"env","vars":{"K":"plain"}},
	  {"kind":"env","vars":{"K":"cond"},"when_mount":"seed/x"}
	]}`)}
	withheld := scopeFor(t, p, false, nil)
	if got := foldKeys(withheld.FoldFor("agent"))["K"]; got != "plain" {
		t.Errorf("withheld gate: fold K = %q, want the earlier plain value", got)
	}
	if v, ok := withheld.EnvFor("agent").Value("K"); !ok || v != "plain" {
		t.Errorf("withheld gate: composed K = %q (set %v), want plain", v, ok)
	}
	delivered := scopeFor(t, p, false, []string{"seed/x"})
	if got := foldKeys(delivered.FoldFor("agent"))["K"]; got != "cond" {
		t.Errorf("delivered gate: fold K = %q, want the later cond value", got)
	}
}
