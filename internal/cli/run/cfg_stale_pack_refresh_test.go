package run

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/testsupport"
)

// cfg_stale_pack_refresh_test.go pins the config gate's refresh: a host launch whose cached fetched
// pack fails validation refreshes it once and validates again, so a pack an upstream fix already
// repaired no longer blocks the launch. Each test uses a real git repository and a real fetch.

// commitGitPackFile replaces the pack's manifest in repo and commits it.
func commitGitPackFile(t *testing.T, repo, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repo, "pack.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-qm", "manifest"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(testsupport.HermeticGitEnv(packsrc.CleanGitEnv(os.Environ())), "GIT_AUTHOR_NAME=t",
			"GIT_AUTHOR_EMAIL=t@e", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@e")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

// retiredFollowManifest is a pack manifest the current yolo refuses: `follow` is retired.
const retiredFollowManifest = `{"name":"gp","contributes":[{"kind":"program","bin":"gp-cli","via":"npm","package":"gp@1","follow":"main"}]}`

// staleGitPackUserConfig selects the git pack and names it in an allow table, so the gate's
// readable-scope check resolves the selected pack and reports an unloadable one as a refusal.
// The allow table is user-scoped because a workspace may not set it.
func staleGitPackUserConfig(t *testing.T, home, repo string) {
	t.Helper()
	dir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"packs": [{"name": "gp", "source": "git+file://` + repo + `?ref=main"}], "allow": {"gp": {}}}`
	if err := os.WriteFile(filepath.Join(dir, "config.jsonc"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestStaleFetchedPackSelfHeals: the cached copy of a fetched pack carries a retired field, and the
// upstream has since fixed it. The launch refreshes the pack and validates the new manifest.
func TestStaleFetchedPackSelfHeals(t *testing.T) {
	home := hostRefreshEnv(t)
	repo := refreshGitRepo(t)
	commitGitPackFile(t, repo, retiredFollowManifest)
	staleGitPackUserConfig(t, home, repo)
	ws := t.TempDir()

	// The cache holds the broken commit: fetch it now, as an earlier launch did.
	RefreshConfiguredPacks(func(string) {}, func(string) {})
	commitGitPackFile(t, repo, `{"name":"gp"}`)

	var stderr bytes.Buffer
	perfPath := filepath.Join(t.TempDir(), "perf.log")
	o := hostRunOptions(ws, &stderr)
	o.Perf = perf.New(nil, perf.FileSink(perfPath, "test", &stderr, time.Now()))
	if _, ok := o.loadAndValidateConfig(); !ok {
		t.Fatalf("the stale fetched pack was not refreshed and revalidated:\n%s", stderr.String())
	}
	if !o.packsRefreshed {
		t.Errorf("the config gate did not record its refresh")
	}
	// A subsequent refreshPacks call in the same launch must be a no-op so the launch
	// never emits a second launch.refresh_configured_packs span.
	o.refreshPacks()
	perfData, err := os.ReadFile(perfPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"start  ", "end    "} {
		if n := strings.Count(string(perfData), kind+"launch.refresh_configured_packs"); n != 1 {
			t.Fatalf("refresh phase %q: count=%d, want 1\n%s", kind, n, perfData)
		}
	}
}

// TestStaleFetchedPackUnchangedRemoteFailsClosed: the upstream still has the broken manifest, so the
// refresh moves nothing and the launch refuses as it did before.
func TestStaleFetchedPackUnchangedRemoteFailsClosed(t *testing.T) {
	home := hostRefreshEnv(t)
	repo := refreshGitRepo(t)
	commitGitPackFile(t, repo, retiredFollowManifest)
	staleGitPackUserConfig(t, home, repo)
	ws := t.TempDir()

	RefreshConfiguredPacks(func(string) {}, func(string) {})

	var stderr bytes.Buffer
	o := hostRunOptions(ws, &stderr)
	if _, ok := o.loadAndValidateConfig(); ok {
		t.Fatalf("a broken pack whose remote did not change launched:\n%s", stderr.String())
	}
	if !strings.Contains(stderr.String(), "Invalid jail config") {
		t.Errorf("the refusal did not name the invalid config:\n%s", stderr.String())
	}
}

// TestStaleFetchedPackGuardrails: an in-jail launch, a dry run, and a config typo that names no
// fetched pack never refresh. The refresh is not reached, so nothing is fetched.
func TestStaleFetchedPackGuardrails(t *testing.T) {
	home := hostRefreshEnv(t)
	repo := refreshGitRepo(t)
	writeUserPacks(t, home, `[{"name": "gp", "source": "git+file://`+repo+`?ref=main"}]`)
	ws := t.TempDir()
	mirrors := filepath.Join(paths.PacksDir(), "mirrors")

	t.Setenv("YOLO_VERSION", "0.0.0-test")
	var stderr bytes.Buffer
	io := hostRunOptions(ws, &stderr)
	if _, ok := io.loadAndValidateConfig(); !ok {
		t.Fatalf("in-jail control launch refused:\n%s", stderr.String())
	}
	if _, err := os.Stat(mirrors); err == nil {
		t.Fatalf("an in-jail launch fetched into %s", mirrors)
	}
	t.Setenv("YOLO_VERSION", "")

	dry := hostRunOptions(ws, &stderr)
	dry.DryRun = true
	if dry.fetchedPackRefreshMayHelp(configCheck{errors: []string{"gp: pack.json broken"}}) {
		t.Errorf("a dry run may refresh")
	}

	sealed := hostRunOptions(ws, &stderr)
	sealed.Sealed = true
	sealed.OnlyPacks = []string{"gp"}
	if sealed.fetchedPackRefreshMayHelp(configCheck{errors: []string{"gp: pack.json broken"}}) {
		t.Errorf("a narrowed sealed build may refresh")
	}

	if fetchedPackFailureLikely([]string{"unknown key foo in config"}, nil, nil) {
		t.Errorf("a config typo that names no fetched pack was judged a pack failure")
	}
}
