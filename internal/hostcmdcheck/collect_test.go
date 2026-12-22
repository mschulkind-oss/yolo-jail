package hostcmdcheck

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholegrant"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// envOf is a Getenv over a fixed map: an unset key reads "".
func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

// noStat reports every path absent, so no cgroup socket is seen.
func noStat(string) (fs.FileInfo, error) { return nil, fs.ErrNotExist }

func TestHostOSForFallback(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		goos string
		want string
	}{
		{"explicit wins over everything", map[string]string{paths.HostOSEnv: "linux", paths.JailBackendEnv: "container"}, "darwin", "linux"},
		{"darwin runtime", nil, "darwin", "darwin"},
		{"macos-user backend", map[string]string{paths.JailBackendEnv: "macos-user"}, "linux", "darwin"},
		{"container backend", map[string]string{paths.JailBackendEnv: "container"}, "linux", "darwin"},
		{"podman backend stays linux", map[string]string{paths.JailBackendEnv: "podman"}, "linux", "linux"},
		{"Users host dir", map[string]string{envHostDir: "/Users/me/proj"}, "linux", "darwin"},
		{"other host dir", map[string]string{envHostDir: "/home/me/proj"}, "linux", "linux"},
		{"empty host os is not an answer", map[string]string{paths.HostOSEnv: ""}, "linux", "linux"},
	}
	for _, c := range cases {
		if got := HostOSFor(envOf(c.env), c.goos); got != c.want {
			t.Errorf("%s: HostOSFor = %q, want %q", c.name, got, c.want)
		}
	}
}

// shippedCatalog collects against the real packs.FS with no environment and no probe.
func shippedCatalog(t *testing.T, env map[string]string, probe func(context.Context, string, []string) (string, error), argv []string) (CheckSnapshot, *BrokerPrediction) {
	t.Helper()
	return CollectSnapshot(context.Background(), CollectInput{
		Argv:   argv,
		Getenv: envOf(env),
		GOOS:   "linux",
		Stat:   noStat,
		Probe:  probe,
	})
}

func findEntry(t *testing.T, cat []CatalogEntry, loophole string) CatalogEntry {
	t.Helper()
	for _, e := range cat {
		if e.Loophole == loophole {
			return e
		}
	}
	t.Fatalf("catalog has no %q; got %d entries", loophole, len(cat))
	return CatalogEntry{}
}

func TestShippedCatalogIsReadFromPacksFS(t *testing.T) {
	snap, pred := shippedCatalog(t, nil, nil, nil)
	if pred != nil {
		t.Fatalf("no probe and no argv: prediction = %+v, want nil", pred)
	}
	if len(snap.Warnings) != 0 {
		t.Fatalf("shipped packs produced warnings: %v", snap.Warnings)
	}
	gh := findEntry(t, snap.Catalog, "github-broker")
	if gh.Pack != "github" || gh.ClientBin != "gh" {
		t.Fatalf("github-broker entry = %+v", gh)
	}
	if snap.SnapshotState != "absent" {
		t.Fatalf("SnapshotState = %q with no launch env, want absent", snap.SnapshotState)
	}
}

func TestMatchCatalogFindsTheBrokerForGh(t *testing.T) {
	snap, _ := shippedCatalog(t, nil, nil, nil)
	got := MatchCatalog(snap.Catalog, "linux", []string{"gh", "pr", "list"})
	found := false
	for _, e := range got {
		if e.Loophole == "github-broker" {
			found = true
		}
	}
	if !found {
		t.Fatalf("MatchCatalog(gh pr list) = %+v, want github-broker", got)
	}
	if none := MatchCatalog(snap.Catalog, "linux", []string{"definitely-not-a-command"}); len(none) != 0 {
		t.Fatalf("unmatched argv matched %+v", none)
	}
}

func TestSnapshotAbsentAndCorruptFabricateNoGrants(t *testing.T) {
	env := map[string]string{envWorkspace: "/ws", paths.LaunchIDEnv: "launch-1"}
	cases := []struct {
		name  string
		err   error
		state string
	}{
		{"absent", fs.ErrNotExist, "absent"},
		{"corrupt", errors.New("malformed snapshot"), "unreadable"},
	}
	for _, c := range cases {
		snap, _ := CollectSnapshot(context.Background(), CollectInput{
			Getenv: envOf(env), GOOS: "linux", Stat: noStat,
			ReadSnapshot: func(string, string, string) (*loopholegrant.Snapshot, error) { return nil, c.err },
		})
		if snap.SnapshotState != c.state {
			t.Errorf("%s: SnapshotState = %q, want %q", c.name, snap.SnapshotState, c.state)
		}
		if len(snap.Grants) != 0 || len(snap.Selected) != 0 {
			t.Errorf("%s: fabricated standing: grants=%v selected=%v", c.name, snap.Grants, snap.Selected)
		}
		if len(snap.Warnings) == 0 {
			t.Errorf("%s: no warning recorded", c.name)
		}
	}
}

func TestSnapshotGrantsAreReadWhenPresent(t *testing.T) {
	env := map[string]string{envWorkspace: "/ws", paths.LaunchIDEnv: "launch-1"}
	snap, _ := CollectSnapshot(context.Background(), CollectInput{
		Getenv: envOf(env), GOOS: "linux", Stat: noStat,
		ReadSnapshot: func(ws, id, expected string) (*loopholegrant.Snapshot, error) {
			if ws != "/ws" || id != "launch-1" || expected != "/ws" {
				t.Errorf("ReadSnapshot args = %q %q %q", ws, id, expected)
			}
			return &loopholegrant.Snapshot{Loopholes: []loopholegrant.SnapshotLoophole{{
				Loophole: "journal", Pack: "journal",
				Kinds: map[string]loopholegrant.Kind{"read": {Standing: loopholegrant.Granted}},
			}}}, nil
		},
	})
	if snap.SnapshotState != "present" {
		t.Fatalf("SnapshotState = %q, want present", snap.SnapshotState)
	}
	if !snap.Selected["journal"] || snap.Grants["journal"]["read"] != "granted" {
		t.Fatalf("selected=%v grants=%v", snap.Selected, snap.Grants)
	}
}

func TestThirdPartyPackRootOverlaysAndWarnsOnBrokenManifest(t *testing.T) {
	root := t.TempDir()
	good := filepath.Join(root, "acme")
	bad := filepath.Join(root, "broken")
	for _, d := range []string{good, bad} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bad, "pack.toml"), []byte("this is = = not toml ["), 0o644); err != nil {
		t.Fatal(err)
	}
	snap, _ := CollectSnapshot(context.Background(), CollectInput{
		Getenv: envOf(map[string]string{envPackRoot: root}), GOOS: "linux", Stat: noStat,
	})
	if len(snap.Catalog) == 0 {
		t.Fatal("shipped catalog vanished alongside a third-party pack root")
	}
	warned := false
	for _, w := range snap.Warnings {
		if strings.Contains(w, "broken") {
			warned = true
		}
	}
	if !warned {
		t.Fatalf("broken third-party manifest produced no warning: %v", snap.Warnings)
	}
}

func TestMemFSPackDecodesWithoutDisk(t *testing.T) {
	fsys := fstest.MapFS{
		"tool/pack.toml": &fstest.MapFile{Data: []byte("name = \"tool\"\n[[intercept]]\nbin = \"tool\"\nforward = [\"yolo\", \"tool\", \"--\"]\n")},
	}
	snap, _ := CollectSnapshot(context.Background(), CollectInput{
		Getenv: envOf(nil), GOOS: "linux", Stat: noStat, Shipped: fsys,
	})
	if len(snap.Catalog) != 0 {
		t.Fatalf("a pack without loopholes contributed entries: %+v", snap.Catalog)
	}
}

// liveEnv marks github-broker live and selected through its endpoint variable.
func liveEnv() map[string]string {
	return map[string]string{"YOLO_SERVICE_GITHUB_BROKER_ENDPOINT": "127.0.0.1:1"}
}

func TestProbeRunsOnceForTheLiveMatchedBroker(t *testing.T) {
	calls := 0
	probe := func(_ context.Context, lp string, argv []string) (string, error) {
		calls++
		if lp != "github-broker" || argv[0] != "gh" {
			t.Errorf("probe(%q, %v)", lp, argv)
		}
		return "allow", nil
	}
	snap, pred := shippedCatalog(t, liveEnv(), probe, []string{"gh", "pr", "list"})
	if calls != 1 {
		t.Fatalf("probe called %d times, want 1", calls)
	}
	if pred == nil || pred.Loophole != "github-broker" || pred.Decision != "allow" || pred.Timeout {
		t.Fatalf("prediction = %+v", pred)
	}
	if !snap.Live["github-broker"] {
		t.Fatal("github-broker not live from its endpoint variable")
	}
}

func TestProbeSkippedWithoutLiveBroker(t *testing.T) {
	calls := 0
	probe := func(context.Context, string, []string) (string, error) { calls++; return "allow", nil }
	_, pred := shippedCatalog(t, nil, probe, []string{"gh", "pr", "list"})
	if calls != 0 || pred != nil {
		t.Fatalf("probe calls=%d pred=%+v, want none", calls, pred)
	}
}

func TestProbeErrorAndMalformedDegradeWithWarning(t *testing.T) {
	cases := map[string]func(context.Context, string, []string) (string, error){
		"error":     func(context.Context, string, []string) (string, error) { return "", errors.New("connection refused") },
		"malformed": func(context.Context, string, []string) (string, error) { return "maybe", nil },
	}
	for name, probe := range cases {
		snap, pred := shippedCatalog(t, liveEnv(), probe, []string{"gh", "pr", "list"})
		if pred != nil {
			t.Errorf("%s: prediction = %+v, want nil (static standing)", name, pred)
		}
		if len(snap.Warnings) == 0 {
			t.Errorf("%s: no warning recorded", name)
		}
	}
}

func TestProbeTimeoutReportsTimeout(t *testing.T) {
	probe := func(ctx context.Context, _ string, _ []string) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	}
	_, pred := shippedCatalog(t, liveEnv(), probe, []string{"gh", "pr", "list"})
	if pred == nil || !pred.Timeout || pred.Decision != "" || pred.Loophole != "github-broker" {
		t.Fatalf("prediction = %+v, want a timed-out prediction for github-broker", pred)
	}
}

func TestAppleAdmissionIsInjected(t *testing.T) {
	snap, _ := CollectSnapshot(context.Background(), CollectInput{
		Getenv: envOf(map[string]string{paths.JailBackendEnv: backendContain, "YOLO_SERVICE_GITHUB_BROKER_ENDPOINT": "x"}),
		GOOS:   "darwin", Stat: noStat,
		AppleAdmitted: func(lp string) bool { return lp != "github-broker" },
	})
	if !snap.AppleUnadmitted["github-broker"] {
		t.Fatalf("AppleUnadmitted = %v, want github-broker unadmitted", snap.AppleUnadmitted)
	}
}
