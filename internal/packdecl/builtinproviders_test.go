package packdecl

import (
	"reflect"
	"strings"
	"testing"
)

// `built_in_providers` is a program's fact (docs/design/pi-codex-provider-shadowing.md OQ-3,
// amended by docs/design/provider-reachability-and-model-names.md OQ-PR3 / PR-D2): the names
// decode as written, a plan names the program's own provider and the key it reads, `unserved`
// names the yolo providers the program has a built-in name for on another plan and none for
// yolo's, and a program that says nothing decodes to none. BuiltInProvidersFor reads it by bin.
func TestBuiltInProvidersIsAProgramsFact(t *testing.T) {
	m, probs := Decode([]byte(`{"name":"acme","contributes":[
	  {"kind":"program","bin":"acme","via":"npm","package":"@acme/acme",
	   "built_in_providers":{"names":["zai","zai-coding-plan","foo"],
	     "plans":{"zai":{"provider":"zai-coding-plan","api_key_env_name":"ZHIPU_API_KEY"}},
	     "unserved":["foo"]}},
	  {"kind":"program","bin":"other","via":"npm","package":"@acme/other"}]}`))
	if len(probs) != 0 {
		t.Fatalf("fixture: %v", probs)
	}
	got := m.BuiltInProvidersFor("acme")
	if got == nil {
		t.Fatal("acme declares built_in_providers, BuiltInProvidersFor returned nil")
	}
	if want := []string{"zai", "zai-coding-plan", "foo"}; !reflect.DeepEqual(got.Names, want) {
		t.Errorf("names = %v, want %v", got.Names, want)
	}
	if p := got.Plans["zai"]; p == nil || p.Provider != "zai-coding-plan" || p.APIKeyEnvName != "ZHIPU_API_KEY" {
		t.Errorf("plans.zai = %+v, want zai-coding-plan reading ZHIPU_API_KEY", p)
	}
	if want := []string{"foo"}; !reflect.DeepEqual(got.Unserved, want) || !got.IsUnserved("foo") || got.IsUnserved("zai") {
		t.Errorf("unserved = %v (IsUnserved(foo)=%v, IsUnserved(zai)=%v), want %v", got.Unserved, got.IsUnserved("foo"), got.IsUnserved("zai"), want)
	}
	if (*BuiltInProviders)(nil).IsUnserved("foo") {
		t.Error("no declaration has no unserved provider")
	}
	if m.BuiltInProvidersFor("other") != nil {
		t.Error("a program that declares nothing must decode to no built_in_providers")
	}
	if m.BuiltInProvidersFor("") != nil || m.BuiltInProvidersFor("absent") != nil {
		t.Error("a bin the manifest does not install has no built_in_providers")
	}
}

// What no reader could use as written is refused at load: the field on another kind, no names, an
// empty, padded or repeated name, a plan with no provider, a plan naming a provider that is not one
// of the names, a bad key name, an unknown key, and the field on a fork, whose base keeps it (FP-D6).
func TestBuiltInProvidersIsRefusedWhereNothingCouldReadIt(t *testing.T) {
	const prog = `{"kind":"program","bin":"a","via":"npm","package":"a","built_in_providers":`
	for _, tc := range []struct{ name, contribution, want string }{
		{"another kind", `{"kind":"env","env":{"A":"b"},"built_in_providers":{"names":["x"]}}`,
			`does not take "built_in_providers"`},
		{"no names", prog + `{"names":[]}}`, `"built_in_providers.names" is empty`},
		{"names absent", prog + `{}}`, `"built_in_providers.names" is empty`},
		{"an empty name", prog + `{"names":[""]}}`, "empty provider name"},
		{"a padded name", prog + `{"names":[" zai"]}}`, "holds whitespace"},
		{"a name twice", prog + `{"names":["p","p"]}}`, `names "p" twice`},
		{"a null plan is removed", prog + `{"names":["p"],"plans":{"q":null}}}`,
			`is null, which has been removed`},
		{"a plan naming no provider", prog + `{"names":["p"],"plans":{"q":{}}}}`, "names no provider"},
		{"a plan off the names", prog + `{"names":["p"],"plans":{"q":{"provider":"r"}}}}`,
			`names "r", which is not in "built_in_providers.names"`},
		{"a bad key name", prog + `{"names":["p"],"plans":{"q":{"provider":"p","api_key_env_name":"1X"}}}}`,
			"is not an environment variable name"},
		{"an empty plan key", prog + `{"names":["p"],"plans":{"":{"provider":"p"}}}}`, "keyed by an empty"},
		{"an empty unserved entry", prog + `{"names":["p"],"unserved":[""]}}`, `"built_in_providers.unserved" holds an empty`},
		{"a padded unserved entry", prog + `{"names":["p"],"unserved":[" p"]}}`, `"built_in_providers.unserved" entry " p" holds whitespace`},
		{"an unserved entry twice", prog + `{"names":["p"],"unserved":["q","q"]}}`, `"built_in_providers.unserved" names "q" twice`},
		{"unserved overlapping a plan", prog + `{"names":["p"],"plans":{"q":{"provider":"p"}},"unserved":["q"]}}`,
			`"built_in_providers.unserved" names "q", which is also a key of "built_in_providers.plans"`},
		{"an unknown key", prog + `{"name":["p"]}}`, `unknown field "name"`},
		{"a yolo list off the names", prog + `{"names":["p"],"yolo_lists":["q"]}}`,
			`"built_in_providers.yolo_lists" names "q", which is neither`},
		{"a yolo list overlapping unserved", prog + `{"names":["p"],"unserved":["p"],"yolo_lists":["p"]}}`,
			`which is listed in "built_in_providers.unserved"`},
		{"a yolo list twice", prog + `{"names":["p"],"yolo_lists":["p","p"]}}`, `"built_in_providers.yolo_lists" names "p" twice`},
		{"an empty yolo list name", prog + `{"names":["p"],"yolo_lists":[""]}}`, `"built_in_providers.yolo_lists" holds an empty`},
		{"a fork", `{"kind":"program","bin":"a","via":"source","fork_of":"base",
		  "source":"git+https://example.test/a.git#0123456789abcdef0123456789abcdef01234567",
		  "build":"make","produces":[".local/bin/a"],"built_in_providers":{"names":["p"]}}`,
			`does not take "built_in_providers"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, probs := Decode([]byte(`{"name":"acme","contributes":[` + tc.contribution + `]}`))
			if !strings.Contains(strings.Join(probs, "\n"), tc.want) {
				t.Errorf("problems %v, want one containing %q", probs, tc.want)
			}
		})
	}
}

// `yolo_lists` names the built-in providers a program runs on yolo's list, a name or a plan key,
// and RendersYoloList answers for one of them and no other.
func TestYoloListsNamesTheBuiltInProvidersOnYolosList(t *testing.T) {
	m, probs := Decode([]byte(`{"name":"acme","contributes":[
	  {"kind":"program","bin":"acme","via":"npm","package":"@acme/acme",
	   "built_in_providers":{"names":["openai","zai"],"plans":{"openai-codex":{"provider":"openai"}},
	     "yolo_lists":["openai-codex","zai"]}}]}`))
	if len(probs) != 0 {
		t.Fatalf("fixture: %v", probs)
	}
	got := m.BuiltInProvidersFor("acme")
	for name, want := range map[string]bool{"openai-codex": true, "zai": true, "openai": false, "": false} {
		if got.RendersYoloList(name) != want {
			t.Errorf("RendersYoloList(%q) = %v, want %v", name, !want, want)
		}
	}
	if (*BuiltInProviders)(nil).RendersYoloList("zai") {
		t.Error("no declaration renders no list")
	}
}
