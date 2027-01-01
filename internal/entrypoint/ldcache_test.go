package entrypoint

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ldCacheHarness stands a fake ldconfig, a temp ld.so.conf and a temp cache path in for the host's,
// and returns the Env plus the call counter. The fake writes its cache from its own -C argument, so
// a restore is observable as the bytes that land in the cache path.
func ldCacheHarness(t *testing.T) (*Env, func() int) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	calls := filepath.Join(dir, "calls")
	t.Setenv("LDCONFIG_CALLS", calls)
	fakeBin(t, "ldconfig", `printf 'call\n' >> "$LDCONFIG_CALLS"
if [ -n "$LDCONFIG_FAIL" ]; then exit 23; fi
printf 'cache-of-inputs\n' > "$2"`)
	prevCache, prevConf, prevStore := ldSoCachePath, ldSoConfPath, ldStoreRoot
	t.Cleanup(func() { ldSoCachePath, ldSoConfPath, ldStoreRoot = prevCache, prevConf, prevStore })
	ldSoCachePath = filepath.Join(dir, "ld.so.cache")
	ldSoConfPath = filepath.Join(dir, "ld.so.conf")
	ldStoreRoot = filepath.Join(dir, "store") + "/"
	if err := os.WriteFile(ldSoConfPath, []byte("# farm\n"+filepath.Join(dir, "libs")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{filepath.Join(dir, "libs"), filepath.Join(dir, "store", "pkg-1", "lib")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// The store-package lib dir is a link into the store, as a farm's is: re-pointing it is a change.
	if err := os.MkdirAll(filepath.Join(dir, "store", "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "store", "pkg-1", "lib"), filepath.Join(dir, "store", "pkg", "lib")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "store", "pkg-1", "lib", "libq.so.1"), []byte("q"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "libs", "libx.so.1"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	e, _, _ := loudEnv(t)
	count := func() int {
		raw, _ := os.ReadFile(calls)
		return strings.Count(string(raw), "call\n")
	}
	return e, count
}

// runLdCache is one boot's generate_ld_cache over the harness's two scanned directories.
func runLdCache(e *Env) {
	generateLdCache(e, filepath.Join(filepath.Dir(ldSoConfPath), "libs"),
		filepath.Join(filepath.Dir(ldSoConfPath), "store", "pkg", "lib"))
}

func readLdCache(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(ldSoCachePath)
	if err != nil {
		t.Fatalf("no ld.so.cache: %v", err)
	}
	return string(raw)
}

// An unchanged second boot restores the saved copy and does not run ldconfig (c5).
func TestLdCacheHitRestoresWithoutRunningLdconfig(t *testing.T) {
	e, count := ldCacheHarness(t)
	runLdCache(e)
	if count() != 1 {
		t.Fatalf("first boot ran ldconfig %d times, want 1", count())
	}
	if err := os.Remove(ldSoCachePath); err != nil {
		t.Fatal(err)
	}
	runLdCache(e)
	if count() != 1 {
		t.Fatalf("unchanged second boot ran ldconfig again (calls=%d), want a restore", count())
	}
	if got := readLdCache(t); got != "cache-of-inputs\n" {
		t.Fatalf("restored cache = %q", got)
	}
}

// Each change that the digest names must miss and run ldconfig: a changed lib dir, a changed
// store-package farm, a damaged saved copy, and a changed ld.so.conf (c5).
func TestLdCacheMissesOnEachChangedInput(t *testing.T) {
	cases := map[string]func(t *testing.T, e *Env){
		"changed lib dir": func(t *testing.T, _ *Env) {
			dir := filepath.Dir(ldSoConfPath)
			if err := os.WriteFile(filepath.Join(dir, "libs", "liby.so.1"), []byte("y"), 0o644); err != nil {
				t.Fatal(err)
			}
		},
		"changed store-package lib dir": func(t *testing.T, _ *Env) {
			dir := filepath.Dir(ldSoConfPath)
			repointed := filepath.Join(dir, "store", "pkg-2", "lib")
			if err := os.MkdirAll(repointed, 0o755); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(dir, "store", "pkg", "lib")
			if err := os.Remove(link); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(repointed, link); err != nil {
				t.Fatal(err)
			}
		},
		"changed glibc-hwcaps lib": func(t *testing.T, _ *Env) {
			dir := filepath.Join(filepath.Dir(ldSoConfPath), "libs", "glibc-hwcaps", "x86-64-v3")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "libh.so.1"), []byte("h"), 0o644); err != nil {
				t.Fatal(err)
			}
		},
		"changed ldconfig": func(t *testing.T, _ *Env) {
			bin := filepath.Join(os.Getenv("PATH"), "ldconfig")
			raw, err := os.ReadFile(bin)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(bin, append(raw, []byte("# changed\n")...), 0o755); err != nil {
				t.Fatal(err)
			}
		},
		"damaged saved copy": func(t *testing.T, e *Env) {
			if err := os.WriteFile(ldCacheSavedPath(e), []byte("damaged"), 0o644); err != nil {
				t.Fatal(err)
			}
		},
		"changed ld.so.conf": func(t *testing.T, _ *Env) {
			dir := filepath.Dir(ldSoConfPath)
			if err := os.WriteFile(ldSoConfPath, []byte("# farm\n"+filepath.Join(dir, "libs")+"\n# more\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			e, count := ldCacheHarness(t)
			runLdCache(e)
			change(t, e)
			before := count()
			runLdCache(e)
			if count() != before+1 {
				t.Fatalf("%s: boot ran ldconfig %d times, want a miss", name, count()-before)
			}
		})
	}
}

// A failed run leaves no record, so a later boot over the inputs of the earlier good run runs
// ldconfig again (c5). The inputs change, the run fails, and the inputs change back: the third boot
// digests the same as the first, and must not restore the record the failed run should have dropped.
func TestLdCacheFailedRunForcesARerun(t *testing.T) {
	e, count := ldCacheHarness(t)
	libs := filepath.Join(filepath.Dir(ldSoConfPath), "libs", "liby.so.1")
	runLdCache(e)
	if err := os.WriteFile(libs, []byte("y"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LDCONFIG_FAIL", "1")
	runLdCache(e)
	if count() != 2 {
		t.Fatalf("failing boot calls = %d, want 2", count())
	}
	t.Setenv("LDCONFIG_FAIL", "")
	if err := os.Remove(libs); err != nil {
		t.Fatal(err)
	}
	runLdCache(e)
	if count() != 3 {
		t.Fatalf("boot after a failed run restored a record instead of running ldconfig (calls=%d)", count())
	}
}

// An ld.so.conf include is never cached: ldconfig reads files the digest cannot see (c5).
func TestLdCacheNeverCachesAnInclude(t *testing.T) {
	e, count := ldCacheHarness(t)
	if err := os.WriteFile(ldSoConfPath, []byte("include /etc/ld.so.conf.d/*.conf\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runLdCache(e)
	runLdCache(e)
	if count() != 2 {
		t.Fatalf("an include was cached: ldconfig ran %d times over two boots, want 2", count())
	}
}

// A store directory whose entries are unchanged restores, which is the store arm of the digest.
func TestLdCacheStoreDirHitsWhenUnchanged(t *testing.T) {
	e, count := ldCacheHarness(t)
	runLdCache(e)
	runLdCache(e)
	if count() != 1 {
		t.Fatalf("unchanged store dir ran ldconfig %d times, want 1", count())
	}
}

// Bytes behind an unchanged store path are never read, so they still hit (c6).
func TestLdCacheStoreBytesChangeStillHits(t *testing.T) {
	e, count := ldCacheHarness(t)
	runLdCache(e)
	dir := filepath.Dir(ldSoConfPath)
	if err := os.WriteFile(filepath.Join(dir, "store", "pkg-1", "lib", "libq.so.1"), []byte("changed bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	runLdCache(e)
	if count() != 1 {
		t.Fatalf("changed bytes behind a store path ran ldconfig again (calls=%d), want a hit", count())
	}
}

// A scanned directory reached through a symlink is read at its resolved root, so a change in it misses (c7).
func TestLdCacheSymlinkedScanDirChangeMisses(t *testing.T) {
	e, count := ldCacheHarness(t)
	dir := filepath.Dir(ldSoConfPath)
	real := filepath.Join(dir, "reallibs")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(real, "librl.so.1"), []byte("r"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "linked")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ldSoConfPath, []byte("# farm\n"+link+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runLdCache(e)
	if err := os.WriteFile(filepath.Join(real, "librl.so.1"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := count()
	runLdCache(e)
	if count() != before+1 {
		t.Fatalf("change in a symlinked scan dir ran ldconfig %d times, want a miss", count()-before)
	}
}

// The digest does not name the yolo build stamp: a new build over unchanged inputs still hits (c5).
func TestLdCacheKeyIgnoresBuildStamp(t *testing.T) {
	e, count := ldCacheHarness(t)
	runLdCache(e)
	buildStamp()
	prev := buildStampOnce.val
	t.Cleanup(func() { buildStampOnce.val = prev })
	buildStampOnce.val = "a-different-build"
	runLdCache(e)
	if count() != 1 {
		t.Fatalf("new build stamp over unchanged inputs ran ldconfig again (calls=%d), want a hit", count())
	}
}
