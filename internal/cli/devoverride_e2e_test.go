package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
	"github.com/mschulkind-oss/yolo-jail/internal/testutil"
)

// devLoop is one jail home driven through the production entrypoints: programsMain for the jail-side
// verb, GenerateAgentLaunchers for boot, and the generated launcher ~/.yolo/bin/launch/mybin executed
// as a separate process per invocation (one per simulated tab). The launcher's resolver call is the
// real `yolo internal dev-override-resolve`; the materialize step is a stub that writes the pack's
// build and logs each run, so a test can count materializations.
type devLoop struct {
	t            *testing.T
	home         string
	root         string
	fakeBin      string
	materializes string
	captures     string
}

func newDevLoop(t *testing.T) *devLoop {
	t.Helper()
	t.Cleanup(packload.OverrideSkewTolerance(false))
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	l := &devLoop{t: t, home: home, root: t.TempDir(), fakeBin: t.TempDir(),
		materializes: filepath.Join(t.TempDir(), "materialize.log"), captures: t.TempDir()}
	t.Setenv("HOME", home)
	t.Setenv("JAIL_HOME", home)
	t.Setenv("YOLO_PACK_ROOT", l.root)
	t.Setenv(entrypoint.CapturesDirEnv, l.captures)
	realYolo := filepath.Join(testutil.YoloBinaryDir(t), "yolo")
	stub := `#!/bin/bash
case "$1 $2" in
    "internal dev-override-resolve")
        exec ` + shquote.Quote(realYolo) + ` "$@"
        ;;
    "internal capture-materialize")
        case " $* " in *" --verify-installed "*) exit 0 ;; esac
        key=""
        for a in "$@"; do case "$a" in --key=*) key="${a#--key=}" ;; esac; done
        echo "$key" >> ` + shquote.Quote(l.materializes) + `
        mkdir -p "$HOME/.local/state/yolo/fork-keys"
        echo "$key" > "$HOME/.local/state/yolo/fork-keys/mybin"
        mkdir -p "$HOME/.local/bin"
        printf '#!/bin/sh\necho build-%s "$@"\n' "$key" > "$HOME/.local/bin/mybin"
        chmod 755 "$HOME/.local/bin/mybin"
        exit 0
        ;;
esac
exit 0
`
	if err := os.WriteFile(filepath.Join(l.fakeBin, "yolo"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	return l
}

// setPack makes the only selected pack name, which builds mybin from source with delivery key, and
// hands the host's fork decision for mybin to the boot through ForkBuildsEnv.
func (l *devLoop) setPack(name, key string) {
	l.t.Helper()
	entries, err := os.ReadDir(l.root)
	if err != nil {
		l.t.Fatal(err)
	}
	for _, en := range entries {
		if err := os.RemoveAll(filepath.Join(l.root, en.Name())); err != nil {
			l.t.Fatal(err)
		}
	}
	// The npm pack the source pack replaces is always selected, as in overrideJailWithSourceBin.
	write := func(dir, manifest string) {
		if err := os.MkdirAll(filepath.Join(l.root, dir), 0o755); err != nil {
			l.t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(l.root, dir, "pack.json"), []byte(manifest), 0o644); err != nil {
			l.t.Fatal(err)
		}
	}
	write("mybin", `{"name":"mybin","contributes":[{"kind":"program","bin":"mybin","via":"npm","package":"mybin-pkg"}]}`)
	write(name, fmt.Sprintf(`{"name":%q,"contributes":[{"kind":"program","bin":"mybin","via":"source",`+
		`"fork_of":"mybin","source":"git+https://example.invalid/mybin?ref=main","build":"make install",`+
		`"produces":[".local/bin/mybin"]}]}`, name))
	deliveries, err := json.Marshal(map[string]entrypoint.ForkDelivery{"mybin": {Key: key}})
	if err != nil {
		l.t.Fatal(err)
	}
	l.t.Setenv(entrypoint.ForkBuildsEnv, string(deliveries))
}

// regenerate is a jail boot's launcher generation, the production GenerateAgentLaunchers.
func (l *devLoop) regenerate() {
	l.t.Helper()
	if err := entrypoint.GenerateAgentLaunchers(entrypoint.JailEnvFromOS()); err != nil {
		l.t.Fatalf("GenerateAgentLaunchers: %v", err)
	}
}

// programs runs `yolo programs override <args>` through the production dispatcher.
func (l *devLoop) programs(args ...string) {
	l.t.Helper()
	var out, errw bytes.Buffer
	if rc := programsMain(append([]string{"override"}, args...), &out, &errw, false); rc != 0 {
		l.t.Fatalf("yolo programs override %v: rc=%d stderr=%q", args, rc, errw.String())
	}
}

// resolve asks the resolver through runInternal, the production `yolo internal` dispatcher, and returns
// the exit code. A valid answer's target is checked by the caller.
func (l *devLoop) resolve(owner string) (int, string) {
	l.t.Helper()
	var out, errw bytes.Buffer
	args := []string{"--bin=mybin", "--owner=" + owner, "--home=" + l.home, "--generated-bin-dir=" + filepath.Join(l.home, ".yolo", "bin")}
	return runDevOverrideResolve(args, &out, &errw), strings.TrimSpace(out.String())
}

type loopRun struct {
	stdout, stderr string
	exit           int
	materialized   int
}

// launch runs the generated launcher as one invocation in its own process, with env added to a clean
// environment. It reports how many materializations that invocation caused.
func (l *devLoop) launch(tab string, env ...string) loopRun {
	l.t.Helper()
	before := l.materializeCount()
	launcher := filepath.Join(l.home, ".yolo", "bin", "launch", "mybin")
	if _, err := os.Stat(launcher); err != nil {
		l.t.Fatalf("no generated launcher at %s: %v", launcher, err)
	}
	cmd := exec.Command(launcher, tab)
	cmd.Env = testtmp.ChildEnv(append([]string{
		"HOME=" + l.home,
		"JAIL_HOME=" + l.home,
		"PATH=" + l.fakeBin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"TMPDIR=" + l.t.TempDir(),
	}, env...))
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	run := loopRun{}
	if err := cmd.Run(); err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			l.t.Fatalf("run launcher: %v\nstderr:\n%s", err, stderr.String())
		}
		run.exit = ee.ExitCode()
	}
	run.stdout, run.stderr = stdout.String(), stderr.String()
	run.materialized = l.materializeCount() - before
	return run
}

func (l *devLoop) materializeCount() int {
	data, err := os.ReadFile(l.materializes)
	if errors.Is(err, fs.ErrNotExist) {
		return 0
	}
	if err != nil {
		l.t.Fatal(err)
	}
	return strings.Count(string(data), "\n")
}

// writeBuild puts an executable that names its version at path, as a developer's build does.
func (l *devLoop) writeBuild(path, version string) {
	l.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		l.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho "+version+" \"$@\"\n"), 0o755); err != nil {
		l.t.Fatal(err)
	}
	if err := os.Chmod(path, 0o755); err != nil {
		l.t.Fatal(err)
	}
}

func (l *devLoop) expect(what string, run loopRun, stdout string, materialized int) {
	l.t.Helper()
	if run.exit != 0 {
		l.t.Fatalf("%s: exit %d, stderr:\n%s", what, run.exit, run.stderr)
	}
	if run.stdout != stdout {
		l.t.Fatalf("%s: stdout %q, want %q (stderr %q)", what, run.stdout, stdout, run.stderr)
	}
	if run.materialized != materialized {
		l.t.Fatalf("%s: %d materializations, want %d", what, run.materialized, materialized)
	}
}

// TestDevOverrideEndToEndLoop drives the developer loop across two simulated tabs, an in-place rebuild, a
// jail restart with the same pack, a restart with a same-name replacement pack, and a clear. It runs with the
// developer's build at a workspace path, outside the generated bin directory.
func TestDevOverrideEndToEndLoop(t *testing.T) {
	{
		{
			l := newDevLoop(t)
			ws, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(ws, "workspace", "mybin")
			record := func() error {
				_, err := entrypoint.ReadDevOverrideFile(l.home, "mybin")
				return err
			}

			// 1. The initial launch materializes and runs the pack's build.
			l.setPack("mypack", "kA")
			l.regenerate()
			l.expect("initial launch", l.launch("tab-a"), "build-kA tab-a\n", 1)

			// 2. The developer builds v1 and sets the override; two tabs run v1 without materializing.
			l.writeBuild(target, "v1")
			l.programs("set", "mybin", target)
			if rc := runInternal([]string{"dev-override-resolve", "--bin=mybin", "--owner=mypack", "--home=" + l.home,
				"--generated-bin-dir=" + filepath.Join(l.home, ".yolo", "bin")}); rc != entrypoint.DevOverrideResolveValid {
				t.Fatalf("runInternal dev-override-resolve: rc=%d, want valid", rc)
			}
			l.expect("tab a runs v1", l.launch("tab-a"), "v1 tab-a\n", 0)
			l.expect("tab b runs v1", l.launch("tab-b"), "v1 tab-b\n", 0)

			// 3. The developer rebuilds v2 in place; the next invocation in either tab runs v2.
			l.writeBuild(target, "v2")
			l.expect("tab a runs v2", l.launch("tab-a"), "v2 tab-a\n", 0)
			l.expect("tab b runs v2", l.launch("tab-b"), "v2 tab-b\n", 0)

			// 4. A jail restart with the same pack keeps the override and does not clobber v2.
			l.regenerate()
			run := l.launch("boot", "YOLO_INSTALL_ONLY=1")
			if run.exit != 0 || run.materialized != 0 || !strings.Contains(run.stderr, "yolo programs override clear mybin") {
				t.Fatalf("install-only restart: exit %d, %d materializations, stderr %q", run.exit, run.materialized, run.stderr)
			}
			run = l.launch("boot", "YOLO_PACK_UPDATE=1", "YOLO_INSTALL_ONLY=1")
			if run.exit != 0 || run.materialized != 0 || !strings.Contains(run.stderr, "yolo programs override clear mybin") {
				t.Fatalf("update+install-only restart: exit %d, %d materializations, stderr %q", run.exit, run.materialized, run.stderr)
			}
			if err := record(); err != nil {
				t.Fatalf("same-pack restart lost the override: %v", err)
			}
			l.expect("tab a after restart", l.launch("tab-a"), "v2 tab-a\n", 0)

			// 5. A replacement pack B declares the same source-built mybin: the boot prunes A's override and
			// delivers B's build.
			l.setPack("packB", "kB")
			l.regenerate()
			if err := record(); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("pack A's override survived replacement by pack B: %v", err)
			}
			if rc, _ := l.resolve("packB"); rc != entrypoint.DevOverrideResolveAbsent {
				t.Fatalf("resolver for pack B: rc=%d, want absent", rc)
			}
			l.expect("replacement pack runs its build", l.launch("tab-a"), "build-kB tab-a\n", 1)

			// 6. clear restores the pack build on the next invocation, idempotently.
			l.programs("clear", "mybin")
			l.programs("clear", "mybin")
			l.expect("after clear", l.launch("tab-a"), "build-kB tab-a\n", 0)
		}
	}
}
