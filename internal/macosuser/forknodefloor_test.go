package macosuser

// forknodefloor_test.go pins FP-D26 (docs/reference/forked-programs-as-packs.md): on a Mac fork
// build, honor the resolved program's node_floor before the build line by installing node@<floor>
// via mise into a sibling mise/ directory outside home/ whenever the darwin floor's Node does not
// already satisfy it, prepending its bin ahead of the darwin floor on PATH, and failing before the
// build line if mise cannot satisfy it.

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

func TestBuildForkBuildPlanWithNodeFloorUsesSiblingMiseDir(t *testing.T) {
	opts := testForkBuildOptions()
	opts.NodeFloor = "25"
	plan := BuildForkBuildPlan(opts)
	if plan.NodeFloor != "25" {
		t.Fatalf("plan.NodeFloor = %q, want 25", plan.NodeFloor)
	}
	wantMise := ForkBuildMiseDir(plan.StagingRoot)
	if plan.MiseDir != wantMise {
		t.Fatalf("plan.MiseDir = %q, want %q", plan.MiseDir, wantMise)
	}
	if problems := ForkBuildPlanInvariants(plan); len(problems) > 0 {
		t.Fatalf("ForkBuildPlanInvariants rejected valid node_floor plan:\n%s", strings.Join(problems, "\n"))
	}
	var dry bytes.Buffer
	PrintForkBuildPlan(&dry, plan, nil)
	if !strings.Contains(dry.String(), "node_floor:  >=25 (mise "+wantMise+")") {
		t.Errorf("PrintForkBuildPlan omitted node_floor line:\n%s", dry.String())
	}

	// Each invariant violation must be caught.
	cases := []struct {
		name string
		mut  func(*ForkBuildPlan)
		want string
	}{
		{"mise inside home", func(p *ForkBuildPlan) { p.MiseDir = filepath.Join(p.StagingHome, "mise") },
			"is not a sibling of the staging home"},
		{"mise inside out", func(p *ForkBuildPlan) { p.MiseDir = filepath.Join(p.OutDir, "mise") },
			"is not a sibling of the staging home"},
		{"mise outside staging root", func(p *ForkBuildPlan) { p.MiseDir = "/tmp/mise" },
			"is not a sibling of the staging home"},
		{"invalid node_floor", func(p *ForkBuildPlan) { p.NodeFloor = ">=25" },
			"is not a comparable version"},
		{"driver without node_floor step", func(p *ForkBuildPlan) {
			p.DriverArgv = ForkBuildDriverArgv(p.RunAs, p.StagedYolo, p.StagingHome, p.OutDir, p.SrcDir,
				p.ToolchainFile, "", p.Build, p.ProfilePath, p.EnvFile, p.DarwinPathPrefix)
		}, "does not run the fork's build line"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := BuildForkBuildPlan(opts)
			tc.mut(&p)
			if problems := ForkBuildPlanInvariants(p); !anyContains(problems, tc.want) {
				t.Errorf("ForkBuildPlanInvariants did not report %q; got:\n%s", tc.want, strings.Join(problems, "\n"))
			}
		})
	}
}

func TestBuildForkBuildPlanWithoutNodeFloorLeavesMiseDirEmpty(t *testing.T) {
	opts := testForkBuildOptions()
	plan := BuildForkBuildPlan(opts)
	if plan.NodeFloor != "" || plan.MiseDir != "" {
		t.Fatalf("unexpected NodeFloor=%q MiseDir=%q when no node_floor is declared", plan.NodeFloor, plan.MiseDir)
	}
	got := ForkBuildScriptWithNodeFloor(plan.SrcDir, plan.ToolchainFile, "yolo test", plan.Build, plan.StagedYolo, "", "")
	want := ForkBuildScript(plan.SrcDir, plan.ToolchainFile, "yolo test", plan.Build)
	if got != want {
		t.Errorf("empty nodeFloor altered ForkBuildScript:\ngot:  %q\nwant: %q", got, want)
	}
}

func writeExecScript(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
}

// TestForkBuildScriptSkipsMiseWhenDarwinFloorSatisfiesNodeFloor executes the real generated script
// when node-floor-satisfied already passes on the darwin floor: mise is never called, the sibling
// mise dir is never created, and the build line runs with the original PATH.
func TestForkBuildScriptSkipsMiseWhenDarwinFloorSatisfiesNodeFloor(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	src := filepath.Join(root, "src")
	miseDir := filepath.Join(root, "mise")
	toolchain := filepath.Join(root, "toolchain")
	floorBin := filepath.Join(root, "floor", "bin")
	marker := filepath.Join(root, "built")
	miseCalled := filepath.Join(root, "mise-called")
	for _, d := range []string{home, src, floorBin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	stagedYolo := filepath.Join(root, "staged-yolo")
	writeExecScript(t, stagedYolo, `
if [ "$1" = "internal" ] && [ "$2" = "node-floor-satisfied" ] && [ "$3" = "22.19" ]; then
  exit 0
fi
exit 2
`)
	writeExecScript(t, filepath.Join(floorBin, "mise"), `
touch `+shQuote(miseCalled)+`
exit 99
`)
	writeExecScript(t, filepath.Join(floorBin, "node"), `echo "v24.0.0"`)

	script := ForkBuildScriptWithNodeFloor(src, toolchain, "yolo test",
		`node --version > `+shQuote(marker), stagedYolo, miseDir, "22.19")
	cmd := exec.Command("/bin/bash", "-c", script)
	cmd.Env = testtmp.ChildEnv([]string{"HOME=" + home, "PATH=" + floorBin + ":/usr/bin:/bin"})
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("script failed: %v\n%s", err, out)
	}
	if _, err := os.Stat(miseCalled); err == nil {
		t.Fatal("mise was invoked even though the darwin floor satisfied node_floor")
	}
	if _, err := os.Stat(miseDir); err == nil {
		t.Fatal("sibling mise dir was created even though the darwin floor satisfied node_floor")
	}
	got, err := os.ReadFile(marker)
	if err != nil || strings.TrimSpace(string(got)) != "v24.0.0" {
		t.Fatalf("build line output = %q (%v), want v24.0.0", got, err)
	}
}

// TestForkBuildScriptInstallsUnmetNodeFloorIntoSiblingMiseDirAndPrependsPath executes the real
// generated script when the darwin floor does not satisfy node_floor: mise installs node@25 with
// all four MISE_*_DIR variables under <stagingRoot>/mise (never home/), prepends its bin ahead of
// the darwin floor on PATH, and the build line runs on the installed Node.
func TestForkBuildScriptInstallsUnmetNodeFloorIntoSiblingMiseDirAndPrependsPath(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	src := filepath.Join(root, "src")
	miseDir := filepath.Join(root, "mise")
	toolchain := filepath.Join(root, "toolchain")
	floorBin := filepath.Join(root, "floor", "bin")
	marker := filepath.Join(root, "built")
	envLog := filepath.Join(root, "mise-env.log")
	for _, d := range []string{home, src, floorBin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Fake stagedYolo: satisfied only once $MISE_DATA_DIR/installs/node/25.1.0/bin/node exists.
	stagedYolo := filepath.Join(root, "staged-yolo")
	writeExecScript(t, stagedYolo, `
if [ "$1" = "internal" ] && [ "$2" = "node-floor-satisfied" ] && [ "$3" = "25" ]; then
  if [ -n "$MISE_DATA_DIR" ] && [ -x "$MISE_DATA_DIR/installs/node/25.1.0/bin/node" ]; then
    exit 0
  fi
  exit 1
fi
exit 2
`)
	// Fake darwin floor node (too old) and mise (installs node 25.1.0 into $MISE_DATA_DIR).
	writeExecScript(t, filepath.Join(floorBin, "node"), `echo "v24.0.0"`)
	writeExecScript(t, filepath.Join(floorBin, "mise"), `
printf 'DATA=%s\nCACHE=%s\nSTATE=%s\nCONFIG=%s\n' "$MISE_DATA_DIR" "$MISE_CACHE_DIR" "$MISE_STATE_DIR" "$MISE_CONFIG_DIR" >> `+shQuote(envLog)+`
if [ "$1" = "install" ] && [ "$2" = "node@25" ]; then
  dir="$MISE_DATA_DIR/installs/node/25.1.0/bin"
  /bin/mkdir -p "$dir"
  printf '#!/bin/sh\necho "v25.1.0"\n' > "$dir/node"
  chmod 0755 "$dir/node"
  exit 0
fi
if [ "$1" = "where" ] && [ "$2" = "node@25" ]; then
  printf '%s\n' "$MISE_DATA_DIR/installs/node/25.1.0"
  exit 0
fi
exit 2
`)

	script := ForkBuildScriptWithNodeFloor(src, toolchain, "yolo test",
		`printf '%s\n%s\n' "$(command -v node)" "$(node --version)" > `+shQuote(marker),
		stagedYolo, miseDir, "25")
	cmd := exec.Command("/bin/bash", "-c", script)
	cmd.Env = testtmp.ChildEnv([]string{"HOME=" + home, "PATH=" + floorBin + ":/usr/bin:/bin"})
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("script failed: %v\n%s", err, out)
	}
	got, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("build line did not write marker: %v", err)
	}
	wantNode := filepath.Join(miseDir, "data", "installs", "node", "25.1.0", "bin", "node")
	lines := strings.Split(strings.TrimSpace(string(got)), "\n")
	if len(lines) != 2 || lines[0] != wantNode || lines[1] != "v25.1.0" {
		t.Fatalf("build line saw node %q, want [%q, \"v25.1.0\"]", lines, wantNode)
	}
	envBytes, err := os.ReadFile(envLog)
	if err != nil {
		t.Fatalf("mise did not log env: %v", err)
	}
	for _, want := range []string{
		"DATA=" + filepath.Join(miseDir, "data"),
		"CACHE=" + filepath.Join(miseDir, "cache"),
		"STATE=" + filepath.Join(miseDir, "state"),
		"CONFIG=" + filepath.Join(miseDir, "config"),
	} {
		if !strings.Contains(string(envBytes), want) {
			t.Errorf("mise env missing %q:\n%s", want, envBytes)
		}
	}
	// Nothing was written inside home/.
	homeEntries, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(homeEntries) != 0 {
		t.Errorf("mise wrote inside staging home (%v); must stay in sibling %s", homeEntries, miseDir)
	}
}

// TestForkBuildScriptFailsBeforeBuildLineWhenMiseInstallFails verifies FP-D26's failure mode: when
// mise cannot install the required node_floor, the script fails before running the build line while
// still having written the toolchain record.
func TestForkBuildScriptFailsBeforeBuildLineWhenMiseInstallFails(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	src := filepath.Join(root, "src")
	miseDir := filepath.Join(root, "mise")
	toolchain := filepath.Join(root, "toolchain")
	floorBin := filepath.Join(root, "floor", "bin")
	buildRan := filepath.Join(root, "build-ran")
	for _, d := range []string{home, src, floorBin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	stagedYolo := filepath.Join(root, "staged-yolo")
	writeExecScript(t, stagedYolo, `exit 1`)
	writeExecScript(t, filepath.Join(floorBin, "mise"), `echo "network offline" >&2; exit 1`)

	script := ForkBuildScriptWithNodeFloor(src, toolchain, "yolo test",
		`touch `+shQuote(buildRan), stagedYolo, miseDir, "25")
	cmd := exec.Command("/bin/bash", "-c", script)
	cmd.Env = testtmp.ChildEnv([]string{"HOME=" + home, "PATH=" + floorBin + ":/usr/bin:/bin"})
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected failure when mise install fails; output:\n%s", out)
	}
	if !strings.Contains(string(out), "fork build requires Node >=25") {
		t.Errorf("stderr did not name the unmet node_floor:\n%s", out)
	}
	if _, err := os.Stat(buildRan); err == nil {
		t.Fatal("build line ran after mise install failed")
	}
	if _, err := os.Stat(toolchain); err != nil {
		t.Errorf("toolchain record was not written before the node_floor step: %v", err)
	}
}
