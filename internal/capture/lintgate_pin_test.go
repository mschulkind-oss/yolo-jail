package capture

// lintgate_pin_test.go is the CROSS-LANGUAGE call-site pin for this repo's cross-GOOS
// lint gate.
//
// internal/capture is one of the two packages that made the gate necessary. Its reflink arm
// is split by GOOS — clone_linux.go's FICLONE and clone_darwin.go's clonefile(2), which
// replaced a `//go:build !linux` refusal — so everything the analyzers say about that arm on
// a Mac is said about a DIFFERENT function than the one they read on Linux. Nothing in Go's
// toolchain looks past a build constraint it did not select, so for as long as the gate
// ran one GOOS, every non-linux half in the tree was unanalyzed and the findings waited for
// whoever built from source on macOS first (GitHub issue #42).
//
// The gate itself is a `just` recipe: no compiler, no import graph, nothing that fails when
// it is deleted. AGENTS.md names that shape — "a test that pins the CALLEE while the CALL
// SITE is unpinned is not a test" — so the recipe is pinned from here, and the SURVEY below
// pins the thing the recipe is for: that no file in the tree is left outside every pass.

import (
	"fmt"
	"go/build"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/testutil"
)

// lintedGOOS is the set of GOOS values the `lint` recipe analyzes, and the set this test
// evaluates every build constraint against. It is a copy of a decision made in the
// Justfile; TestLintRecipeRunsStaticcheckForEveryLintedGOOS is what keeps the copy honest.
var lintedGOOS = []string{"linux", "darwin"}

// gateGOARCH is every architecture a host running the gate can have. The `lint` recipe
// passes no GOARCH, so each host lints at its own, and a file an amd64 host analyzes can be
// invisible to an arm64 one (CI's check-macos runner, an Apple Silicon Mac, arm64 Linux).
var gateGOARCH = []string{"amd64", "arm64"}

// unanalyzedFiles names every file no pass in lintedGOOS selects, with the reason. An entry
// here is a DECISION to leave a file unlinted — the list exists so that "outside the gate"
// cannot be an oversight, the same way shipSetExemptCmds does it for the ship set.
//
// Keys are slash-separated paths relative to the repo root.
var unanalyzedFiles = map[string]string{
	"internal/cli/packtreeboot_other.go": "`!linux && !darwin` is the empty boot-identity fallback " +
		"for unsupported hosts; yolo only ships and lints Linux and Darwin.",
	"internal/cli/stores/fsstat_other.go": "`!linux && !darwin` is the unsupported-OS filesystem-stat " +
		"fallback for store headroom accounting; yolo only ships and lints Linux and Darwin.",
	"internal/packsrc/skillpayload_clone_other.go": "`!linux && !darwin` is the non-reflink fallback " +
		"for skill payload copy; yolo only ships and lints Linux and Darwin.",
	"internal/approvalqueue/decider/proc_other.go": "`!unix` is the completeness arm of the " +
		"decider's process-group primitives (proc_unix.go): the non-unix fallback, not a target. yolo " +
		"only builds for linux and darwin, both of which select proc_unix.go, so a lint pass over it " +
		"would report nothing about shipped code.",
	"internal/approvalqueue/tty_other.go": "`!(linux || darwin || the BSDs)` is the completeness arm of " +
		"the terminal probe's constraint set (it answers false, so the queue refuses to start), not " +
		"a target: yolo does not build for those systems, so a lint pass over it would report " +
		"nothing about shipped code.",
	"cmd/yolo-serial/pty_other.go": "`!linux && !darwin` since the client gained a darwin " +
		"openPty for the macos-user guest (pty_darwin.go): the completeness arm of its " +
		"constraint set, for serialdaemon's reason below.",
	"internal/cli/run/procstart_other.go": "`!linux && !darwin` is the completeness arm of " +
		"osProcessStartTime's constraint set, for serialdaemon's reason above.",
	"internal/cli/hoststarttoken_other.go": "`!linux && !darwin` is the completeness arm of " +
		"platformProcStart's constraint set, for serialdaemon's reason above.",
	"internal/serialdaemon/serial_other.go": "`!linux && !darwin` is the completeness arm of " +
		"serialdaemon's constraint set, not a target: the tree does not compile under " +
		"GOOS=windows at all, so a third lint pass would report a broken build rather than a " +
		"finding. Adding a GOOS that DOES compile is the way to retire this entry.",
	"internal/hostcas/probe_other.go": "`!linux && !darwin` since darwin shares the access(2) " +
		"probe (probe_unix.go) for macos-user's run-as-you mode: the completeness arm of its " +
		"constraint set, for serialdaemon's reason above.",
	"cmd/yolo-ps/self_other.go": "`!linux && !darwin` completeness arm for `yolo-ps --self` " +
		"local process memory reporting; yolo only builds for linux and darwin.",
	"internal/sharedartifacts/clone_other.go": "`!linux && !darwin` completeness arm for " +
		"sharedartifacts block-cloning (Linux FICLONE / macOS clonefile); yolo only builds for linux and darwin.",
	"internal/perf/rename_noreplace_other.go": "`!linux && !darwin` declines atomic pending " +
		"publication instead of an unsafe overwrite or copy: only Linux and Darwin are " +
		"shipped and linted. This is a refusal-only completeness arm, not an implementation " +
		"for an unsupported target.",
	"internal/cli/run/proxy_other.go": "`!linux && !darwin` is the completeness arm of the " +
		"run-pipeline PTY proxy constraint set, not a shipped target.",
	"internal/cli/run/keeperlogwatch_other.go": "`!linux && !darwin` is the completeness arm of " +
		"watchLogWrites's constraint set (the keeper log watch falls back to polling), not a shipped target.",
	"internal/storegc/scheduler_other.go": "`!linux && !darwin` is the completeness arm of " +
		"the storegc scheduler platform constraint set, not a shipped target.",
	"internal/packstage/clone_other.go": "`!linux && !darwin` is the completeness arm of " +
		"the packstage CoW reflink platform constraint set, not a shipped target.",
	"internal/cli/run/keeperexit_other.go": "`!linux && !darwin` is the completeness arm of the " +
		"keeper exit watcher platform constraint set, not a shipped target.",
	"internal/cli/run/readywatch_other.go": "`!linux && !darwin` is the completeness arm of " +
		"the readiness watcher platform constraint set, not a shipped target.",
	"internal/capture/readonly_other.go": "`!linux && !darwin` is the completeness arm of " +
		"isReadOnlyMount's platform constraint set, not a shipped target.",
}

// repoRootDir locates the checkout from this test file's compile-time path.
//
// It FAILS rather than skips when the tree is not readable, for the reason
// internal/entrypoint's repoRoot does: a skip would turn the silent non-coverage this test
// exists to catch into silent non-coverage one level up.
func repoRootDir(t *testing.T) string {
	t.Helper()
	root := testutil.RepoRoot(t)
	if _, err := os.Stat(filepath.Join(root, "flake.nix")); err != nil {
		t.Fatalf("no flake.nix at the resolved repo root %s: %v", root, err)
	}
	return root
}

// justRecipeRe captures a named recipe's body: the dependency line, then every indented or
// blank line until the next line that starts in column zero.
func justRecipeRe(name string) *regexp.Regexp {
	return regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(name) + `:[^\n]*\n((?:[ \t][^\n]*\n|\n)*)`)
}

func justRecipeBody(t *testing.T, name string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(repoRootDir(t), "Justfile"))
	if err != nil {
		t.Fatalf("read Justfile: %v", err)
	}
	m := justRecipeRe(name).FindSubmatch(body)
	if m == nil {
		t.Fatalf("the Justfile no longer declares a %q recipe. The cross-GOOS lint gate "+
			"lives in it; if the recipe was renamed, move this pin with it rather than "+
			"deleting it.", name)
	}
	return string(m[1])
}

// TestLintRecipeRunsStaticcheckForEveryLintedGOOS is the call-site pin.
//
// It accepts only the direct `GOOS=<os> <tool>` form or the exact Git-aware wrapper
// `GOOS=<os> go run ./tools/devgate packages run <tool>` form. A pass removed from the
// production `lint` recipe makes this fail; comments and unrelated commands cannot stand in
// for the call site.
func lintRecipePassErrors(body string) []string {
	counts := make(map[string]int)
	var errors []string
	invocation := regexp.MustCompile(`(?:^|\s)(?:staticcheck|go\s+vet)(?:\s|$)`)
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if comment := strings.IndexByte(line, '#'); comment >= 0 {
			line = strings.TrimSpace(line[:comment])
		}
		if !invocation.MatchString(line) {
			continue
		}

		matched := false
		for _, goos := range lintedGOOS {
			for _, tool := range []string{"staticcheck", "go vet"} {
				direct := regexp.QuoteMeta(tool)
				wrapped := `go run \./tools/devgate packages run ` + direct
				want := regexp.MustCompile(`^GOOS=` + regexp.QuoteMeta(goos) + `\s+(?:` + direct + `|` + wrapped + `)(?:\s|$)`)
				if want.MatchString(line) {
					counts[goos+"/"+tool]++
					matched = true
				}
			}
		}
		if !matched {
			errors = append(errors, fmt.Sprintf("unexpected lint command %q; each analyzer pass must name its GOOS and use the direct tool or exact Git-aware wrapper", line))
		}
	}
	for _, goos := range lintedGOOS {
		for _, tool := range []string{"staticcheck", "go vet"} {
			key := goos + "/" + tool
			if counts[key] != 1 {
				errors = append(errors, fmt.Sprintf("expected exactly one %s pass for GOOS=%s, found %d", tool, goos, counts[key]))
			}
		}
	}
	return errors
}

func TestLintRecipeRunsStaticcheckForEveryLintedGOOS(t *testing.T) {
	body := justRecipeBody(t, "lint")
	for _, problem := range lintRecipePassErrors(body) {
		t.Errorf("the `lint` recipe no longer preserves every GOOS analyzer pass. A build-tagged file is type-checked and analyzed only under the GOOS that selects it, so dropping a pass makes files behind that constraint silently unlinted (GitHub issue #42). Restore the pass, or remove a GOOS from lintedGOOS and say why in the Justfile: %s", problem)
	}
}

func TestLintRecipePassMatcherRejectsRegressions(t *testing.T) {
	goodWrapped := strings.Join([]string{
		"GOOS=linux go run ./tools/devgate packages run go vet",
		"GOOS=linux go run ./tools/devgate packages run staticcheck",
		"GOOS=darwin go run ./tools/devgate packages run go vet",
		"GOOS=darwin go run ./tools/devgate packages run staticcheck -checks=inherit,-SA4023",
	}, "\n")
	goodDirect := strings.Join([]string{
		"GOOS=linux go vet",
		"GOOS=linux staticcheck",
		"GOOS=darwin go vet",
		"GOOS=darwin staticcheck -checks=inherit,-SA4023",
	}, "\n")
	for name, body := range map[string]string{"wrapped": goodWrapped, "direct": goodDirect} {
		t.Run(name, func(t *testing.T) {
			if problems := lintRecipePassErrors(body); len(problems) != 0 {
				t.Fatalf("valid lint recipe rejected: %v", problems)
			}
		})
	}

	firstPass := "GOOS=linux go run ./tools/devgate packages run staticcheck"
	cases := map[string]string{
		"wrong GOOS":          strings.Replace(goodWrapped, firstPass, "GOOS=freebsd go run ./tools/devgate packages run staticcheck", 1),
		"missing GOOS":        strings.Replace(goodWrapped, firstPass, "go run ./tools/devgate packages run staticcheck", 1),
		"wrong tool":          strings.Replace(goodWrapped, firstPass, "GOOS=linux go run ./tools/devgate packages run fake-linter", 1),
		"bare direct tool":    strings.Replace(goodWrapped, firstPass, "staticcheck", 1),
		"bare wrapped tool":   strings.Replace(goodWrapped, firstPass, "go run ./tools/devgate packages run staticcheck", 1),
		"commented fake call": strings.Replace(goodWrapped, firstPass, "# "+firstPass, 1),
	}
	for _, pass := range strings.Split(goodWrapped, "\n") {
		cases["deleted pass: "+pass] = strings.Replace(goodWrapped, pass, "", 1)
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if problems := lintRecipePassErrors(body); len(problems) == 0 {
				t.Fatalf("invalid lint recipe accepted: %s", name)
			}
		})
	}
}

// TestTheHookAndCIReachTheSameLintPasses pins the OTHER half of the call site. `check-go` in
// ci.yml and a contributor's landing both run `just check-ci` -> `lint-ci`, so a `lint-ci` that
// restates the commands instead of depending on `lint` is a second list to keep in step —
// and a gate applied on one path and not the other is the failure mode this whole file is
// about, one level up.
func TestTheHookAndCIReachTheSameLintPasses(t *testing.T) {
	body, err := os.ReadFile(filepath.Join(repoRootDir(t), "Justfile"))
	if err != nil {
		t.Fatalf("read Justfile: %v", err)
	}
	dep := regexp.MustCompile(`(?m)^lint-ci:([^\n]*)$`)
	m := dep.FindSubmatch(body)
	if m == nil {
		t.Fatal("the Justfile no longer declares a `lint-ci` recipe — `just check-ci`, the " +
			"landing gate, and ci.yml's check-go job both reach the lint passes through it")
	}
	if !strings.Contains(string(m[1]), "lint") {
		t.Errorf("`lint-ci` no longer depends on `lint` (its dependency line is %q), so the "+
			"hook and CI run whatever `lint-ci` restates rather than the passes `lint` "+
			"declares. Two hand-kept lists is how a gate gets applied on one path and not "+
			"the other.", strings.TrimSpace(string(m[1])))
	}
}

// TestEveryGoFileIsAnalyzedBySomeLintPass is the survey half: the recipe pin above proves
// the passes are RUN, this proves they are ENOUGH.
//
// It asks the same question the toolchain does — go/build's own MatchFile, so filename
// suffixes (`foo_darwin.go`), `//go:build` expressions and pseudo-tags like `unix` are all
// honoured exactly as `go build` honours them — for each GOOS in lintedGOOS. A file no
// context selects is a file every analyzer this repo pays for skips, forever, with every
// gate green. Add `//go:build freebsd` tomorrow and this fails until someone decides
// whether to widen the gate or to declare the file unanalyzed.
//
// GOARCH: the `lint` recipe leaves it at the HOST's, and the gate runs on hosts of both
// architectures in gateGOARCH (CI's Linux amd64 and macOS arm64 runners, and developers'
// machines of either kind). So a file must be selected at EVERY one of them, not just at
// the architecture this test happens to run on: a `_linux_amd64.go` file passed an amd64
// gate and then failed check-macos on arm64 (2026-09-24), because on arm64 no lint pass
// ever reads it.
func TestEveryGoFileIsAnalyzedBySomeLintPass(t *testing.T) {
	root := repoRootDir(t)

	contexts := map[string][]build.Context{}
	for _, goarch := range gateGOARCH {
		for _, goos := range lintedGOOS {
			ctx := build.Default
			ctx.GOOS = goos
			ctx.GOARCH = goarch
			// Cross-compilation disables cgo, and so does every pass but the host's.
			ctx.CgoEnabled = false
			contexts[goarch] = append(contexts[goarch], ctx)
		}
	}

	seen := map[string]bool{}
	for _, top := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(d.Name(), ".go") {
				return nil
			}
			rel, rerr := filepath.Rel(root, path)
			if rerr != nil {
				return rerr
			}
			rel = filepath.ToSlash(rel)
			seen[rel] = true

			why, exempt := unanalyzedFiles[rel]
			for _, goarch := range gateGOARCH {
				selected := false
				for _, ctx := range contexts[goarch] {
					ok, merr := ctx.MatchFile(filepath.Dir(path), d.Name())
					if merr != nil {
						t.Errorf("%s: cannot evaluate its build constraint for %s/%s: %v",
							rel, ctx.GOOS, goarch, merr)
						return nil
					}
					if ok {
						selected = true
						if exempt {
							t.Errorf("%s is declared unanalyzed (%q) but %s/%s DOES select "+
								"it — drop the unanalyzedFiles entry.", rel, why, ctx.GOOS, goarch)
						}
						break
					}
				}
				if !selected && !exempt {
					t.Errorf("%s is selected by no GOOS in %v at GOARCH=%s, so `just lint` on "+
						"an %s host never reads it: go vet, staticcheck and the type-checker all "+
						"stop at the build constraint. Widen lintedGOOS (and the Justfile's "+
						"`lint` recipe with it), drop the architecture constraint, or add the "+
						"file to unanalyzedFiles with the reason.",
						rel, lintedGOOS, goarch, goarch)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s/: %v", top, err)
		}
	}

	// An exemption for a file that no longer exists is a stale claim about the tree, and
	// the next reader has no way to tell it from a live one.
	for rel := range unanalyzedFiles {
		if !seen[rel] {
			t.Errorf("unanalyzedFiles names %s, which is not in the tree — remove the "+
				"entry", rel)
		}
	}
}
