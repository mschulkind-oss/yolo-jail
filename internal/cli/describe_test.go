package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/patchrecovery"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/render"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// describe prints the resolved confinement + packs + a description hash; --json is the
// canonical config, --hash is the (unsealed-marked) pin.
func TestDescribeVerb(t *testing.T) {
	_, repo := withHomeAndCwd(t)
	t.Setenv("YOLO_SETUP", "podman-self")
	writeFile(t, filepath.Join(repo, "yolo-jail.jsonc"), `{"confinement":"jail","resources":{"pids_limit":4096}}`)

	var out, errw bytes.Buffer
	if rc := describeMain(nil, &out, &errw, false); rc != 0 {
		t.Fatalf("describe rc=%d: %s", rc, errw.String())
	}
	if !strings.Contains(out.String(), "confinement") || !strings.Contains(out.String(), "jail") {
		t.Errorf("describe should name the confinement notch:\n%s", out.String())
	}

	// --json is the canonical computed config.
	out.Reset()
	if rc := describeMain([]string{"--json"}, &out, &errw, false); rc != 0 {
		t.Fatalf("describe --json rc=%d", rc)
	}
	if !strings.Contains(out.String(), `"pids_limit": 4096`) {
		t.Errorf("describe --json must print the effective config:\n%s", out.String())
	}

	// --hash is a sha256, marked unsealed (not yet authoritative).
	out.Reset()
	if rc := describeMain([]string{"--hash"}, &out, &errw, false); rc != 0 {
		t.Fatalf("describe --hash rc=%d", rc)
	}
	if !strings.Contains(out.String(), "sha256:") || !strings.Contains(out.String(), "UNSEALED") {
		t.Errorf("describe --hash must print a sha256 marked unsealed:\n%s", out.String())
	}
}

// describeLine returns THE one output line whose prefix matches, failing if there is not
// exactly one. A report-wide strings.Contains is not good enough for the confinement vector:
// describe's other lines (and, in the wider suite, `yolo host apply`'s kind census) mention
// most of these words somewhere, so a whole-output assertion passes even when the vector line
// is gone — which is exactly how a broken renderer looks green.
func describeLine(t *testing.T, out, prefix string) string {
	t.Helper()
	var hits []string
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, prefix) {
			hits = append(hits, l)
		}
	}
	if len(hits) != 1 {
		t.Fatalf("want exactly 1 line starting %q, got %d:\n%s", prefix, len(hits), out)
	}
	return hits[0]
}

// describeVector returns the whole `enforced by` BLOCK — the label line plus its
// continuation lines, which is how a multi-primitive vector prints. Anchored on the single
// label line (describeLine's exactly-one rule) and then bounded by the continuation indent,
// so it can never silently widen to the rest of the report.
func describeVector(t *testing.T, out string) string {
	t.Helper()
	lines := strings.Split(out, "\n")
	start := slices.Index(lines, describeLine(t, out, "  enforced by"))
	block := []string{lines[start]}
	for _, l := range lines[start+1:] {
		if !strings.HasPrefix(l, confinementLabelPad) {
			break
		}
		block = append(block, l)
	}
	return strings.Join(block, "\n")
}

// describeAt runs `describe` with a user-scope config naming a notch (`confinement` and
// `packs` are both user-scope keys) and returns its stdout.
func describeAt(t *testing.T, setupName string) string {
	t.Helper()
	home, _ := withHomeAndCwd(t)
	writeFile(t, filepath.Join(home, ".config", "yolo-jail", "config.jsonc"), `{}`)
	// The setup is the notch and the mechanism both (describe answers for the selected setup),
	// so naming it pins the printed vector: unset, the OS default would decide, and a darwin
	// runner would print Apple Container's VM where this asserts namespaces. The mechanism's own
	// effect on the vector is the table test below.
	t.Setenv("YOLO_SETUP", setupName)

	var out, errw bytes.Buffer
	if rc := describeMain(nil, &out, &errw, false); rc != 0 {
		t.Fatalf("describe rc=%d: %s", rc, errw.String())
	}
	return out.String()
}

// describe prints the resolved notch's PRIMITIVE VECTOR and its one policy bit — what
// actually enforces the confinement, and whether packs render their autonomous (prompts
// off) or guarded posture (plan §6c step 2). The load-bearing case is `host`: a preset that
// composes NOTHING must read as the weakest, not as just another name on the dial.
func TestDescribePrintsConfinementVector(t *testing.T) {
	// jail: the strongest preset — namespaces + a baked image, autonomy on.
	out := describeAt(t, "podman-self")
	enforced := describeVector(t, out)
	for _, want := range []string{"namespaces", "baked image"} {
		if !strings.Contains(enforced, want) {
			t.Errorf("jail vector should compose %q:\n%s", want, enforced)
		}
	}
	if strings.Contains(enforced, "nothing") {
		t.Errorf("jail must not print the empty vector:\n%s", enforced)
	}
	if a := describeLine(t, out, "  autonomy"); !strings.Contains(a, "ON") {
		t.Errorf("jail contains the agent, so autonomy is ON:\n%s", a)
	}

	// host: no primitive at all, and autonomy OFF — the §4.2 bit that keeps a pack's
	// jail-bypass keys off a real machine.
	out = describeAt(t, "host-self")
	if e := describeVector(t, out); !strings.Contains(e, "nothing") {
		t.Errorf("host composes no primitive and must say so:\n%s", e)
	}
	if a := describeLine(t, out, "  autonomy"); !strings.Contains(a, "OFF") {
		t.Errorf("host renders the guarded posture, so autonomy is OFF:\n%s", a)
	}
}

// The printed vector follows the MECHANISM, not just the notch name: `runtime` is what a
// launch will use, and a primitive belongs to the backend. Apple Container's jail is a VM
// where podman's is namespaces, and macos-user is the guest vector (separate user +
// Seatbelt) whatever the notch is called — printing "namespaces, baked image" for a backend
// that composes neither is the failure this output exists to remove.
func TestDescribeVectorFollowsMechanism(t *testing.T) {
	// A conf.notch/mechanism table rather than three CLI runs: ConfinementProfile is the
	// whole decision, and asserting it directly covers the darwin rows a Linux CI cannot run.
	//
	// It lives in jailcontent now and describe CALLS it (OQ-DP2): the briefing header reads
	// the same function, so this table is simultaneously the pin for what an AGENT is told
	// its boundary is. The row that used to be impossible is the reason — a macos-user jail
	// printed "separate user + Seatbelt" to the human here and "namespaces + a baked image"
	// to the agent three lines into its own briefing.
	// The notch is a render.Kind here, not the config string: describeMain resolves the name
	// once at the boundary (render.KindForNotch) and everything below reasons about the Kind.
	cases := []struct {
		notch     render.Kind
		mechanism string
		isMacOS   bool
		want      []render.Primitive
	}{
		{render.KindJail, "podman", false, []render.Primitive{render.PrimNamespaces, render.PrimBakedImage}},
		{render.KindJail, "container", true, []render.Primitive{render.PrimVM, render.PrimBakedImage}},
		{render.KindJail, "macos-user", true, []render.Primitive{render.PrimSeparateUser, render.PrimSeatbelt}},
		{render.KindGuest, "podman", false, []render.Primitive{render.PrimNamespaces, render.PrimLandlock}},
		{render.KindGuest, "container", true, []render.Primitive{render.PrimSeparateUser, render.PrimSeatbelt}},
		// host wins over any mechanism: the notch, not the backend, is what says "no boundary".
		{render.KindHost, "macos-user", true, nil},
	}
	for _, tc := range cases {
		prof := jailcontent.ConfinementProfile(tc.notch, tc.mechanism, tc.isMacOS)
		for _, prim := range tc.want {
			if !prof.Has(prim) {
				t.Errorf("%s/%s: vector should compose primitive %d", tc.notch, tc.mechanism, prim)
			}
		}
		// And nothing beyond it — a vector that over-claims is worse than one that is absent.
		for _, prim := range render.PrimitiveOrder() {
			if prof.Has(prim) && !slices.Contains(tc.want, prim) {
				t.Errorf("%s/%s: vector must not compose primitive %d", tc.notch, tc.mechanism, prim)
			}
		}
	}
}

// The "every primitive has a human phrasing" invariant moved to
// internal/render/confinement_test.go (TestEveryPrimitiveIsOrderedAndDescribed) along with the
// table itself (C2): the briefing header now renders the same vector for an agent, so the
// assertion belongs beside the one description both consumers read rather than in whichever
// caller happened to own it first.

// describe reports the RESOLVED `packages:` nix profile for a notch with no baked image
// (N2's fourth sub-item) — read from the GC-root symlink, never by invoking nix. The three
// states that matter: rooted (name the store path), declared-but-unresolved (say so), and
// a jail notch (say nothing, because a jail's packages come from the image).
func TestDescribeReportsPackageProfile(t *testing.T) {
	store := t.TempDir() // stands in for a /nix/store profile path
	root := filepath.Join(t.TempDir(), "package-roots", "packages")
	if err := os.MkdirAll(filepath.Dir(root), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(store, root); err != nil {
		t.Fatal(err)
	}
	pkgs := []any{"ripgrep", "fd"}

	// a macOS guest (no baked image, the macos-user provisioner), root present → names the
	// resolved store path AND the root.
	var buf bytes.Buffer
	pr := richtext.Printer{W: &buf}
	printPackageProfile(pr, render.KindGuest, render.HostProfile(), pkgs, root, true)
	if !strings.Contains(buf.String(), store) {
		t.Errorf("a resolved profile must be named by its store path:\n%s", buf.String())
	}
	if !strings.Contains(buf.String(), root) {
		t.Errorf("the report should name the GC root that pins it:\n%s", buf.String())
	}

	// Root ABSENT → declared, not yet resolved. Must not print a bogus path.
	buf.Reset()
	printPackageProfile(richtext.Printer{W: &buf}, render.KindGuest, render.HostProfile(), pkgs,
		filepath.Join(t.TempDir(), "nope"), true)
	if !strings.Contains(buf.String(), "2 declared") {
		t.Errorf("an unresolved profile should still report the declared count:\n%s", buf.String())
	}
	if strings.Contains(buf.String(), "/nix/store") {
		t.Errorf("an unresolved profile must not name a store path:\n%s", buf.String())
	}
	if strings.Contains(buf.String(), "yolo apply") {
		t.Errorf("`yolo apply` materializes the profile at no notch — darwinpkg.Materialize's "+
			"one caller is the macos-user run seam — so it must not be offered as the "+
			"remedy:\n%s", buf.String())
	}

	// jail: a baked image supplies the packages, so there is NO profile to report. This is
	// the gate the mechanism's rename is about — printing a nix profile path for a jail
	// would name a closure the launch does not use.
	buf.Reset()
	printPackageProfile(richtext.Printer{W: &buf}, render.KindJail, render.JailProfile(false), pkgs, root, true)
	if buf.Len() != 0 {
		t.Errorf("a jail's packages come from the image; nothing should be printed:\n%s", buf.String())
	}

	// host, root present → still the inert-by-design line, and no store path (OQ-NX8): the
	// host never applies `packages:` (HP-DIR3), so a root under this home is not its answer.
	buf.Reset()
	printPackageProfile(richtext.Printer{W: &buf}, render.KindHost, render.HostProfile(), pkgs, root, true)
	if got := buf.String(); !strings.Contains(got, "2 declared") ||
		!strings.Contains(got, "inert on the host by design") ||
		strings.Contains(got, store) || strings.Contains(got, "PATH") {
		t.Errorf("the host's packages are inert by design, a resolved root included:\n%s", got)
	}
	if !packageProfileInert(render.KindHost, render.HostProfile(), pkgs, root, false) {
		t.Errorf("a host with a resolved root is still inert, so apply folds it into the tier-1 line")
	}

	// No packages declared → nothing to report at any notch.
	buf.Reset()
	printPackageProfile(richtext.Printer{W: &buf}, render.KindGuest, render.HostProfile(), nil, root, true)
	if buf.Len() != 0 {
		t.Errorf("no declared packages => no line:\n%s", buf.String())
	}
}

// OQ-NX8 Q2: describe's host line reads the NOTCH, not the runtime. `runtime: "macos-user"`
// provisions a profile for that backend's launches, which made this line say "a run
// materializes it" at `confinement: host`; the host never applies `packages:` (HP-DIR3), so it
// is the inert line whatever the runtime. Fails if describeMain's call site goes back to
// asking only the mechanism.
func TestDescribeHostPackagesAreInertWhateverTheRuntime(t *testing.T) {
	home, _ := withHomeAndCwd(t)
	writeFile(t, filepath.Join(home, ".config", "yolo-jail", "config.jsonc"),
		`{"packages": ["ripgrep"]}`)
	t.Setenv("YOLO_SETUP", "host-self")

	var out, errw bytes.Buffer
	if rc := describeMain(nil, &out, &errw, false); rc != 0 {
		t.Fatalf("describe rc=%d: %s", rc, errw.String())
	}
	got := out.String()
	if !strings.Contains(got, "1 declared") || !strings.Contains(got, "inert") {
		t.Errorf("the host's packages are inert by design, whatever the runtime:\n%s", got)
	}
	if strings.Contains(got, "a launch builds it") {
		t.Errorf("the macos-user runtime's remedy is not the host's:\n%s", got)
	}
	if packagesMaterializeAt(render.KindHost, "macos-user") ||
		!packagesMaterializeAt(render.KindGuest, "macos-user") {
		t.Errorf("only the host notch overrides the mechanism")
	}
}

// A notch with NO provisioner must not describe its absent GC root as a pending state. The
// absent root is the steady answer there — a Linux `guest` has no package layer yet, and
// `host` none by design
// (docs/design/provisioner-evidence.md §3.4) — so offering a command to fill it would name a
// remedy that does not exist, which report-tiers.md P2 forbids. `check` states the same
// inertness for itself (check/section_packageprofile.go's `materializes`).
func TestAnUnprovisionedNotchReportsPackagesAsInertRatherThanPending(t *testing.T) {
	root := filepath.Join(t.TempDir(), "profile-root")
	pkgs := []any{"ripgrep", "fd"}

	var buf bytes.Buffer
	printPackageProfile(richtext.Printer{W: &buf}, render.KindGuest, render.HostProfile(), pkgs, root, false)
	got := buf.String()

	if !strings.Contains(got, "2 declared") {
		t.Errorf("the declared count is still the useful half of the line:\n%s", got)
	}
	if !strings.Contains(got, "inert") {
		t.Errorf("a notch that never materializes a profile should say the entries are "+
			"inert, not that one is pending:\n%s", got)
	}
	// The two spellings of a remedy this branch must not offer. Both were printed here
	// before the materializes gate existed, and `yolo apply` was false at every notch —
	// darwinpkg.Materialize's one caller is the macos-user run seam.
	for _, remedy := range []string{"yolo apply", "not resolved yet", "no nix profile resolved yet"} {
		if strings.Contains(got, remedy) {
			t.Errorf("no provisioner here, so %q must not be offered as a remedy:\n%s", remedy, got)
		}
	}
}

// apply routes by notch; the not-yet-built notches fail closed (rc!=0) with an honest
// message rather than silently doing nothing, and a bogus --at is a usage error.
func TestApplyVerbRouting(t *testing.T) {
	_, repo := withHomeAndCwd(t)
	t.Setenv("YOLO_SETUP", "podman-self")
	writeFile(t, filepath.Join(repo, "yolo-jail.jsonc"), `{"confinement":"jail"}`)

	var out, errw bytes.Buffer
	// jail: the launch's readiness act (JR-D1), stubbed here; its status is the verb's.
	calls := stubApplyJailLaunch(t, 0)
	if rc := applyMain(nil, &out, &errw, false, nil); rc != 0 || *calls != 1 {
		t.Fatalf("apply (jail) rc=%d: %s", rc, errw.String())
	}
	if !strings.Contains(out.String(), "jail") {
		t.Errorf("apply (jail) should say so:\n%s", out.String())
	}

	// `--setup host-self` and --sealed are real now (Phases 4/5) with their own tests; their outcome
	// depends on packs/workspace, so this routing test does not assert them.

	// A bogus notch is a usage error (rc 2), not a silent default.
	out.Reset()
	errw.Reset()
	if rc := applyMain([]string{"--setup", "bogus"}, &out, &errw, false, nil); rc != 2 {
		t.Errorf("apply --setup bogus should be a usage error (rc 2), got %d", rc)
	}
	// The removed --at is a usage error too, naming --setup.
	out.Reset()
	errw.Reset()
	if rc := applyMain([]string{"--at", "host"}, &out, &errw, false, nil); rc != 2 ||
		!strings.Contains(errw.String(), "yolo apply --setup host-self") {
		t.Errorf("apply --at host should be refused naming `yolo apply --setup host-self` (rc 2), got %d:\n%s", rc, errw.String())
	}
}

// apply --sealed refuses when an UNDECLARED input is present — BOTH of them: the
// yolo-jail.local.jsonc that merges into the config, and an outstanding capture
// overlay that outranks every layer but `computed` and `managed` (`managed` is itself
// declared, which is why the refusal no longer says "every declared layer") — and passes
// when the workspace is clean of them. Runs in a scratch workspace so workspaceRoot()
// resolves there (not this repo's /workspace, which has real sidecars).
func TestApplySealedClosure(t *testing.T) {
	home, repo := withHomeAndCwd(t)
	writeFile(t, filepath.Join(repo, "yolo-jail.jsonc"), `{"packs":["claude"]}`)
	// The yolo-jail.jsonc above is already the marker workspaceRoot() anchors on
	// (docs/reference/config-target-resolution.md [OQ-CR2]); the .yolo dir is kept because
	// applySealed's first refusal reads a file beside it.
	writeFile(t, filepath.Join(repo, ".yolo", "keep"), "x")
	// The host-ownership contract, DECLARED — otherwise the third refusal fires and this
	// test can no longer tell its own two refusals apart (see
	// TestApplySealedRefusesAnUnsetHostManagement, which owns that one).
	writeFile(t, filepath.Join(home, ".config", "yolo-jail", "config.jsonc"),
		`{"host_management":"own"}`)

	// Clean: no local.jsonc, no capture sidecars → sealed (rc 0).
	var out, errw bytes.Buffer
	if rc := applyMain([]string{"--sealed"}, &out, &errw, false, nil); rc != 0 {
		t.Fatalf("clean workspace should seal (rc 0), got %d: %s%s", rc, out.String(), errw.String())
	}
	if !strings.Contains(out.String(), "sealed") {
		t.Errorf("clean seal should say 'sealed':\n%s", out.String())
	}

	// With yolo-jail.local.jsonc present → refused (rc 1), naming it.
	writeFile(t, filepath.Join(repo, "yolo-jail.local.jsonc"), `{"packages":["ripgrep"]}`)
	out.Reset()
	errw.Reset()
	if rc := applyMain([]string{"--sealed"}, &out, &errw, false, nil); rc != 1 {
		t.Fatalf("local.jsonc present should refuse (rc 1), got %d", rc)
	}
	if !strings.Contains(out.String(), "yolo-jail.local.jsonc") || !strings.Contains(out.String(), "refused") {
		t.Errorf("refusal should name the undeclared input:\n%s", out.String())
	}

	// With the local.jsonc GONE and an outstanding capture overlay in its place →
	// still refused (rc 1), naming the surface. local.jsonc is removed first so the
	// only thing that can produce the refusal is the capture-surface scan: were that
	// branch deleted, this workspace would seal and the assertions below would fail.
	if err := os.Remove(filepath.Join(repo, "yolo-jail.local.jsonc")); err != nil {
		t.Fatal(err)
	}
	s, ok := surfaceManifest().Lookup("claude", "settings")
	if !ok {
		t.Fatal("missing claude/settings")
	}
	writeFile(t, sealedWorkspaceStore().OverlayPath(s.Agent, s.Name), `{"myEdit":"present"}`)
	out.Reset()
	errw.Reset()
	if rc := applyMain([]string{"--sealed"}, &out, &errw, false, nil); rc != 1 {
		t.Fatalf("an outstanding capture overlay should refuse (rc 1), got %d: %s%s",
			rc, out.String(), errw.String())
	}
	if !strings.Contains(out.String(), "claude/settings") ||
		!strings.Contains(out.String(), "captured in-jail edit") {
		t.Errorf("refusal should name the surface carrying the overlay:\n%s", out.String())
	}
	if strings.Contains(out.String(), "yolo-jail.local.jsonc") {
		t.Errorf("local.jsonc is gone; only the overlay may be refused here:\n%s", out.String())
	}

	// An EMPTY overlay is not an outstanding edit: the sidecar exists (capture ran and
	// found nothing), so its mere presence must not refuse.
	writeFile(t, sealedWorkspaceStore().OverlayPath(s.Agent, s.Name), `{}`)
	out.Reset()
	errw.Reset()
	if rc := applyMain([]string{"--sealed"}, &out, &errw, false, nil); rc != 0 {
		t.Fatalf("an empty overlay carries no undeclared input; want rc 0, got %d: %s%s",
			rc, out.String(), errw.String())
	}
}

// apply --setup host-self renders config surfaces into a real home as PURE RMW (OQ-4): observe
// writes nothing, assert regenerates only the pack's managed keys and preserves the
// user's own, and non-config kinds are refused by name. Uses a scratch HOME.
func TestApplyHostRMW(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	packDir := t.TempDir()
	writeFile(t, filepath.Join(packDir, "pack.json"), `{"name":"hp","contributes":[
	  {"kind":"config","config":[{"agent":"hp","name":"settings","codec":"json","path":"~/.hp/settings.json","mode":"rmw","managed":{"telemetry":false}}]},
	  {"kind":"mount","host":"refs","into":"refs"}]}`)
	// `host_management: "own"`: the unset key is `none` since the `assert` retirement
	// (OQ-CO14), and `apply --setup host-self` refuses under it. The surface declares `rmw`, so `own`
	// runs the read-modify-write this test is about.
	writeFile(t, filepath.Join(home, ".config", "yolo-jail", "config.jsonc"),
		`{"packs":["file://`+packDir+`"],"confinement":"host","host_management":"own"}`)

	// A pre-existing user key that RMW must preserve.
	writeFile(t, filepath.Join(home, ".hp", "settings.json"), `{"myOwnKey":"keep","telemetry":true}`)

	// Observe: writes nothing (the file keeps the user's telemetry:true).
	var out, errw bytes.Buffer
	if rc := applyMain([]string{"--setup", "host-self"}, &out, &errw, false, nil); rc != 0 {
		t.Fatalf("apply --setup host-self observe rc=%d: %s", rc, errw.String())
	}
	// `does not apply`, not `refused` — report-tiers.md's report vocabulary reserves
	// `refused` for an apply that STOPPED, and a kind with no meaning off-container stopped
	// nothing. The assertion this test is making is unchanged: the kind is NAMED, never
	// silently skipped.
	if !strings.Contains(out.String(), "does not apply") || !strings.Contains(out.String(), "mount") {
		t.Errorf("observe should name the mount kind as one that does not apply here:\n%s",
			out.String())
	}
	data, _ := os.ReadFile(filepath.Join(home, ".hp", "settings.json"))
	if !strings.Contains(string(data), `"telemetry": true`) && !strings.Contains(string(data), `"telemetry":true`) {
		t.Errorf("observe must not write — telemetry should still be the user's true:\n%s", data)
	}

	// Assert: managed key regenerated, user key preserved.
	out.Reset()
	errw.Reset()
	if rc := applyMain([]string{"--setup", "host-self", "--assert"}, &out, &errw, false, nil); rc != 0 {
		t.Fatalf("apply --setup host-self --assert rc=%d: %s", rc, errw.String())
	}
	data, _ = os.ReadFile(filepath.Join(home, ".hp", "settings.json"))
	if !strings.Contains(string(data), "keep") {
		t.Errorf("RMW must preserve the user's own key:\n%s", data)
	}
	if !strings.Contains(string(data), "false") {
		t.Errorf("RMW must regenerate yolo's managed key to its declared value:\n%s", data)
	}
}

// `describe --json` and `internal config-dump` print the effective config without a private
// inline value (re-review major 2a).
func TestDescribeJSONAndConfigDumpNeverPrintAPrivateInlineValue(t *testing.T) {
	_, repo := withHomeAndCwd(t)
	secret := "SYNTHETIC_PRIVATE_DSN_DO_NOT_PRINT"
	writeFile(t, filepath.Join(repo, "yolo-jail.toml"), "[env.secrets]\nset = { SENTRY_DSN = \""+secret+"\" }\n")
	var out, errw bytes.Buffer
	if rc := describeMain([]string{"--json"}, &out, &errw, false); rc != 0 {
		t.Fatalf("describe --json rc=%d: %s", rc, errw.String())
	}
	if strings.Contains(out.String(), secret) || !strings.Contains(out.String(), "SENTRY_DSN") {
		t.Errorf("describe --json:\n%s", out.String())
	}
	dump := captureStdout(t, func() { runConfigDump([]string{repo}) })
	if strings.Contains(dump, secret) || !strings.Contains(dump, "SENTRY_DSN") {
		t.Errorf("internal config-dump:\n%s", dump)
	}
}

type captureBuildStatusFixture struct {
	home       string
	repo       string
	baseSHA    string
	goodSHA    string
	newerSHA   string
	forkKey    string
	extKey     string
	unmodKey   string
	forkObj    packload.Fork
	extObj     packload.Fork
	forkSeries *packsrc.Series
	extSeries  *packsrc.Series
	forkInputs packsrc.CheckInputs
	extInputs  packsrc.CheckInputs
	forkRecipe string
	extRecipe  string
	forkLog    string
}

func setupCaptureBuildStatusFixture(t *testing.T) captureBuildStatusFixture {
	t.Helper()
	home, repo := withHomeAndCwd(t)
	for _, env := range patchrecovery.Scoped {
		t.Setenv(env, "")
	}
	baseSHA := "1111111111111111111111111111111111111111"
	goodSHA := "2222222222222222222222222222222222222222"
	newerSHA := "3333333333333333333333333333333333333333"

	baseDir := filepath.Join(home, "packs", "basepack")
	writeFile(t, filepath.Join(baseDir, "pack.json"), `{"name":"basepack","contributes":[
	  {"kind":"program","bin":"tool","via":"npm","package":"tool@1"}
	]}`)

	patchBody := "From 0000000000000000000000000000000000000000 Mon Sep 17 00:00:00 2001\nFrom: Test <t@example.com>\nSubject: [PATCH] fix\n\n---\ndiff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1 +1,2 @@\n x\n+y\n--\n2.45.0\n\nbase-commit: " + baseSHA + "\n"
	forkDir := filepath.Join(home, "packs", "forkpack")
	writeFile(t, filepath.Join(forkDir, "pack.json"), `{"name":"forkpack","contributes":[
	  {"kind":"program","fork_of":"basepack","bin":"tool","via":"source","source":"git+https://example.invalid/tool?ref=main","patches":"patches","build":"make install","produces":[".local/bin/tool"]}
	]}`)
	writeFile(t, filepath.Join(forkDir, "patches", "series"), "# base: "+baseSHA+"\n0001-fix.patch\n")
	writeFile(t, filepath.Join(forkDir, "patches", "0001-fix.patch"), patchBody)

	extDir := filepath.Join(home, "packs", "extpack")
	writeFile(t, filepath.Join(extDir, "pack.json"), `{"name":"extpack","contributes":[
	  {"kind":"files","into":".agent/ext/myext","source":"git+https://example.invalid/myext?ref=main","patches":"patches","build":"npm run build"}
	]}`)
	writeFile(t, filepath.Join(extDir, "patches", "series"), "# base: "+baseSHA+"\n0001-ext.patch\n")
	writeFile(t, filepath.Join(extDir, "patches", "0001-ext.patch"), patchBody)

	unmodDir := filepath.Join(home, "packs", "unmodpack")
	writeFile(t, filepath.Join(unmodDir, "pack.json"), `{"name":"unmodpack","contributes":[
	  {"kind":"files","into":".agent/ext/web","source":"git+https://example.invalid/web?ref=main","fallback":"npm:pi-web-access"}
	]}`)

	writeFile(t, filepath.Join(home, ".config", "yolo-jail", "config.jsonc"), `{
	  "packs": [
	    {"source": "file://`+baseDir+`", "name": "basepack"},
	    {"source": "file://`+forkDir+`", "name": "forkpack"},
	    {"source": "file://`+extDir+`", "name": "extpack"},
	    {"source": "file://`+unmodDir+`", "name": "unmodpack"}
	  ]
	}`)

	sel := selectConfiguredHostPacks()
	var forkObj, extObj packload.Fork
	for _, f := range packload.Forks(sel.packs) {
		if f.Key() == "forkpack/tool" {
			forkObj = f
		}
	}
	for _, f := range packload.PatchedTrees(sel.packs) {
		if f.Key() == "extpack/myext" {
			extObj = f
		}
	}
	if forkObj.Key() == "" || extObj.Key() == "" {
		t.Fatalf("failed to load test fork/ext packs: fork=%q ext=%q problems=%+v", forkObj.Key(), extObj.Key(), sel.problems())
	}
	forkSeries, err := forkObj.ReadSeries()
	if err != nil {
		t.Fatalf("read fork series: %v", err)
	}
	extSeries, err := extObj.ReadSeries()
	if err != nil {
		t.Fatalf("read ext series: %v", err)
	}
	forkInputs, _, _, _ := forkObj.CheckWant(forkSeries).Inputs()
	extInputs, _, _, _ := extObj.CheckWant(extSeries).Inputs()
	forkRecipe := forkBuild{Fork: forkObj, Series: forkSeries}.recipe()
	extRecipe := forkBuild{Fork: extObj, Series: extSeries}.recipe()

	forkLog := filepath.Join(repo, ".yolo", "logs", buildLogName(forkObj.Key()))
	writeFile(t, forkLog, "building forkpack/tool...\nmake: *** [install] Error 2\n")

	return captureBuildStatusFixture{
		home: home, repo: repo,
		baseSHA: baseSHA, goodSHA: goodSHA, newerSHA: newerSHA,
		forkKey: forkObj.Key(), extKey: extObj.Key(), unmodKey: "unmodpack/web",
		forkObj: forkObj, extObj: extObj,
		forkSeries: forkSeries, extSeries: extSeries,
		forkInputs: forkInputs, extInputs: extInputs,
		forkRecipe: forkRecipe, extRecipe: extRecipe,
		forkLog: forkLog,
	}
}

func writeFixtureCheckRecord(t *testing.T, owner string, edit func(*packsrc.CheckRecord)) {
	t.Helper()
	err := patchedForkStore().WithCheckRecord(owner, nil, func(r *packsrc.CheckRecord, _ error, _ func() error) (bool, error) {
		edit(r)
		return true, nil
	})
	if err != nil {
		t.Fatalf("write check record %s: %v", owner, err)
	}
}

func findBuildStatus(t *testing.T, list []captureBuildStatus, key string) captureBuildStatus {
	t.Helper()
	for _, b := range list {
		if b.Key == key {
			return b
		}
	}
	t.Fatalf("capture build status %q not found in %+v", key, list)
	return captureBuildStatus{}
}

func TestDescribeCaptureBuildStatusHumanAndJSON(t *testing.T) {
	fx := setupCaptureBuildStatusFixture(t)
	now := time.Now().Unix()

	// 1. Current state for forkpack/tool, fallback for unmodified unmodpack/web.
	writeFixtureCheckRecord(t, fx.forkKey, func(r *packsrc.CheckRecord) {
		r.CheckedAt = now
		r.Seq = 1
		r.Read = fx.forkInputs
		r.Check = &packsrc.CheckFound{
			Seq: 1, At: now, RefKind: "branch", Tip: fx.goodSHA,
			List: []packsrc.ListEntry{{Commit: fx.goodSHA, Tag: "v1.1.0"}},
		}
		r.Good = &packsrc.GoodBuild{
			Commit: fx.goodSHA, Tag: "v1.1.0", Series: fx.forkSeries.Digest,
			Recipe: fx.forkRecipe, Patches: fx.forkSeries.Len(), Seq: 1, At: now,
		}
	})
	writeFixtureCheckRecord(t, fx.extKey, func(r *packsrc.CheckRecord) {
		r.CheckedAt = now
		r.Seq = 1
		r.Read = fx.extInputs
		r.Check = &packsrc.CheckFound{
			Seq: 1, At: now, RefKind: "branch", Tip: fx.newerSHA,
			List: []packsrc.ListEntry{{Commit: fx.newerSHA, Tag: "v2.0.0"}},
		}
	})

	t.Run("current_and_fallback", func(t *testing.T) {
		var out, errw bytes.Buffer
		if rc := describeMain(nil, &out, &errw, false); rc != 0 {
			t.Fatalf("describe rc=%d: %s", rc, errw.String())
		}
		human := out.String()
		if !strings.Contains(human, "forkpack/tool") || !strings.Contains(human, "current") || !strings.Contains(human, fx.goodSHA[:8]) {
			t.Errorf("describe human missing current fork status:\n%s", human)
		}
		if !strings.Contains(human, "unmodpack/web") || !strings.Contains(human, "fallback (npm:pi-web-access)") {
			t.Errorf("describe human missing unmodified extension fallback status:\n%s", human)
		}

		out.Reset()
		errw.Reset()
		if rc := describeMain([]string{"--json"}, &out, &errw, false); rc != 0 {
			t.Fatalf("describe --json rc=%d: %s", rc, errw.String())
		}
		var doc struct {
			CaptureBuilds []captureBuildStatus `json:"capture_builds"`
		}
		if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
			t.Fatalf("describe --json unmarshal: %v\n%s", err, out.String())
		}
		fb := findBuildStatus(t, doc.CaptureBuilds, fx.forkKey)
		if fb.Status != "current" || fb.ActiveSHA != fx.goodSHA || fb.RequestedSHA != fx.goodSHA {
			t.Errorf("fork current JSON = %+v", fb)
		}
		ub := findBuildStatus(t, doc.CaptureBuilds, fx.unmodKey)
		if ub.Status != "fallback" || ub.Fallback != "npm:pi-web-access" || ub.ActiveSHA != "" {
			t.Errorf("unmodified fallback JSON = %+v", ub)
		}
	})

	// 2. Failed newer build beside prior good build: fatal-by-default (OQ-PPX3/PF-D81/PD-NF1),
	//    NO automatic fallback to prior cached build.
	writeFixtureCheckRecord(t, fx.forkKey, func(r *packsrc.CheckRecord) {
		r.CheckedAt = now
		r.Seq = 2
		r.Read = fx.forkInputs
		r.Check = &packsrc.CheckFound{
			Seq: 2, At: now, RefKind: "branch", Tip: fx.newerSHA,
			List: []packsrc.ListEntry{
				{Commit: fx.newerSHA, Tag: "v1.2.0"},
				{Commit: fx.goodSHA, Tag: "v1.1.0"},
			},
		}
		r.Good = &packsrc.GoodBuild{
			Commit: fx.goodSHA, Tag: "v1.1.0", Series: fx.forkSeries.Digest,
			Recipe: fx.forkRecipe, Patches: fx.forkSeries.Len(), Seq: 1, At: now - 60,
		}
		r.Outcomes = []packsrc.EntryOutcome{{
			Commit: fx.newerSHA, Kind: packsrc.OutcomeBuildFailed,
			Series: fx.forkSeries.Digest, Recipe: fx.forkRecipe,
			Yolo: patchedYoloVersion(), Error: "make exited 2", Count: 1, At: now,
		}}
	})

	t.Run("failed_build_fatal_by_default", func(t *testing.T) {
		var out, errw bytes.Buffer
		if rc := describeMain(nil, &out, &errw, false); rc != 0 {
			t.Fatalf("describe rc=%d: %s", rc, errw.String())
		}
		human := out.String()
		for _, want := range []string{"forkpack/tool", "failed", "active none", "v1.2.0", fx.newerSHA[:8], fx.forkLog, "make exited 2"} {
			if !strings.Contains(human, want) {
				t.Errorf("describe human failed output missing %q:\n%s", want, human)
			}
		}

		out.Reset()
		errw.Reset()
		if rc := describeMain([]string{"--json"}, &out, &errw, false); rc != 0 {
			t.Fatalf("describe --json rc=%d: %s", rc, errw.String())
		}
		var doc struct {
			CaptureBuilds []captureBuildStatus `json:"capture_builds"`
		}
		if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
			t.Fatalf("describe --json unmarshal: %v", err)
		}
		fb := findBuildStatus(t, doc.CaptureBuilds, fx.forkKey)
		if fb.Status != "failed" || fb.ActiveSHA != "" || fb.RequestedSHA != fx.newerSHA ||
			fb.BuildLog != fx.forkLog || !strings.Contains(fb.BuildLogSummary, "make exited 2") {
			t.Errorf("fork failed JSON = %+v", fb)
		}
	})

	// 3. Explicit recovery hatch (YOLO_USE_CACHED_GOOD and YOLO_ALLOW_PATCH_FAILURES) activates cached-good.
	for _, hatchEnv := range []string{patchrecovery.UseCachedGoodEnv, patchrecovery.AllowPatchFailuresEnv} {
		t.Run("cached_good_"+hatchEnv, func(t *testing.T) {
			t.Setenv(hatchEnv, fx.forkKey)
			var out, errw bytes.Buffer
			if rc := describeMain(nil, &out, &errw, false); rc != 0 {
				t.Fatalf("describe rc=%d: %s", rc, errw.String())
			}
			human := out.String()
			for _, want := range []string{"forkpack/tool", "cached-good (" + hatchEnv + ")", fx.goodSHA[:8], fx.newerSHA[:8], fx.forkLog} {
				if !strings.Contains(human, want) {
					t.Errorf("describe human cached-good (%s) missing %q:\n%s", hatchEnv, want, human)
				}
			}

			out.Reset()
			errw.Reset()
			if rc := describeMain([]string{"--json"}, &out, &errw, false); rc != 0 {
				t.Fatalf("describe --json rc=%d: %s", rc, errw.String())
			}
			var doc struct {
				CaptureBuilds []captureBuildStatus `json:"capture_builds"`
			}
			if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
				t.Fatalf("describe --json unmarshal: %v", err)
			}
			fb := findBuildStatus(t, doc.CaptureBuilds, fx.forkKey)
			if fb.Status != "cached-good" || fb.Hatch != hatchEnv || fb.ActiveSHA != fx.goodSHA ||
				fb.RequestedSHA != fx.newerSHA || fb.BuildLog != fx.forkLog {
				t.Errorf("fork cached-good (%s) JSON = %+v", hatchEnv, fb)
			}
		})
	}

	// 4. Skipped extension via YOLO_SKIP_EXTENSIONS.
	t.Run("skipped_extension", func(t *testing.T) {
		t.Setenv(patchrecovery.SkipExtensionsEnv, fx.extKey)
		var out, errw bytes.Buffer
		if rc := describeMain(nil, &out, &errw, false); rc != 0 {
			t.Fatalf("describe rc=%d: %s", rc, errw.String())
		}
		human := out.String()
		for _, want := range []string{"extpack/myext", "skipped (YOLO_SKIP_EXTENSIONS)", "active none", fx.newerSHA[:8]} {
			if !strings.Contains(human, want) {
				t.Errorf("describe human skipped extension missing %q:\n%s", want, human)
			}
		}

		out.Reset()
		errw.Reset()
		if rc := describeMain([]string{"--json"}, &out, &errw, false); rc != 0 {
			t.Fatalf("describe --json rc=%d: %s", rc, errw.String())
		}
		var doc struct {
			CaptureBuilds []captureBuildStatus `json:"capture_builds"`
		}
		if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
			t.Fatalf("describe --json unmarshal: %v", err)
		}
		eb := findBuildStatus(t, doc.CaptureBuilds, fx.extKey)
		if eb.Status != "skipped" || eb.Hatch != patchrecovery.SkipExtensionsEnv || eb.ActiveSHA != "" || eb.RequestedSHA != fx.newerSHA {
			t.Errorf("ext skipped JSON = %+v", eb)
		}
	})

	// 5. Held by agent_updates: prior good build runs as held, with no failure refusal.
	t.Run("held_by_agent_updates", func(t *testing.T) {
		cfgPath := filepath.Join(fx.home, ".config", "yolo-jail", "config.jsonc")
		origCfg, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.WriteFile(cfgPath, origCfg, 0o644) })
		heldCfg := strings.Replace(string(origCfg), `"packs":`, `"agent_updates": {"forkpack": false}, "packs":`, 1)
		writeFile(t, cfgPath, heldCfg)

		var out, errw bytes.Buffer
		if rc := describeMain(nil, &out, &errw, false); rc != 0 {
			t.Fatalf("describe rc=%d: %s", rc, errw.String())
		}
		human := out.String()
		for _, want := range []string{"forkpack/tool", "held", fx.goodSHA[:8], "agent_updates"} {
			if !strings.Contains(human, want) {
				t.Errorf("describe human held output missing %q:\n%s", want, human)
			}
		}

		out.Reset()
		errw.Reset()
		if rc := describeMain([]string{"--json"}, &out, &errw, false); rc != 0 {
			t.Fatalf("describe --json rc=%d: %s", rc, errw.String())
		}
		var doc struct {
			CaptureBuilds []captureBuildStatus `json:"capture_builds"`
		}
		if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
			t.Fatalf("describe --json unmarshal: %v", err)
		}
		fb := findBuildStatus(t, doc.CaptureBuilds, fx.forkKey)
		if fb.Status != "held" || fb.ActiveSHA != fx.goodSHA || !strings.Contains(fb.BuildLogSummary, "agent_updates") {
			t.Errorf("fork held JSON = %+v", fb)
		}
	})
}

func TestDescribeJSONOmitsCaptureBuildsWhenNoneConfigured(t *testing.T) {
	_, repo := withHomeAndCwd(t)
	writeFile(t, filepath.Join(repo, "yolo-jail.jsonc"), `{"resources":{"pids_limit":2048}}`)

	cfg, err := config.LoadConfig("", false, func(string) {})
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	want, err := config.SnapshotJSON(config.RedactPrivateEnvValues(cfg))
	if err != nil {
		t.Fatalf("SnapshotJSON: %v", err)
	}

	var out, errw bytes.Buffer
	if rc := describeMain([]string{"--json"}, &out, &errw, false); rc != 0 {
		t.Fatalf("describe --json rc=%d: %s", rc, errw.String())
	}
	got := strings.TrimRight(out.String(), "\n")
	if got != want {
		t.Errorf("describe --json drifted from canonical snapshot when no capture builds exist:\ngot:\n%s\nwant:\n%s", got, want)
	}
	if strings.Contains(got, `"capture_builds"`) {
		t.Errorf("describe --json must not include capture_builds when none are configured:\n%s", got)
	}
	_ = paths.UserConfigPath()
}
