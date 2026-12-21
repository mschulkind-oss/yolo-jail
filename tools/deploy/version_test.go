package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestStampLabelNamesAnEmptyStamp pins the fallback the deploy output prints when git has no
// version to give, so the "Installed" line never shows an empty parenthesis.
func TestStampLabelNamesAnEmptyStamp(t *testing.T) {
	if got := stampLabel(""); got != "unknown" {
		t.Fatalf("stampLabel(\"\") = %q, want unknown", got)
	}
	if got := stampLabel("v0.23.0-8-gf8254317f"); got != "v0.23.0-8-gf8254317f" {
		t.Fatalf("stampLabel kept %q as %q", "v0.23.0-8-gf8254317f", got)
	}
}

// TestSourceVersionIsTheStampTheLauncherCarries pins the version the deploy output names to
// the git describe bundleCommand stamps into the launcher: a tagged checkout reads as
// `<tag>-<commits>-g<sha>`, the same string `yolo --version` reports for that build.
func TestSourceVersionIsTheStampTheLauncherCarries(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(gitCleanEnv(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q")
	run("commit", "-q", "--allow-empty", "-m", "root")
	run("tag", "v0.23.0")
	run("commit", "-q", "--allow-empty", "-m", "next")
	sha := run("rev-parse", "--short=12", "HEAD")

	got := sourceVersion(repo)
	want := "v0.23.0-1-g" + sha
	if got != want {
		t.Fatalf("sourceVersion = %q, want %q", got, want)
	}
}

// captureStdout runs fn and returns what it printed to os.Stdout, the boundary the deploy
// commands report through.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = old }()
	fn()
	w.Close()
	os.Stdout = old
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// initTaggedCheckout makes a git checkout with a scripts/dev-wrapper.sh and one tagged
// commit beyond the tag, and returns its path and the version its build will carry.
func initTaggedCheckout(t *testing.T, repo string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(repo, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "scripts", "dev-wrapper.sh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(gitCleanEnv(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("add", "scripts/dev-wrapper.sh")
	git("commit", "-q", "-m", "root")
	git("tag", "v0.23.0")
	git("commit", "-q", "--allow-empty", "-m", "next")
	return "v0.23.0-1-g" + git("rev-parse", "--short=12", "HEAD")
}

// TestDeployDevNamesTheCheckoutVersion pins the version on the `just deploy-dev` output: the
// checkout's git describe, the same string the bundle it builds is stamped with.
func TestDeployDevNamesTheCheckoutVersion(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	want := initTaggedCheckout(t, repo)
	gobin := filepath.Join(tmp, "bin")
	if err := os.MkdirAll(gobin, 0o755); err != nil {
		t.Fatal(err)
	}
	var err error
	out := captureStdout(t, func() {
		_, err = slotDeployDev(repo, gobin, "yolo")
	})
	if err != nil {
		t.Fatalf("slotDeployDev: %v\n%s", err, out)
	}
	if !strings.Contains(out, "(checkout "+want+")") {
		t.Fatalf("deploy-dev output does not name checkout %s:\n%s", want, out)
	}
}

// TestUndeployDevLinkNamesTheCheckoutVersion runs scripts/undeploy.sh --dry-run on a dev link to
// this checkout's wrapper and pins the removal line to the checkout's version. The wrapper is
// never run (that would build a bundle), so the version comes from git alone.
func TestUndeployDevLinkNamesTheCheckoutVersion(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not installed")
	}
	repo, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	repoReal, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := sourceStamps(repoReal)
	if want == "" {
		t.Skip("checkout has no git describe")
	}
	tmp := t.TempDir()
	gobin := filepath.Join(tmp, "bin")
	if err := os.MkdirAll(gobin, 0o755); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(gobin, "yolo")
	wrapper := filepath.Join(repoReal, "scripts", "dev-wrapper.sh")
	if err := os.Symlink(wrapper, bin); err != nil {
		t.Fatal(err)
	}
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if k == "YOLO_VERSION" || k == "GOBIN" || k == "HOME" {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "GOBIN="+gobin, "HOME="+tmp)
	cmd := exec.Command("sh", filepath.Join(repoReal, "scripts", "undeploy.sh"), "--dry-run")
	cmd.Dir = repoReal
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("undeploy.sh --dry-run: %v\n%s", err, out)
	}
	line := "Removing the dev launcher link " + bin + " (-> " + wrapper + ", checkout " + want + ")"
	if !strings.Contains(string(out), line) {
		t.Fatalf("undeploy output lacks %q:\n%s", line, out)
	}
}

// TestReportInstalledNamesTheIncomingVersion pins the "Installed" line the install step prints
// after writing the launcher: it names the path and the version being installed.
func TestReportInstalledNamesTheIncomingVersion(t *testing.T) {
	out := captureStdout(t, func() {
		reportInstalled("/home/matt/.local/bin/yolo", "v0.23.0-8-gf8254317f")
	})
	want := "Installed /home/matt/.local/bin/yolo (v0.23.0-8-gf8254317f)\n"
	if out != want {
		t.Fatalf("Installed line = %q, want %q", out, want)
	}
}

// TestReportReplacedNamesTheIncomingVersion pins the "Replaced" line a deploy prints: it names
// the launcher it replaced and the version it is replaced with.
func TestReportReplacedNamesTheIncomingVersion(t *testing.T) {
	out := captureStdout(t, func() {
		reportReplaced("the deployed yolo launcher v0.22.0-314-gaf3e17fa7940", "v0.23.0-8-gf8254317f")
	})
	want := "Replaced the deployed yolo launcher v0.22.0-314-gaf3e17fa7940 with v0.23.0-8-gf8254317f.\n"
	if out != want {
		t.Fatalf("Replaced line = %q, want %q", out, want)
	}
}

// stubInstallBundle swaps the install step for one that writes nothing and reports the slot it
// would have installed, so slotDeploy's own output runs for real without a nix bundle build.
func stubInstallBundle(t *testing.T) {
	t.Helper()
	old := installBundle
	installBundle = func(opts bundleOpts) (string, error) {
		return filepath.Join(opts.gobin, opts.name), nil
	}
	t.Cleanup(func() { installBundle = old })
}

// TestSlotDeployPrintsTheIncomingVersionOnInstall runs the production slotDeploy into an empty
// slot and pins the "Installed" line to the version the checkout's build carries.
func TestSlotDeployPrintsTheIncomingVersionOnInstall(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	stubInstallBundle(t)
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	want := initTaggedCheckout(t, repo)
	gobin := filepath.Join(tmp, "bin")
	if err := os.MkdirAll(gobin, 0o755); err != nil {
		t.Fatal(err)
	}
	slot := filepath.Join(gobin, "yolo")
	var err error
	out := captureStdout(t, func() {
		_, err = slotDeploy(repo, tmp, gobin, "yolo")
	})
	if err != nil {
		t.Fatalf("slotDeploy: %v\n%s", err, out)
	}
	wantLine := "Installed " + slot + " (" + want + ")\n"
	if !strings.Contains(out, wantLine) {
		t.Fatalf("deploy output lacks %q:\n%s", wantLine, out)
	}
}

// TestSlotDeployPrintsTheIncomingVersionOnReplace runs the production slotDeploy over an existing
// dev launcher and pins the replacement line to the incoming version, not the launcher replaced.
func TestSlotDeployPrintsTheIncomingVersionOnReplace(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	stubInstallBundle(t)
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	want := initTaggedCheckout(t, repo)
	repoReal, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	gobin := filepath.Join(tmp, "bin")
	if err := os.MkdirAll(gobin, 0o755); err != nil {
		t.Fatal(err)
	}
	slot := filepath.Join(gobin, "yolo")
	if err := os.Symlink(filepath.Join(repoReal, "scripts", devWrapper), slot); err != nil {
		t.Fatal(err)
	}
	out := captureStdout(t, func() {
		_, err = slotDeploy(repo, tmp, gobin, "yolo")
	})
	if err != nil {
		t.Fatalf("slotDeploy: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Installed "+slot+" ("+want+")\n") {
		t.Fatalf("deploy output lacks the Installed line with %s:\n%s", want, out)
	}
	if !strings.Contains(out, "Switched yolo from the dev launcher to a deployed one ("+want+")") {
		t.Fatalf("deploy output lacks the replacement line with %s:\n%s", want, out)
	}
}

// buildStandInDeployedLauncher builds a tiny program at the yolo main package path that answers
// `--version --full` the way a deployed launcher does, so slot.go classifies it as deployed.
func buildStandInDeployedLauncher(t *testing.T, slot, stamp string) {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	mod := t.TempDir()
	if err := os.WriteFile(filepath.Join(mod, "go.mod"), []byte("module github.com/mschulkind-oss/yolo-jail\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"build kind: installed\")\n\tfmt.Println(\"build stamp: " + stamp + "\")\n}\n"
	if err := os.MkdirAll(filepath.Join(mod, "cmd", "yolo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mod, "cmd", "yolo", "main.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-o", slot, "./cmd/yolo")
	cmd.Dir = mod
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build stand-in launcher: %v\n%s", err, out)
	}
}

// TestSlotDeployPrintsTheIncomingVersionOnReplacingADeployedLauncher runs the production slotDeploy
// over a deployed launcher and pins the "Replaced" line: it names the launcher replaced and the
// checkout version that replaces it.
func TestSlotDeployPrintsTheIncomingVersionOnReplacingADeployedLauncher(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	stubInstallBundle(t)
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	want := initTaggedCheckout(t, repo)
	gobin := filepath.Join(tmp, "bin")
	if err := os.MkdirAll(gobin, 0o755); err != nil {
		t.Fatal(err)
	}
	slot := filepath.Join(gobin, "yolo")
	const old = "v0.22.0-314-gaf3e17fa7940"
	buildStandInDeployedLauncher(t, slot, old)
	var err error
	out := captureStdout(t, func() {
		_, err = slotDeploy(repo, tmp, gobin, "yolo")
	})
	if err != nil {
		t.Fatalf("slotDeploy: %v\n%s", err, out)
	}
	wantLine := "Replaced the deployed yolo launcher " + old + " with " + want + ".\n"
	if !strings.Contains(out, wantLine) {
		t.Fatalf("deploy output lacks %q:\n%s", wantLine, out)
	}
}
