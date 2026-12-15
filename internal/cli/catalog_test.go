package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/assetcatalog"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func evalCatalogTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("eval temp dir: %v", err)
	}
	return dir
}

func TestCatalogFlagValueDispatchAndHelp(t *testing.T) {
	// "catalog" as a launch value flag's value must never dispatch to the catalog subcommand.
	for _, tc := range []struct {
		name    string
		args    []string
		wantSub string
		want    []string
	}{
		{
			name:    "--network catalog routes to run",
			args:    []string{"--network", "catalog", "--", "bash"},
			wantSub: "run",
			want:    []string{"run", "--network", "catalog", "--", "bash"},
		},
		{
			name:    "-p catalog routes to run",
			args:    []string{"-p", "catalog", "--", "bash"},
			wantSub: "run",
			want:    []string{"run", "-p", "catalog", "--", "bash"},
		},
		{
			name:    "--setup catalog routes to run",
			args:    []string{"--setup", "catalog", "--", "bash"},
			wantSub: "run",
			want:    []string{"run", "--setup", "catalog", "--", "bash"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sub, routed, _ := routeArgv(slices.Clone(tc.args))
			if sub != tc.wantSub || !reflect.DeepEqual(routed, tc.want) {
				t.Errorf("routeArgv(%q) = (%q, %q), want (%q, %q)", tc.args, sub, routed, tc.wantSub, tc.want)
			}
		})
	}

	// Value flags on `yolo catalog` must consume `--help` as a value rather than treating it as help.
	if subcommandHelpRequested("catalog", []string{"catalog", "pin", "weights", "--session", "--help"}) {
		t.Error("subcommandHelpRequested treated --session's value --help as a help request")
	}
	if !subcommandHelpRequested("catalog", []string{"catalog", "--help"}) {
		t.Error("subcommandHelpRequested did not recognize catalog --help")
	}
}

func TestCatalogCLILifecyclePublishPinListRollbackUnpin(t *testing.T) {
	root := evalCatalogTempDir(t)
	home := filepath.Join(root, "home")
	t.Setenv("HOME", home)
	t.Setenv("YOLO_NO_BANNER", "1")
	storeDir := filepath.Join(root, "store")
	pinsDir := filepath.Join(root, "pins")

	srcV1 := filepath.Join(root, "src-v1")
	if err := os.MkdirAll(filepath.Join(srcV1, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcV1, "model.bin"), []byte("v1-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcV1, "nested", "meta.txt"), []byte("v1-meta"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Publish v1 via Main.
	rc, out, errs := captureStd(t, func() int {
		return Main([]string{"yolo", "catalog", "publish", "weights", "v1", "--from", srcV1, "--store", storeDir, "--json"})
	})
	if rc != 0 {
		t.Fatalf("publish v1 rc=%d out=%q err=%q", rc, out, errs)
	}
	var gen1 assetcatalog.Generation
	if err := json.Unmarshal([]byte(out), &gen1); err != nil {
		t.Fatalf("unmarshal publish v1 json: %v\n%s", err, out)
	}
	if gen1.Catalog != "weights" || gen1.ID != "v1" || len(gen1.Manifest.Assets) != 2 {
		t.Fatalf("unexpected gen1: %+v", gen1)
	}

	// Pin foreground session fg-1 to v1.
	rc, out, errs = captureStd(t, func() int {
		return Main([]string{"yolo", "catalog", "pin", "weights", "--session", "fg-1", "--dest", "/run/yolo/asset-catalogs/weights-fg", "--store", storeDir, "--pins-dir", pinsDir, "--json"})
	})
	if rc != 0 {
		t.Fatalf("pin fg-1 rc=%d out=%q err=%q", rc, out, errs)
	}
	var fgDel assetcatalog.Delivery
	if err := json.Unmarshal([]byte(out), &fgDel); err != nil {
		t.Fatalf("unmarshal pin json: %v\n%s", err, out)
	}
	if fgDel.GenerationID != "v1" || !fgDel.Pinned || fgDel.ContainerDest != "/run/yolo/asset-catalogs/weights-fg" {
		t.Fatalf("unexpected fgDel: %+v", fgDel)
	}

	// Publish immutable second generation v2.
	srcV2 := filepath.Join(root, "src-v2")
	if err := os.MkdirAll(srcV2, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcV2, "model.bin"), []byte("v2-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	rc, out, errs = captureStd(t, func() int {
		return Main([]string{"yolo", "catalog", "publish", "weights", "v2", "--from", srcV2, "--store", storeDir})
	})
	if rc != 0 || !strings.Contains(out, "Published weights/v2") {
		t.Fatalf("publish v2 rc=%d out=%q err=%q", rc, out, errs)
	}

	// Foreground session pin remains isolated on v1 while current is v2.
	rc, out, errs = captureStd(t, func() int {
		return Main([]string{"yolo", "catalog", "pin", "weights", "--session", "fg-1", "--store", storeDir, "--pins-dir", pinsDir, "--json"})
	})
	if rc != 0 {
		t.Fatalf("re-pin fg-1 rc=%d out=%q err=%q", rc, out, errs)
	}
	var fgAgain assetcatalog.Delivery
	if err := json.Unmarshal([]byte(out), &fgAgain); err != nil {
		t.Fatal(err)
	}
	if fgAgain.GenerationID != "v1" {
		t.Fatalf("foreground pin drifted to %q, want v1", fgAgain.GenerationID)
	}

	// List shows current=v2 and protected=[v1, v2].
	rc, out, errs = captureStd(t, func() int {
		return Main([]string{"yolo", "catalog", "list", "weights", "--store", storeDir, "--pins-dir", pinsDir, "--format", "json"})
	})
	if rc != 0 {
		t.Fatalf("list rc=%d out=%q err=%q", rc, out, errs)
	}
	var entry catalogListEntry
	if err := json.Unmarshal([]byte(out), &entry); err != nil {
		t.Fatal(err)
	}
	if entry.Current != "v2" || !slices.Equal(entry.Generations, []string{"v1", "v2"}) || !slices.Equal(entry.Protected, []string{"v1", "v2"}) {
		t.Fatalf("unexpected list entry: %+v", entry)
	}

	// Roll back to v1; v2 remains on disk.
	rc, out, errs = captureStd(t, func() int {
		return Main([]string{"yolo", "catalog", "rollback", "weights", "--store", storeDir, "--json"})
	})
	if rc != 0 {
		t.Fatalf("rollback rc=%d out=%q err=%q", rc, out, errs)
	}
	var rolled assetcatalog.Generation
	if err := json.Unmarshal([]byte(out), &rolled); err != nil {
		t.Fatal(err)
	}
	if rolled.ID != "v1" {
		t.Fatalf("rolled back to %q, want v1", rolled.ID)
	}

	// Unpin fg-1.
	rc, out, errs = captureStd(t, func() int {
		return Main([]string{"yolo", "catalog", "unpin", "--session", "fg-1", "--pins-dir", pinsDir})
	})
	if rc != 0 || !strings.Contains(out, "Unpinned session fg-1") {
		t.Fatalf("unpin rc=%d out=%q err=%q", rc, out, errs)
	}
}

func TestCatalogUnrequestRemovesFromCorrectWorkspaceFileWithoutTouchingSiblingsOrHostGrants(t *testing.T) {
	root := evalCatalogTempDir(t)
	home := filepath.Join(root, "home")
	ws := filepath.Join(root, "ws")
	if err := os.MkdirAll(filepath.Join(home, ".config", "yolo-jail"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("YOLO_NO_BANNER", "1")
	t.Chdir(ws)

	hostFile := filepath.Join(home, ".config", "yolo-jail", "config.toml")
	const hostBefore = "[allow.catalogs.alpha]\nmode = \"on_request\"\nallowed_generations = [\"v1\", \"v2\"]\n\n[allow.catalogs.beta]\nmode = \"always\"\n"
	if err := os.WriteFile(hostFile, []byte(hostBefore), 0o600); err != nil {
		t.Fatal(err)
	}

	projectFile := filepath.Join(ws, paths.WorkspaceConfigTOMLName)
	const projectBefore = "[requests.git]\npush = [\"main\"]\n\n[requests.catalogs.beta]\npinned_generation = \"v2\"\n"
	if err := os.WriteFile(projectFile, []byte(projectBefore), 0o600); err != nil {
		t.Fatal(err)
	}

	localFile := filepath.Join(ws, paths.WorkspaceLocalConfigTOMLName)
	const localBefore = "[requests.catalogs.alpha]\npinned_generation = \"v1\"\n\n[requests.catalogs.gamma]\npinned_generation = \"v3\"\n"
	if err := os.WriteFile(localFile, []byte(localBefore), 0o600); err != nil {
		t.Fatal(err)
	}

	// Refuses --user.
	rc, _, errs := captureStd(t, func() int {
		return Main([]string{"yolo", "catalog", "unrequest", "alpha", "--user"})
	})
	if rc != 2 || !strings.Contains(errs, "never --user") {
		t.Fatalf("expected --user refusal, got rc=%d err=%q", rc, errs)
	}

	// Dry-run does not modify localFile.
	rc, out, errs := captureStd(t, func() int {
		return Main([]string{"yolo", "catalog", "unrequest", "alpha", "--dry-run"})
	})
	if rc != 0 || !strings.Contains(out, "Dry run; would remove [requests.catalogs.alpha]") {
		t.Fatalf("dry-run rc=%d out=%q err=%q", rc, out, errs)
	}
	if got, _ := os.ReadFile(localFile); string(got) != localBefore {
		t.Fatalf("dry-run modified localFile:\n%s", got)
	}

	// Automatic target resolution finds alpha in localFile and removes only alpha.
	rc, out, errs = captureStd(t, func() int {
		return Main([]string{"yolo", "catalog", "unrequest", "alpha"})
	})
	if rc != 0 || !strings.Contains(out, "Removed [requests.catalogs.alpha]") {
		t.Fatalf("unrequest alpha rc=%d out=%q err=%q", rc, out, errs)
	}
	localAfterBytes, err := os.ReadFile(localFile)
	if err != nil {
		t.Fatal(err)
	}
	localAfter := string(localAfterBytes)
	if strings.Contains(localAfter, "alpha") {
		t.Fatalf("alpha still present in localFile:\n%s", localAfter)
	}
	if !strings.Contains(localAfter, "[requests.catalogs.gamma]") || !strings.Contains(localAfter, `pinned_generation = "v3"`) {
		t.Fatalf("sibling gamma lost from localFile:\n%s", localAfter)
	}
	if got, _ := os.ReadFile(projectFile); string(got) != projectBefore {
		t.Fatalf("projectFile was modified when alpha lived in localFile:\n%s", got)
	}
	if got, _ := os.ReadFile(hostFile); string(got) != hostBefore {
		t.Fatalf("hostFile was modified:\n%s", got)
	}

	// Explicit --project removes beta from projectFile without touching gamma or hostFile.
	rc, out, errs = captureStd(t, func() int {
		return Main([]string{"yolo", "catalog", "unrequest", "beta", "--project"})
	})
	if rc != 0 || !strings.Contains(out, "Removed [requests.catalogs.beta]") {
		t.Fatalf("unrequest beta --project rc=%d out=%q err=%q", rc, out, errs)
	}
	projectAfterBytes, err := os.ReadFile(projectFile)
	if err != nil {
		t.Fatal(err)
	}
	projectAfter := string(projectAfterBytes)
	if strings.Contains(projectAfter, "beta") {
		t.Fatalf("beta still present in projectFile:\n%s", projectAfter)
	}
	if !strings.Contains(projectAfter, "[requests.git]") || !strings.Contains(projectAfter, `push = ["main"]`) {
		t.Fatalf("sibling git request lost from projectFile:\n%s", projectAfter)
	}
	if got, _ := os.ReadFile(hostFile); string(got) != hostBefore {
		t.Fatalf("hostFile was modified after --project unrequest:\n%s", got)
	}

	// Absent catalog is a clean no-op.
	rc, out, errs = captureStd(t, func() int {
		return Main([]string{"yolo", "catalog", "unrequest", "missing"})
	})
	if rc != 0 || !strings.Contains(out, "nothing was written") {
		t.Fatalf("unrequest missing rc=%d out=%q err=%q", rc, out, errs)
	}
}
