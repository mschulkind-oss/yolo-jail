package prune

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExternalMiseStoreDedupExclusionAndVersionPruningIsolation(t *testing.T) {
	gs, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	extMise, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	// Seed identical 4 KiB files in cache/, home/, inactive GlobalMise(), and external mise_store.
	payload := bytes.Repeat([]byte("A"), 4096)
	cacheFile := filepath.Join(gs, "cache", "npm", "dup.bin")
	homeFile := filepath.Join(gs, "home", "dup.bin")
	legacyMiseFile := filepath.Join(gs, "mise", "installs", "node", "20.0.0", "dup.bin")
	extMiseFile := filepath.Join(extMise, "installs", "node", "22.0.0", "dup.bin")
	for _, p := range []string{cacheFile, homeFile, legacyMiseFile, extMiseFile} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, payload, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// WalkGlobalDedupableExcludingMise must include cache/ and home/ and exclude mise/.
	entries := WalkGlobalDedupableExcludingMise(gs)
	var pathsSeen []string
	for _, e := range entries {
		pathsSeen = append(pathsSeen, e.Path)
	}
	joined := strings.Join(pathsSeen, "\n")
	if !strings.Contains(joined, cacheFile) || !strings.Contains(joined, homeFile) {
		t.Fatalf("expected cache and home files in dedup walk, got:\n%s", joined)
	}
	if strings.Contains(joined, legacyMiseFile) {
		t.Fatalf("inactive legacy mise/ must be excluded from WalkGlobalDedupableExcludingMise:\n%s", joined)
	}

	// Run prune --dedup-global --apply with MiseStoreExternal=true:
	// - prints dim exclusion note (STR-D6)
	// - leaves inactive GlobalMise() sentinel untouched
	var out bytes.Buffer
	opts := NewDefaultOptions()
	opts.Apply = true
	opts.DedupGlobal = true
	opts.NoContainers = true
	opts.NoImages = true
	opts.CacheAge = 0
	opts.GlobalStorage = func() string { return gs }
	opts.GlobalHome = func() string { return filepath.Join(gs, "home") }
	opts.GlobalCache = func() string { return filepath.Join(gs, "cache") }
	opts.BuildDir = func() string { return filepath.Join(gs, "build") }
	opts.AgentsDir = func() string { return filepath.Join(gs, "agents") }
	opts.ContainerDir = func() string { return filepath.Join(gs, "containers") }
	opts.EmbeddedPacksDir = func() string { return "" }
	opts.DevBundlesDir = func() string { return "" }
	opts.TempDirs = func() []string { return nil }
	opts.RelayBase = t.TempDir()
	opts.MiseStore = func() string { return extMise }
	opts.MiseStoreExternal = true
	opts.InJail = func() bool { return false }
	opts.DetectRuntime = func() string { return "podman" }
	opts.Exec = func(argv []string, timeout time.Duration) ProbeResult {
		return ProbeResult{Ran: true, RC: 0, Stdout: ""}
	}
	opts.Out = &out
	opts.Now = func() time.Time { return time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC) }

	if rc := Run(opts); rc != 0 {
		t.Fatalf("prune Run rc=%d:\n%s", rc, out.String())
	}
	if !strings.Contains(out.String(), "external mise_store and inactive default mise/ excluded") {
		t.Fatalf("expected STR-D6 dim note in prune --dedup-global output:\n%s", out.String())
	}
	if _, err := os.Stat(legacyMiseFile); err != nil {
		t.Fatalf("inactive GlobalMise() sentinel must remain untouched: %v", err)
	}

	// PurgeCacheByAge still targets GlobalCache()/mise unchanged.
	oldMiseCache := filepath.Join(gs, "cache", "mise", "old-download.tar")
	if err := os.MkdirAll(filepath.Dir(oldMiseCache), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldMiseCache, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	_ = os.Chtimes(oldMiseCache, oldTime, oldTime)
	PurgeCacheByAge(filepath.Join(gs, "cache"), []string{"mise"}, nil, 30, true, time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC))
	if _, err := os.Stat(oldMiseCache); !os.IsNotExist(err) {
		t.Fatalf("PurgeCacheByAgeFrom must still purge GlobalCache()/mise; stat err=%v", err)
	}
}
