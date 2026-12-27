package run

// sealnarrowing_test.go pins PPX-D39 (docs/reference/pi-extensions.md; selectionNarrowed, seal.go)
// from Run's own entry point: a build jail's NARROWED selection is not refused by a gate asking
// whether another selected pack provides what one names, because the narrowing is what dropped that
// pack. Each fixture is a config the user's own launch accepts; its build jail, sealed to the pack
// that names the other one, must reach the runtime too. Red, case by case, if the skip in front of
// its gate is deleted. The first launch with patched extensions met the briefing case: pack matt's
// `agents: ["pi"]`, and every patched extension's build jail refused before its build line ran.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
)

// narrowingHome writes a user config selecting agentpack, whose program makes `tool` an agent, and
// treepack, which contributes a patched extension listed in tool's settings and, beside it, extra
// (contributions appended to its list) and top (top-level manifest members, each ending in a
// comma). agentExtra is appended to agentpack's contributions, and files are written relative to
// the packs directory.
func narrowingHome(t *testing.T, extra, top, agentExtra string, files map[string]string) {
	t.Helper()
	home := packHome(t)
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_PACK_ROOT", "")
	packs := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(packs, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("agentpack/pack.json", `{"contributes":[{"kind":"program","bin":"tool","via":"npm","package":"tool"},
		{"kind":"config","config":[{"agent":"tool","name":"settings","codec":"json","path":"~/.tool/settings.json"}]}`+
		agentExtra+`]}`)
	write("treepack/pack.json", `{`+top+`"contributes":[{"kind":"files","into":"`+treeInto+`",
		"source":"git+https://example.invalid/tree-ext?ref=main","patches":"patches"},
		{"kind":"config-list","surface":"tool/settings","path":"/packages","add":["~/`+treeInto+`"]}`+extra+`]}`)
	write("treepack/patches/0001-x.patch", "From 0123456789abcdef0123456789abcdef01234567 Mon Sep 17 00:00:00 2001\n"+
		"Subject: [PATCH] x\n\n---\n\nbase-commit: 0123456789abcdef0123456789abcdef01234567\n")
	for rel, body := range files {
		write(rel, body)
	}
	writeUserPacks(t, home, `[{"source":"file://`+filepath.Join(packs, "agentpack")+`","name":"agentpack"},`+
		`{"source":"file://`+filepath.Join(packs, "treepack")+`","name":"treepack"}]`)
}

// narrowingRefusals are what a refusal from one of the skipped gates says, and what the skipped
// report says (reportUnmatchedAudiences): content addressed to an agent the seal does not carry.
var narrowingRefusals = []string{"which no pack in `packs` provides", "Refusing to launch", "no capability",
	"so this launch delivers it to no agent"}

func TestABuildJailsNarrowingIsNotRefusedForWhatItDropped(t *testing.T) {
	for _, tc := range []struct {
		name, extra, top, agentExtra string
		files                        map[string]string
	}{
		// THE ONE THE MAINTAINER MET: prose addressed to an agent the seal does not carry.
		{name: "a briefing `agents` selector",
			extra: `,{"kind":"briefing","agents":["tool"],"from":"briefing/tool.md"}`,
			files: map[string]string{"treepack/briefing/tool.md": "Prose for tool.\n"}},
		{name: "a skills `agents` selector",
			extra: `,{"kind":"skills","agents":["tool"],"from":"skills"}`,
			files: map[string]string{"treepack/skills/hello/SKILL.md": "---\nname: hello\ndescription: Says hello.\n---\nHello.\n"}},
		// A claim on a capability only the dropped pack's loophole serves.
		{name: "a `supersedes` claim",
			top:        `"supersedes":[{"capability":"tool-refresh","because":"the fixture refreshes tool itself"}],`,
			agentExtra: `,{"kind":"loophole","from":"loopholes/tool-broker"}`,
			files: map[string]string{"agentpack/loopholes/tool-broker/manifest.jsonc": `{"name":"tool-broker",` +
				`"description":"tool's refresher","transport":"none","serves":["tool-refresh"]}`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			narrowingHome(t, tc.extra, tc.top, tc.agentExtra, tc.files)
			// THE USER'S OWN LAUNCH accepts the config: the gate has nothing to refuse over the
			// whole selection, so a refusal below is the narrowing's alone.
			if argv, printed := fakePodmanLaunch(t, func(*Options) {}); argv == nil {
				t.Fatalf("the user's own launch of the fixture never reached the runtime:\n%s", printed)
			}
			// THE BUILD JAIL, as runCaptureJail makes it: sealed, told its tree, narrowed to the
			// contributing pack, and with no capture store.
			argv, printed := fakePodmanLaunch(t, func(o *Options) {
				o.Sealed, o.SealedTree, o.OnlyPacks = true, "tree-ext", []string{"treepack"}
				o.CapturesDir = func() string { return "" }
			})
			if argv == nil {
				t.Fatalf("the sealed build jail never reached the runtime:\n%s", printed)
			}
			for _, w := range narrowingRefusals {
				if strings.Contains(printed, w) {
					t.Errorf("the sealed build jail says %q:\n%s", w, printed)
				}
			}
		})
	}
}

// A FORK'S BUILD JAIL TOO (seal = [fork pack, base]): the fork pack addresses prose to an agent a
// third pack provides, which the seal does not carry.
func TestAForkBuildJailsNarrowingIsNotRefusedForWhatItDropped(t *testing.T) {
	home := packHome(t)
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_PACK_ROOT", "")
	packs := t.TempDir()
	for rel, body := range map[string]string{
		"basepack/pack.json":  `{"contributes":[{"kind":"program","bin":"tool","via":"npm","package":"tool"}]}`,
		"otherpack/pack.json": `{"contributes":[{"kind":"program","bin":"other","via":"npm","package":"other"}]}`,
		"forkpack/pack.json": `{"contributes":[{"kind":"program","bin":"tool","via":"source","fork_of":"basepack",` +
			`"source":"` + forkPinSource + `","build":"make install","produces":[".local/bin/tool"]},` +
			`{"kind":"briefing","agents":["other"],"from":"briefing/other.md"}]}`,
		"forkpack/briefing/other.md": "Prose for other.\n",
	} {
		p := filepath.Join(packs, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeUserPacks(t, home, `[{"source":"file://`+filepath.Join(packs, "basepack")+`","name":"basepack"},`+
		`{"source":"file://`+filepath.Join(packs, "otherpack")+`","name":"otherpack"},`+
		`{"source":"file://`+filepath.Join(packs, "forkpack")+`","name":"forkpack"}]`)
	argv, printed := fakePodmanLaunch(t, func(o *Options) {
		o.Sealed, o.OnlyPacks = true, []string{"forkpack", "basepack"}
		o.CapturesDir = func() string { return "" }
	})
	if argv == nil {
		t.Fatalf("the fork's sealed build jail never reached the runtime:\n%s", printed)
	}
	if strings.Contains(printed, "which no pack in `packs` provides") {
		t.Errorf("the fork's sealed build jail refused the agent the seal dropped:\n%s", printed)
	}
	// FS-D6: the skip is a disclosure, so the build jail says it too
	// (TestANarrowedLaunchSkipsWithoutAPackAddStep has why it names no `yolo pack add`).
	if !strings.Contains(printed, "pack forkpack: yolo skipped its briefing for other") {
		t.Errorf("the build jail did not disclose the skipped audience:\n%s", printed)
	}
}

// THE VIA-ROUTE GATE is skipped for a narrowed selection as well: what it protects is an agent's
// first request through the bridge, and a build jail hands its agents no profile at all
// (sealedChannel). The same config unnarrowed is refused (TestAViaWithNoRouteForItsAgentIsRefused).
func TestABuildJailsNarrowingIsNotRefusedForAViaRoute(t *testing.T) {
	home := packHome(t)
	writeUserConfig(t, home, `{"packs": ["pi"],
	  "profiles": {"pa": {"provider": "anth", "via": "wire-bridge"}}}`)
	o := &Options{Workspace: t.TempDir(), Stdout: discardBuf(), Stderr: discardBuf(),
		UseProfiles: map[string]string{"pi": "pa"}, OnlyPacks: []string{"pi"},
		stagingCfg: viaStagingCfg(t, "anth", `{"anthropic": {"base_url": "https://anth.example"}}`)}
	if _, _, _, err := o.stagePacks("yolo-test-via-narrowed"); err != nil {
		t.Fatalf("a narrowed selection was refused by the via-route gate: %v", err)
	}
}

// A FORK WHOSE BASE FORKS A THIRD PACK: forkpack forks basepack's tool and basepack forks cpack's c,
// all three configured. The user's own launch is accepted; a build jail sealed to the fork and its
// base alone is refused by the fork rewrite, which no gate's skip can answer; sealed to every base
// down the chain, as packload.Fork.PackBases now carries them, it reaches the runtime.
func TestAForkBuildJailSealedToEveryBaseDownTheChainIsAccepted(t *testing.T) {
	home := packHome(t)
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_PACK_ROOT", "")
	packs := t.TempDir()
	for rel, body := range map[string]string{
		"cpack/pack.json": `{"contributes":[{"kind":"program","bin":"c","via":"npm","package":"c"}]}`,
		"basepack/pack.json": `{"contributes":[{"kind":"program","bin":"tool","via":"npm","package":"tool"},` +
			`{"kind":"program","bin":"c","via":"source","fork_of":"cpack","source":"` + forkPinSource + `",` +
			`"build":"make install","produces":[".local/bin/c"]}]}`,
		"forkpack/pack.json": `{"contributes":[{"kind":"program","bin":"tool","via":"source","fork_of":"basepack",` +
			`"source":"` + forkPinSource + `","build":"make install","produces":[".local/bin/tool"]}]}`,
	} {
		p := filepath.Join(packs, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeUserPacks(t, home, `[{"source":"file://`+filepath.Join(packs, "cpack")+`","name":"cpack"},`+
		`{"source":"file://`+filepath.Join(packs, "basepack")+`","name":"basepack"},`+
		`{"source":"file://`+filepath.Join(packs, "forkpack")+`","name":"forkpack"}]`)
	if argv, printed := fakePodmanLaunch(t, func(*Options) {}); argv == nil {
		t.Fatalf("the user's own launch of the fixture never reached the runtime:\n%s", printed)
	}
	sealed := func(only ...string) ([]string, string) {
		return fakePodmanLaunch(t, func(o *Options) {
			o.Sealed, o.OnlyPacks = true, only
			o.CapturesDir = func() string { return "" }
		})
	}
	if argv, printed := sealed("forkpack", "basepack"); argv != nil || !strings.Contains(printed, "cpack is not selected") {
		t.Errorf("sealed to the fork and its base alone, the build jail was not refused for the base's own base:\n%s", printed)
	}
	if argv, printed := sealed("forkpack", "basepack", "cpack"); argv == nil {
		t.Fatalf("sealed to every base down the chain, the build jail never reached the runtime:\n%s", printed)
	}
}

// EVERY SEALED BUILD JAIL IS TOLD IT IS ONE (entrypoint.SealedBuildEnv, PPX-D41), a patched
// extension's and a fork's alike, so its boot renders no pack-declared surface: the fixture's
// contributing pack declares its own surface for the agent the seal drops, under that agent's home
// directory and fed by a host read, as pack matt's pi `automode` surface is. No other launch is told.
// Red if assembly stops emitting it.
func TestEverySealedBuildJailIsToldItIsOne(t *testing.T) {
	narrowingHome(t, `,{"kind":"config","config":[{"agent":"tool","name":"automode","codec":"json",
		"path":"~/.tool/ext/automode/config.json","readsHost":true}]}`, "", "", nil)
	sealed := func(tree string) func(*Options) {
		return func(o *Options) {
			o.Sealed, o.SealedTree, o.OnlyPacks = true, tree, []string{"treepack"}
			o.CapturesDir = func() string { return "" }
		}
	}
	for _, tc := range []struct {
		name string
		set  func(*Options)
		want bool
	}{
		{"the user's own launch", func(*Options) {}, false},
		{"a patched extension's build jail", sealed("tree-ext"), true},
		{"a sealed build jail told no tree, as a fork's is", sealed(""), true},
	} {
		argv, printed := fakePodmanLaunch(t, tc.set)
		if argv == nil {
			t.Fatalf("%s: the runtime was never run:\n%s", tc.name, printed)
		}
		if got := slices.Contains(argvValues(argv, "-e"), entrypoint.SealedBuildEnv+"=1"); got != tc.want {
			t.Errorf("%s: %s=1 on the argv = %v, want %v", tc.name, entrypoint.SealedBuildEnv, got, tc.want)
		}
	}
}

func TestNarrowedSealedBuildJailSkipsBriefingsAndUnrelatedPacks(t *testing.T) {
	narrowingHome(t,
		`,{"kind":"briefing","from":"briefing/tool.md","into":".tool/TOOL.md"},{"kind":"skills","from":"skills","into":".tool/skills"}`,
		"", "",
		map[string]string{
			"treepack/briefing/tool.md":      "Prose for tool.\n",
			"treepack/skills/hello/SKILL.md": "---\nname: hello\ndescription: Says hello.\n---\nHello.\n",
		})

	runCase := func(sealed bool, only []string) (argv []string, printed string, events []perf.Event) {
		argv, printed = fakePodmanLaunch(t, func(o *Options) {
			o.Perf = perf.New(nil, func(e perf.Event) { events = append(events, e) })
			o.Sealed = sealed
			o.OnlyPacks = only
			if sealed {
				o.CapturesDir = func() string { return "" }
			}
		})
		return argv, printed, events
	}

	hasBriefingSpan := func(events []perf.Event) bool {
		for _, e := range events {
			if e.Name == "launch.refresh_jail_briefings" {
				return true
			}
		}
		return false
	}
	// A mount is `src:dst[:opts]`, and the STAGED-DIRECTORY name is the basename of src. Match
	// that basename, never the whole string: a lane or workspace path can contain "skills-" too.
	hasVolumeMountPrefix := func(argv []string, prefix string) bool {
		for _, v := range argvValues(argv, "-v") {
			src, _, _ := strings.Cut(v, ":")
			if strings.HasPrefix(filepath.Base(src), prefix) {
				return true
			}
		}
		return false
	}

	// Control: normal unsealed launch runs briefing composition, stages briefings/skills, and stages both packs.
	ctrlArgv, ctrlPrinted, ctrlEvents := runCase(false, nil)
	if ctrlArgv == nil {
		t.Fatalf("control launch never reached runtime:\n%s", ctrlPrinted)
	}
	if !hasBriefingSpan(ctrlEvents) {
		t.Error("control launch did not emit launch.refresh_jail_briefings")
	}
	if !hasVolumeMountPrefix(ctrlArgv, "skills-") && !hasVolumeMountPrefix(ctrlArgv, "briefing-") {
		t.Errorf("control launch did not mount skills or briefings: %v", argvValues(ctrlArgv, "-v"))
	}

	// Narrowed sealed build/capture jail: skips briefing composition and unrelated pack staging.
	sealArgv, sealPrinted, sealEvents := runCase(true, []string{"treepack"})
	if sealArgv == nil {
		t.Fatalf("narrowed sealed launch never reached runtime:\n%s", sealPrinted)
	}
	if hasBriefingSpan(sealEvents) {
		t.Error("narrowed sealed launch emitted launch.refresh_jail_briefings, want skipped")
	}
	if strings.Contains(sealPrinted, "Composing the jail briefings") {
		t.Errorf("narrowed sealed launch printed briefing progress:\n%s", sealPrinted)
	}
	if hasVolumeMountPrefix(sealArgv, "skills-") || hasVolumeMountPrefix(sealArgv, "briefing-") {
		t.Errorf("narrowed sealed launch mounted skills/briefings: %v", argvValues(sealArgv, "-v"))
	}
	// Verify stagePacks with Sealed+OnlyPacks stages treepack and skips unrelated agentpack.
	o := &Options{
		Workspace: t.TempDir(),
		Sealed:    true,
		OnlyPacks: []string{"treepack"},
		Stderr:    &strings.Builder{},
		Getenv:    os.Getenv,
	}
	stagedRoot, loaded, _, err := o.stagePacks("test-narrow-stage")
	if err != nil {
		t.Fatalf("stagePacks: %v", err)
	}
	defer func() { _ = os.RemoveAll(stagedRoot) }()
	if len(loaded) != 1 || loaded[0].Name != "treepack" {
		t.Errorf("stagePacks loaded = %v, want [treepack]", loaded)
	}
	entries, err := os.ReadDir(stagedRoot)
	if err != nil {
		t.Fatalf("read staged pack root %s: %v", stagedRoot, err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if slices.Contains(names, "agentpack") {
		t.Errorf("unrelated pack agentpack was staged into %s: %v", stagedRoot, names)
	}
	if !slices.Contains(names, "treepack") {
		t.Errorf("target pack treepack was not staged into %s: %v", stagedRoot, names)
	}
}

func TestSealedBuildSkipsSealWithheldConfigValidation(t *testing.T) {
	home := packHome(t)
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_PACK_ROOT", "")
	ws := t.TempDir()
	cfgPath := filepath.Join(home, ".config", "yolo-jail", "config.toml")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	tomlBody := `
packs = ["no-such-unrelated-pack"]
mounts = ["/nonexistent/seal/mount"]
writable_home_dirs = ["relative-dir"]
`
	if err := os.WriteFile(cfgPath, []byte(tomlBody), 0o644); err != nil {
		t.Fatal(err)
	}

	var sealedErr, normalErr strings.Builder
	oSealed := &Options{
		Workspace: ws,
		Sealed:    true,
		OnlyPacks: []string{},
		Stderr:    &sealedErr,
		Getenv:    os.Getenv,
	}
	if _, ok := oSealed.loadAndValidateConfig(); !ok {
		t.Fatalf("sealed loadAndValidateConfig() refused seal-withheld/unrelated-pack config:\n%s", sealedErr.String())
	}

	oNormal := &Options{
		Workspace: ws,
		Sealed:    false,
		Stderr:    &normalErr,
		Getenv:    os.Getenv,
	}
	if _, ok := oNormal.loadAndValidateConfig(); ok {
		t.Fatal("control unsealed loadAndValidateConfig() accepted broken config, want refusal")
	}
}

func TestNarrowedSealedBuildJailSkipsUnrelatedPackRefreshAndProbing(t *testing.T) {
	skillGlobalsRestored(t)
	home := packHome(t)
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_PACK_ROOT", "")
	packs := t.TempDir()
	treepackDir := filepath.Join(packs, "treepack")
	if err := os.MkdirAll(treepackDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(treepackDir, "pack.json"), []byte(`{"contributes":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(home, ".config", "yolo-jail", "config.toml")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	tomlBody := `
packs = ["local/treepack", "remote/unrelated"]

[pack_sources]
local = "` + packs + `"
remote = "git+https://example.invalid/acme/unrelated.git?ref=main"

[allow.unrelated]
env = ["UNRELATED_ENV"]

[allow.unselected]
env = ["UNSELECTED_ENV"]
`
	if err := os.WriteFile(cfgPath, []byte(tomlBody), 0o644); err != nil {
		t.Fatal(err)
	}

	poisonBin := t.TempDir()
	gitLog := filepath.Join(t.TempDir(), "git-calls")
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not available")
	}
	// Allow `git describe` (used by version/flake stamp) while failing and logging any pack/repo git call.
	gitScript := "#!/bin/sh\nif [ \"$1\" = describe ]; then exec '" + realGit + "' \"$@\"; fi\necho \"$@\" >> '" + gitLog + "'\nexit 1\n"
	if err := os.WriteFile(filepath.Join(poisonBin, "git"), []byte(gitScript), 0o755); err != nil {
		t.Fatal(err)
	}

	var loopholeCalls int
	prevResolve := resolveLoopholes
	t.Cleanup(func() { resolveLoopholes = prevResolve })
	resolveLoopholes = func() config.LoopholeResolver {
		loopholeCalls++
		return prevResolve()
	}

	var checkCalls int
	prevCheck := packCheckStart
	t.Cleanup(func() { packCheckStart = prevCheck })
	packCheckStart = func() (*packsrc.PackCheck, context.CancelFunc) {
		checkCalls++
		return prevCheck()
	}

	var (
		eventsMu sync.Mutex
		events   []perf.Event
	)
	argv, printed := fakePodmanLaunch(t, func(o *Options) {
		t.Setenv("PATH", poisonBin+string(os.PathListSeparator)+os.Getenv("PATH"))
		o.Perf = perf.New(nil, func(e perf.Event) {
			eventsMu.Lock()
			events = append(events, e)
			eventsMu.Unlock()
		})
		o.Sealed = true
		o.OnlyPacks = []string{"treepack"}
		o.CapturesDir = func() string { return "" }
	})
	if argv == nil {
		t.Fatalf("sealed narrowed launch never reached runtime:\n%s", printed)
	}
	if gitData, _ := os.ReadFile(gitLog); len(gitData) != 0 {
		t.Errorf("sealed narrowed launch invoked git:\n%s", string(gitData))
	}
	if loopholeCalls != 0 {
		t.Errorf("resolveLoopholes calls = %d, want 0", loopholeCalls)
	}
	if checkCalls != 0 {
		t.Errorf("packCheckStart calls = %d, want 0", checkCalls)
	}

	var sawProbeConfig, sawRefreshPacks bool
	for _, e := range events {
		if e.Name == "launch.probe.config" {
			sawProbeConfig = true
		}
		if e.Name == "launch.refresh_configured_packs" {
			sawRefreshPacks = true
		}
	}
	if !sawProbeConfig {
		t.Error("sealed narrowed launch did not record launch.probe.config span")
	}
	if sawRefreshPacks {
		t.Error("sealed narrowed launch recorded launch.refresh_configured_packs, want omitted")
	}

	// Control: un-narrowed sealed launch (OnlyPacks == nil) still calls loopholeResolver and AllowPackSwitchErrors.
	unnarrowedArgv, unnarrowedPrinted := fakePodmanLaunch(t, func(o *Options) {
		o.Sealed = true
		o.OnlyPacks = nil
		o.CapturesDir = func() string { return "" }
	})
	if unnarrowedArgv != nil {
		t.Fatalf("un-narrowed sealed launch should have refused [allow.unselected]:\n%s", unnarrowedPrinted)
	}
	if loopholeCalls == 0 {
		t.Error("un-narrowed sealed launch did not call resolveLoopholes")
	}
	if !strings.Contains(unnarrowedPrinted, "allow.unselected") {
		t.Errorf("un-narrowed sealed launch did not report allow.unselected:\n%s", unnarrowedPrinted)
	}

	// Invalid core config (invalid packages at top level) must still be rejected.
	if err := os.WriteFile(cfgPath, []byte("packages = [123]\n"+tomlBody), 0o644); err != nil {
		t.Fatal(err)
	}
	badArgv, badPrinted := fakePodmanLaunch(t, func(o *Options) {
		o.Sealed = true
		o.OnlyPacks = []string{"treepack"}
		o.CapturesDir = func() string { return "" }
	})
	if badArgv != nil {
		t.Fatalf("sealed narrowed launch accepted invalid packages entry:\n%s", badPrinted)
	}
	if !strings.Contains(badPrinted, "packages") {
		t.Errorf("invalid packages refusal did not mention packages:\n%s", badPrinted)
	}

	// Malformed TOML config must still be rejected.
	if err := os.WriteFile(cfgPath, []byte("packs = [not valid toml\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	malArgv, _ := fakePodmanLaunch(t, func(o *Options) {
		o.Sealed = true
		o.OnlyPacks = []string{"treepack"}
		o.CapturesDir = func() string { return "" }
	})
	if malArgv != nil {
		t.Fatal("sealed narrowed launch accepted malformed TOML config")
	}
}
