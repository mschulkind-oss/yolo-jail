package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
)

func TestEligibleSource(t *testing.T) {
	for _, tc := range []struct {
		path string
		want bool
	}{
		{"internal/cli/main.go", true},
		{"main.go", true},
		{"internal/cli/testdata/x.go", false},
		{"vendor/foo/foo.go", false},
		{".hidden/x.go", false},
		{"internal/_priv/x.go", false},
		{"internal/cli/_gen.go", false},
	} {
		if got := eligibleSource(tc.path); got != tc.want {
			t.Errorf("eligibleSource(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestPartitionTestsLPT(t *testing.T) {
	tests := []string{"TestA", "TestB", "TestC", "TestD"}
	table := map[string]int{"TestA": 100, "TestB": 80, "TestC": 30, "TestD": 20}
	bins := partitionTests(tests, table, 2)
	if len(bins) != 2 {
		t.Fatalf("len(bins) = %d, want 2", len(bins))
	}
	seen := map[string]int{}
	for _, b := range bins {
		for _, name := range b {
			seen[name]++
		}
	}
	for _, name := range tests {
		if seen[name] != 1 {
			t.Errorf("test %s appeared %d times", name, seen[name])
		}
	}
}

func TestLeakGateCatchesAndCleansLeftover(t *testing.T) {
	var out, errb bytes.Buffer
	rc := runLeakGateCmd([]string{"sh", "-c", "mkdir -p \"$TMPDIR/leaked_dir\""}, &out, &errb)
	if rc == 0 {
		t.Fatalf("expected non-zero exit on TMPDIR leak")
	}
	if !strings.Contains(errb.String(), "TMPDIR LEAK") || !strings.Contains(errb.String(), "leaked_dir") {
		t.Fatalf("expected TMPDIR LEAK message naming leaked_dir, got:\n%s", errb.String())
	}

	out.Reset()
	errb.Reset()
	rc = runLeakGateCmd([]string{"sh", "-c", "true"}, &out, &errb)
	if rc != 0 {
		t.Fatalf("expected exit 0 on clean command, got %d (%s)", rc, errb.String())
	}
}

func TestSelectAffected(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "pkg", "pkg.go"), []byte("package pkg\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mode, _, _ := selectAffected(root, "", "", []string{"docs/readme.md"})
	if mode != "skip" {
		t.Errorf("docs-only change mode = %q, want skip", mode)
	}
	mode, _, _ = selectAffected(root, "", "", []string{"go.mod"})
	if mode != "all" {
		t.Errorf("go.mod change mode = %q, want all", mode)
	}
}

func writeDevgateFixture(t *testing.T, files map[string]string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, contents := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Its own repository, so package selection never reads an enclosing checkout.
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	return root
}

// A gate may mint TMPDIR under an ignored directory of an enclosing checkout. The
// fixture must not be read through that checkout, which lists none of its files.
func TestDevgateFixtureUnderIgnoredDirOfACheckout(t *testing.T) {
	outer := t.TempDir()
	if out, err := exec.Command("git", "-C", outer, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	if err := os.WriteFile(filepath.Join(outer, ".gitignore"), []byte("ignored/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Join(outer, "ignored")
	if err := os.Mkdir(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", tmp)
	t.Setenv("GOTMPDIR", "")
	// A subtest, because t.TempDir reuses the parent directory it first made.
	t.Run("fixture", func(t *testing.T) {
		root := writeDevgateFixture(t, map[string]string{
			"go.mod":     "module example.com/fixture\n\ngo 1.22\n",
			"pkg/pkg.go": "package pkg\n",
		})
		got, err := packagePatterns(root, nil)
		if err != nil || !reflect.DeepEqual(got, []string{"./pkg"}) {
			t.Fatalf("packagePatterns = (%v, %v), want ([./pkg], nil)", got, err)
		}
	})
}

func TestSelectAffectedTestOnlyAndProduction(t *testing.T) {
	root := writeDevgateFixture(t, map[string]string{
		"go.mod":          "module example.com/fixture\n\ngo 1.22\n",
		"pkg/pkg.go":      "package pkg\n",
		"pkg/pkg_test.go": "package pkg\n",
		"app/app.go":      "package app\nimport _ \"example.com/fixture/pkg\"\n",
		"top/top.go":      "package top\nimport _ \"example.com/fixture/app\"\n",
	})
	for _, tc := range []struct {
		name  string
		paths []string
		want  []string
	}{
		{"test-only", []string{"pkg/pkg_test.go"}, []string{"./pkg"}},
		{"production", []string{"pkg/pkg.go"}, []string{"./app", "./pkg", "./top"}},
		{"mixed", []string{"pkg/pkg.go", "pkg/pkg_test.go"}, []string{"./app", "./pkg", "./top"}},
		{"mixed-reversed", []string{"pkg/pkg_test.go", "pkg/pkg.go"}, []string{"./app", "./pkg", "./top"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mode, pkgs, note := selectAffected(root, "", "", tc.paths)
			if mode != "some" || !reflect.DeepEqual(pkgs, tc.want) || note != "" {
				t.Fatalf("selectAffected = (%q, %v, %q), want (some, %v, empty)", mode, pkgs, note, tc.want)
			}
		})
	}
	graph := goGraph(root, "linux")
	if !reflect.DeepEqual(graph["example.com/fixture/app"].Imports, []string{"example.com/fixture/pkg"}) {
		t.Fatalf("goGraph omitted direct Imports: %v", graph)
	}
}

func TestSelectAffectedHubFanoutCap(t *testing.T) {
	for _, tc := range []struct {
		name            string
		directImporters int
		extraChanged    int
	}{
		{"only-one-hop", 1, 0},
		{"up-to-limit", 30, 0},
		{"preserve-all-direct-changes", 30, affectedMaxPackages},
	} {
		t.Run(tc.name, func(t *testing.T) {
			graph := map[string]graphPkg{
				"hub":      {Rel: "hub"},
				"testonly": {Rel: "testonly"},
				"testdep":  {Rel: "testdep", Imports: []string{"testonly"}, Deps: []string{"testonly"}},
				"a-test":   {Rel: "a-test", TestImports: []string{"hub"}},
				"b-xtest":  {Rel: "b-xtest", XTestImports: []string{"hub"}},
			}
			paths := []string{"hub/hub.go", "testonly/only_test.go"}
			want := []string{"./hub", "./testonly"}
			for i := 0; i < tc.extraChanged; i++ {
				ip := fmt.Sprintf("z-changed-%02d", i)
				graph[ip] = graphPkg{Rel: ip}
				paths = append(paths, ip+"/file.go")
				want = append(want, "./"+ip)
			}
			importers := []string{"./a-test", "./b-xtest"}
			for i := 0; i < tc.directImporters; i++ {
				ip := fmt.Sprintf("importer-%02d", i)
				graph[ip] = graphPkg{Rel: ip, Imports: []string{"hub"}, Deps: []string{"hub"}}
				importers = append(importers, "./"+ip)
			}
			for i := 0; i < 30; i++ {
				ip := fmt.Sprintf("indirect-%02d", i)
				graph[ip] = graphPkg{Rel: ip, Imports: []string{"importer-00"}, Deps: []string{"hub", "importer-00"}}
			}
			for _, ip := range importers {
				if len(want) >= affectedMaxPackages {
					break
				}
				want = append(want, ip)
			}
			sort.Strings(want)
			wantNote := fmt.Sprintf("go-affected: hub fanout capped (%d transitive -> %d direct+1-hop; full suite runs in heavy test-fast)", len(graph)-1, len(want))
			for i := 0; i < 10; i++ {
				mode, pkgs, note := selectAffectedFromGraph(graph, paths)
				if mode != "some" || !reflect.DeepEqual(pkgs, want) || note != wantNote {
					t.Fatalf("selectAffectedFromGraph = (%q, %v, %q), want (some, %v, %q)", mode, pkgs, note, want, wantNote)
				}
			}
		})
	}
}

func TestPackagesRunLeakGate(t *testing.T) {
	root := writeDevgateFixture(t, map[string]string{
		"go.mod":   "module example.com/fixture\n\ngo 1.22\n",
		"a/a.go":   "package a\n",
		"b/b.go":   "package b\n",
		"c/c.go":   "package c\n",
		"sentinel": "fixture root\n",
	})
	for _, flags := range [][]string{
		{"--leak-gate", "--batch-size", "1"},
		{"--batch-size", "1", "--leak-gate"},
		{"--batch-size=1", "--leak-gate"},
		{"--leak-gate", "--batch-size=1"},
		{"--leak-gate"},
	} {
		for _, leak := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/leak=%v", strings.Join(flags, "_"), leak), func(t *testing.T) {
				// Each batch records its private TMPDIR outside the gate for comparison.
				// Checking sentinel also pins execution to the selected repository root.
				script := `test -f sentinel || exit 2; printf '%s\n' "$TMPDIR" >> tmpdirs; `
				if leak {
					script += `mkdir "$TMPDIR/leaked_dir"`
				} else {
					script += `mkdir "$TMPDIR/cleaned_dir" && rmdir "$TMPDIR/cleaned_dir"`
				}
				args := append(append([]string(nil), flags...), "sh", "-c", script, "batch")
				var errb bytes.Buffer
				rc := runPackagesRun(root, args, &errb)
				if (rc != 0) != leak || strings.Contains(errb.String(), "TMPDIR LEAK") != leak {
					t.Fatalf("runPackagesRun exit %d, leak=%v: %s", rc, leak, errb.String())
				}
				if leak && strings.Count(errb.String(), "leaked_dir") != 3 && len(flags) > 1 {
					t.Fatalf("not all three batches reported their leak: %s", errb.String())
				}
				data, err := os.ReadFile(filepath.Join(root, "tmpdirs"))
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(filepath.Join(root, "tmpdirs")); err != nil {
					t.Fatal(err)
				}
				seen := map[string]bool{}
				dirs := strings.Fields(string(data))
				wantBatches := 3
				if len(flags) == 1 {
					wantBatches = 1
				}
				if len(dirs) != wantBatches {
					t.Fatalf("ran %d batches, want %d", len(dirs), wantBatches)
				}
				for _, dir := range dirs {
					if seen[dir] {
						t.Fatalf("batches reused private TMPDIR %s", dir)
					}
					seen[dir] = true
					if _, err := os.Stat(dir); !os.IsNotExist(err) {
						t.Fatalf("gate did not remove private TMPDIR %s: %v", dir, err)
					}
				}
			})
		}
	}
}

func TestSelectAffectedHubFanoutFromGoGraph(t *testing.T) {
	files := map[string]string{
		"go.mod":                  "module example.com/fixture\n\ngo 1.22\n",
		"hub/hub.go":              "package hub\n",
		"direct/direct.go":        "package direct\nimport _ \"example.com/fixture/hub\"\n",
		"testimport/pkg.go":       "package testimport\n",
		"testimport/pkg_test.go":  "package testimport\nimport _ \"example.com/fixture/hub\"\n",
		"xtestimport/pkg.go":      "package xtestimport\n",
		"xtestimport/pkg_test.go": "package xtestimport_test\nimport _ \"example.com/fixture/hub\"\n",
	}
	for i := 0; i < 30; i++ {
		files[fmt.Sprintf("indirect%02d/pkg.go", i)] = "package indirect\nimport _ \"example.com/fixture/direct\"\n"
	}
	root := writeDevgateFixture(t, files)
	mode, pkgs, note := selectAffected(root, "", "", []string{"hub/hub.go"})
	want := []string{"./direct", "./hub", "./testimport", "./xtestimport"}
	wantNote := "go-affected: hub fanout capped (34 transitive -> 4 direct+1-hop; full suite runs in heavy test-fast)"
	if mode != "some" || !reflect.DeepEqual(pkgs, want) || note != wantNote {
		t.Fatalf("selectAffected = (%q, %v, %q), want (some, %v, %q)", mode, pkgs, note, want, wantNote)
	}
}

func devgateGitCommit(t *testing.T, root, msg string) {
	t.Helper()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=devgate", "-c", "user.email=devgate@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	git("add", "-A")
	git("commit", "-q", "-m", msg)
}

func writeDevgateFile(t *testing.T, root, name, contents string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSelectAffectedSkipsCommentOnlyGoEdits(t *testing.T) {
	root := writeDevgateFixture(t, map[string]string{
		"go.mod":     "module example.com/fixture\n\ngo 1.22\n",
		"pkg/pkg.go": "package pkg\n\nfunc Value() int { return 1 }\n",
		"app/app.go": "package app\n\nimport _ \"example.com/fixture/pkg\"\n",
	})
	devgateGitCommit(t, root, "base")
	writeDevgateFile(t, root, "pkg/pkg.go", "// Package pkg has one value.\npackage pkg\n\n// Value returns one.\nfunc Value() int { return 1 }\n")
	devgateGitCommit(t, root, "comment only")
	mode, pkgs, note := selectAffected(root, "HEAD~1", "HEAD", []string{"pkg/pkg.go"})
	if mode != "skip" || pkgs != nil || note != "" {
		t.Fatalf("comment-only edit selectAffected = (%q, %v, %q), want (skip, nil, empty)", mode, pkgs, note)
	}

	writeDevgateFile(t, root, "pkg/pkg.go", "// Package pkg has one value.\npackage pkg\n\n// Value returns one.\nfunc Value() int { return 2 }\n")
	devgateGitCommit(t, root, "code edit")
	mode, pkgs, note = selectAffected(root, "HEAD~1", "HEAD", []string{"pkg/pkg.go"})
	want := []string{"./app", "./pkg"}
	if mode != "some" || !reflect.DeepEqual(pkgs, want) || note != "" {
		t.Fatalf("code edit selectAffected = (%q, %v, %q), want (some, %v, empty)", mode, pkgs, note, want)
	}
}

func TestSelectAffectedKeepsDirectiveEdits(t *testing.T) {
	root := writeDevgateFixture(t, map[string]string{
		"go.mod":     "module example.com/fixture\n\ngo 1.22\n",
		"pkg/pkg.go": "package pkg\n",
		"app/app.go": "package app\n\nimport _ \"example.com/fixture/pkg\"\n",
	})
	devgateGitCommit(t, root, "base")
	writeDevgateFile(t, root, "pkg/pkg.go", "//go:build unix\n\npackage pkg\n")
	devgateGitCommit(t, root, "build constraint")
	mode, pkgs, _ := selectAffected(root, "HEAD~1", "HEAD", []string{"pkg/pkg.go"})
	want := []string{"./app", "./pkg"}
	if mode != "some" || !reflect.DeepEqual(pkgs, want) {
		t.Fatalf("build-constraint edit selectAffected = (%q, %v), want (some, %v)", mode, pkgs, want)
	}
}

func TestPrivateTmpBaseHonorsShortTMPDIR(t *testing.T) {
	tmp := privateTmpBase("")
	if tmp == "" {
		t.Skip("neither /tmp nor /var/tmp is a directory on this host")
	}
	long := filepath.Join(t.TempDir(), strings.Repeat("d", 40))
	if err := os.MkdirAll(long, 0o700); err != nil {
		t.Fatal(err)
	}
	if len(long) <= maxPrivateTmpBaseLen {
		t.Fatalf("test path %q must exceed %d bytes", long, maxPrivateTmpBaseLen)
	}
	for _, tc := range []struct {
		name   string
		tmpdir string
		want   string
	}{
		{"short existing absolute dir", "/", "/"},
		{"trailing slash is cleaned", "/./", "/"},
		{"unset falls back to the balanced fallback", "", tmp},
		{"long existing dir falls back to the balanced fallback", long, tmp},
		{"missing short dir falls back to the balanced fallback", "/nonexistent-devgate-tmpdir", tmp},
		{"relative dir falls back to the balanced fallback", "relative", tmp},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := privateTmpBase(tc.tmpdir); got != tc.want {
				t.Errorf("privateTmpBase(%q) = %q, want %q", tc.tmpdir, got, tc.want)
			}
		})
	}
}

// devgateTmpStat returns a statDir stub backed by a fixed table. Dirs absent from the table
// report ok=false, the same as a missing directory.
func devgateTmpStat(table map[string][2]uint64) func(string) (uint64, uint64, bool) {
	return func(dir string) (uint64, uint64, bool) {
		v, ok := table[dir]
		return v[0], v[1], ok
	}
}

func TestPrivateTmpBaseBalancesAcrossDistinctFallbackMounts(t *testing.T) {
	for _, tc := range []struct {
		name  string
		table map[string][2]uint64
		want  string
	}{
		{
			name:  "same device prefers /tmp even when /var/tmp has more bytes",
			table: map[string][2]uint64{"/tmp": {1, 100}, "/var/tmp": {1, 900}},
			want:  "/tmp",
		},
		{
			name:  "distinct devices with /tmp more free prefers /tmp",
			table: map[string][2]uint64{"/tmp": {1, 900}, "/var/tmp": {2, 100}},
			want:  "/tmp",
		},
		{
			name:  "distinct devices with /tmp equally free prefers /tmp",
			table: map[string][2]uint64{"/tmp": {1, 500}, "/var/tmp": {2, 500}},
			want:  "/tmp",
		},
		{
			name:  "distinct devices with /var/tmp strictly freer picks /var/tmp",
			table: map[string][2]uint64{"/tmp": {1, 100}, "/var/tmp": {2, 900}},
			want:  "/var/tmp",
		},
		{
			name:  "missing /tmp with /var/tmp present picks /var/tmp",
			table: map[string][2]uint64{"/var/tmp": {2, 900}},
			want:  "/var/tmp",
		},
		{
			name:  "missing /var/tmp prefers /tmp",
			table: map[string][2]uint64{"/tmp": {1, 100}},
			want:  "/tmp",
		},
		{
			name:  "neither directory present has no base",
			table: map[string][2]uint64{},
			want:  "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := privateTmpBaseWith("", devgateTmpStat(tc.table)); got != tc.want {
				t.Errorf("privateTmpBaseWith(\"\") = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPrivateTmpBaseShortExplicitTMPDIRWinsOverVarTmp(t *testing.T) {
	stat := devgateTmpStat(map[string][2]uint64{"/tmp": {1, 100}, "/var/tmp": {2, 900}})
	if got := privateTmpBaseWith("/", stat); got != "/" {
		t.Errorf("privateTmpBaseWith(\"/\") = %q, want \"/\"", got)
	}
}

func TestPrivateTmpSweepBasesIncludesVarTmp(t *testing.T) {
	if !containsString(privateTmpSweepBases(), "/var/tmp") {
		t.Errorf("privateTmpSweepBases() = %v, want it to include /var/tmp", privateTmpSweepBases())
	}
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// shortPrivateTmpBase returns a TMPDIR short enough that privateTmpBase honors it, so the
// gate mints its private dir inside the test's own directory.
func shortPrivateTmpBase(t *testing.T) string {
	t.Helper()
	// testtmp:literal-tmp the base must be short and independent of TMPDIR; removed by t.Cleanup below.
	base, err := os.MkdirTemp("/tmp", "dg-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	if len(base) > maxPrivateTmpBaseLen {
		t.Fatalf("test base %q must fit maxPrivateTmpBaseLen", base)
	}
	return base
}

func entryNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// TestPrivateTmpClaimHelper is the child process for the SIGKILL test: it claims a
// private TMPDIR and blocks until its stdin closes, so the parent can kill it mid-run.
func TestPrivateTmpClaimHelper(t *testing.T) {
	base := os.Getenv("DEVGATE_HOLD_TMP_BASE")
	if base == "" {
		t.Skip("helper process only")
	}
	dir, _, err := claimPrivateTmpDir(base)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Println("claimed", dir)
	_, _ = io.Copy(io.Discard, os.Stdin)
}

func TestLeakGateReapsOrphanedPrivateTmpAfterSIGKILL(t *testing.T) {
	base := shortPrivateTmpBase(t)
	helper := exec.Command(os.Args[0], "-test.run=^TestPrivateTmpClaimHelper$")
	helper.Env = append(os.Environ(), "DEVGATE_HOLD_TMP_BASE="+base)
	stdin, err := helper.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := helper.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := helper.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "claimed ") {
		t.Fatalf("helper did not claim a private TMPDIR: %q, %v", line, err)
	}
	if err := helper.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = helper.Wait()
	_ = stdin.Close()

	orphan := strings.TrimSpace(strings.TrimPrefix(line, "claimed "))
	if _, err := os.Stat(orphan); err != nil {
		t.Fatalf("SIGKILLed gate must leave its private TMPDIR behind: %v", err)
	}

	var out, errb bytes.Buffer
	t.Setenv("TMPDIR", base)
	if rc := runLeakGateCmd([]string{"sh", "-c", "true"}, &out, &errb); rc != 0 {
		t.Fatalf("clean run after an orphan: exit %d (%s)", rc, errb.String())
	}
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Errorf("next leak-gate run must reap the SIGKILL orphan %s, stat err = %v", orphan, err)
	}
	if names := entryNames(t, base); len(names) != 0 {
		t.Errorf("orphan reap must leave no yt.* dir or claim file behind, got %v", names)
	}
}

func TestLeakGateSweepSparesLivePrivateTmp(t *testing.T) {
	base := shortPrivateTmpBase(t)
	live, claim, err := claimPrivateTmpDir(base)
	if err != nil {
		t.Fatal(err)
	}
	defer claim.Close()

	sweepOrphanPrivateTmpDirs(base)
	if _, err := os.Stat(live); err != nil {
		t.Fatalf("sweep must not touch a live gate's private TMPDIR: %v", err)
	}

	var out, errb bytes.Buffer
	t.Setenv("TMPDIR", base)
	if rc := runLeakGateCmd([]string{"sh", "-c", "true"}, &out, &errb); rc != 0 {
		t.Fatalf("concurrent gate run: exit %d (%s)", rc, errb.String())
	}
	if _, err := os.Stat(live); err != nil {
		t.Fatalf("a concurrent leak-gate run must not reap a live private TMPDIR: %v", err)
	}
}

func TestLeakGateNormalRunLeavesNoPrivateTmpBehind(t *testing.T) {
	base := shortPrivateTmpBase(t)
	var out, errb bytes.Buffer
	t.Setenv("TMPDIR", base)
	if rc := runLeakGateCmd([]string{"sh", "-c", "true"}, &out, &errb); rc != 0 {
		t.Fatalf("clean run: exit %d (%s)", rc, errb.String())
	}
	if names := entryNames(t, base); len(names) != 0 {
		t.Errorf("a normal leak-gate run must leave no yt.* dir or claim file, got %v", names)
	}
}

func TestSplitShardedShortPackages(t *testing.T) {
	regular, sharded := splitShardedShortPackages([]string{"./a", "./internal/callbroker", "./internal/cli", "./internal/cli/check", "./internal/cli/run", "./internal/config", "./internal/configmigrate", "./b", "./c"})
	wantSharded := []string{"./internal/callbroker", "./internal/cli", "./internal/cli/check", "./internal/cli/run", "./internal/config", "./internal/configmigrate"}
	if !reflect.DeepEqual(regular, []string{"./a", "./b", "./c"}) || !reflect.DeepEqual(sharded, wantSharded) {
		t.Fatalf("splitShardedShortPackages = (%v, %v)", regular, sharded)
	}
	regular, sharded = splitShardedShortPackages([]string{"./a"})
	if !reflect.DeepEqual(regular, []string{"./a"}) || sharded != nil {
		t.Fatalf("splitShardedShortPackages without sharded = (%v, %v)", regular, sharded)
	}
}

func TestBuildTestRunRegexChunks(t *testing.T) {
	if got := buildTestRunRegexChunks(nil, testRunRegexMaxBytes); got != nil {
		t.Fatalf("no names gave chunks %v", got)
	}
	names := []string{"TestA", "TestB.x", "TestC(1)", "ExampleD", "FuzzE"}
	chunks := buildTestRunRegexChunks(names, testRunRegexMaxBytes)
	if len(chunks) != 1 || chunks[0] != `^(TestA|TestB\.x|TestC\(1\)|ExampleD|FuzzE)$` {
		t.Fatalf("chunks = %q", chunks)
	}
	re := regexp.MustCompile(chunks[0])
	if re.MatchString("TestBxx") || !re.MatchString("TestB.x") || re.MatchString("TestAA") {
		t.Fatalf("chunk %q does not match names exactly", chunks[0])
	}

	var many []string
	for i := 0; i < 200; i++ {
		many = append(many, fmt.Sprintf("TestGenerated%03d", i))
	}
	const maxBytes = 300
	chunks = buildTestRunRegexChunks(many, maxBytes)
	if len(chunks) < 2 {
		t.Fatalf("200 names under %d bytes gave %d chunk(s)", maxBytes, len(chunks))
	}
	seen := map[string]int{}
	for _, chunk := range chunks {
		if len(chunk) > maxBytes {
			t.Fatalf("chunk is %d bytes, want <= %d: %q", len(chunk), maxBytes, chunk)
		}
		re := regexp.MustCompile(chunk)
		for _, name := range many {
			if re.MatchString(name) {
				seen[name]++
			}
		}
	}
	for _, name := range many {
		if seen[name] != 1 {
			t.Fatalf("%s matched %d chunks, want exactly 1", name, seen[name])
		}
	}
}

func TestIsGoTestShortCommand(t *testing.T) {
	for _, tc := range []struct {
		name    string
		command []string
		want    bool
	}{
		{"justfile test-fast", []string{"go", "test", "-mod=vendor", "-short", "-trimpath", "-timeout=3h"}, true},
		{"count is fine", []string{"go", "test", "-short", "-count=1"}, true},
		{"missing short", []string{"go", "test", "-count=1", "-timeout", "0"}, false},
		{"run override", []string{"go", "test", "-short", "-run=TestX"}, false},
		{"double-dash run override", []string{"go", "test", "--short", "--run", "TestX"}, false},
		{"list override", []string{"go", "test", "-short", "-list=.*"}, false},
		{"compile-only override", []string{"go", "test", "-short", "-c"}, false},
		{"bench override", []string{"go", "test", "-short", "-bench=."}, false},
		{"coverprofile is not -c", []string{"go", "test", "-short", "-coverprofile=c.out"}, true},
		{"not go test", []string{"go", "build", "-short"}, false},
		{"too short", []string{"go"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := isGoTestShortCommand(tc.command); got != tc.want {
				t.Fatalf("isGoTestShortCommand(%v) = %v, want %v", tc.command, got, tc.want)
			}
		})
	}
}

func TestRunShardedShortPackageExecutesAllTestsInPackageDir(t *testing.T) {
	var testFiles strings.Builder
	testFiles.WriteString("package pkg\n\nimport (\n\t\"os\"\n\t\"strings\"\n\t\"testing\"\n)\n")
	for i := 0; i < 6; i++ {
		fmt.Fprintf(&testFiles, "\nfunc TestRan%d(t *testing.T) {\n\tif err := os.WriteFile(\"ran%d\", nil, 0o644); err != nil {\n\t\tt.Fatal(err)\n\t}\n}\n", i, i)
	}
	testFiles.WriteString("\nfunc TestReadsTestdata(t *testing.T) {\n\tdata, err := os.ReadFile(\"testdata/hello.txt\")\n\tif err != nil {\n\t\tt.Fatal(err)\n\t}\n\tif strings.TrimSpace(string(data)) != \"hello\" {\n\t\tt.Fatalf(\"testdata = %q\", data)\n\t}\n}\n")
	files := map[string]string{
		"go.mod":                 "module example.com/shardfixture\n\ngo 1.22\n",
		"pkg/pkg.go":             "package pkg\n",
		"pkg/pkg_test.go":        testFiles.String(),
		"pkg/testdata/hello.txt": "hello\n",
	}
	t.Run("all-pass", func(t *testing.T) {
		root := writeDevgateFixture(t, files)
		var out, errb bytes.Buffer
		if rc := runShardedShortPackage(root, "./pkg", 2, "2m", true, &out, &errb); rc != 0 {
			t.Fatalf("rc = %d\nout:\n%s\nerr:\n%s", rc, out.String(), errb.String())
		}
		if !strings.Contains(out.String(), "devgate: sharding ./pkg across 2 shards (7 tests)") {
			t.Fatalf("missing shard header:\n%s", out.String())
		}
		for i := 0; i < 6; i++ {
			if _, err := os.Stat(filepath.Join(root, "pkg", fmt.Sprintf("ran%d", i))); err != nil {
				t.Fatalf("TestRan%d did not run in the package dir: %v\n%s", i, err, out.String())
			}
		}
		if strings.Count(out.String(), "ok  \t./pkg [shard ") != 2 {
			t.Fatalf("want two shard ok lines:\n%s", out.String())
		}
	})
	t.Run("failing-test", func(t *testing.T) {
		root := writeDevgateFixture(t, map[string]string{
			"go.mod":          "module example.com/shardfixture\n\ngo 1.22\n",
			"pkg/pkg.go":      "package pkg\n",
			"pkg/pkg_test.go": "package pkg\n\nimport \"testing\"\n\nfunc TestFails(t *testing.T) { t.Fatal(\"boom\") }\n",
		})
		var out, errb bytes.Buffer
		if rc := runShardedShortPackage(root, "./pkg", 2, "2m", false, &out, &errb); rc == 0 {
			t.Fatalf("failing test gave rc 0\nout:\n%s\nerr:\n%s", out.String(), errb.String())
		}
		if !strings.Contains(errb.String(), "FAIL\t./pkg [shard 1/1]") || !strings.Contains(errb.String(), "boom") {
			t.Fatalf("failure not reported with shard output:\n%s", errb.String())
		}
	})
}

// The affected pipeline end to end on real git history: changedPathNames reads the
// commit diff, and a production edit in one package selects that package and its importers.
func TestAffectedSelectsFromGitDiff(t *testing.T) {
	root := writeDevgateFixture(t, map[string]string{
		"go.mod":              "module example.com/fixture\n\ngo 1.22\n",
		"internal/cli/cli.go": "package cli\n",
		"cmd/tool/main.go":    "package main\nimport _ \"example.com/fixture/internal/cli\"\nfunc main() {}\n",
		"docs/readme.md":      "readme\n",
	})
	git := func(args ...string) {
		t.Helper()
		full := append([]string{"-C", root, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)
		if out, err := exec.Command("git", full...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("add", "-A")
	git("commit", "-q", "-m", "base")
	base := strings.TrimSpace(gitMust(t, root, "rev-parse", "HEAD"))
	if err := os.WriteFile(filepath.Join(root, "internal/cli/cli.go"), []byte("package cli\n\nvar X = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("commit", "-qam", "change cli")
	head := strings.TrimSpace(gitMust(t, root, "rev-parse", "HEAD"))
	paths, err := changedPathNames(root, base, head)
	if err != nil || !reflect.DeepEqual(paths, []string{"internal/cli/cli.go"}) {
		t.Fatalf("changedPathNames = (%v, %v), want ([internal/cli/cli.go], nil)", paths, err)
	}
	mode, pkgs, note := selectAffected(root, base, head, paths)
	if mode != "some" || note != "" || !reflect.DeepEqual(pkgs, []string{"./cmd/tool", "./internal/cli"}) {
		t.Fatalf("selectAffected = (%q, %v, %q), want (some, [./cmd/tool ./internal/cli], empty)", mode, pkgs, note)
	}
}

func gitMust(t *testing.T, root string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", root}, args...)...).Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return string(out)
}
