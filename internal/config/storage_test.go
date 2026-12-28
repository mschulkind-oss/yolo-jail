package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func TestLoadSharedArtifactTiersUnsetUsesDefaultRoot(t *testing.T) {
	miseStoreUserHome(t, `packs = []`+"\n")
	got, err := LoadSharedArtifactTiers(nil)
	if err != nil {
		t.Fatalf("LoadSharedArtifactTiers: %v", err)
	}
	if got.DefaultRoot != paths.SharedArtifactsDir() || got.FastRoot != "" || got.ColdRoot != "" {
		t.Fatalf("got %+v, want only DefaultRoot=%q", got, paths.SharedArtifactsDir())
	}
}

func TestLoadSharedArtifactTiersReadsBothRoots(t *testing.T) {
	home := miseStoreUserHome(t, "")
	fast := filepath.Join(home, "nvme tier")
	cold := filepath.Join(home, "bulk", "cold")
	write(t, filepath.Join(home, ".config", "yolo-jail", "config.toml"),
		"[storage]\nartifacts_fast_root = \"~/nvme tier\"\nartifacts_cold_root = \""+cold+"\"\n")

	got, err := LoadSharedArtifactTiers(nil)
	if err != nil {
		t.Fatalf("LoadSharedArtifactTiers: %v", err)
	}
	if got.FastRoot != fast || got.ColdRoot != cold {
		t.Fatalf("got %+v, want FastRoot=%q ColdRoot=%q", got, fast, cold)
	}
}

func TestLoadSharedArtifactTiersInertInJail(t *testing.T) {
	miseStoreUserHome(t, "[storage]\nartifacts_fast_root = \"/nonexistent/in/jail\"\n")
	t.Setenv("YOLO_VERSION", "9.9.9")

	got, err := LoadSharedArtifactTiers(nil)
	if err != nil {
		t.Fatalf("LoadSharedArtifactTiers in jail: %v", err)
	}
	if got.FastRoot != "" || got.ColdRoot != "" || got.DefaultRoot != paths.SharedArtifactsDir() {
		t.Fatalf("in jail got %+v, want only the default root", got)
	}
}

func TestValidateArtifactTierRootRefusals(t *testing.T) {
	cases := []struct {
		name string
		v    any
		want string
	}{
		{"relative", "relative/dir", "absolute host path"},
		{"empty", "   ", "must not be empty"},
		{"non-string", 42, "expected an absolute host folder path"},
		{"inside global cache", "{cache}/artifacts", "global cache"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			miseStoreUserHome(t, "")
			v := tc.v
			if s, ok := v.(string); ok {
				v = strings.Replace(s, "{cache}", paths.GlobalCache(), 1)
			}
			_, err := ValidateArtifactTierRoot(storageArtifactsFastRootKey, v)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestValidateArtifactTierRootAcceptsOutsideCache(t *testing.T) {
	home := miseStoreUserHome(t, "")
	want := filepath.Join(home, "fast")
	got, err := ValidateArtifactTierRoot(storageArtifactsFastRootKey, "~/fast")
	if err != nil || got != want {
		t.Fatalf("ValidateArtifactTierRoot = (%q, %v), want (%q, nil)", got, err, want)
	}
}

// The host refuses a symlink whose target lies in the global cache, because it resolves the
// link. Inside a jail the host path is inert, so the same value is shape-checked only and no
// host filesystem probe runs.
func TestValidateArtifactTierRootInJailSkipsHostProbe(t *testing.T) {
	home := miseStoreUserHome(t, "")
	cacheArtifacts := filepath.Join(paths.GlobalCache(), "artifacts")
	if err := os.MkdirAll(cacheArtifacts, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	link := filepath.Join(home, "looks-outside")
	if err := os.Symlink(cacheArtifacts, link); err != nil {
		t.Fatalf("Symlink: %v", err)
	}

	if _, err := ValidateArtifactTierRoot(storageArtifactsFastRootKey, link); err == nil ||
		!strings.Contains(err.Error(), "global cache") {
		t.Fatalf("on host: err = %v, want global cache refusal via symlink resolution", err)
	}

	t.Setenv("YOLO_VERSION", "9.9.9")
	if got, err := ValidateArtifactTierRoot(storageArtifactsFastRootKey, link); err != nil || got != link {
		t.Fatalf("in jail: (%q, %v), want (%q, nil): no host probe", got, err, link)
	}
	// A lexical hit in the cache is still refused in a jail.
	if _, err := ValidateArtifactTierRoot(storageArtifactsFastRootKey, cacheArtifacts); err == nil {
		t.Fatal("in jail: a lexical path inside the global cache was accepted")
	}
}

func storageMap(t *testing.T, storage *jsonx.OrderedMap) *jsonx.OrderedMap {
	t.Helper()
	cfg := jsonx.NewOrderedMap()
	cfg.Set(StorageKey, storage)
	return cfg
}

func TestValidateStorageRejectsUnknownKeysAndNonTables(t *testing.T) {
	home := miseStoreUserHome(t, "")
	ok := jsonx.NewOrderedMap()
	ok.Set(storageArtifactsFastRootKey, filepath.Join(home, "fast"))

	var errs []string
	validateStorage(storageMap(t, ok), home, &errs, nil)
	if len(errs) != 0 {
		t.Fatalf("valid [storage] errs = %v, want none", errs)
	}

	bad := jsonx.NewOrderedMap()
	bad.Set("artifacts_warm_root", filepath.Join(home, "warm"))
	errs = nil
	validateStorage(storageMap(t, bad), home, &errs, nil)
	if len(errs) != 1 || !strings.Contains(errs[0], "config.storage.artifacts_warm_root: unknown key") {
		t.Fatalf("unknown key errs = %v", errs)
	}

	nullCfg := jsonx.NewOrderedMap()
	nullCfg.Set(StorageKey, nil)
	errs = nil
	validateStorage(nullCfg, home, &errs, nil)
	if len(errs) != 0 {
		t.Fatalf("null [storage] errs = %v, want none", errs)
	}
	cfg := jsonx.NewOrderedMap()
	cfg.Set(StorageKey, "fast")
	errs = nil
	validateStorage(cfg, home, &errs, nil)
	if len(errs) != 1 || !strings.Contains(errs[0], "expected a table") {
		t.Fatalf("scalar [storage] errs = %v", errs)
	}
}

func TestValidateStorageRefusesWorkspaceScope(t *testing.T) {
	home := miseStoreUserHome(t, "")
	ws := jsonx.NewOrderedMap()
	ws.Set(storageArtifactsFastRootKey, filepath.Join(home, "fast"))
	inWorkspace := jsonx.NewOrderedMap()
	inWorkspace.Set(StorageKey, ws)

	cfg := jsonx.NewOrderedMap()
	cfg.Set(StorageKey, ws)
	var errs []string
	validateStorage(cfg, home, &errs, nil, &editValidationContext{rawWorkspace: inWorkspace})
	if len(errs) == 0 || !strings.Contains(strings.Join(errs, "\n"), StorageKey+": ") {
		t.Fatalf("workspace [storage] errs = %v, want a user-scope refusal", errs)
	}
}
