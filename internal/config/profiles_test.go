package config

import (
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"path/filepath"
	"strings"
	"testing"
)

// profiles_test.go pins the `profiles` key's two guarantees: USER SCOPE ONLY, by
// construction (OQ-CS5), and an entry shape narrow enough that a profile can only ever
// be a provider plus free string options (§5.2 property 3, and docs/reference/providers.md
// §"Profiles and options": "no value validation happens in core" — the derive validates).

// TestLoadProfilesIgnoresWorkspaceScopeByConstruction is the packs_test.go test of the
// same name, pointed at the second key that reads user scope directly. The guarantee is
// CONSTRUCTION, not validation: LoadProfiles is handed no merged config, so a workspace
// value cannot reach it even if every validator were deleted.
func TestLoadProfilesIgnoresWorkspaceScopeByConstruction(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	write(t, filepath.Join(home, ".config", "yolo-jail", "config.jsonc"),
		`{"profiles": {"zai-fast": {"provider": "zai", "model": "fast"}}}`)
	write(t, filepath.Join(ws, WorkspaceConfigName),
		`{"profiles": {"from-workspace": {"provider": "zai"}}}`)

	got, err := LoadProfiles(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("profiles = %v, want exactly the user entry", got)
	}
	p, ok := got["zai-fast"]
	if !ok {
		t.Fatalf("want the USER profile zai-fast, got %v", got)
	}
	if p.Provider != "zai" || p.Options["model"] != "fast" {
		t.Errorf("entry lowered wrong: %+v", p)
	}
	if _, ok := got["from-workspace"]; ok {
		t.Errorf("the workspace entry must not be readable at user scope, got %v", got)
	}
}

// A `profiles` key in workspace scope is a hard ERROR naming the move, not a silently
// inert key — the validatePacks shape, because the two keys are one boundary.
func TestValidateProfilesRejectsWorkspaceScope(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	write(t, filepath.Join(home, ".config", "yolo-jail", "config.jsonc"), `{}`)
	write(t, filepath.Join(ws, WorkspaceConfigName), `{"profiles": {"zai": {"provider": "zai"}}}`)

	errs, _ := ValidateConfig(decode(t, `{}`), ws, nil)
	found := ""
	for _, e := range errs {
		if strings.HasPrefix(e, "config.profiles") {
			found = e
		}
	}
	if found == "" {
		t.Fatalf("no config.profiles error; got %v", errs)
	}
	for _, want := range []string{"only your own config can set this", paths.UserConfigDisplayPath()} {
		if !strings.Contains(found, want) {
			t.Errorf("error %q missing %q", found, want)
		}
	}
}

// TestValidateProfilesRejectsWorkspaceScopeForBothKeys is OQ-CS5's ruling as an
// assertion: USER SCOPE ONLY, BOTH keys. `profiles` declares what a profile is and
// `profile` switches one on, and the second is the dangerous half to have missed —
// it is read off the MERGED config by the launch, so a workspace spelling did not sit
// inert the way a workspace `profiles` does, it took effect. Same refusal both ways, and
// the message names the file to move it to, because that is the whole fix.
func TestValidateProfilesRejectsWorkspaceScopeForBothKeys(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	write(t, filepath.Join(home, ".config", "yolo-jail", "config.jsonc"), `{}`)
	write(t, filepath.Join(ws, WorkspaceConfigName),
		`{"profiles": {"zai": {"provider": "zai"}}, "profile": {"claude": "zai"}}`)

	errs, _ := ValidateConfig(decode(t, `{}`), ws, nil)
	for _, key := range []string{profilesKey, ProfileKey} {
		found := ""
		for _, e := range errs {
			if strings.HasPrefix(e, "config."+key+":") {
				found = e
			}
		}
		if found == "" {
			t.Errorf("no config.%s error; got %v", key, errs)
			continue
		}
		for _, want := range []string{"only your own config can set this", paths.UserConfigDisplayPath()} {
			if !strings.Contains(found, want) {
				t.Errorf("config.%s error %q missing %q", key, found, want)
			}
		}
		// ONE message for the pair, the key name swapped: the two keys are one boundary,
		// and two wordings of a boundary is how the boundary stops being one.
		if !strings.Contains(found, "A profile decides which provider an agent talks to") {
			t.Errorf("config.%s error is not the shared user-scope text: %q", key, found)
		}
	}
}

// TestValidateProfilesAcceptsBothKeysAtUserScope is the inverse pin: the ruling limits
// SCOPE, not the keys. A user config may declare a profile and select it in the same
// file, and nothing here may refuse that — the launch is where the declared name is
// resolved, not where the user is told they cannot have one.
func TestValidateProfilesAcceptsBothKeysAtUserScope(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	write(t, filepath.Join(home, ".config", "yolo-jail", "config.jsonc"),
		`{"profiles": {"zai-fast": {"provider": "zai", "model": "fast"}},`+
			` "profile": {"claude": "zai-fast"}}`)

	errs, _ := ValidateConfig(decode(t, `{}`), t.TempDir(), nil)
	for _, e := range errs {
		if strings.Contains(e, "profiles") {
			t.Errorf("both keys at user scope must validate clean, got %q", e)
		}
	}
}

// TestValidateProfilesAcceptsTheBriefsEntry is the shape the whole step exists for: a
// new profile name over a shipped provider, stating one option. The entry must lower
// clean HERE — the option-name census, if any, is the provider's to impose later, in
// packload.ResolveProfiles, which is what reads the composed table.
func TestValidateProfilesAcceptsTheBriefsEntry(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	write(t, filepath.Join(home, ".config", "yolo-jail", "config.jsonc"),
		`{"profiles": {"zai-fast": {"provider": "zai", "model": "fast"}}}`)

	errs, _ := ValidateConfig(decode(t, `{}`), t.TempDir(), nil)
	for _, e := range errs {
		if strings.Contains(e, "profiles") {
			t.Errorf("a well-formed profile must validate clean, got %q", e)
		}
	}
}

// TestCheckProfilesRefusesAnEntryWithoutAProvider is property 3, inverted deliberately
// (OQ-CS6): an entry that names no provider declares nothing, and the refusal says so.
func TestCheckProfilesRefusesAnEntryWithoutAProvider(t *testing.T) {
	_, problems := checkProfiles(decodeAny(t, `{"zai": {}}`))
	if len(problems) != 1 {
		t.Fatalf("want one problem, got %v", problems)
	}
	for _, want := range []string{"config.profiles.zai", `missing required "provider"`, "declares nothing"} {
		if !strings.Contains(problems[0], want) {
			t.Errorf("problem %q missing %q", problems[0], want)
		}
	}
}

// TestValidateProfilesRefusesAProfileNamedNative: "native" is the selection's reserved word
// (OQ-RC20), so a user profile by that name is fatal at validation, naming the fix, and the
// launch's loader skips it rather than letting it shadow the word.
func TestValidateProfilesRefusesAProfileNamedNative(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	write(t, filepath.Join(home, ".config", "yolo-jail", "config.jsonc"),
		`{"profiles": {"native": {"provider": "zai"}, "ok": {"provider": "zai"}}}`)

	errs, _ := ValidateConfig(decode(t, `{}`), t.TempDir(), nil)
	var found string
	for _, e := range errs {
		if strings.Contains(e, "config.profiles.native") {
			found = e
		}
	}
	if found == "" {
		t.Fatalf("a profile named native validated clean: %v", errs)
	}
	for _, want := range []string{"reserved", "Rename the profile", "no provider"} {
		if !strings.Contains(found, want) {
			t.Errorf("refusal %q does not name %q", found, want)
		}
	}
	got, err := LoadProfiles(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, kept := got["native"]; kept {
		t.Error("LoadProfiles kept a profile named native")
	}
	if _, kept := got["ok"]; !kept {
		t.Error("LoadProfiles dropped the well-formed entry beside it")
	}
}

// TestCheckProfilesRefusesNonObjectEntries pins the entry shape: a bare string where an
// entry belongs is the typo the message should name.
func TestCheckProfilesRefusesNonObjectEntries(t *testing.T) {
	_, problems := checkProfiles(decodeAny(t, `{"zai": "fast"}`))
	if len(problems) != 1 || !strings.Contains(problems[0], `config.profiles.zai`) {
		t.Fatalf("want the entry-path problem, got %v", problems)
	}
	if _, problems := checkProfiles(decodeAny(t, `["zai"]`)); len(problems) != 1 ||
		!strings.Contains(problems[0], "expected an object of profile name") {
		t.Fatalf("want the key-shape problem, got %v", problems)
	}
}

// TestCheckProfilesRefusesANonStringOptionValue is the one shape check an option gets:
// the derive consumes strings, so a number or a bool is a typo — and a NULL is refused
// with the reason spelled out, because null means DELETE everywhere else in this config
// and would here compose exactly what an omitted key composes. The one place a null does
// NOT delete is the PROVIDER's options map, and that carve-out is about keeping an option
// declared, which a profile has no equivalent of (docs/reference/providers.md §"How the
// table composes").
func TestCheckProfilesRefusesANonStringOptionValue(t *testing.T) {
	for _, body := range []string{
		`{"zai": {"provider": "zai", "model": 7}}`,
		`{"zai": {"provider": "zai", "model": null}}`,
	} {
		_, problems := checkProfiles(decodeAny(t, body))
		if len(problems) != 1 || !strings.Contains(problems[0], "expected a string") {
			t.Errorf("%s should be refused as a non-string value, got %v", body, problems)
		}
	}
	_, nullProblems := checkProfiles(decodeAny(t, `{"zai": {"provider": "zai", "model": null}}`))
	if !strings.Contains(nullProblems[0], "remove the key") {
		t.Errorf("the null refusal should name the spelling that works, got %q", nullProblems[0])
	}
}

// TestCheckProfilesLowersFreeOptionValues pins that core validates no VALUES
// (docs/reference/providers.md §"Profiles and options"): whatever string the user wrote
// arrives verbatim, because what it means is the derive's business.
func TestCheckProfilesLowersFreeOptionValues(t *testing.T) {
	entries, problems := checkProfiles(decodeAny(t,
		`{"zai-fast": {"provider": "zai", "model": "fast", "thinking": "low"}}`))
	if len(problems) != 0 {
		t.Fatalf("problems = %v", problems)
	}
	p := entries["zai-fast"]
	if p.Provider != "zai" || p.Options["model"] != "fast" || p.Options["thinking"] != "low" {
		t.Errorf("entry lowered wrong: %+v", p)
	}
}

// TestLoadProfilesWarnsAndSkipsAMalformedEntry pins the reader's fallback: an entry that
// cannot lower is skipped with a warning rather than dropped in silence — and never
// turned into an error here, since the fatal channel is validateProfiles'.
func TestLoadProfilesWarnsAndSkipsAMalformedEntry(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	write(t, filepath.Join(home, ".config", "yolo-jail", "config.jsonc"),
		`{"profiles": {"good": {"provider": "zai"}, "bad": {}}}`)

	var warned []string
	got, err := LoadProfiles(func(w string) { warned = append(warned, w) })
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got["bad"]; ok {
		t.Errorf("the malformed entry must be skipped, got %v", got)
	}
	if _, ok := got["good"]; !ok {
		t.Errorf("the well-formed entry must survive its neighbour, got %v", got)
	}
	if len(warned) != 1 || !strings.Contains(warned[0], `missing required "provider"`) {
		t.Errorf("the skip should be loud and name the reason, got %v", warned)
	}
}

// A declared profile name carrying "=" is unspellable on the launch flags: the
// -p/--profile value grammar dispatches on it (bare name vs cli=name). Refused at
// declaration so the two grammars cannot be ambiguous.
func TestProfileNameRefusesThePairSeparator(t *testing.T) {
	_, problem := checkProfileEntry("claude=zai", map[string]any{"provider": "zai"})
	if problem == "" || !strings.Contains(problem, "must not contain \"=\"") {
		t.Fatalf("problem = %q, want the = refusal", problem)
	}
}

// `via` is a profile FIELD, lifted out before options are read (OQ-WG6): it lands on
// UserProfile.Via and never in Options, and a value that cannot name a pack is refused.
func TestAProfileViaIsAFieldNotAnOption(t *testing.T) {
	got, problems := checkProfiles(decode(t, `{"pz": {"provider": "zai", "via": "wire-bridge", "model": "glm"}}`))
	if len(problems) != 0 {
		t.Fatalf("problems: %v", problems)
	}
	p := got["pz"]
	if p.Via != "wire-bridge" || p.Options["model"] != "glm" {
		t.Errorf("entry = %+v, want via lifted and model kept", p)
	}
	if _, leaked := p.Options["via"]; leaked {
		t.Errorf("via leaked into options: %v", p.Options)
	}
	_, problems = checkProfiles(decode(t, `{"pz": {"provider": "zai", "via": "no/pack"}}`))
	if !strings.Contains(strings.Join(problems, "\n"), "pz.via: expected the name of a pack that runs a service") {
		t.Errorf("problems %v, want the via refusal", problems)
	}
}

// `enforce_models` is a profile FIELD too (docs/design/model-lists-and-pickers.md MM-D5):
// lifted out before options are read, so a provider's option census never sees it, and a
// boolean — a string "false" would read as on to anyone skimming, and is refused.
func TestAProfileEnforceModelsIsABooleanField(t *testing.T) {
	got, problems := checkProfiles(decode(t, `{"pz": {"provider": "zai", "enforce_models": false, "model": "glm"}}`))
	if len(problems) != 0 {
		t.Fatalf("problems: %v", problems)
	}
	p := got["pz"]
	if p.EnforceModels == nil || *p.EnforceModels || p.Options["model"] != "glm" {
		t.Errorf("entry = %+v, want enforce_models lifted as false and model kept", p)
	}
	if _, leaked := p.Options["enforce_models"]; leaked {
		t.Errorf("enforce_models leaked into options: %v", p.Options)
	}
	if got, _ := checkProfiles(decode(t, `{"pz": {"provider": "zai"}}`)); got["pz"].EnforceModels != nil {
		t.Errorf("a profile that says nothing lowered enforce_models = %v, want nil (the default)", *got["pz"].EnforceModels)
	}
	_, problems = checkProfiles(decode(t, `{"pz": {"provider": "zai", "enforce_models": "false"}}`))
	if !strings.Contains(strings.Join(problems, "\n"), "pz.enforce_models: expected true or false") {
		t.Errorf("problems %v, want the enforce_models refusal", problems)
	}
}

// `subagents` is the third profile FIELD lifted out before options are read (for `via` and
// `enforce_models`' reason): a nested object can be neither a string option nor part of the
// provider-option census. It lowers to UserProfile.Subagents and puts NOTHING into Options,
// so the census in packload.ResolveProfiles never sees it.
func TestAProfileSubagentsIsAFieldNotAnOption(t *testing.T) {
	got, problems := checkProfiles(decode(t, `{"or": {"provider": "openrouter", "model": "deepseek-whale",`+
		` "subagents": {"default": "deepseek-floor", "roles": {"worker": "deepseek-floor",`+
		` "reviewer": "deepseek-whale"}}}}`))
	if len(problems) != 0 {
		t.Fatalf("problems: %v", problems)
	}
	p := got["or"]
	if p.Subagents.Default != "deepseek-floor" {
		t.Errorf("Subagents.Default = %q, want deepseek-floor", p.Subagents.Default)
	}
	wantRoles := map[string]string{"worker": "deepseek-floor", "reviewer": "deepseek-whale"}
	if len(p.Subagents.Roles) != len(wantRoles) {
		t.Fatalf("Subagents.Roles = %v, want %v", p.Subagents.Roles, wantRoles)
	}
	for role, want := range wantRoles {
		if p.Subagents.Roles[role] != want {
			t.Errorf("Subagents.Roles[%q] = %q, want %q", role, p.Subagents.Roles[role], want)
		}
	}
	if len(p.Options) != 1 || p.Options["model"] != "deepseek-whale" {
		t.Errorf("Options = %v, want exactly {model: deepseek-whale} — subagents is a field", p.Options)
	}
	// A profile that declares nothing about children lowers the zero value, which the derive
	// reads as "no declaration" and renders no block for.
	plain, _ := checkProfiles(decode(t, `{"or": {"provider": "openrouter"}}`))
	if s := plain["or"].Subagents; s.Default != "" || len(s.Roles) != 0 {
		t.Errorf("a profile with no `subagents` lowered %+v, want the zero declaration", s)
	}
}

// A `subagents` declaration is refused, never skipped, for every shape this build cannot
// read: an unknown key, a non-object, a non-string or empty value, an empty role name, and
// an object that declares neither half. The refusal names the path to the key, because "my
// children are not being routed" is the failure a silently-skipped key produces.
func TestCheckProfilesRefusesSubagentsShapes(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want string
	}{
		{"not an object", `"subagents": "worker=deepseek-floor"`, `config.profiles.or.subagents: expected an object`},
		{"default is not a string", `"subagents": {"default": 7}`, `config.profiles.or.subagents.default: expected a non-empty string`},
		{"default is empty", `"subagents": {"default": ""}`, `config.profiles.or.subagents.default: expected a non-empty string`},
		{"roles is not an object", `"subagents": {"roles": ["worker"]}`, `config.profiles.or.subagents.roles: expected an object`},
		{"roles is not an object, said in either format's words (LC-D12)", `"subagents": {"roles": ["worker"]}`, `a key per role, such as worker`},
		{"a role value is not a string", `"subagents": {"roles": {"worker": 7}}`,
			`config.profiles.or.subagents.roles.worker: expected a non-empty string`},
		{"a role value is empty", `"subagents": {"roles": {"worker": ""}}`,
			`config.profiles.or.subagents.roles.worker: expected a non-empty string`},
		{"a role name is empty", `"subagents": {"roles": {"": "deepseek-floor"}}`,
			`config.profiles.or.subagents.roles: a role name must not be ""`},
		{"an unknown key", `"subagents": {"role": "worker"}`,
			`config.profiles.or.subagents.role: unknown key`},
		{"declares nothing", `"subagents": {}`, `config.profiles.or.subagents: declares nothing`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, problems := checkProfiles(decode(t, `{"or": {"provider": "openrouter", `+tc.body+`}}`))
			if len(problems) != 1 {
				t.Fatalf("want one problem, got %v", problems)
			}
			if !strings.Contains(problems[0], tc.want) {
				t.Errorf("problem %q missing %q", problems[0], tc.want)
			}
		})
	}
}

// The other half of EVERY refusal above: it names the next step, so a user who wrote the
// key wrong is told what the shapes are rather than only that one did not fit (the
// invariant AGENTS.md states — a stop that only reports is a defect).
func TestSubagentsRefusalsNameTheFix(t *testing.T) {
	for _, body := range []string{
		`"subagents": {}`,
		`"subagents": {"nope": "x"}`,
		`"subagents": "x"`,
	} {
		_, problems := checkProfiles(decode(t, `{"or": {"provider": "openrouter", `+body+`}}`))
		msg := strings.Join(problems, "\n")
		if !strings.Contains(msg, "default") || !strings.Contains(msg, "roles") {
			t.Errorf("the refusal for %s should name `default` and `roles` as the accepted keys, got %q",
				body, msg)
		}
	}
}
