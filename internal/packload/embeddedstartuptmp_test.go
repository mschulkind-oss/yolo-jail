package packload

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// startupTmpHelperEnv marks the fresh test-binary process TestLookupsAfterPerTestTMPDIRRemovalStayOutsideIt
// runs, so TestStartupTMPDIRHelperProcess is the only test it executes.
const startupTmpHelperEnv = "YOLO_TEST_STARTUP_TMP_HELPER"

// A test that points TMPDIR at its own t.TempDir() must not move the shared test base into that
// dir: t.TempDir cleanup removes it, and the process-cached embedded packs would go with it.
func TestTestSharedCacheBaseIgnoresPerTestTMPDIR(t *testing.T) {
	before := testSharedCacheBase()
	if before != filepath.Join(processStartTempDir, TestSharedCachePrefix+strconv.Itoa(os.Geteuid())) {
		t.Fatalf("testSharedCacheBase() = %s, not under the process-startup temp dir %s", before, processStartTempDir)
	}
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	if got := testSharedCacheBase(); got != before {
		t.Errorf("testSharedCacheBase() moved with TMPDIR: %s -> %s", before, got)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if got := testSharedCacheBase(); strings.HasPrefix(got, dir) {
		t.Errorf("testSharedCacheBase() = %s points into the removed per-test dir %s", got, dir)
	}
}

// TestLookupsAfterPerTestTMPDIRRemovalStayOutsideIt runs a fresh copy of this test binary, outside
// cmd/go's $WORK, so it takes the shared test base (the sharded-binary fallback). Its startup TMPDIR
// is a scratch dir; the child points TMPDIR at its own per-test dir, loads the packs, removes that
// dir, and checks that later lookups do not point into it.
// MUTATION: resolve testSharedCacheBase from live os.TempDir() again and the child's first load lands
// in the per-test dir, so this fails.
func TestLookupsAfterPerTestTMPDIRRemovalStayOutsideIt(t *testing.T) {
	if os.Getenv(startupTmpHelperEnv) != "" {
		t.Skip("the helper's own run")
	}
	scratch, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(scratch, "bin", "packload.test")
	copyStartupTmpBinary(t, exe, bin)
	startTmp := filepath.Join(scratch, "startup")
	if err := os.Mkdir(startTmp, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "-test.run=^TestStartupTMPDIRHelperProcess$", "-test.count=1")
	cmd.Env = append(os.Environ(), "TMPDIR="+startTmp, startupTmpHelperEnv+"=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("helper process: %v\n%s", err, out)
	}
	shared := filepath.Join(startTmp, TestSharedCachePrefix+strconv.Itoa(os.Geteuid()))
	if !strings.Contains(string(out), "ROOT="+shared+string(filepath.Separator)) {
		t.Fatalf("helper did not load from the startup shared base %s:\n%s", shared, out)
	}
	if !strings.Contains(string(out), "LATE-ROOT="+shared+string(filepath.Separator)) {
		t.Fatalf("a lookup after the per-test dir was removed did not stay in the startup shared base %s:\n%s", shared, out)
	}
	if !strings.Contains(string(out), "LATE-OK") {
		t.Fatalf("helper did not finish its post-removal lookups:\n%s", out)
	}
}

// TestStartupTMPDIRHelperProcess is TestLookupsAfterPerTestTMPDIRRemovalStayOutsideIt's child. Its
// startup TMPDIR (the shared base's parent) is snapshotted before TMPDIR is pointed at perTest.
func TestStartupTMPDIRHelperProcess(t *testing.T) {
	if os.Getenv(startupTmpHelperEnv) == "" {
		t.Skip("only runs as a helper process")
	}
	perTest := t.TempDir()
	t.Setenv("TMPDIR", perTest)
	if len(Embedded()) == 0 {
		t.Fatalf("Embedded() is empty: %v", EmbeddedProblems())
	}
	root, fallback := EmbeddedLocation()
	if fallback || root == "" {
		t.Fatalf("the helper did not load the shared base: root=%q fallback=%v", root, fallback)
	}
	os.Stdout.WriteString("ROOT=" + root + "\n")

	if err := os.RemoveAll(perTest); err != nil {
		t.Fatal(err)
	}
	ReleaseEmbedded()
	packs := Embedded()
	if len(packs) == 0 {
		t.Fatalf("Embedded() is empty after removal: %v", EmbeddedProblems())
	}
	late, fallback := EmbeddedLocation()
	if fallback || strings.HasPrefix(late, perTest) {
		t.Fatalf("a lookup after the per-test dir was removed loaded %s (fallback=%v)", late, fallback)
	}
	for _, p := range packs {
		if strings.HasPrefix(p.Root, perTest) {
			t.Fatalf("pack %s still points into the removed per-test dir: %s", p.Name, p.Root)
		}
		if _, err := os.Stat(p.Root); err != nil {
			t.Fatalf("pack %s root %s unreadable after removal: %v", p.Name, p.Root, err)
		}
	}
	os.Stdout.WriteString("LATE-ROOT=" + late + "\nLATE-OK\n")
}

func copyStartupTmpBinary(t *testing.T, src, dst string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}
