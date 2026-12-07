---
title: "Plan: composable sandbox boundaries — Seam 1 steps S1.1 and S1.2"
date: 2026-12-07
status: accepted
stage: BUILT
planning-actions: none
next: "Owner's Mac agent runs Step P0 (§3.2's six witnesses against real `sv2`), then plan and build S1.3–S1.5; Tasks s1–s4 (S1.1–S1.2) are built"
depends-on:
  - composable-sandbox-interface.md
tags: [plan, sandvault, confinement, setups, interface]
summary: "Implementation plan for the Linux-testable half of Seam 1: the `confinement = \"external\"` setup schema (S1.1, refused at launch as not built until S1.4) and the provider-neutral `internal/extconfinement` contract with its fail-closed capability gate (S1.2). S1.3 to S1.5 wait on the Mac-only P0 witnesses and are not planned here."
---

# Plan: composable sandbox boundaries — S1.1 and S1.2

**Status:** 2026-12-07 — MEASURED: unit tests landed on Linux for all four tasks (`s1`: `6f472daec`, `s2`: `4ecfa3793`, `s3`: `e846613a4`, `s4`: `85e0143b8`); UNMEASURED: macOS runtime execution against real `sv2` (waits on Mac-only Step P0 and S1.3–S1.5). Written against `842ee365ab`.
**Design:** [`composable-sandbox-interface.md`](composable-sandbox-interface.md), its
[§3.4](composable-sandbox-interface.md#34-seam-1-implementation-plan-and-verification) steps S1.1
and S1.2, under decisions [SI-D1](composable-sandbox-interface.md#SI-D1),
[SI-D5](composable-sandbox-interface.md#SI-D5), [SI-D6](composable-sandbox-interface.md#SI-D6) and
[SI-D7](composable-sandbox-interface.md#SI-D7).

**Scope.** S1.1 and S1.2 only. S1.3 (the `sv2` adapter), S1.4 (wall-prefix substitution in the
macos-user pipeline) and S1.5 (real-`sv2` verification) consume P0's Mac measurements and get
their own plan once P0 lands; [Handoff to S1.4](#handoff-to-s14) records what this tree read found
for them.

**Precedence.** The design wins on behavior. The tree wins on fact, for cosmetic drift only (a
moved line, a renamed helper with the same role): follow the tree and say so in the report and
the commit. This plan is advice and is the first thing to be wrong; never twist the code to match
it. **Stop and report, do not commit,** when a test does not fail the way its task predicts, a
named file is dirty with someone else's work, a named symbol is gone, the fix needs a file outside
the task's fence, or a gate fails outside the task's scope.

## Map

| Path | Task | Change |
| :--- | :--- | :--- |
| `internal/setup/setup.go` | `s1` | `ConfinementExternal`, `Provider`/`ProviderBin` fields, `ProviderBinary()`, Decode fields and refusals, `Kind`/`Backend`/`Describe`/`technologyName` cases |
| `internal/setup/provider.go` | `s1` | new — the closed provider list (`sandvault` → binary `sv2`, display name, install URL) |
| `internal/setup/builtins.go` | `s1` | `Buildable`: darwin-only, provider binary present, `run_as = "yolo-account"` refused, then "not built yet" |
| `internal/setup/network.go` | `s1` | `networkPhrase` and `networkHeadline` cases for external (the Seatbelt answers) |
| `internal/setup/external_test.go` | `s1` | new — Task s1's tests |
| `internal/setup/setup_test.go` | `s1` | rewrite the exact texts that list the confinements or the fields; add an external row to `TestDerivedValuesFollowConfinementOnly` |
| `internal/config/schema.go` | `s2` | `setups.*.provider`, `setups.*.provider_bin` as string paths (~`:104`, ~`:615`) |
| `internal/config/setups.go` | `s2` | `validateSetups` type-checks the two new fields; `setupsProjectRefusal` names a step that exists for an external table |
| `internal/config/setups_test.go` | `s2` | external table validates clean; project refusal next step |
| `internal/cli/setupcmd.go` | `s2` | `setupSummary`, `setupTable`, `setupNew` carry the provider fields |
| `internal/cli/setupcmd_test.go` | `s2` | list/show/new for an external setup |
| `docs/reference/named-setups.md` | `s2` | a short "External confinement (not built yet)" section and the field table rows |
| `internal/setupcensus/census.go` | `s3` | `ExternalMac` setup outside `Setups()`, `Entry.External *Cell`, `Cell(ExternalMac)` inheritance |
| `internal/setupcensus/census_test.go` | `s3` | inheritance and the override rule |
| `internal/extconfinement/provider.go` | `s4` | new — `Provider`, `ExecSpec`, `Account` |
| `internal/extconfinement/capabilities.go` | `s4` | new — `Capabilities`, `Request` |
| `internal/extconfinement/validate.go` | `s4` | new — `ValidateGrants` and its refusal type |
| `internal/extconfinement/mock.go` | `s4` | new — `Mock` provider for S1.4's tests |
| `internal/extconfinement/extconfinement_test.go` | `s4` | new — Task s4's tests |

## Reuse

- **`setup.Decode`'s refusal shape** (`internal/setup/setup.go`): every refusal is
  `setups.<name>: <what>. <next step>:\n    yolo config set|unset setups.<name>.<field> ... --user`.
  Copy it exactly; `TestDecodeRefusals` and `TestExactRefusalTexts` show the house spelling.
- **`setup.MissingTechnologyError`** (`builtins.go`) already carries Technology, Binary, Install
  and Alternative, and `yolo setup list` renders it as "`<Technology> not installed`"
  (`setupcmd.go` `setupList`). Return it for a missing provider binary; do not add a second error
  type. Put the provider's binary and URL where `install` is consulted, not in the `install` map,
  whose key is the confinement alone.
- **The container + yolo-account refusal in `buildable`** (`builtins.go`, the
  "cannot run as the yolo account yet" branch) is the sibling for the external run_as refusal:
  same position, same three-line next step.
- **`config` test helpers** (`internal/config/setups_test.go`): `setupsHome`, `userTOMLWith`,
  `validateUserTOML`, `wantAll`. **`setupcmd_test.go`** has its own harness for `setupMain`; read
  `TestSetupShowPrintsAUserSetupWithBothFields` and `TestSetupNewCopiesTheSourceIntoTheUserConfig`
  and mirror them.
- **`yolo config set` already accepts any `setups.*.*` field** (`schema.go` `setups.*.*`, so
  `setup.Decode` refuses unknown ones); Task s2 only types the two new paths as strings.
- **`render.Profile.AgentAutonomy`** (`internal/render/confinement.go`) is the bit Task s4's
  `Request.Autonomy` stands for. Task s4 does not import `render`; S1.4 maps one to the other.

## House style that is not obvious

- **Every refusal names its next step** (AGENTS.md, *Every stop names the next step*): one
  command per line, indented four spaces, after a colon.
- **`internal/setup` and `internal/extconfinement` are stdlib-only.** `internal/setup`'s package
  comment states why (config and render both import it). `internal/extconfinement` must stay
  importable by `internal/macosuser` and `internal/cli/run` without a cycle; it imports nothing
  under `internal/`.
- **Tests are external test packages** (`package setup_test`) and assert exact refusal text with
  `strings.Contains`, not a regex.
- **`just format`** before each commit; there is no pre-commit hook.

## Traps

- **A defined external setup must not launch before S1.4.** After Task s1, `Backend()` returns
  `"macos-user"`, so `resolveSetup` (`internal/cli/run/setupgate.go`) would pass it straight to
  the macos-user arm, which knows nothing of providers and runs yolo's own Seatbelt wall while the
  launch line names SandVault. **Constraint:** `Buildable` ends with a "not built yet" refusal for
  every external setup (Task s1). S1.4 deletes that one branch and rewrites its one test case.
- **The confinement list appears in refusal text.** Adding `external` to `Confinements()` changes
  the `confinement = "docker" is not a confinement. The values: ...` line, and the unknown-field
  refusal's "a setup has `confinement` and `run_as`" clause changes too. `TestDecodeRefusals`
  pins both: **rewrite** those literals to the new text; do not loosen the assertions.
- **`Decode` reads keys in sorted order** (`provider` before `run_as`, `confinement` before
  `provider`). A cross-field rule (provider without external, external without provider) checks
  after the loop, never inside it, or the result depends on key order.
- **`setupsProjectRefusal` builds `--from <confinement>-<run_as>`** (`internal/config/setups.go`). For an
  external table that is `external-self`, which is not a built-in, and the fallback
  `external-self` is not one either: the refusal would name a command that fails. Task s2 names a
  different step for it.
- **`setupNew` copies two fields by hand** (`setupcmd.go`, the `{"confinement", ...},
  {"run_as", ...}` slice). `yolo setup new x --from <an external setup>` would write
  `confinement = "external"` with no provider, which then fails `Decode`. Copy the provider fields
  too, provider before confinement is not required (Decode checks after the loop), but write
  `confinement` first so the existing partial-write message stays true.
- **`provider_bin` is a binary path, and setups are user-scope only.** A project file cannot set
  it (`validateSetups` and the readable walk already refuse any `[setups.*]` in a project file).
  Do not add a project-scope path for it.
- **`setupcensus.Setups()` is the user guide's column list.** `guide_test.go` iterates it against
  `userguide/reference/settings-per-setup.md`. Adding the external column to `Setups()` fails
  every guide row. Task s3 keeps it out.
- **Temp files:** no test here writes outside `t.TempDir()`; `just test-fast` fails on any TMPDIR
  leftover (`scripts/tmp-leak-gate.py`).

## Tasks

### Task s1: External confinement in `internal/setup` (S1.1, part 1)

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Creates:** `internal/setup/provider.go`, `internal/setup/external_test.go`
- **Verify:** `go test -timeout 120s ./internal/setup ./internal/config ./internal/cli/... -short`
- **Criteria:**
  - **c1:** `internal/setup/setup.go` adds `ConfinementExternal = "external"` (appended last in `Confinements()`), `Provider` and `ProviderBin` fields on `Setup`, `Kind() == KindGuest`, `Backend() == "macos-user"` ([SI-D5](composable-sandbox-interface.md#SI-D5)), `Describe` / `technologyName` formatting, and `Decode` cross-field refusals ([SI-D7](composable-sandbox-interface.md#SI-D7)).
  - **c2:** `internal/setup/provider.go` defines the closed provider registry (`sandvault` -> default binary `sv2`, display name `SandVault`, install URL `https://github.com/webcoyote/sandvault`) and `(Setup) ProviderBinary()`.
  - **c3:** `internal/setup/builtins.go` (`Buildable`) refuses external setups on non-darwin, refuses `run_as = "yolo-account"`, returns `MissingTechnologyError` when the provider binary is absent, and refuses on darwin as not built yet naming `seatbelt-self` until S1.4 lands.
  - **c4:** `internal/setup/network.go` handles `ConfinementExternal` identically to Seatbelt (refusing `network.mode = "bridge"`, accepting `"host"`), and `internal/setup/external_test.go` plus updated literals in `internal/setup/setup_test.go` pass.

**Details:**

- **Settled — do not re-open.**
  - `confinement = "external"` is `KindGuest`, and `Backend()` returns `"macos-user"`
    ([SI-D5](composable-sandbox-interface.md#SI-D5)); the provider is read through its own
    fields, never through `Backend()`.
  - Fields: `provider` (required for external; the one value today is `sandvault`) and optional
    `provider_bin` (default `sv2`; an absolute path or a bare name looked up on `PATH`).
    `provider` or `provider_bin` on any other confinement is refused
    ([SI-D7](composable-sandbox-interface.md#SI-D7)).
  - `run_as = "yolo-account"` with external is refused: the provider runs the agent under its own
    account ([SI-D6](composable-sandbox-interface.md#SI-D6), SI-D7). The default `self` is
    accepted and changes nothing.
  - Network: an external setup shares the Mac's network, so `network.mode = "bridge"` is refused
    as for Seatbelt (SI-D7).
  - v1 is darwin-only (SI-D5). No built-in setup is external: a provider is a user choice.
- **Preconditions.** `go test -timeout 120s ./internal/setup` green at the base; if not, stop and
  report.
- **Tests first** — `internal/setup/external_test.go`:

```go
package setup_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

func TestAnExternalSetupDecodesWithItsProvider(t *testing.T) {
	s, err := setup.Decode("sv", map[string]string{"confinement": "external", "provider": "sandvault"})
	if err != nil {
		t.Fatal(err)
	}
	if s.Confinement != setup.ConfinementExternal || s.Provider != "sandvault" || s.ProviderBin != "" || s.RunAs != setup.RunAsSelf {
		t.Fatalf("decoded %+v", s)
	}
	if s.Kind() != setup.KindGuest || s.Backend() != "macos-user" {
		t.Fatalf("kind %v backend %q, want guest and macos-user (SI-D5)", s.Kind(), s.Backend())
	}
	if got := s.ProviderBinary(); got != "sv2" {
		t.Fatalf("ProviderBinary() = %q, want the provider's default sv2", got)
	}
	s, err = setup.Decode("sv", map[string]string{"confinement": "external", "provider": "sandvault", "provider_bin": "/opt/sv/bin/sv2"})
	if err != nil || s.ProviderBinary() != "/opt/sv/bin/sv2" {
		t.Fatalf("provider_bin: %+v, %v", s, err)
	}
}

func TestExternalDecodeRefusals(t *testing.T) {
	for _, c := range []struct {
		fields map[string]string
		want   []string
	}{
		{map[string]string{"confinement": "external"}, []string{
			"setups.sv: confinement = \"external\" needs a provider. Set one:\n    yolo config set setups.sv.provider sandvault --user",
		}},
		{map[string]string{"confinement": "external", "provider": "firejail"}, []string{
			`setups.sv: provider = "firejail" is not a provider. The values: sandvault.`,
			"yolo config set setups.sv.provider sandvault --user",
		}},
		{map[string]string{"confinement": "seatbelt", "provider": "sandvault"}, []string{
			"setups.sv: `provider` applies only to confinement = \"external\". Remove it:\n    yolo config unset setups.sv.provider --user",
		}},
		{map[string]string{"confinement": "podman", "provider_bin": "/opt/sv/bin/sv2"}, []string{
			"setups.sv: `provider_bin` applies only to confinement = \"external\". Remove it:\n    yolo config unset setups.sv.provider_bin --user",
		}},
		{map[string]string{"confinement": "external", "provider": "sandvault", "provider_bin": "bin/sv2"}, []string{
			`setups.sv: provider_bin = "bin/sv2" is neither an absolute path nor a bare command name.`,
			"yolo config set setups.sv.provider_bin sv2 --user",
		}},
	} {
		_, err := setup.Decode("sv", c.fields)
		if err == nil {
			t.Errorf("Decode(%v) accepted", c.fields)
			continue
		}
		for _, w := range c.want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("Decode(%v):\n%s\nwants %q", c.fields, err, w)
			}
		}
	}
}

func TestAnExternalSetupIsBuildableNowhereYet(t *testing.T) {
	sv := setup.Setup{Name: "sv", Confinement: setup.ConfinementExternal, Provider: "sandvault", RunAs: setup.RunAsSelf}
	all := func(string) bool { return true }

	if err := setup.Buildable(sv, "linux", all); err == nil || !strings.Contains(err.Error(), "uses SandVault, which only macOS has") {
		t.Errorf("linux: %v", err)
	}

	var missing *setup.MissingTechnologyError
	err := setup.Buildable(sv, "darwin", func(bin string) bool { return bin != "sv2" })
	if !errors.As(err, &missing) || missing.Binary != "sv2" || missing.Technology != "SandVault" ||
		missing.Install != "https://github.com/webcoyote/sandvault" {
		t.Errorf("missing sv2: %#v", err)
	}

	acct := sv
	acct.RunAs = setup.RunAsYoloAccount
	if err := setup.Buildable(acct, "darwin", all); err == nil ||
		!strings.Contains(err.Error(), "setups.sv: SandVault runs the agent under its own account. Run it as you:\n    yolo config set setups.sv.run_as self --user") {
		t.Errorf("yolo-account: %v", err)
	}

	// Until S1.4 substitutes the provider's wall, a defined external setup never launches.
	// S1.4 deletes this case with the branch it pins.
	if err := setup.Buildable(sv, "darwin", all); err == nil ||
		!strings.Contains(err.Error(), "setup \"sv\" is not built yet") ||
		!strings.Contains(err.Error(), "yolo --setup seatbelt-self -- claude") {
		t.Errorf("not built yet: %v", err)
	}
}

func TestAnExternalSetupSharesTheMacsNetwork(t *testing.T) {
	sv := setup.Setup{Name: "sv", Confinement: setup.ConfinementExternal, Provider: "sandvault", RunAs: setup.RunAsSelf}
	if got, want := setup.Describe(sv), "SandVault (external provider), as its own account; shares the Mac's network"; got != want {
		t.Errorf("Describe = %q, want %q", got, want)
	}
	if p := setup.NetworkModeProblem(sv, "bridge", setup.Here{GOOS: "darwin"}); !strings.Contains(p, "setup sv always shares the Mac's network") {
		t.Errorf("bridge: %q", p)
	}
	if p := setup.NetworkModeProblem(sv, "host", setup.Here{GOOS: "darwin"}); p != "" {
		t.Errorf("host is the network it has: %q", p)
	}
}
```

  Red: `go test -timeout 120s ./internal/setup -run 'External'` fails to compile
  (`setup.ConfinementExternal` undefined). That is the expected red.
- **Change.**
  - `setup.go`: add `ConfinementExternal Confinement = "external"` and append it last in
    `Confinements()`. Add `Provider string` and `ProviderBin string` to `Setup`. `Kind()` →
    `KindGuest`; `Backend()` → `"macos-user"`. `Decode`: cases `provider` and `provider_bin`
    store the value; after the loop, the cross-field refusals in the order of the test table.
    The unknown-field clause becomes "a setup has `confinement`, `run_as`, `provider` and
    `provider_bin`". `technologyName` and `Describe`: the provider's display name, the words
    "(external provider)", and "as its own account" in place of the run_as phrase.
  - `provider.go` (new): `Providers() []string` returning `{"sandvault"}`, and unexported lookups
    for display name (`SandVault`), default binary (`sv2`) and install URL
    (`https://github.com/webcoyote/sandvault`, the repository
    [`docs/research/sandvault-macos-privileges.md`](../research/sandvault-macos-privileges.md)
    cites). `(Setup) ProviderBinary() string`: `ProviderBin` when set, else the default.
  - `builtins.go` `buildable`: for external, in this order — non-darwin refusal (mirror the
    Seatbelt one, naming `podman-self`); the run_as refusal; a `MissingTechnologyError` built
    from the provider lookups and `ProviderBinary()` when `hasBinary` says it is absent; then
    `setup %q is not built yet: yolo does not hand the wall to <display name> until its adapter
    lands. The nearest built setup on macOS:\n    yolo --setup seatbelt-self -- claude`.
  - `network.go`: `networkPhrase` and `networkHeadline` treat external as Seatbelt.
- **Rewrite, do not repair:** `TestDecodeRefusals`'s "The values: ..." and unknown-field
  literals; add `{setup.ConfinementExternal, "macos-user", setup.KindGuest}` to
  `TestDerivedValuesFollowConfinementOnly`. Any other `internal/setup` test that goes red is a
  stop-and-report.
- **Cheap and yours:** the display-name lookup's shape (a switch or a small map); the exact
  wording of the not-built headline beyond the substrings the test pins.
- **Gates.** `go test -timeout 120s ./internal/setup ./internal/config ./internal/cli/... -short`,
  then `just format` and `go vet ./internal/setup`.
- **Fences.** Only `internal/setup/`. Nothing under `internal/cli/run`, `internal/macosuser` or
  `internal/render` (S1.4's).
- **Commit:** `feat(setup): add the external confinement with a provider, refused as not built`
- **Report:** the red compile error, the green gate output, and every pre-existing test whose
  literal you rewrote.

### Task s2: Config and `yolo setup` carry the provider (S1.1, part 2)

- **Seat:** build
- **After:** s1
- **Waits on questions:** none
- **Verify:** `go test -timeout 300s -short ./internal/config ./internal/cli`
- **Criteria:**
  - **c1:** `internal/config/schema.go` registers `setups.*.provider` and `setups.*.provider_bin` as string paths (user-scope only).
  - **c2:** `internal/config/setups.go` type-checks both provider fields in `validateSetups` and updates `setupsProjectRefusal` so external tables emit runnable `yolo config set setups.<name>.<field> <value> --user` commands instead of `--from external-*`.
  - **c3:** `internal/cli/setupcmd.go` renders and copies `provider` and `provider_bin` in `setupSummary`, `setupTable`, and `setupNew`, and unit tests in `internal/config/setups_test.go` and `internal/cli/setupcmd_test.go` pass.
  - **c4:** `docs/reference/named-setups.md` documents `provider` and `provider_bin` in the field table and adds a short "External confinement (not built yet)" section linking the design.

**Details:**

- **Settled — do not re-open.** As Task s1. `[setups.*]` stays user-scope only.
- **Preconditions.** Task s1 landed; `go test -timeout 300s -short ./internal/config ./internal/cli`
  green.
- **Tests first.**
  - `internal/config/setups_test.go`:

```go
func TestAnExternalUserSetupValidatesClean(t *testing.T) {
	home := setupsHome(t)
	userTOMLWith(t, home, "[setups.sv]\nconfinement = \"external\"\nprovider = \"sandvault\"\nprovider_bin = \"/opt/sv/bin/sv2\"\n")
	if errs := validateUserTOML(t); len(errs) != 0 {
		t.Fatalf("errors = %v", errs)
	}
	_, user, _ := SelectedSetupFromConfig()
	if user["sv"].Provider != "sandvault" || user["sv"].ProviderBinary() != "/opt/sv/bin/sv2" {
		t.Fatalf("user setups = %+v", user)
	}
}

func TestAProviderFieldMustBeAString(t *testing.T) {
	home := setupsHome(t)
	userTOMLWith(t, home, "[setups.sv]\nconfinement = \"external\"\nprovider = 3\n")
	wantAll(t, validateUserTOML(t), "config.setups.sv.provider: expected a string (got 3)")
}

func TestAProjectExternalTableNamesStepsThatRun(t *testing.T) {
	table := jsonx.NewOrderedMap()
	table.Set("confinement", "external")
	table.Set("provider", "sandvault")
	msg := setupsProjectRefusal("sv", table)
	if strings.Contains(msg, "--from external-") {
		t.Fatalf("names a built-in that does not exist:\n%s", msg)
	}
	for _, w := range []string{
		"yolo config set setups.sv.confinement external --user",
		"yolo config set setups.sv.provider sandvault --user",
	} {
		if !strings.Contains(msg, w) {
			t.Errorf("missing %q in:\n%s", w, msg)
		}
	}
}
```

    `setupFields` reads only a `*jsonx.OrderedMap` (`asMap`, `config.go`), so the fixture builds
    one; add the `jsonx` import if the test file lacks it.
  - `internal/cli/setupcmd_test.go`: with a user config holding the `[setups.sv]` table above,
    `setup show sv` prints `provider = "sandvault"` and `provider_bin = "/opt/sv/bin/sv2"` after
    `run_as`; `setup list` prints `sv` with summary `SandVault, as its own account` and the note
    `not available here` on Linux; `setup new sv2-copy --from sv` writes all four fields and the
    copy decodes. Mirror `TestSetupShowPrintsAUserSetupWithBothFields` and
    `TestSetupNewCopiesTheSourceIntoTheUserConfig` for the harness.
  - Red: `go test -timeout 300s -short ./internal/config -run 'External|ProviderField'` and
    `./internal/cli -run 'Setup'`.
- **Change.**
  - `schema.go`: add `"setups.*.provider"`, `"setups.*.provider_bin"` to the named-setups path
    list (~`:104`) and to the `SchemaTypeString` case (~`:615`).
  - `internal/config/setups.go` `validateSetups`: the type-check loop covers the four fields.
    `setupsProjectRefusal`: when the table's confinement is external, the step is the
    `yolo config set setups.<name>.<field> <value> --user` lines for each field the table
    wrote, instead of `yolo setup new --from`.
  - `setupcmd.go`: `setupSummary` gains an external case (display name plus "as its own
    account"; take the words from `setup.Describe` up to the `;` rather than a second copy);
    `setupTable` prints the two provider lines when set; `setupNew` writes `provider` and
    `provider_bin` after `confinement` and `run_as` when the source has them.
- **Ships with.** `docs/reference/named-setups.md`: the field table gains `provider` and
  `provider_bin`, and a short section "External confinement (not built yet)" says what the
  fields mean, that a launch refuses until the adapter lands, and links the design. The summary
  frontmatter's "two independent fields" stays true of the built setups; add "plus provider
  fields for an external setup". No `userguide/` change until S1.4: the feature is not usable.
- **Gates.** The two red commands green; `just format`; `just check-ci` before landing.
- **Fences.** `internal/cli/run/`, `internal/cli/ps.go`, `internal/cli/check/` (S1.4).
- **Commit:** `feat(config): read provider fields of an external setup in config and yolo setup`
- **Report:** red and green runs.

### Task s3: The census's external column inherits Seatbelt (S1.1, part 3)

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Verify:** `go test -timeout 120s ./internal/setupcensus ./internal/macosuser`
- **Criteria:**
  - **c1:** `internal/setupcensus/census.go` adds `ExternalMac` (`String() == "external/macOS"`) outside `Setups()`, adds `Entry.External *Cell`, and returns `*e.External` when set or `e.MacosUser` otherwise from `Entry.Cell(ExternalMac)`.
  - **c2:** `internal/setupcensus/census_test.go` verifies inheritance from `e.MacosUser`, requires any `External` override to be a `Refused` cell naming `extconfinement.ValidateGrants`, and asserts `ExternalMac` is not in `Setups()`.

**Details:**

- **Settled — do not re-open.** "The setupcensus gains an external/macOS column whose cells
  inherit the Seatbelt/macOS cell unless the capability gate can refuse that key or kind, and the
  census test fails a cell that is neither"
  ([§3.4 S1.1](composable-sandbox-interface.md#34-seam-1-implementation-plan-and-verification)).
- **Tests first** — append to `internal/setupcensus/census_test.go`:

```go
func TestTheExternalColumnInheritsSeatbelt(t *testing.T) {
	for _, p := range Paths() {
		e, _ := Find(p)
		got := e.Cell(ExternalMac)
		if e.External == nil {
			if got != e.MacosUser {
				t.Errorf("%s: external cell %+v, want the Seatbelt/macOS cell %+v", p, got, e.MacosUser)
			}
			continue
		}
		if got.Disposition != Refused || !strings.Contains(got.Reason, "extconfinement.ValidateGrants") {
			t.Errorf("%s: an external override must be a refusal by the capability gate, got %+v", p, got)
		}
	}
	for _, s := range Setups() {
		if s == ExternalMac {
			t.Fatal("ExternalMac is not a user-guide column; keep it out of Setups()")
		}
	}
	if ExternalMac.String() != "external/macOS" {
		t.Errorf("String() = %q", ExternalMac.String())
	}
}
```

  Red: `go test -timeout 120s ./internal/setupcensus -run External` fails to compile.
- **Change** (`census.go`): `ExternalMac` after `MacosUser` in the `Setup` constants, not in
  `Setups()`; `String()` case `external/macOS`; `Entry.External *Cell` with a doc comment
  quoting the settled sentence; `Entry.Cell(ExternalMac)` returns `*e.External` when set, else
  `e.MacosUser`. No entry sets `External` yet: the gate that could refuse is S1.2's, wired in
  S1.4, and an override belongs with that wiring.
- **Gates.** `go test -timeout 120s ./internal/setupcensus ./internal/macosuser`.
- **Fences.** `configkeys.go`, `kinds.go`, the user guide.
- **Commit:** `feat(setupcensus): add an external/macOS column inheriting the Seatbelt cell`
- **Report:** red and green runs.

### Task s4: Provider-neutral `internal/extconfinement` contract and fail-closed gate (S1.2)

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Creates:** `internal/extconfinement/`, `internal/extconfinement/provider.go`, `internal/extconfinement/capabilities.go`, `internal/extconfinement/validate.go`, `internal/extconfinement/mock.go`, `internal/extconfinement/extconfinement_test.go`
- **Verify:** `go test -timeout 120s ./internal/extconfinement`
- **Criteria:**
  - **c1:** `internal/extconfinement/` defines the stdlib-only, provider-neutral `Provider`, `ExecSpec`, `Account`, `Capabilities`, `Request`, `Refusal`, and `ValidateGrants` contract (`go list -deps ./internal/extconfinement | rg yolo-jail` lists only the package itself).
  - **c2:** `ValidateGrants` fails closed, checks only requested grants, requires both `FilesystemConfinement` and `CredentialOmission` for `Request.Autonomy`, and returns `*Refusal` naming every missing capability in `Capabilities` field order with the next step `yolo --setup seatbelt-self -- claude`.
  - **c3:** `internal/extconfinement/mock.go` provides `Mock` implementing `Provider` and recording each wrapped `ExecSpec` in `Calls`, and `internal/extconfinement/extconfinement_test.go` passes.

**Details:**

- **Settled — do not re-open.**
  - The contract names no SandVault concept ([P4](composable-sandbox-interface.md#p4-zero-vendor-lock)).
  - The provider wraps every confined exec: `WallPrefix(spec)` is called once per exec site and
    returns the prefix that replaces `RunAs.Argv` + `sandbox-exec -f <profile>`
    ([SI-D6](composable-sandbox-interface.md#SI-D6)). The `env -i` pairs and env file stay
    yolo's, so `ExecSpec` carries no secret and nothing in it is a token
    ([SI-D2](composable-sandbox-interface.md#SI-D2)).
  - Autonomy is granted only when the provider declares both filesystem confinement and
    credential omission; any requested grant the provider cannot express **refuses by name**,
    never a silent drop ([P2](composable-sandbox-interface.md#p2-fail-closed-capabilities)).
- **Contract** (signatures only; S1.3 and S1.4 must match them):

```go
type Capabilities struct {
	FilesystemConfinement, CredentialOmission bool
	ReadOnlyPaths, CustomHome, CustomEnv, LoopbackPorts bool
}

// Request is what one launch asks of the wall, derived by S1.4 from config, packs and render.Profile.
type Request struct {
	Autonomy      bool
	ReadOnlyPaths bool
	CustomHome    bool
	CustomEnv     bool
	LoopbackPorts bool
}

type ExecSpec struct {
	Workspace     string
	Home          string
	ReadOnly      []string
	ReadWrite     []string
	LoopbackPorts []int
	Argv          []string // the command after the env -i pairs; yolo composes those
}

type Account struct{ User, Home string }

type Provider interface {
	Name() string // "sandvault"; matches setup.Setup.Provider
	Version() (string, error)
	Capabilities() Capabilities
	Account() (Account, error)
	WallPrefix(spec ExecSpec) []string
}

// ValidateGrants returns nil, or a *Refusal naming every missing capability in Capabilities field order.
func ValidateGrants(provider string, caps Capabilities, req Request) error

type Refusal struct {
	Provider string
	Missing  []string // "filesystem confinement", "credential omission", "read-only paths", "a custom HOME", "custom environment", "loopback ports"
}
```

- **Tests first** — `internal/extconfinement/extconfinement_test.go`:

```go
package extconfinement_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/extconfinement"
)

var full = extconfinement.Capabilities{
	FilesystemConfinement: true, CredentialOmission: true,
	ReadOnlyPaths: true, CustomHome: true, CustomEnv: true, LoopbackPorts: true,
}

var everything = extconfinement.Request{Autonomy: true, ReadOnlyPaths: true, CustomHome: true, CustomEnv: true, LoopbackPorts: true}

func TestAFullProviderGrantsEverything(t *testing.T) {
	if err := extconfinement.ValidateGrants("sandvault", full, everything); err != nil {
		t.Fatal(err)
	}
}

func TestEachMissingCapabilityRefusesByName(t *testing.T) {
	for _, c := range []struct {
		drop func(*extconfinement.Capabilities)
		want string
	}{
		{func(c *extconfinement.Capabilities) { c.FilesystemConfinement = false }, "filesystem confinement"},
		{func(c *extconfinement.Capabilities) { c.CredentialOmission = false }, "credential omission"},
		{func(c *extconfinement.Capabilities) { c.ReadOnlyPaths = false }, "read-only paths"},
		{func(c *extconfinement.Capabilities) { c.CustomHome = false }, "a custom HOME"},
		{func(c *extconfinement.Capabilities) { c.CustomEnv = false }, "custom environment"},
		{func(c *extconfinement.Capabilities) { c.LoopbackPorts = false }, "loopback ports"},
	} {
		caps := full
		c.drop(&caps)
		err := extconfinement.ValidateGrants("sandvault", caps, everything)
		var r *extconfinement.Refusal
		if !errors.As(err, &r) || !reflect.DeepEqual(r.Missing, []string{c.want}) {
			t.Errorf("without %s: %#v", c.want, err)
			continue
		}
		msg := err.Error()
		for _, w := range []string{`setup provider "sandvault" cannot guarantee ` + c.want, "yolo --setup seatbelt-self -- claude"} {
			if !strings.Contains(msg, w) {
				t.Errorf("without %s: %q wants %q", c.want, msg, w)
			}
		}
	}
}

// An unrequested grant is never a refusal: a launch with no mounts does not need ReadOnlyPaths.
func TestOnlyRequestedGrantsAreChecked(t *testing.T) {
	if err := extconfinement.ValidateGrants("p", extconfinement.Capabilities{FilesystemConfinement: true, CredentialOmission: true},
		extconfinement.Request{Autonomy: true}); err != nil {
		t.Fatal(err)
	}
	if err := extconfinement.ValidateGrants("p", extconfinement.Capabilities{}, extconfinement.Request{}); err != nil {
		t.Fatal(err)
	}
}

// Autonomy needs both walls; one is not enough, and both are named.
func TestAutonomyNeedsBothDeclarations(t *testing.T) {
	err := extconfinement.ValidateGrants("p", extconfinement.Capabilities{}, extconfinement.Request{Autonomy: true})
	var r *extconfinement.Refusal
	if !errors.As(err, &r) || !reflect.DeepEqual(r.Missing, []string{"filesystem confinement", "credential omission"}) {
		t.Fatalf("%#v", err)
	}
}

func TestTheMockIsAProvider(t *testing.T) {
	var p extconfinement.Provider = &extconfinement.Mock{
		ProviderName: "mock", Caps: full, Acct: extconfinement.Account{User: "sandbox", Home: "/Users/sandbox"},
		Prefix: []string{"mock-wall", "--"},
	}
	spec := extconfinement.ExecSpec{Workspace: "/w", Argv: []string{"claude"}}
	if got := p.WallPrefix(spec); !reflect.DeepEqual(got, []string{"mock-wall", "--"}) {
		t.Fatalf("prefix %v", got)
	}
	if m := p.(*extconfinement.Mock); len(m.Calls) != 1 || !reflect.DeepEqual(m.Calls[0], spec) {
		t.Fatalf("the mock records each exec it wrapped: %+v", m.Calls)
	}
}
```

  Red: `go test -timeout 120s ./internal/extconfinement` fails (package does not exist).
- **Change.** The four new files in the [Map](#map). The refusal text: headline
  `setup provider "<name>" cannot guarantee <missing, joined with ", ">, which this launch
  needs.`, then the next step `Use yolo's own Seatbelt wall for this launch:\n    yolo --setup
  seatbelt-self -- claude`, then `Or ask the provider's maintainer for it, and upgrade when it
  ships.` `Mock` records each `ExecSpec` in `Calls` and returns its configured fields; its
  `Version` returns `"mock"`.
- **Cheap and yours:** file split inside the package; whether `Missing` is built by a table or by
  ifs, so long as the order is `Capabilities`' field order.
- **Gates.** `go test -timeout 120s ./internal/extconfinement`, `go vet ./internal/extconfinement`,
  `just format`.
- **Fences.** Nothing outside `internal/extconfinement/`. Do not import it anywhere yet; S1.4 is
  the first caller. An unused package compiles and is linted like any other.
- **Commit:** `feat(extconfinement): add the provider-neutral confinement contract and capability gate`
- **Report:** red and green runs, and `go list -deps ./internal/extconfinement | rg yolo-jail`
  (expected: only the package itself).

## Ships with

- **Unit tests**, by task above. **No integration test** in S1.1 or S1.2: nothing launches
  through an external setup until S1.4, and Task s1's "not built yet" refusal is the behavior
  a launch has. The launch-path pin is `resolveSetup`'s existing `Buildable` call
  (`setupgate.go`), which `internal/cli/run`'s setup-gate tests already drive; no new run test.
- **Docs**: `docs/reference/named-setups.md` (Task s2). `userguide/reference/settings-per-setup.md`
  and `userguide/` gain the external setup in S1.4, when it runs.
- **Config surface**: `setups.<name>.provider`, `setups.<name>.provider_bin`, user scope, no
  defaults beyond `provider_bin` → the provider's binary.
- **No changelog entry** (AGENTS.md: written at release).

## Don't

- Don't add `"external"` as a backend string, to `paths.SupportedRuntimes`, or as an arm in
  `internal/cli/run`: [SI-D5](composable-sandbox-interface.md#SI-D5) rejected it, and every
  `rt != "macos-user"` site would route it down container paths with the parity census green.
- Don't add a built-in `sandvault-*` setup: the built-ins are one per `<confinement>-<run_as>`
  pair, and `TestBuiltInNamesDecodeToTheirFields` counts eight.
- Don't wire `ValidateGrants` into `render`, `jailcontent` or the run pipeline now: the request
  derivation needs the macos-user run plan S1.4 changes, and a half-wired gate is a gate with a
  path around it.
- Don't make `ValidateGrants` downgrade autonomy instead of refusing: P2 refuses by name.

## Handoff to S1.4

Found while reading the tree for this plan; S1.4's own plan re-checks each at its commit.

- Literal-Seatbelt sites that an external setup must also take, or deliberately not:
  `internal/cli/run/unifyhome.go` `isYoloAccountSetup` (`ConfinementSeatbelt && RunAsYoloAccount`),
  `internal/cli/run/legacyhome.go` `readsLegacyHome` and its `ConfinementSeatbelt` check near
  `:407`, `internal/cli/ps.go`'s source table (~`:84`) and its darwin check (~`:262`).
- `setupgate.go` sets `o.MacosUserMode = macosuser.ModeFor(s.RunAs)`; with run_as forced to
  `self`, an external launch arrives in self mode, and the account comes from
  `Provider.Account()` (SI-D6), not from the mode.
- `Buildable`'s "not built yet" branch and its one test case are S1.4's to delete.
