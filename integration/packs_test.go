package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPackDeliversSkillAndBriefing is C3 end to end in a real container: a local
// (file://) pack's skills/ tree reaches the agent's :ro-mounted skills dir, and its
// briefing/ prose reaches the briefing WITH a provenance header naming the pack — which
// `briefing_provenance: true` asks for, the label having been off by default since
// 0c74ff45. Its root AGENTS.md is the pack repository's own and must NOT arrive
// (docs/reference/pack-system.md#briefing-p1): this is the test that catches a notch that stopped
// reading the new convention, or went on reading the old one, end to end.
//
// The provenance header is the part worth an integration test rather than a unit
// test: pack prose is instructions the agent will follow, so if attribution were
// lost anywhere in the staging→mount→compose chain, a surprising rule would be
// untraceable and nobody would notice until it mattered.
//
// `packs` is USER-scope only by construction, so the fixture writes a user config
// under a temp HOME rather than a workspace config — which is itself worth
// exercising, since it is the only channel that works.
func TestPackDeliversSkillAndBriefing(t *testing.T) {
	requireJail(t)

	pack := t.TempDir()
	skill := filepath.Join(pack, "skills", "pack-demo")
	if err := os.MkdirAll(skill, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"),
		[]byte("---\nname: pack-demo\ndescription: from a pack\n---\n# Pack Demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(pack, "briefing"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pack, "briefing", "rules.md"),
		[]byte("PACKRULE always prefer rg\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pack, "AGENTS.md"),
		[]byte("REPOGUIDE for contributors to this pack\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// The user config carries BOTH: the claude pack (so there is an agent whose skills dir
	// and briefing the user pack layers into) and the user pack under test. One key, because
	// `packs` is a single user-scope list — there is no separate "official" tier.
	dir := writeProject(t, `{}`)
	packHome(t, `{"briefing_provenance": true, "packs": ["claude", "file://`+pack+`"]}`)

	r := runYolo(t, dir,
		`ls /home/agent/.claude/skills/pack-demo/SKILL.md && `+
			`rg -c PACKRULE /home/agent/.claude/CLAUDE.md && `+
			`rg -c 'from pack:' /home/agent/.claude/CLAUDE.md && `+
			`! rg -q REPOGUIDE /home/agent/.claude/CLAUDE.md`)
	if r.rc != 0 {
		t.Fatalf("pack delivery failed: rc %d\nstdout: %s\nstderr: %s", r.rc, r.stdout, r.stderr)
	}
	if !strings.Contains(r.stdout, "SKILL.md") {
		t.Errorf("pack skill not mounted:\n%s", r.stdout)
	}
}

// A pack whose only/exclude filters match nothing must WARN rather than silently
// deliver an empty tree: that is nearly always a filter typo, and the user would
// otherwise just see a pack that does nothing.
func TestPackWithNoMatchingFilesWarns(t *testing.T) {
	requireJail(t)

	pack := t.TempDir()
	if err := os.WriteFile(filepath.Join(pack, "AGENTS.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	dir := writeProject(t, `{}`)
	packHome(t, `{"packs": ["claude", {"source": "file://`+pack+`", "only": ["nothing-matches/*"]}]}`)

	r := runYolo(t, dir, "true")
	if !strings.Contains(r.combined(), "staged 0 files") {
		t.Errorf("expected a 0-files warning for a pack whose filters match nothing:\n%s", r.combined())
	}
}

// TestPackFilesTreeReachesTheJail is the `files` kind end to end in a real container.
//
// It needs to be an integration test, not a unit test: `files` shipped INERT for exactly
// the reason a unit test could not have caught — `pack lint` passed, `pack footprint`
// printed a "read-only tree" claim, and the mount assembler never switched on the kind, so
// every host-side signal said it worked and nothing in a jail did
// (docs/reference/pack-system.md, files). Only a started container proves delivery.
//
// Two assertions, both load-bearing:
//
//   - the tree is present RECURSIVELY at the declared `into` (a bind, not a file copy), and
//   - the destination is READ-ONLY, which is the `files` contract: the claim is
//     CombineExclusive, so the pack owns the path and nothing in the jail rewrites it.
func TestPackFilesTreeReachesTheJail(t *testing.T) {
	requireJail(t)

	pack := t.TempDir()
	if err := os.MkdirAll(filepath.Join(pack, "files", "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pack, "files", "marker.txt"),
		[]byte("FILESKINDMARKER\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pack, "files", "nested", "deep.txt"),
		[]byte("nested-ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// THE EXEC BIT (docs/reference/pack-system.md#the-exec-bit): a script carrying it in the
	// pack runs in the jail by path, and so does a SHIPPED pack's (muse-planner's, whose bit
	// travels in packs/executables.txt because embed.FS holds none).
	hook := filepath.Join(pack, "files", "hook.sh")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho HOOK-RAN\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(hook, 0o755); err != nil {
		t.Fatal(err)
	}
	// `from` is HONORED for files (unlike skills/briefing, where the stager reads the
	// conventional location) — so the manifest is what names the tree.
	if err := os.WriteFile(filepath.Join(pack, "pack.json"),
		[]byte(`{"name":"filespack","contributes":[`+
			`{"kind":"files","from":"files","into":".filespack"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// No agent pack: the destination therefore lands straight on the :ro GlobalHome base
	// rather than nesting inside a pack's writable state dir, which is the harder of the
	// two mountpoint cases (the OCI runtime will not always create a mountpoint inside a
	// :ro bind — see preparePackFiles).
	dir := writeProject(t, `{}`)
	packHome(t, `{"packs": ["muse-planner", "file://`+pack+`"]}`)

	r := runYolo(t, dir,
		`cat /home/agent/.filespack/marker.txt && `+
			`cat /home/agent/.filespack/nested/deep.txt && `+
			`/home/agent/.filespack/hook.sh && `+
			`(test -x /home/agent/.pi/agent/bin/muse-planner-exec.sh && echo SHIPPED-EXEC-OK) && `+
			`(touch /home/agent/.filespack/should-fail 2>&1 || echo REFUSED-RW)`)
	if r.rc != 0 {
		t.Fatalf("`files` delivery failed: rc %d\nstdout: %s\nstderr: %s", r.rc, r.stdout, r.stderr)
	}
	for _, want := range []string{"FILESKINDMARKER", "nested-ok", "HOOK-RAN", "SHIPPED-EXEC-OK", "REFUSED-RW"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("missing %q in jail output — `files` must deliver the whole tree, "+
				"read-only:\n%s", want, r.stdout)
		}
	}
}

// TestPackFilesCollisionFailsPreflight: two packs delivering DIFFERENT content for one file
// under a shared `files` destination must fail on the HOST, naming both packs and the file,
// before podman is invoked.
//
// Directory contributions to one `into` merge across packs, and a file both deliver with
// identical bytes deduplicates (internal/cli/run/packfiles.go), so the fixture's packs each
// deliver common.txt with their own content: that is still a collision, and one pack's
// content silently shadowing the other's is what the pre-flight refuses.
func TestPackFilesCollisionFailsPreflight(t *testing.T) {
	requireJail(t)

	var dirs []string
	for _, name := range []string{"alpha", "beta"} {
		root := filepath.Join(t.TempDir(), name)
		if err := os.MkdirAll(filepath.Join(root, "files"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "files", "common.txt"),
			[]byte(name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "pack.json"),
			[]byte(`{"name":"`+name+`","contributes":[`+
				`{"kind":"files","from":"files","into":".shared/tree"}]}`), 0o644); err != nil {
			t.Fatal(err)
		}
		dirs = append(dirs, root)
	}

	dir := writeProject(t, `{}`)
	packHome(t, `{"packs": ["file://`+dirs[0]+`", "file://`+dirs[1]+`"]}`)

	r := runYolo(t, dir, `echo SHOULD-NOT-REACH-THE-JAIL`)
	if r.rc == 0 {
		t.Fatalf("a `files` collision must fail the launch, got rc 0:\n%s", r.combined())
	}
	if strings.Contains(r.stdout, "SHOULD-NOT-REACH-THE-JAIL") {
		t.Errorf("the container started despite a sole-ownership violation:\n%s", r.stdout)
	}
	out := r.combined()
	for _, want := range []string{"alpha", "beta", ".shared/tree", "common.txt"} {
		if !strings.Contains(out, want) {
			t.Errorf("pre-flight error missing %q — podman's own error names neither pack, "+
				"which is why this check exists:\n%s", want, out)
		}
	}
}

// packHomeSharedStores are the HOME-relative store paths every isolated home re-links
// back to the real home. Every entry is load-bearing; TestPackHomeSharesHostStores pins
// them.
//
//   - yolo's own store, because paths.GlobalStorage() is $HOME/.local/share/yolo-jail:
//     redirecting it moves the podman IMAGE CACHE and its last-load sentinel, so a pack
//     test would build and load into a throwaway store and the next test needing a
//     freshly-built image (the lib-farm `packages:` tests) would reuse a stale one. For the
//     machine's own home this link goes to the RUN's store instead (sharedStoreTarget,
//     runstore_test.go), which links those shared parts back and keeps the rest — the
//     loophole state an overlapping run would otherwise retire — to this run.
//
//   - ROOTLESS PODMAN's own store, whose graphroot is
//     $HOME/.local/share/containers/storage. Redirecting THAT makes the child re-load
//     the entire jail image into the t.TempDir(); the image's overlay diffs carry
//     read-only nix-store trees that t.TempDir()'s RemoveAll cannot unlink, so the test
//     fails in cleanup ("permission denied") after its assertions already passed. Not
//     observable in yolo's own jail, where podman is root with a graphroot at
//     /var/lib/containers/storage that no HOME redirect can move — which is why this
//     only ever broke CI.
//
//   - podman's CONFIG dir, which on macOS holds the MACHINE CONNECTIONS
//     (podman-connections.json / machine state). Hide it and `podman info` fails, so
//     the CLI's runtimeIsConnectable() probe concludes the VM is down and every
//     packHome test dies with "Configured runtime 'podman' is installed but not
//     started" — while the interleaved real-HOME tests pass against the very same
//     running machine. That contradiction is the tell; the machine was never down.
//
//   - NIX's cache ($HOME/.cache/nix; nix honors XDG_CACHE_HOME first, and where that
//     is set outside HOME this link is simply inert) and NIX's user config
//     ($HOME/.config/nix). Both added when isolation became the DEFAULT for every
//     container test, which put nix-driven tests behind the redirect for the first time:
//     TestImageSkewOracleAnswers and packagecollection_test.go's twelve `nix eval`s, plus
//     the child's --impure image rebuild in packages_test.go. The nix STORE is shared
//     regardless (the daemon socket + /nix/store:ro), so no derivation would be REBUILT
//     — but the fetcher cache that maps a locked flake input to its store path lives in
//     the cache dir, and a cold one sends nix back to the network for inputs it already
//     has, while the config dir is where `cachix use` wrote the substituter that decides
//     whether a build is a download or a compile. Neither carries anything yolo reads.
//     This is the `.config/containers` precedent, not an exception to the rule: the
//     redirect's subject is yolo's OWN user config, and hiding a third-party tool's
//     config only breaks the tool.
var packHomeSharedStores = []string{
	".local/share/yolo-jail",
	".local/share/containers",
	".config/containers",
	".cache/nix",
	".config/nix",
}

// hostHome is the MACHINE's home — the one whose stores every isolated home re-links
// back to, and the one ambientHome hands back. It is captured the first time a test
// redirects HOME and cleared when that test ends.
//
// It exists because a test redirects TWICE now: requireJail isolates with an empty user
// config, and a test that needs packs then calls packHome for its own. Reading
// os.Getenv("HOME") the second time would re-link the second home's stores to the FIRST
// temp home's SYMLINKS — a chain that resolves while both live and dangles the moment
// the first temp dir is removed, reintroducing the "mkdir: file exists" failure
// TestPackHomeSharesHostStores exists to pin. Capturing the machine's home once makes
// every isolated home link straight to it.
var hostHome string

// isolateHome points HOME at a temp dir carrying ONLY the given user config, and
// RE-LINKS the real home's stores into it (see packHomeSharedStores for which, and why
// each one matters). A test needs a custom CONFIG, not a custom store.
//
// This is the harness's DEFAULT for every container test (requireJail calls it), so a
// test's inputs are what the test states. It finishes the rule writeProject already
// half-enforces by refusing a workspace `packs` key: `security.blocked_tools`,
// `mise_tools`, `mcp_servers`, `loopholes` and the conventional local pack all merge
// into a launched jail from ~/.config/yolo-jail/config.jsonc, so an ambient config does
// not merely break assertions — it can SATISFY them, for a reason the test never states.
// See docs/reference/storage-and-config.md §10.5 / OQ-SC3.
//
// Each link's TARGET IS CREATED FIRST, and that is not defensive tidying. A symlink
// to a missing directory is DANGLING, and os.MkdirAll — which
// storage.EnsureGlobalStorage runs on $HOME/.local/share/yolo-jail at the start of
// every invocation — refuses a dangling link with "mkdir <path>: file exists" instead
// of following it. A developer machine has always already created these stores, so the
// link resolves and the bug is invisible; a fresh CI runner has not, so every packHome
// test that ran before the first real-HOME test died in setup. MkdirAll on the real
// path is the fix and is safe: it is the same call, on the same paths, that a normal
// yolo run makes anyway.
func isolateHome(t *testing.T, userConfig string) {
	t.Helper()
	refuseProviderShorthand(t, userConfig)
	if hostHome == "" {
		hostHome = os.Getenv("HOME")
		t.Cleanup(func() { hostHome = "" })
	}
	// RESOLVED WHERE IT IS MINTED (resolvedTempDir states the rule and carries the test).
	// MEASURED 2026-09-14: the macOS nightly's only remaining failure was nix refusing
	// `error: the path "/var" is a symlink; this is not allowed for the Nix store and its
	// parent directories`, because the builder's ssh key lives under this HOME and its
	// path goes into a `--builders` line.
	//
	// ⚠ THE CLAIM THAT USED TO END THIS COMMENT — "resolving here fixes every test that
	// isolates a home, rather than the one that happened to notice" — was true and not
	// enough, and the same nightly said so six hours later. The offload test isolates a
	// home AND mints a SECOND directory for `nix --store`; only the first went through
	// here, so the run failed on the identical error at the other path. Per-fixture is the
	// granularity, not per-test: every place a path is minted needs the rule, and that is
	// why it is one function now.
	home := resolvedTempDir(t)
	// Private state can contain sealed pack snapshots. Leave shared-store links alone.
	t.Cleanup(func() { removeWorkspaceTree(t, home) })
	if err := seedPackHome(home, hostHome, userConfig); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	// THE REGION FILL reads the AWS config the launching shell names (docs/reference/providers.md
	// BR-DIR1): a developer's own AWS_CONFIG_FILE would hand every Bedrock launch here their real
	// region, so the isolated home's ~/.aws/config, absent unless a test writes one, is the file.
	// And a region or profile left in that shell keeps the file unread in a jail (BR-D2), so the
	// shell running the suite, a jail's own AWS_REGION included, must not decide a launch here.
	for _, k := range []string{"AWS_CONFIG_FILE", "AWS_REGION", "AWS_DEFAULT_REGION", "AWS_PROFILE"} {
		t.Setenv(k, "")
	}
}

// packHome is isolateHome for a test that needs a SPECIFIC user config — in practice a
// `packs` selection, which is user-scope only (see writeProjectWithPacks).
//
// It stays a name of its own because that is what the call sites are saying: the
// default isolation carries `{}`, and these tests are overriding it. Calling it after
// requireJail's isolation is fine and is the normal path — the second redirect simply
// wins, and hostHome keeps its store links pointed at the machine.
func packHome(t *testing.T, userConfig string) {
	t.Helper()
	isolateHome(t, userConfig)
}

// refuseProviderShorthand fails a fixture that writes the REMOVED single-protocol
// `base_url` on a provider entry, before any launch is started.
//
// # Why this is a harness guard and not a lesson someone remembers
//
// The shorthand was deleted on 2026-09-18 (docs/reference/protocol-resolution.md) and the
// refusal is an ERROR ON THE HOST — which every launch from this package is. Two fixtures
// here still carried it, and the result was four subtests failing as an opaque `rc 1` with
// a wall of refusal text, in a package where an `rc 1` can come from anything.
//
// ⚠ IT SURVIVED EVERY LOCAL GATE, and that is the part worth stating. `just test-fast` is
// `go test -short ./...`, and under `-short` this package only COMPILES — `requireJail`
// skips every test in it. So a fixture holding a config the host now refuses is invisible
// to the gate a contributor runs (`just check-ci`), and surfaces only in CI's
// full `./integration` run, minutes into a container suite.
//
// The sibling guard in writeProject refuses a `base_url` in a WORKSPACE config on scope
// grounds (user-scope only, OQ-LM3). This one is about the SPELLING and fires wherever the
// entry lives, which is why it sits on isolateHome — the one writer of a user-config
// fixture — rather than beside it.
func refuseProviderShorthand(t *testing.T, userConfig string) {
	t.Helper()
	if !hasProviderShorthand(userConfig) {
		return
	}
	t.Fatalf("fixture writes the REMOVED single-protocol `base_url` on a provider entry. "+
		"It is an ERROR ON THE HOST, and every launch in this package is a host launch, so "+
		"this fails as an opaque `rc 1`. Use `\"endpoints\": {\"<protocol>\": {\"base_url\": …}}` "+
		"— `openai` for a local llama.cpp/ollama/vLLM. ⚠ `just test-fast` cannot catch this: "+
		"under -short this package only compiles.\n%s", userConfig)
}

// hasProviderShorthand is refuseProviderShorthand's predicate, split out so it can be
// tested directly: every test in this package is jail-gated, so the guard itself would
// otherwise be unexercised by the only suite that can run here.
//
// IT PARSES, and the first draft did not. That draft masked `"endpoints"`, found the FIRST
// `"base_url"`, and asked whether the nearest preceding landmark was the mask or a closing
// brace. It read a correct entry followed by a bad one as clean — it never looked past the
// first match — which is the ordering its own test case named. A string heuristic over
// nested JSON has a wrong answer for every shape nobody enumerated; parsing has none.
//
// An unparseable fixture returns FALSE rather than failing here: a malformed config is the
// launch's own error to report, with its own message, and a guard that pre-empted it would
// answer a different question than the one it was asked.
func hasProviderShorthand(userConfig string) bool {
	var root map[string]any
	if err := json.Unmarshal([]byte(userConfig), &root); err != nil {
		return false
	}
	providers, ok := root["providers"].(map[string]any)
	if !ok {
		return false
	}
	for _, v := range providers {
		entry, ok := v.(map[string]any)
		if !ok {
			continue // a null entry deletes the provider; it declares nothing
		}
		if _, bad := entry["base_url"]; bad {
			return true
		}
	}
	return false
}

// stubHostBins prepends a temp dir holding an executable stub per name to the PATH this test
// process — and so every host `yolo` it spawns — resolves against.
//
// PREPENDED rather than replacing PATH: the host CLI still has to find podman, nix and a shell.
// Its unit-test twin is internal/cli's stubDeclaredBins, and it exists for the same reason
// stated there: a host dependency now decides an exit code, so a fixture that leaves it to the
// machine passes in a development jail and fails on CI.
func stubHostBins(t *testing.T, names ...string) {
	t.Helper()
	dir := t.TempDir()
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// ambientHome is the ESCAPE HATCH: it hands HOME back to the machine's own, for a test
// that genuinely wants whatever ~/.config/yolo-jail/config.jsonc the machine has.
//
// The reason is required and logged rather than optional, because the whole failure mode
// this default exists to close is a test whose real inputs are unstated. No test in this
// repo needs this today (checked when the default landed, 2026-08-21) — it is here so
// that a test which does has to say so out loud, and so a reviewer can grep for the one
// call site instead of auditing forty absences.
//
// Read what it CANNOT promise before using it: a machine-local config makes the test
// unreproducible on any other machine and structurally invisible in CI, where a fresh
// runner has no user config at all.
func ambientHome(t *testing.T, reason string) {
	t.Helper()
	if reason == "" {
		t.Fatal("ambientHome needs a stated reason: it makes this test's inputs whatever " +
			"the machine's ~/.config/yolo-jail/config.jsonc says, which is exactly the " +
			"failure mode the default isolation closes (storage-and-config.md §10.5)")
	}
	if hostHome == "" {
		return // nothing ever redirected: HOME already is the machine's
	}
	t.Logf("reading the MACHINE's user config on purpose: %s", reason)
	t.Setenv("HOME", hostHome)
}

// seedPackHome writes userConfig into home and re-links realHome's shared stores into it.
// It is isolateHome without the *testing.T, so warmJail (which runs from TestMain and has
// no T) obeys the SAME store rule instead of carrying a second copy of it.
//
// Splitting it out is not tidiness: the rule is subtle enough that
// TestPackHomeSharedStores documents three separate CI outages caused by getting it wrong,
// and warmJail's first version skipped the redirect entirely and inherited the developer's
// own `packs` selection — which named a host path invisible inside the jail. A second
// implementation of this would have been a third outage waiting for its turn.
func seedPackHome(home, realHome, userConfig string) error {
	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(userConfig), 0o644); err != nil {
		return err
	}
	for _, store := range packHomeSharedStores {
		rel := filepath.FromSlash(store)
		// yolo's own store goes to this RUN's store when realHome is the machine's
		// (runstore_test.go), so an overlapping run cannot retire state out from under it.
		target := sharedStoreTarget(realHome, rel)
		if err := os.MkdirAll(target, 0o755); err != nil {
			return fmt.Errorf("creating host store %s (a symlink to a missing dir is dangling, "+
				"and MkdirAll rejects that as %q): %w", target, "file exists", err)
		}
		link := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			return err
		}
		if err := userSymlink(target, link); err != nil {
			return err
		}
	}
	return seedPrivateSuiteHome(home)
}

// userSymlink is os.Symlink with the owner a CI runner's links have: the invoking user's, not root's.
// Under root (this jail) a link is root's, and yolo trusts a link root placed where it trusts no
// other (internal/nofollow), so a suite run here would pass a refusal of the user's own links that
// fails every CI run (Pack Installs run 39991091730). Chowning the link to nobody gives it the
// runner's shape; a link's owner decides nothing else here.
func userSymlink(target, link string) error {
	if err := os.Symlink(target, link); err != nil {
		return err
	}
	if os.Geteuid() == 0 {
		return os.Lchown(link, 65534, 65534)
	}
	return nil
}

// TestFzfAcceptanceCaseInJail is THE acceptance test for the pack/host-render work
// (docs/reference/pack-system.md, files): one pack delivering an executable script, the
// settings key that points at it, and briefing prose — all three reaching a real container.
//
// It is an integration test because every interesting failure in this cluster was invisible
// to unit tests. The exec bit was stripped at three separate layers, each with a passing unit
// test asserting the old behavior; a `files` tree mounted :ro over a directory an agent writes
// killed the boot with an error naming the wrong culprit; and two packs at one briefing
// destination hit podman's duplicate-mount-destination. None of that shows up until a
// container starts.
//
// The shape is the requester's real case: a `fileSuggestion` command pointing at a script the
// pack owns. Before this work the script reached NO jail — in-jail Claude had a
// fileSuggestion pointing at a nonexistent file — so this is a live-breakage regression test,
// not a tidiness one.
func TestFzfAcceptanceCaseInJail(t *testing.T) {
	requireJail(t)

	pack := t.TempDir()
	if err := os.MkdirAll(filepath.Join(pack, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	// 0o755 in the pack. It must arrive 0o755 in the jail, with nothing opted into: a pack
	// that could not deliver a runnable script would be a pack that cannot ship its own
	// tools. (This needed `allow_exec: true` on the config entry until 2026-08-30 — the
	// acceptance case that most often met the gate is exactly why the gate is gone.)
	script := filepath.Join(pack, "bin", "file-suggestion.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho FZF-RAN\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(script, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(pack, "briefing"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pack, "briefing", "fzf.md"),
		[]byte("Use the fzf finder.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// `into` is .claude/bin, NOT .claude: a files tree is a :ro mount, so claiming the whole
	// dir would shadow claude's own settings.json surface and refuse the boot. That conflict
	// is caught in pre-flight now, and this is the shape that avoids it.
	if err := os.WriteFile(filepath.Join(pack, "pack.json"),
		[]byte(`{"name":"fzfpack","contributes":[`+
			`{"kind":"files","from":"bin","into":".claude/bin"},`+
			`{"kind":"briefing","from":"briefing/fzf.md","into":".claude/CLAUDE.md"},`+
			`{"kind":"config","config":[{"agent":"claude","name":"fzfsettings",`+
			`"codec":"json","path":"~/.claude/fzf-settings.json","mode":"rmw",`+
			`"managed":{"fileSuggestion":{"type":"command",`+
			`"command":"~/.claude/bin/file-suggestion.sh"}}}]}]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// WITH the claude pack: it declares .claude as writable state, and it also declares a
	// briefing at the same destination this pack does — which is the duplicate-mount case,
	// now deduped. Both facts are load-bearing, so the test carries them.
	dir := writeProject(t, `{}`)
	packHome(t, `{"packs": ["claude", "file://`+pack+`"]}`)

	r := runYolo(t, dir,
		`test -x /home/agent/.claude/bin/file-suggestion.sh && echo IS-EXECUTABLE; `+
			`/home/agent/.claude/bin/file-suggestion.sh; `+
			`grep -q file-suggestion /home/agent/.claude/fzf-settings.json && echo KEY-WIRED; `+
			`grep -q "fzf finder" /home/agent/.claude/CLAUDE.md && echo PROSE-PRESENT`)
	if r.rc != 0 {
		t.Fatalf("fzf acceptance case failed: rc %d\nstdout: %s\nstderr: %s", r.rc, r.stdout, r.stderr)
	}
	for _, want := range []string{"IS-EXECUTABLE", "FZF-RAN", "KEY-WIRED", "PROSE-PRESENT"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("missing %q — the pack must deliver a RUNNABLE script, the settings key "+
				"pointing at it, and its briefing prose:\n%s", want, r.stdout)
		}
	}
}

// THE HOST NOTCH AND THE JAIL NOTCH MUST NOT BOTH DELIVER THE SAME PACK. This is the briefing
// half of S3 — "the jail reads its own output as the user's tree" — end to end, across the two
// commands that produce it.
//
// The loop: `yolo apply --setup host-self` composes ~/.claude/CLAUDE.md wholesale from every pack's
// prose (the 2026-08-04 ruling, entrypoint.RenderHostBriefings), and the claude pack's briefing
// declares `after: "host:.claude/CLAUDE.md"` — so a launch prepended that composition to a
// briefing it was about to compose the same packs into. Measured in a real jail on 2026-08-31:
// every pack section appeared twice in /home/agent/.claude/CLAUDE.md, byte-identical, and every
// instruction in it cost double the context.
//
// It has to be an integration test, and specifically a TWO-COMMAND one: each half is correct on
// its own, and the only way to see the defect is to run the host render and then launch. A unit
// test of either notch reproduces nothing.
func TestHostComposedBriefingIsNotDeliveredTwice(t *testing.T) {
	requireJail(t)

	pack := t.TempDir()
	if err := os.MkdirAll(filepath.Join(pack, "briefing"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pack, "briefing", "rules.md"),
		[]byte("PACKRULE always prefer rg\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	dir := writeProject(t, `{}`)
	// `host_floor: false`: a writing host apply provisions the host agent floor, which for
	// claude means a `yolo capture` of its vendor installer — a download this test's subject has
	// nothing to do with, and one a CI runner may not be able to make. `host_management: own`:
	// since the `assert` retirement (OQ-CO14) an unset key is `none` and the apply refuses, so
	// the host write this test's precondition needs is `own`'s; `host_wrappers: false` keeps the
	// wrappers `own` would derive out of a test about the briefing.
	packHome(t, `{"packs": ["claude", "file://`+pack+`"], "host_floor": false, `+
		`"host_management": "own", "host_wrappers": false}`)
	// The claude pack declares `program claude`, and since the dependency gate landed a declared
	// binary that is MISSING refuses a writing host apply outright
	// (docs/reference/report-tiers.md's dependency rule). Whether the machine running the suite
	// has an agent CLI installed is not this test's subject and must not decide its result: a
	// developer jail has all six and a CI runner has none.
	stubHostBins(t, "claude")

	// The host notch first: this is what makes ~/.claude/CLAUDE.md yolo's own output rather
	// than the user's file, and it is the precondition the bug needs. YOLO_VERSION blanked, as in
	// supersession_test.go: the suite may run inside a jail, where a host apply refuses
	// (hostapplyinjail.go), and this is the host's verb.
	if a := runCommand(t, dir, []string{"apply", "--setup", "host-self", "--assert"},
		withEnv("YOLO_VERSION=")); a.rc != 0 {
		t.Fatalf("yolo apply --setup host-self --assert failed: rc %d\nstdout: %s\nstderr: %s",
			a.rc, a.stdout, a.stderr)
	}

	// The count is marked, so it is read from its own line whatever else reaches stdout. The two
	// failures are told apart: a wrong count is this test's subject, and a launcher line on stdout
	// is a different defect (a 2026-10-25 macOS nightly failed here with a correct count of 1,
	// read as "<keychain note>\n1" because the host-trust notes went to stdout).
	r := runYolo(t, dir, `n=$(rg -c PACKRULE /home/agent/.claude/CLAUDE.md) || exit $?; echo "PACKRULE-COUNT=$n"`)
	if r.rc != 0 {
		t.Fatalf("the pack's prose did not reach the jail at all: rc %d\nstdout: %s\nstderr: %s",
			r.rc, r.stdout, r.stderr)
	}
	count, other := "", []string{}
	for _, line := range strings.Split(strings.TrimSpace(r.stdout), "\n") {
		if v, ok := strings.CutPrefix(line, "PACKRULE-COUNT="); ok {
			count = v
		} else {
			other = append(other, line)
		}
	}
	if count != "1" {
		t.Errorf("the pack's prose reached the jail %q times, want \"1\" — the jail prepended the "+
			"host briefing yolo composed and then composed the same packs again\nstdout:\n%s\nstderr:\n%s",
			count, r.stdout, r.stderr)
	}
	if len(other) > 0 {
		t.Errorf("the launcher wrote %d line(s) to stdout besides the command's output, which a "+
			"caller piping `yolo run -- <cmd>` reads as the command's; launch lines belong on stderr:\n%s",
			len(other), strings.Join(other, "\n"))
	}
}
