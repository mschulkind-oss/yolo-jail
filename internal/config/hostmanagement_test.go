package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestHostManagementUnsetIsNone is OQ-CO14 face 2's whole shape at the reader: since the
// `assert` retirement the unset state is `none`, silently — no prompt and no notice at upgrade
// (the ruling, 2026-10-05), so a home yolo asserted into is left exactly as `assert` last
// rendered it. The `declared` half is the one thing that separates unset from a written
// "none" — `yolo apply --sealed` is the only place the difference bites (§4.3 item 3).
//
// It was TestHostManagementUnsetIsAssert, pinning the OQ-CO2 default the retirement moved.
func TestHostManagementUnsetIsNone(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	userCfgPath := filepath.Join(home, ".config", "yolo-jail", "config.jsonc")
	if err := os.MkdirAll(filepath.Dir(userCfgPath), 0o755); err != nil {
		t.Fatal(err)
	}

	// No file at all. An absent CONFIG is not an unreadable one: nothing is broken, the key
	// simply has no value, so the default carries it.
	if mode, declared := HostManagementDeclared(); mode != HostManagementNone || declared {
		t.Errorf("with no user config = (%q, %v), want (\"none\", false)", mode, declared)
	}
	write(t, userCfgPath, `{"packs": []}`)
	if mode, declared := HostManagementDeclared(); mode != HostManagementNone || declared {
		t.Errorf("with the key absent = (%q, %v), want (\"none\", false)", mode, declared)
	}
	if got := HostManagementRetired(); got != "" {
		t.Errorf("an unset key reads as the retired value: %q", got)
	}
	for _, want := range KnownHostManagements {
		write(t, userCfgPath, `{"host_management": "`+string(want)+`"}`)
		mode, declared := HostManagementDeclared()
		if mode != want || !declared {
			t.Errorf("with %q written = (%q, %v), want (%q, true)", want, mode, declared, want)
		}
		if HostManagementMode() != want {
			t.Errorf("HostManagementMode() = %q, want %q", HostManagementMode(), want)
		}
		if got := HostManagementRetired(); got != "" {
			t.Errorf("%q reads as the retired value: %q", want, got)
		}
	}
	if len(KnownHostManagements) != 2 {
		t.Errorf("KnownHostManagements = %v, want exactly none and own (OQ-CO1 reversed)",
			KnownHostManagements)
	}
}

// TestHostManagementAssertIsRefusedByName is OQ-CO14 face 1: a config that still says "assert"
// is refused with a message of its own, naming both values left — "none", with --revert for the
// keys yolo wrote, and "own", with `yolo config promote` for the keys the user keeps by hand —
// rather than the generic "is not one of" error a typo gets. It reads as `none` (writes
// nothing) and as UNdeclared, like every unusable value, and HostManagementRetired hands the
// same text to the host verbs that would have written.
func TestHostManagementAssertIsRefusedByName(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	ws := t.TempDir()
	t.Chdir(ws)
	userCfgPath := filepath.Join(home, ".config", "yolo-jail", "config.jsonc")
	if err := os.MkdirAll(filepath.Dir(userCfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, userCfgPath, `{"host_management": "assert"}`)

	if mode, declared := HostManagementDeclared(); mode != HostManagementNone || declared {
		t.Errorf(`with "assert" written = (%q, %v), want ("none", false): the retired value `+
			`must write nothing`, mode, declared)
	}
	retired := HostManagementRetired()
	errs, _ := ValidateConfig(decode(t, `{"host_management": "assert"}`), ws, nil)
	joined := strings.Join(errs, "\n")
	for name, msg := range map[string]string{"HostManagementRetired": retired, "ValidateConfig": joined} {
		for _, want := range []string{`"assert" is RETIRED`, `"none"`, `"own"`,
			"yolo surface promote", "yolo host apply --revert", userCfgPath} {
			if !strings.Contains(msg, want) {
				t.Errorf("%s's message does not say %q:\n%s", name, want, msg)
			}
		}
		if strings.Contains(msg, "is not one of") {
			t.Errorf("%s gave the retired value the generic unknown-value error:\n%s", name, msg)
		}
	}
	if !strings.HasPrefix(joined, "config.host_management: ") {
		t.Errorf("ValidateConfig's error does not name the key: %q", joined)
	}
	// A typo keeps the generic error, so the targeted one is about the retired spelling alone.
	errs, _ = ValidateConfig(decode(t, `{"host_management": "asert"}`), ws, nil)
	if j := strings.Join(errs, "\n"); strings.Contains(j, "RETIRED") || !strings.Contains(j, "is not one of") {
		t.Errorf("a misspelling got the retirement message: %q", j)
	}
}

// TestTheRetirementMessageNamesOwnBeforePromote pins the ORDER the retirement message names:
// `yolo config promote` lifts a CAPTURED key into the local pack, and only an owned apply
// captures one — under the retired value, which reads as "none", there is no capture store at the
// host and promote answers "Nothing to promote". So "own" is named before promote, and the clause
// naming promote never says to run it "first".
func TestTheRetirementMessageNamesOwnBeforePromote(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	msg := retiredHostManagementProblem()
	p := strings.Index(msg, "yolo surface promote")
	if p < 0 {
		t.Fatalf("the message does not name `yolo surface promote`:\n%s", msg)
	}
	// The clause naming promote: from the boundary before it (an opening parenthesis, a
	// semicolon or a sentence end) to the one after (a closing parenthesis or a sentence end).
	start := strings.LastIndexAny(msg[:p], "(;")
	if s := strings.LastIndex(msg[:p], ". "); s > start {
		start = s
	}
	end := len(msg)
	if e := strings.Index(msg[p:], ")"); e >= 0 {
		end = p + e
	}
	if e := strings.Index(msg[p:], ". "); e >= 0 && p+e < end {
		end = p + e
	}
	if !strings.Contains(msg[:start+1], `"own"`) {
		t.Errorf("\"own\" is not named before `yolo surface promote`:\n%s", msg)
	}
	if clause := msg[start+1 : end]; strings.Contains(clause, "first") {
		t.Errorf("the message still says to promote first, which finds nothing before an owned "+
			"apply: %q", clause)
	}
}

// TestHostManagementUnreadableConfigIsNone is the FAIL DIRECTION, and it is the half a shared
// helper cannot express: UserScopeConfigOrEmpty returns an empty map for BOTH "no file" and
// "unreadable file". Since the `assert` retirement the two give the same mode (none), so this
// pins the direction as the KEY's choice rather than the default's coincidence: a broken file
// has granted no write claim whatever the unset state is.
//
// ⚠ The direction is per key. `agent_updates` reads user scope through the same boundary and
// deliberately fails OPEN.
func TestHostManagementUnreadableConfigIsNone(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	userCfgPath := filepath.Join(home, ".config", "yolo-jail", "config.jsonc")
	if err := os.MkdirAll(filepath.Dir(userCfgPath), 0o755); err != nil {
		t.Fatal(err)
	}

	write(t, userCfgPath, `{"host_management": "own`)
	if mode, declared := HostManagementDeclared(); mode != HostManagementNone || declared {
		t.Errorf("with an unparseable user config = (%q, %v), want (\"none\", false) — a "+
			"declaration nobody could read has granted no write claim", mode, declared)
	}
	// The same load reports WHY, so a refusal can quote it rather than call the key unset.
	if mode, declared, err := HostManagementLoad(); mode != HostManagementNone || declared || err == nil {
		t.Errorf("HostManagementLoad with an unparseable user config = (%q, %v, %v), want "+
			"(\"none\", false, <the load error>)", mode, declared, err)
	}
	// A present but unusable VALUE is the same thing one level in: the declaration could not
	// be read, so it is never a value yolo writes under.
	for _, bad := range []string{`{"host_management": "asert"}`, `{"host_management": true}`,
		`{"host_management": {"claude": "own"}}`} {
		write(t, userCfgPath, bad)
		if mode, declared := HostManagementDeclared(); mode != HostManagementNone || declared {
			t.Errorf("with %s = (%q, %v), want (\"none\", false)", bad, mode, declared)
		}
	}
}

// TestHostManagementIgnoresWorkspaceScope is the SECURITY test, and the claim it guards is
// the largest of the four user-scope host keys: /workspace is bind-mounted rw, so a
// repository — or an agent editing one — can set any workspace key. Read from the merged
// config, `host_management: own` in a cloned repo would declare yolo the owner of its user's
// real ~/.claude/settings.json. Reading user scope directly makes that INEXPRESSIBLE; this
// asserts the value is never consulted, not merely rejected.
func TestHostManagementIgnoresWorkspaceScope(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")

	ws := t.TempDir()
	t.Chdir(ws)
	write(t, filepath.Join(ws, WorkspaceConfigName), `{"host_management": "own"}`)
	userCfgPath := filepath.Join(home, ".config", "yolo-jail", "config.jsonc")
	if err := os.MkdirAll(filepath.Dir(userCfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, userCfgPath, `{"packs": []}`)

	if mode, declared := HostManagementDeclared(); mode != HostManagementNone || declared {
		t.Fatalf("a WORKSPACE config set host_management to %q (declared=%v) — a cloned "+
			"repository can now declare itself the owner of its user's real home", mode, declared)
	}
	write(t, userCfgPath, `{"host_management": "none"}`)
	if mode, declared := HostManagementDeclared(); mode != HostManagementNone || !declared {
		t.Errorf("a workspace \"own\" overrode the user's explicit \"none\": (%q, %v)", mode, declared)
	}
}

// TestValidateHostManagementWorkspaceScopeErrors is the defense-in-depth half: the value is
// already inert, and saying so loudly is what keeps it from LOOKING like it worked.
func TestValidateHostManagementWorkspaceScopeErrors(t *testing.T) {
	ws := t.TempDir()
	t.Setenv("YOLO_VERSION", "")
	write(t, filepath.Join(ws, WorkspaceConfigName), `{"host_management": "own"}`)

	var errs []string
	validateHostManagement(decode(t, `{"host_management": "own"}`), ws, &errs)
	if len(errs) == 0 {
		t.Fatal("want an error for a workspace-scoped host_management")
	}
	if joined := strings.Join(errs, "\n"); !strings.Contains(joined, "only your own config can set this") {
		t.Errorf("errors = %v, want one saying 'only your own config can set this'", errs)
	}
}

func TestValidateHostManagementUserScopeQuiet(t *testing.T) {
	ws := t.TempDir()
	t.Setenv("YOLO_VERSION", "")
	for _, v := range KnownHostManagements {
		var errs []string
		validateHostManagement(decode(t, `{"host_management": "`+string(v)+`"}`), ws, &errs)
		if len(errs) != 0 {
			t.Errorf("user-scoped host_management %q produced errors: %v", v, errs)
		}
	}
}

// TestValidateHostManagementTypeCheck pins the two values as the accepted set — none and own,
// since OQ-CO1's three were reversed — and every non-string shape as an error naming both.
func TestValidateHostManagementTypeCheck(t *testing.T) {
	ws := t.TempDir()
	t.Setenv("YOLO_VERSION", "")
	for _, bad := range []string{`{"host_management": "yes"}`, `{"host_management": true}`,
		`{"host_management": ["own"]}`} {
		var errs []string
		validateHostManagement(decode(t, bad), ws, &errs)
		if len(errs) == 0 {
			t.Fatalf("%s produced no error, want one naming the accepted values", bad)
		}
		for _, want := range KnownHostManagements {
			if !strings.Contains(errs[0], string(want)) {
				t.Errorf("%s: error %q never names the accepted value %q", bad, errs[0], want)
			}
		}
	}
	for _, ok := range []string{`{"host_management": null}`, `{}`} {
		var errs []string
		validateHostManagement(decode(t, ok), ws, &errs)
		if len(errs) != 0 {
			t.Errorf("%s produced errors: %v", ok, errs)
		}
	}
}

// TestValidateHostManagementIsReachedFromValidateConfig pins the CALL SITE, not the
// validator: deleting the `validateHostManagement(...)` line from ValidateConfig leaves every
// test above green while a workspace-scoped key goes back to looking accepted.
func TestValidateHostManagementIsReachedFromValidateConfig(t *testing.T) {
	ws := t.TempDir()
	t.Setenv("YOLO_VERSION", "")
	t.Chdir(ws)
	write(t, filepath.Join(ws, WorkspaceConfigName), `{"host_management": "own"}`)

	errs, _ := ValidateConfig(decode(t, `{"host_management": "own"}`), ws, nil)
	if !strings.Contains(strings.Join(errs, "\n"), hostManagementKey) {
		t.Errorf("ValidateConfig does not reach validateHostManagement — a workspace value "+
			"is inert and nothing says so; got %v", errs)
	}
	// The shape half through the same call site: a bad VALUE must be reported too, or the
	// line could be present and the validator gutted.
	errs, _ = ValidateConfig(decode(t, `{"host_management": "asert"}`), ws, nil)
	if !strings.Contains(strings.Join(errs, "\n"), hostManagementKey) {
		t.Errorf("ValidateConfig accepted a misspelled host_management value; got %v", errs)
	}
}

// TestHostManagementIsAKnownKey: an unlisted top-level key is a hard "unknown key" error, so
// the schema set and the validator have to agree or the key is unusable.
func TestHostManagementIsAKnownKey(t *testing.T) {
	if _, known := knownTopLevelConfigKeys[hostManagementKey]; !known {
		t.Error("host_management is not in knownTopLevelConfigKeys")
	}
}

// TestHostManagementIsNeverInherited pins the census VALUE through FilterInherit, which is
// the call site that acts on it — TestInheritCensusIsTotal only proves the key is
// CLASSIFIED, and would stay green if it were classified into both scopes.
//
// The classification is NEITHER because the key's referent rebinds: "the home yolo renders
// into" is the human's laptop on the host and /home/agent in a jail, so an inherited `own`
// would hand a throwaway home an ownership contract nobody declared about it.
func TestHostManagementIsNeverInherited(t *testing.T) {
	effective := decode(t, `{"host_management": "own", "packs": ["claude"]}`)
	for _, scope := range []InheritScope{InheritPreflight, InheritNested} {
		out, unknown := FilterInherit(effective, scope)
		if _, present := out.Get(hostManagementKey); present {
			t.Errorf("the %s scope emits host_management — a nested jail would read an "+
				"ownership declaration about a home that is not the one it names", scope)
		}
		if len(unknown) != 0 {
			t.Errorf("%s scope reported unknown keys %v — host_management must be CLASSIFIED, "+
				"not merely absent", scope, unknown)
		}
	}
}
