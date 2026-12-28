package run

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// packMountTestPack decodes a pack whose only contributions are the given declarations.
func packMountTestPack(t *testing.T, name string, contributions ...string) *packload.Pack {
	t.Helper()
	manifest := `{"name":"` + name + `","contributes":[` + strings.Join(contributions, ",") + `]}`
	decl, problems := packdecl.Decode([]byte(manifest))
	if len(problems) > 0 {
		t.Fatalf("decode %s: %v", name, problems)
	}
	return &packload.Pack{Name: name, Decl: decl}
}

// setSamePlatform states the same_platform fact for one test and restores it after.
func setSamePlatform(t *testing.T, same bool) {
	t.Helper()
	prev := samePlatformJail
	samePlatformJail = func() bool { return same }
	t.Cleanup(func() { samePlatformJail = prev })
}

// TestPackMountEligibility pins the pure helper's answers over every probe it takes.
func TestPackMountEligibility(t *testing.T) {
	plain := packdecl.HostFile{From: ".a", To: "a"}
	optional := packdecl.HostFile{From: ".a", To: "a", Optional: true}
	required := packdecl.HostFile{From: ".a", To: "a", SamePlatform: true}
	samePlatform := packdecl.HostFile{From: ".a", To: "a", Optional: true, SamePlatform: true}
	cases := []struct {
		name     string
		mt       packdecl.HostFile
		present  bool
		sameOS   bool
		roUnsafe string
		want     packMountDelivery
	}{
		{"plain present delivers", plain, true, true, "", packMountDeliver},
		{"plain absent warns", plain, false, true, "", packMountSkipWarning},
		{"optional absent is silent", optional, false, true, "", packMountSkipSilent},
		{"same_platform required absent warns", required, false, true, "", packMountSkipWarning},
		{"same_platform on the host's platform delivers", samePlatform, true, true, "", packMountDeliver},
		{"same_platform on another platform is silent", samePlatform, true, false, "", packMountSkipSilent},
		{"same_platform on another platform is silent even when absent", samePlatform, false, false, "", packMountSkipSilent},
		{"same_platform without :ro is silent", samePlatform, true, true, "no ro", packMountSkipSilent},
		{"plain without :ro warns", plain, true, true, "no ro", packMountSkipWarning},
		{"optional without :ro warns", optional, true, true, "no ro", packMountSkipWarning},
	}
	for _, c := range cases {
		if got := packMountEligibility(c.mt, c.present, c.sameOS, c.roUnsafe); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// TestPackCtxMountsIsOneDecisionForEveryCaller drives the production decider from both of its
// callers (the briefing and the argv's pack list) over a real home. The briefing and the argv must
// name the same delivered grants, and a warned skip prints once for the launch, not again.
func TestPackCtxMountsIsOneDecisionForEveryCaller(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(home, ".present"), 0o755); err != nil {
		t.Fatal(err)
	}
	setSamePlatform(t, false)
	packs := []*packload.Pack{packMountTestPack(t, "acme",
		`{"kind":"mount","host":".present","into":"seed/present","optional":true}`,
		`{"kind":"mount","host":".present-same","into":"seed/same","optional":true,"same_platform":true}`,
		`{"kind":"mount","host":".absent-opt","into":"seed/absent-opt","optional":true}`,
		`{"kind":"mount","host":".absent-req","into":"seed/absent-req"}`,
	)}
	o := &Options{}
	var lines []string
	note := func(s string) { lines = append(lines, s) }

	argv := o.packCtxMounts("podman", packs, note)
	if got := mountDests(argv); got != "/ctx/seed/present" {
		t.Errorf("argv delivered %q, want only /ctx/seed/present", got)
	}
	if len(lines) != 1 || !strings.Contains(lines[0], ".absent-req") {
		t.Errorf("only the required absent source may print, got %q", lines)
	}

	lines = nil
	briefed := o.briefedCtxMounts("podman", "/ctx", nil, packs)
	if len(briefed) != 1 || briefed[0].Path != "/ctx/seed/present" {
		t.Errorf("briefing lists %v, want exactly the argv's delivered grant", briefed)
	}
	if len(lines) != 0 {
		t.Errorf("the briefing must not print the launch's warning again, got %q", lines)
	}
}

// TestPackMountsFollowThePlatformFact: a same_platform grant is delivered only on the platform the
// jail runs, and a macos-user launch (a darwin sandbox, a linux/<arch> jail name) never gets one.
func TestPackMountsFollowThePlatformFact(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(home, ".seed"), 0o755); err != nil {
		t.Fatal(err)
	}
	packs := []*packload.Pack{packMountTestPack(t, "acme",
		`{"kind":"mount","host":".seed","into":"seed","optional":true,"same_platform":true}`)}

	setSamePlatform(t, true)
	if got := mountDests((&Options{}).packCtxMounts("podman", packs, nil)); got != "/ctx/seed" {
		t.Errorf("same platform delivered %q, want /ctx/seed", got)
	}
	setSamePlatform(t, false)
	if got := mountDests((&Options{}).packCtxMounts("podman", packs, nil)); got != "" {
		t.Errorf("cross-platform container delivered %q, want nothing", got)
	}
	if got := mountDests((&Options{}).packCtxMounts("macos-user", packs, nil)); got != "" {
		t.Errorf("macos-user delivered %q, want nothing", got)
	}
}

// mountDests joins the /ctx destinations of a decision, comma-separated.
func mountDests(ms []packCtxMount) string {
	var out []string
	for _, m := range ms {
		out = append(out, m.dest)
	}
	return strings.Join(out, ",")
}

// launchWithPacks composes one launch the production way over the given packs, then returns the
// argv's mount list, the composed channel, the assembled env (the winning value of every key the
// shared fold exports, read off the composition the launch exports) and the disclosure text
// notePackHostAccess prints.
func launchWithPacks(t *testing.T, packs []*packload.Pack) (argv []string, channel *packChannel, env map[string]string, disclosure string) {
	t.Helper()
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".there"), 0o755); err != nil {
		t.Fatal(err)
	}
	return launchWithPacksIn(t, home, packs)
}

// launchWithPacksIn is launchWithPacks over a caller-built host home, so a test can stage the
// host paths a pack's mounts name.
func launchWithPacksIn(t *testing.T, home string, packs []*packload.Pack) (argv []string, channel *packChannel, env map[string]string, disclosure string) {
	t.Helper()
	t.Setenv("HOME", home)
	setSamePlatform(t, true)
	var stderr bytes.Buffer
	o := &Options{Workspace: t.TempDir(), Getenv: func(string) string { return "" },
		runtime: "podman", Stderr: &stderr}
	channel, err := o.composePackChannel(bareConfig(), packs, hydrate(emptyEnv()))
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	argv = o.hostMountArgs(&assembleInput{rt: "podman", packs: packs})
	o.notePackHostAccess(packs, channel, nil)
	env = map[string]string{}
	for _, e := range channel.scope.SharedEnv().Entries() {
		if !e.Unset {
			env[e.Key] = e.Value
		}
	}
	return argv, channel, env, stderr.String()
}

// seedPacks is one pack whose optional present mount and absent mount each carry a when_mount env.
func seedPacks(t *testing.T) []*packload.Pack {
	return []*packload.Pack{packMountTestPack(t, "acme",
		`{"kind":"mount","host":".there","into":"seed/there","optional":true}`,
		`{"kind":"mount","host":".gone","into":"seed/gone","optional":true}`,
		`{"kind":"env","vars":{"THERE_HOME":"/ctx/seed/there"},"when_mount":"seed/there"}`,
		`{"kind":"env","vars":{"GONE_HOME":"/ctx/seed/gone"},"when_mount":"seed/gone"}`,
	)}
}

// TestLaunchMountArgvEnvAndDisclosureAgree is the end-to-end check over one assembly: the mount
// the argv binds, the env the assembled launch exports and the disclosure line all come from the
// one delivered set. A delivered conditional mount's env exports and is disclosed; an absent one's
// neither.
func TestLaunchMountArgvEnvAndDisclosureAgree(t *testing.T) {
	argv, _, env, disclosure := launchWithPacks(t, seedPacks(t))

	joined := strings.Join(argv, " ")
	if !strings.Contains(joined, "/ctx/seed/there:ro") || strings.Contains(joined, "seed/gone") {
		t.Errorf("argv mounts %q: want only the delivered seed/there", joined)
	}
	if got, ok := env["THERE_HOME"]; !ok || got != "/ctx/seed/there" {
		t.Errorf("assembled THERE_HOME = %q (set %v), want /ctx/seed/there", got, ok)
	}
	if _, ok := env["GONE_HOME"]; ok {
		t.Errorf("assembled env exports GONE_HOME for an absent mount")
	}
	if !strings.Contains(disclosure, "THERE_HOME") {
		t.Errorf("delivered when_mount env not disclosed:\n%s", disclosure)
	}
	if strings.Contains(disclosure, "GONE_HOME") {
		t.Errorf("withheld when_mount env disclosed:\n%s", disclosure)
	}
}

// TestSameKeyWithheldAssignmentIsNotDisclosed: an unconditional assignment and a later when_mount
// assignment to the same key. With the gate withheld the banner names the surviving unconditional
// value and never the withheld one; with the gate delivered the conditional value wins and shows.
func TestSameKeyWithheldAssignmentIsNotDisclosed(t *testing.T) {
	cases := []struct {
		name, mount string
		wantEnv     string
		wantShown   string
		wantHidden  string
	}{
		{"withheld", ".gone", "plain", "=plain", "=cond"},
		{"delivered", ".there", "cond", "=cond", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			packs := []*packload.Pack{packMountTestPack(t, "acme",
				`{"kind":"mount","host":"`+c.mount+`","into":"seed/gate","optional":true}`,
				`{"kind":"env","vars":{"K":"plain"}}`,
				`{"kind":"env","vars":{"K":"cond"},"when_mount":"seed/gate"}`,
			)}
			_, _, env, disclosure := launchWithPacks(t, packs)
			if env["K"] != c.wantEnv {
				t.Errorf("assembled K = %q, want %q", env["K"], c.wantEnv)
			}
			if !strings.Contains(disclosure, c.wantShown) {
				t.Errorf("banner lacks %q:\n%s", c.wantShown, disclosure)
			}
			if c.wantHidden != "" && strings.Contains(disclosure, c.wantHidden) {
				t.Errorf("banner names withheld %q:\n%s", c.wantHidden, disclosure)
			}
		})
	}
}

// TestDeliveredConditionalShadowedByLaterPackIsNotDisclosed: pack acme's delivered when_mount
// assignment of K is replaced by pack beta's later unconditional K. The launch exports beta's
// value, so the banner must name that value and never acme's conditional claim as exported.
func TestDeliveredConditionalShadowedByLaterPackIsNotDisclosed(t *testing.T) {
	packs := []*packload.Pack{
		packMountTestPack(t, "acme",
			`{"kind":"mount","host":".there","into":"seed/there","optional":true}`,
			`{"kind":"env","vars":{"K":"cond"},"when_mount":"seed/there"}`,
		),
		packMountTestPack(t, "beta", `{"kind":"env","vars":{"K":"plain"}}`),
	}
	_, _, env, disclosure := launchWithPacks(t, packs)
	if env["K"] != "plain" {
		t.Errorf("assembled K = %q, want plain (beta is later)", env["K"])
	}
	if !strings.Contains(disclosure, "=plain") {
		t.Errorf("banner lacks the exported =plain:\n%s", disclosure)
	}
	if strings.Contains(disclosure, "=cond") {
		t.Errorf("banner names shadowed conditional =cond as exported:\n%s", disclosure)
	}
}

// TestSamePlatformSkipsEveryContainerBackend: a cross-platform host skips a same_platform grant
// silently on every container backend, and the argv, briefing and disclosure all omit it.
func TestSamePlatformSkipsEveryContainerBackend(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(home, ".seed"), 0o755); err != nil {
		t.Fatal(err)
	}
	setSamePlatform(t, false)
	packs := []*packload.Pack{packMountTestPack(t, "acme",
		`{"kind":"mount","host":".seed","into":"seed","optional":true,"same_platform":true}`)}
	for _, rt := range []string{"podman", "container"} {
		o := &Options{acVersion: &acVersionProbe{v: acROBindsFloor, ok: true, ran: true, raw: acROBindsFloor}}
		var lines []string
		if got := mountDests(o.packCtxMounts(rt, packs, func(s string) { lines = append(lines, s) })); got != "" {
			t.Errorf("%s: cross-platform delivered %q", rt, got)
		}
		if len(lines) != 0 {
			t.Errorf("%s: cross-platform skip printed %q, want silence", rt, lines)
		}
		if b := o.briefedCtxMounts(rt, "/ctx", nil, packs); len(b) != 0 {
			t.Errorf("%s: briefing lists %v for a skipped grant", rt, b)
		}
	}
}

// TestAbsentOptionalFileIsSilent: an optional file source that is absent is silent, a required one
// warns, and a present optional file is delivered.
func TestAbsentOptionalFileIsSilent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	setSamePlatform(t, true)
	if err := os.WriteFile(filepath.Join(home, ".present.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	packs := []*packload.Pack{packMountTestPack(t, "acme",
		`{"kind":"mount","host":".absent.json","into":"f/absent","optional":true}`,
		`{"kind":"mount","host":".present.json","into":"f/present","optional":true}`)}
	var lines []string
	got := mountDests((&Options{}).packCtxMounts("podman", packs, func(s string) { lines = append(lines, s) }))
	if got != "/ctx/f/present" {
		t.Errorf("delivered %q, want only /ctx/f/present", got)
	}
	if len(lines) != 0 {
		t.Errorf("optional absent file printed %q, want silence", lines)
	}
}

// TestKeepDeliveredClaimFollowsTheDelivery: an unconditional claim is kept as the base filter says,
// a mount claim only when that exact grant crossed (a different source to the same destination
// does not count), and an env claim only when the composed fold exports that exact assignment.
func TestKeepDeliveredClaimFollowsTheDelivery(t *testing.T) {
	mounted := map[string]bool{mountClaimKey("acme", ".here", "seed/here"): true}
	keep := keepDeliveredClaim(nil, mounted, nil)
	cases := []struct {
		name  string
		claim packload.Claim
		want  bool
	}{
		{"unconditional env", packload.Claim{Kind: packdecl.KindEnv, Target: "X"}, true},
		{"delivered mount", packload.Claim{Kind: packdecl.KindMount, Pack: "acme", Target: ".here", Into: "seed/here"}, true},
		{"other source to delivered destination", packload.Claim{Kind: packdecl.KindMount, Pack: "acme", Target: ".other", Into: "seed/here"}, false},
		{"other pack to delivered destination", packload.Claim{Kind: packdecl.KindMount, Pack: "other", Target: ".here", Into: "seed/here"}, false},
		{"absent mount", packload.Claim{Kind: packdecl.KindMount, Pack: "acme", Target: ".gone", Into: "seed/gone"}, false},
		{"when_mount env with no composed scope", packload.Claim{Kind: packdecl.KindEnv, Target: "X", Into: "seed/here"}, false},
	}
	for _, c := range cases {
		if got := keep(c.claim); got != c.want {
			t.Errorf("%s: kept %v, want %v", c.name, got, c.want)
		}
	}
}

// TestSamePlatformSkipsAnAppleContainerThatCannotBindReadOnly: on the same platform, but an Apple
// Container below the read-only floor, a same_platform grant is skipped silently (it needs :ro and
// cannot have it), while a plain required grant on that backend warns. The argv and the briefing
// both omit the skipped grant.
func TestSamePlatformSkipsAnAppleContainerThatCannotBindReadOnly(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(home, ".seed"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".plain"), 0o755); err != nil {
		t.Fatal(err)
	}
	setSamePlatform(t, true)
	packs := []*packload.Pack{packMountTestPack(t, "acme",
		`{"kind":"mount","host":".seed","into":"seed","optional":true,"same_platform":true}`)}
	o := &Options{acVersion: &acVersionProbe{v: "1.0.0", ok: true, ran: true, raw: "1.0.0"}}
	var lines []string
	note := func(s string) { lines = append(lines, s) }
	if got := mountDests(o.packCtxMounts("container", packs, note)); got != "" {
		t.Errorf("old Apple Container delivered %q for a same_platform grant", got)
	}
	if len(lines) != 0 {
		t.Errorf("same_platform skip on Apple Container printed %q, want silence", lines)
	}
	if b := o.briefedCtxMounts("container", "/ctx", nil, packs); len(b) != 0 {
		t.Errorf("briefing lists %v for a skipped same_platform grant", b)
	}

	plain := []*packload.Pack{packMountTestPack(t, "acme",
		`{"kind":"mount","host":".plain","into":"plain"}`)}
	lines = nil
	if got := mountDests(o.packCtxMounts("container", plain, note)); got != "" {
		t.Errorf("old Apple Container delivered a read-write-able plain grant %q", got)
	}
	if len(lines) != 1 || !strings.Contains(lines[0], "ignores read-only") {
		t.Errorf("plain grant on old Apple Container must warn with the :ro refusal, got %q", lines)
	}
}

// TestMacosUserBannerNamesADeliveredOptionalMount drives the macos-user decider (macosCtxLinks)
// and the launch disclosure together: a present optional grant crosses by link and is disclosed,
// an absent one neither crosses nor is disclosed.
func TestMacosUserBannerNamesADeliveredOptionalMount(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(home, ".there"), 0o755); err != nil {
		t.Fatal(err)
	}
	setSamePlatform(t, true)
	packs := []*packload.Pack{packMountTestPack(t, "acme",
		`{"kind":"mount","host":".there","into":"seed/there","optional":true}`,
		`{"kind":"mount","host":".gone","into":"seed/gone","optional":true}`)}
	var stderr bytes.Buffer
	o := &Options{Workspace: t.TempDir(), Getenv: func(string) string { return "" },
		runtime: "macos-user", Stderr: &stderr}
	deliveringSiting(t, "")(o)
	links, copies, refused := o.macosCtxLinks(bareConfig(), packs, nil)
	if len(refused) != 0 {
		t.Fatalf("macos-user refused %v", refused)
	}
	if len(links)+len(copies) != 1 {
		t.Fatalf("macos-user delivered %d grants, want only the present one", len(links)+len(copies))
	}
	o.notePackHostAccess(packs, nil, nil)
	out := stderr.String()
	if !strings.Contains(out, ".there") {
		t.Errorf("delivered macos-user optional grant not disclosed:\n%s", out)
	}
	if strings.Contains(out, ".gone") {
		t.Errorf("absent macos-user optional grant disclosed:\n%s", out)
	}
}
