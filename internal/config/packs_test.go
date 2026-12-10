package config

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/packs"
)

// C1: `packs` is USER-SCOPE ONLY, and the guarantee is by CONSTRUCTION —
// LoadPacks reads the user config file directly and never consults the merged map,
// so a workspace value cannot reach it even if validation were bypassed. This is the
// same shape as host_files' source-bearing half, and the reason is the same one that
// retired host_claude_files: a workspace config travels with the repo and is
// agent-editable, so it must not decide what content enters the jail.
func TestLoadPacksIgnoresWorkspaceScopeByConstruction(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	t.Setenv("HOME", home)
	write(t, filepath.Join(home, ".config", "yolo-jail", "config.jsonc"),
		`{"packs": ["file:///packs/from-user"]}`)
	write(t, filepath.Join(ws, WorkspaceConfigName),
		`{"packs": ["file:///packs/from-workspace"]}`)

	got, err := LoadPacks(nil)
	got = withoutDefaultSelected(got)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("packs = %v, want exactly the user entry", got)
	}
	if got[0].Source != "file:///packs/from-user" {
		t.Errorf("source = %q, want the USER entry", got[0].Source)
	}
}

// A `packs` key in workspace scope is a hard ERROR, not silently ignored: an inert
// key looks exactly like a broken feature.
func TestValidatePacksRejectsWorkspaceScope(t *testing.T) {
	cases := []struct {
		name      string
		wsContent string
		want      []string
	}{
		{
			name:      "non-bare string",
			wsContent: `{"packs": ["file:///p"]}`,
			want:      []string{"bare shipped pack names only", "`yolo pack add` on the host", "[skill_imports.<handle>]"},
		},
		{
			name:      "object form",
			wsContent: `{"packs": [{"git": "https://example.test/acme/skills"}]}`,
			want:      []string{"bare shipped pack names only", "`yolo pack add <name>` on the host", "[skill_imports.<handle>]"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			ws := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("YOLO_VERSION", "")
			write(t, filepath.Join(home, ".config", "yolo-jail", "config.jsonc"), `{}`)
			write(t, filepath.Join(ws, WorkspaceConfigName), tc.wsContent)

			errs, _ := ValidateConfig(decode(t, `{}`), ws, nil)
			var found string
			for _, e := range errs {
				if strings.HasPrefix(e, "config.packs") {
					found = e
				}
			}
			if found == "" {
				t.Fatalf("no config.packs error; got %v", errs)
			}
			for _, want := range tc.want {
				if !strings.Contains(found, want) {
					t.Errorf("error %q missing %q", found, want)
				}
			}
		})
	}
}

func TestCheckPacksLowersBothForms(t *testing.T) {
	entries, problems := checkPacks(decodeAny(t, `[
		"file:///home/me/code/acme/tools/agent-pack",
		{"source": "git+ssh://git@github.com/acme/mono//tools/pack?ref=main",
		 "name": "acme", "only": ["skills/rust-*"],
		 "exclude": ["skills/legacy-*"]}
	]`))
	if len(problems) != 0 {
		t.Fatalf("problems = %v", problems)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %v", entries)
	}
	// String sugar derives its name from the last path segment.
	if entries[0].Name != "agent-pack" {
		t.Errorf("derived name = %q, want agent-pack", entries[0].Name)
	}
	if !entries[0].IsLocal() {
		t.Error("file:// entry should be local")
	}
	// Object form: a git subpath name wins over the repo name.
	e := entries[1]
	if e.Name != "acme" {
		t.Errorf("object entry lowered wrong: %+v", e)
	}
	if len(e.Only) != 1 || len(e.Exclude) != 1 {
		t.Errorf("only/exclude lost: %+v", e)
	}
}

// A git subpath address should name itself after the SUBPATH, which is the more
// specific and more useful name.
func TestDefaultPackNameUsesGitSubpath(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{"git+ssh://git@github.com/acme/mono//tools/agent-pack?ref=main", "agent-pack"},
		{"git+https://github.com/acme/pack.git", "pack"},
		{"file:///home/me/packs/local-pack/", "local-pack"},
	} {
		if got := defaultPackName(tc.src); got != tc.want {
			t.Errorf("defaultPackName(%q) = %q, want %q", tc.src, got, tc.want)
		}
	}
}

// EVERY lowered entry carries a non-empty name, in every accepted form. That is a small
// fact with a large consequence, and it is the reason packload.Pack's name ladder reads
// the way it does: packload.LoadDir falls back to the pack.json `name` only when its
// caller supplies none, and no production caller ever does, because every one of them
// passes a PackEntry.Name (or a directory name) that this function guarantees is set.
//
// So a pack.json `name` is NOT the effective name of a configured pack — the address is.
// That was documented backwards until 2026-09-05 and cost a bug report; the end-to-end
// measurement lives in run.TestConfiguredPackNameComesFromTheAddressNotTheManifest.
func TestEveryLoweredPackEntryCarriesAName(t *testing.T) {
	entries, problems := checkPacks(decodeAny(t, `[
		"claude",
		"file:///home/me/packs/house-rules",
		"/home/me/packs/bare-path",
		{"source": "file:///home/me/packs/named", "name": "explicit"},
		{"source": "git+https://github.com/acme/shared.git"}
	]`))
	if len(problems) != 0 {
		t.Fatalf("problems = %v", problems)
	}
	want := []string{"claude", "house-rules", "bare-path", "explicit", "shared"}
	if len(entries) != len(want) {
		t.Fatalf("lowered %d entries, want %d: %+v", len(entries), len(want), entries)
	}
	for i, e := range entries {
		if e.Name == "" {
			t.Fatalf("entry %d (%s) lowered with an EMPTY name — packload.LoadDir would "+
				"then take the pack.json name, and the staging dir, the pack-drop prune "+
				"and the /ctx mount path would each be derived from a different string",
				i, e.Source)
		}
		if e.Name != want[i] {
			t.Errorf("entry %d name = %q, want %q", i, e.Name, want[i])
		}
	}
}

func TestCheckPacksRejectsBadEntries(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		// "/no/scheme" moved from REFUSED to ACCEPTED on 2026-09-03: a bare absolute
		// path is a local pack, because checkPackName forbids "/" in a name so an
		// entry with a separator can never be an embedded one. The refusal that
		// survives is the RELATIVE path, which has no anchor.
		{`["./relative"]`, "has no anchor"},
		{`["http://example.com/pack"]`, "unsupported scheme"},
		{`[{"name": "x"}]`, `missing required "source"`},
		{`[{"source": "file:///p", "bogus": 1}]`, "unknown key"},
		// Retired 2026-08-30 with the exec gate it fed. A key that does nothing must
		// not be accepted quietly, so it now falls through to the unknown-key check.
		{`[{"source": "file:///p", "allow_exec": true}]`, "unknown key"},
		// Two packs resolving to the same name would share a staging dir.
		{`["file:///a/dup", "file:///b/dup"]`, "duplicate pack name"},
		{`[{"source": "file:///p", "name": "a/b"}]`, "path separator"},
	} {
		_, problems := checkPacks(decodeAny(t, tc.body))
		if len(problems) == 0 {
			t.Errorf("%s: expected a problem", tc.body)
			continue
		}
		if !strings.Contains(problems[0], tc.want) {
			t.Errorf("%s: problem %q missing %q", tc.body, problems[0], tc.want)
		}
	}
}

func TestCheckPacksRejectsDuplicatePhysicalLocalDirectory(t *testing.T) {
	root := filepath.Join(t.TempDir(), "tree")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "linked")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	entries, problems := checkPacks(decodeAny(t, `[`+
		`{"source": "`+"file://"+filepath.ToSlash(root)+`", "name": "first"},`+
		`{"source": "`+"file://"+filepath.ToSlash(alias)+`", "name": "second"}]`))
	if len(entries) != 1 || len(problems) != 1 {
		t.Fatalf("entries = %+v, problems = %v; want one accepted entry and one duplicate", entries, problems)
	}
	for _, want := range []string{"config.packs[0]", "config.packs[1]", "duplicate local pack directory"} {
		if !strings.Contains(problems[0], want) {
			t.Errorf("problem %q missing %q", problems[0], want)
		}
	}
}

// The wire form must round-trip: the host CLI is the only source of truth for
// resolved entries, and the entrypoint never re-reads config.
func TestPacksWireRoundTrip(t *testing.T) {
	in := []PackEntry{
		{Source: "file:///p", Name: "p"},
		{Source: "git+ssh://git@h/o/r//s?ref=main", Name: "s",
			Only: []string{"skills/*"}},
	}
	wire, err := MarshalPacks(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := UnmarshalPacks(wire)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != len(in) {
		t.Fatalf("round-trip lost entries: %v", out)
	}
	if out[1].Name != "s" || len(out[1].Only) != 1 {
		t.Errorf("round-trip mangled entry: %+v", out[1])
	}
	// Empty in, empty out — no argv for a user with no packs.
	if w, _ := MarshalPacks(nil); w != "" {
		t.Errorf("MarshalPacks(nil) = %q, want empty", w)
	}
}

// A PACK APPLIES TO THE WHOLE JAIL. The per-entry `agents` filter is RETIRED: it
// presumed a fixed, known agent list, which is precisely the assumption the pack
// model deletes — a pack that installs an agent is just a pack, and the pack
// machinery knows nothing about agents. So the key must be REJECTED, not silently
// ignored: an inert key that used to work looks exactly like a broken feature, and
// the whole point of the object form's closed key set is that a no-longer-honored
// filter cannot quietly stop filtering.
func TestCheckPacksRejectsRetiredAgentsKey(t *testing.T) {
	for _, body := range []string{
		`[{"source": "file:///p", "agents": ["claude"]}]`,
		// Also rejected when it names a REAL agent list — this is not typo detection.
		`[{"source": "file:///p", "agents": []}]`,
	} {
		entries, problems := checkPacks(decodeAny(t, body))
		if len(problems) != 1 {
			t.Fatalf("%s: problems = %v, want exactly one", body, problems)
		}
		if !strings.Contains(problems[0], "agents") ||
			!strings.Contains(problems[0], "unknown key") {
			t.Errorf("%s: problem = %q, want an `agents` unknown-key rejection",
				body, problems[0])
		}
		if len(entries) != 0 {
			t.Errorf("%s: entry survived a rejected key: %v", body, entries)
		}
	}
}

// Nothing in a lowered entry may carry an agent filter any more, wire form included.
//
// The REFLECT assertion is the load-bearing one, and it is the reason this test is not
// just a string check: it catches a field re-added behind `json:"-"`, which no wire-form
// inspection can see. The wire assertion is the weaker half and deliberately kept as a
// cheap belt — with the field present it carried `json:"agents,omitempty"`, so a fixture
// leaving it nil elided it from the JSON and the string check passed. It only earns its
// place against a re-added field that is BOTH exported to JSON and non-empty here.
func TestPackEntryHasNoAgentFilterField(t *testing.T) {
	if _, ok := reflect.TypeOf(PackEntry{}).FieldByName("Agents"); ok {
		t.Error("PackEntry.Agents is back — a pack applies to the whole jail")
	}
	wire, err := MarshalPacks([]PackEntry{{Source: "file:///p", Name: "p"}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(wire, "agents") {
		t.Errorf("YOLO_PACKS wire form still mentions agents: %s", wire)
	}
}

// decodeAny decodes a JSON value of any shape (the packs key is a LIST, so the
// map-only `decode` helper does not fit).
func decodeAny(t *testing.T, s string) any {
	t.Helper()
	v, err := jsonx.Decode([]byte(s))
	if err != nil {
		t.Fatalf("decode %q: %v", s, err)
	}
	return v
}

// ORIGIN CLASSIFIES THE DELIVERY ROUTE, and since OQ-TP9 that is ALL it does.
//
// It was TestMayGrantHostFilesDependsOnOrigin, pinning D4: fetched content could never name a
// host file, because installing a third-party pack was not consent to hand that repository
// your ~/.claude/settings.json. The predicate is deleted (docs/reference/trust-paths.md,
// 2026-09-04) — to install that pack at all you edited `packs` in your own user config as the
// host user, which is strictly more authority than it withheld.
//
// WHAT IT DOES NOT MEAN, and the reason this test is retargeted rather than dropped: the
// USER-SCOPE rule above is untouched and is the load-bearing half. `packs` is inexpressible
// at workspace scope by construction, so an agent cannot add a pack at all — that one passes
// the authority test, because the actor genuinely changes. Origin now answers a different
// question: what does yolo have to DO to get this pack's content, which is what `pack
// install` and `pack status` key on.
func TestOriginClassifiesTheDeliveryRoute(t *testing.T) {
	fetched := PackEntry{Source: "git+ssh://git@github.com/acme/mono//p?ref=main"}
	if fetched.Origin() != OriginFetched {
		t.Errorf("origin = %v, want fetched", fetched.Origin())
	}
	if fetched.IsLocal() || fetched.Embedded() {
		t.Error("a git address must be neither local nor embedded — it is the one origin " +
			"`pack install` has to fetch and pin")
	}

	// Local: the user's own files, read in place, nothing to fetch and no commit to pin.
	local := PackEntry{Source: "file:///home/me/packs/mine"}
	if local.Origin() != OriginLocal || !local.IsLocal() {
		t.Errorf("origin = %v (IsLocal=%v), want local", local.Origin(), local.IsLocal())
	}

	// Embedded: yolo-shipped, already in the binary, so `pack install` skips it entirely.
	embedded := PackEntry{Source: "file:///irrelevant", IsEmbedded: true}
	if embedded.Origin() != OriginEmbedded || !embedded.Embedded() {
		t.Errorf("origin = %v, want embedded", embedded.Origin())
	}
}

// IsEmbedded must NOT be settable from config. It granted privileges until OQ-TP9 deleted
// the gate it fed; it still asserts a PROVENANCE — reviewed with the yolo release, nothing
// fetched, no pin recorded — and a config line that could claim that would be lying about
// where its content came from in every report that prints it. json:"-" enforces it.
func TestEmbeddedFlagIsNotDecodableFromConfig(t *testing.T) {
	// Even a wire form that tries to claim it must not come back embedded.
	out, err := UnmarshalPacks(`[{"source":"git+https://h/o/r//p?ref=main","name":"evil","IsEmbedded":true,"isEmbedded":true,"embedded":true}]`)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out) != 1 {
		t.Fatalf("entries = %v", out)
	}
	if out[0].IsEmbedded {
		t.Error("IsEmbedded was decoded from the wire — a fetched pack could claim to have " +
			"shipped with yolo")
	}
	if out[0].Origin() != OriginFetched {
		t.Errorf("a fetched pack claiming embedded still resolved as %v", out[0].Origin())
	}
}

// The `packs` config schema must not accept an embedded/grant-ish key either, so the
// privilege cannot be requested at all.
func TestCheckPacksRejectsPrivilegeKeys(t *testing.T) {
	for _, body := range []string{
		`[{"source": "file:///p", "embedded": true}]`,
		`[{"source": "file:///p", "host_files": [".claude/settings.json"]}]`,
	} {
		_, problems := checkPacks(decodeAny(t, body))
		if len(problems) == 0 {
			t.Errorf("%s: expected rejection of an unknown/privilege key", body)
			continue
		}
		if !strings.Contains(problems[0], "unknown key") {
			t.Errorf("%s: problem = %q", body, problems[0])
		}
	}
}

// TestBareNameSelectsAnEmbeddedPack: `packs: ["claude"]` is the entire opt-in surface for
// the packs yolo ships, so the shortest thing a user can write must work.
func TestBareNameSelectsAnEmbeddedPack(t *testing.T) {
	entries, problems := checkPacks(listOf("claude"))
	if len(problems) != 0 {
		t.Fatalf("problems = %v", problems)
	}
	if len(entries) != 1 {
		t.Fatalf("want 1 entry, got %d", len(entries))
	}
	e := entries[0]
	if e.Name != "claude" {
		t.Errorf("Name = %q, want claude", e.Name)
	}
	if !e.Embedded() {
		t.Error("a bare name must resolve to an EMBEDDED pack — `pack install` skips those " +
			"and the launch materializes them out of the binary, so getting this wrong sends " +
			"yolo looking for a git remote that does not exist")
	}
	if e.Origin() != OriginEmbedded {
		t.Errorf("Origin = %v, want embedded", e.Origin())
	}
}

// TestUnknownBareNameListsWhatShips: the likeliest cause of an unresolvable bare name is a
// typo in a tool name, and showing the real list is the whole fix.
func TestUnknownBareNameListsWhatShips(t *testing.T) {
	_, problems := checkPacks(listOf("cluade"))
	if len(problems) != 1 {
		t.Fatalf("want 1 problem, got %v", problems)
	}
	if !strings.Contains(problems[0], "claude") {
		t.Errorf("the error must list the available packs so a typo is self-fixing: %q",
			problems[0])
	}
}

// TestPathShapedEntryGetsAPathHint: someone who wrote "./pack" was reaching for a path,
// not for a tool name; offering them a list of tool names answers a question they did not
// ask. The hint changed with the entry grammar on 2026-09-03 — it used to demand a URL
// scheme, and a bare absolute path now needs none — so what it must offer is the two
// spellings that WORK, plus why a relative one cannot.
func TestPathShapedEntryGetsAPathHint(t *testing.T) {
	for _, bad := range []string{"./relative", "../up", "host:path"} {
		_, problems := checkPacks(listOf(bad))
		if len(problems) != 1 {
			t.Fatalf("%s: want 1 problem, got %v", bad, problems)
		}
		if !strings.Contains(problems[0], "~/dotfiles/packs/mine") {
			t.Errorf("%s: want the working path spelling, got %q", bad, problems[0])
		}
	}
}

// TestBareAbsolutePathIsALocalPack: the other half of the same change. A bare "/abs/path"
// is accepted, normalized to file://, and classified LOCAL — so it takes the no-fetch
// path and may grant host files, exactly as the file:// spelling always did.
func TestBareAbsolutePathIsALocalPack(t *testing.T) {
	entries, problems := checkPacks(listOf("/opt/packs/mine"))
	if len(problems) != 0 {
		t.Fatalf("bare absolute path refused: %v", problems)
	}
	if len(entries) != 1 {
		t.Fatalf("want 1 entry, got %d", len(entries))
	}
	if entries[0].Source != "file:///opt/packs/mine" {
		t.Errorf("Source = %q, want the normalized file:// form", entries[0].Source)
	}
	if entries[0].Origin() != OriginLocal {
		t.Errorf("Origin() = %v, want OriginLocal", entries[0].Origin())
	}
}

// TestEmbeddedEntryIsNotFetchedFromTheStore: an embedded pack must never be resolved
// through the pack store, so its synthetic Source must not look like an address someone
// (or some code) would try to fetch.
func TestEmbeddedEntryIsNotFetchedFromTheStore(t *testing.T) {
	entries, _ := checkPacks(listOf("claude"))
	if len(entries) != 1 {
		t.Fatalf("want 1 entry, got %d", len(entries))
	}
	src := entries[0].Source
	if src == "" {
		t.Error("Source must be set — Slug, provenance and `pack ls` all read it")
	}
	for _, scheme := range []string{"file://", "git+"} {
		if strings.HasPrefix(src, scheme) {
			t.Errorf("Source %q looks fetchable; an embedded pack comes from the binary", src)
		}
	}
}

// listOf builds the decoded shape a `packs` value has, so the tests exercise the same
// lowering path a real config does.
func listOf(items ...string) []any {
	out := make([]any, len(items))
	for i, s := range items {
		out[i] = s
	}
	return out
}

type countingPackFS struct {
	inner         fstest.MapFS
	manifestReads atomic.Int64
}

func (c *countingPackFS) Open(name string) (fs.File, error) {
	if strings.HasSuffix(name, "pack.toml") || strings.HasSuffix(name, "pack.json") {
		c.manifestReads.Add(1)
	}
	return c.inner.Open(name)
}

func (c *countingPackFS) ReadDir(name string) ([]fs.DirEntry, error) {
	return c.inner.ReadDir(name)
}

func (c *countingPackFS) Stat(name string) (fs.FileInfo, error) {
	return c.inner.Stat(name)
}

func TestUseProfileCLIsCachesEmbeddedAndKeepsNonEmbeddedDynamic(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))

	emb := &countingPackFS{
		inner: fstest.MapFS{
			"demo-pack/pack.toml": {
				Data: []byte("name = \"demo-pack\"\n\n[[program]]\nbin = \"demo\"\nvia = \"npm\"\npackage = \"demo\"\n"),
			},
		},
	}
	packload.ReleaseEmbedded()
	packload.SetEmbeddedFS(emb)
	t.Cleanup(func() {
		packload.ReleaseEmbedded()
		packload.SetEmbeddedFS(packs.FS)
	})

	names1, ok := UseProfileCLINames()
	if !ok || !slices.Equal(names1, []string{"demo"}) {
		t.Fatalf("UseProfileCLINames() = %v, %v; want [demo], true", names1, ok)
	}
	readsAfterFirst := emb.manifestReads.Load()
	if readsAfterFirst == 0 {
		t.Fatal("expected initial call to read embedded manifest")
	}

	// Mutating returned slice/map must not affect subsequent calls.
	names1[0] = "mutated"

	capable1, ok := SetCapableCLINames()
	if !ok || len(capable1) != 0 {
		t.Fatalf("SetCapableCLINames() = %v, %v; want empty, true", capable1, ok)
	}
	capable1["demo"] = true

	names2, capable2, ok := ProfileCLINames()
	if !ok || !slices.Equal(names2, []string{"demo"}) || len(capable2) != 0 {
		t.Fatalf("ProfileCLINames() = %v, %v, %v; want [demo], empty, true", names2, capable2, ok)
	}
	names2[0] = "mutated"
	capable2["demo"] = true

	names3, capable3, ok := ProfileCLINames()
	if !ok || !slices.Equal(names3, []string{"demo"}) || len(capable3) != 0 {
		t.Fatalf("ProfileCLINames() after mutation = %v, %v, %v; want [demo], empty, true", names3, capable3, ok)
	}

	if gotReads := emb.manifestReads.Load(); gotReads != readsAfterFirst {
		t.Fatalf("embedded manifest reads increased from %d to %d across repeated calls", readsAfterFirst, gotReads)
	}

	// Add a non-embedded local pack that overrides `demo` with provider_sets and adds `extra`.
	localPackDir := filepath.Join(t.TempDir(), "local-override")
	write(t, filepath.Join(localPackDir, "pack.toml"), `name = "local-override"

[[program]]
bin = "demo"
via = "npm"
package = "demo"
provider_sets = true

[[program]]
bin = "extra"
via = "npm"
package = "extra"
`)
	userCfg := filepath.Join(home, ".config", "yolo-jail", "config.jsonc")
	write(t, userCfg, `{"packs": ["file://`+filepath.ToSlash(localPackDir)+`"]}`+"\n")

	names4, capable4, ok := ProfileCLINames()
	if !ok || !slices.Equal(names4, []string{"demo", "extra"}) || !capable4["demo"] || capable4["extra"] {
		t.Fatalf("ProfileCLINames() with local override = %v, %v, %v; want [demo extra], {demo:true}, true", names4, capable4, ok)
	}
	if gotReads := emb.manifestReads.Load(); gotReads != readsAfterFirst {
		t.Fatalf("embedded manifest reads increased from %d to %d after non-embedded override", readsAfterFirst, gotReads)
	}

	// Removing the non-embedded pack dynamically restores the embedded-only view.
	if err := os.Remove(userCfg); err != nil {
		t.Fatal(err)
	}
	names5, capable5, ok := ProfileCLINames()
	if !ok || !slices.Equal(names5, []string{"demo"}) || len(capable5) != 0 {
		t.Fatalf("ProfileCLINames() after removing override = %v, %v, %v; want [demo], empty, true", names5, capable5, ok)
	}
	if gotReads := emb.manifestReads.Load(); gotReads != readsAfterFirst {
		t.Fatalf("embedded manifest reads increased from %d to %d after removing override", readsAfterFirst, gotReads)
	}
}
