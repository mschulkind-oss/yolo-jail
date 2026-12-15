package buildcache

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStoreExactHitAndNoOverwrite(t *testing.T) {
	storeRoot := t.TempDir()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	st := &Store{Root: storeRoot, Now: func() time.Time { return now }}
	scope := ScopeID("pi-fork", "program", "pi", "linux/amd64")

	src1 := t.TempDir()
	if err := os.WriteFile(filepath.Join(src1, "package-lock.json"), []byte("lock-v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(src1, "node_modules", "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(src1, "node_modules", ".bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src1, "node_modules", "pkg", "index.js"), []byte("cached-js"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../pkg/index.js", filepath.Join(src1, "node_modules", ".bin", "cli")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(src1, "packages", "core"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src1, "packages", "core", "tsconfig.tsbuildinfo"), []byte("ts-info"), 0o644); err != nil {
		t.Fatal(err)
	}

	entries := []CacheSpec{{
		Key:         `v1-{{ .Platform }}-{{ checksum "package-lock.json" }}`,
		RestoreKeys: []string{`v1-{{ .Platform }}-`},
		Paths:       []string{"node_modules", "packages/**/tsconfig.tsbuildinfo"},
	}}
	ctx1 := EvalContext{SrcDir: src1, Platform: "linux/amd64"}

	// Initial restore is a miss.
	res1, err := st.RestoreAll(scope, ctx1, entries)
	if err != nil {
		t.Fatalf("RestoreAll miss: %v", err)
	}
	if len(res1) != 1 || res1[0].Hit != "miss" || res1[0].ExactExisted {
		t.Fatalf("unexpected miss result: %+v", res1)
	}

	// Save the snapshot.
	saveRes := st.SaveEntry(scope, src1, res1[0].Key, res1[0].Paths)
	if saveRes.Status != "saved" || saveRes.Files == 0 || saveRes.Bytes == 0 {
		t.Fatalf("SaveEntry = %+v, want saved", saveRes)
	}

	// Restore into a second checkout where node_modules/pkg/index.js already exists (patched).
	src2 := t.TempDir()
	if err := os.WriteFile(filepath.Join(src2, "package-lock.json"), []byte("lock-v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(src2, "node_modules", "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src2, "node_modules", "pkg", "index.js"), []byte("PATCHED"), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx2 := EvalContext{SrcDir: src2, Platform: "linux/amd64"}
	res2, err := st.RestoreAll(scope, ctx2, entries)
	if err != nil {
		t.Fatalf("RestoreAll hit: %v", err)
	}
	if len(res2) != 1 || res2[0].Hit != "exact" || !res2[0].ExactExisted {
		t.Fatalf("unexpected exact hit result: %+v", res2)
	}
	gotPatched, err := os.ReadFile(filepath.Join(src2, "node_modules", "pkg", "index.js"))
	if err != nil {
		t.Fatal(err)
	}
	if string(gotPatched) != "PATCHED" {
		t.Errorf("existing file overwritten: got %q, want PATCHED", string(gotPatched))
	}
	gotLink, err := os.Readlink(filepath.Join(src2, "node_modules", ".bin", "cli"))
	if err != nil || gotLink != "../pkg/index.js" {
		t.Errorf("relative symlink = (%q, %v), want ../pkg/index.js", gotLink, err)
	}
	gotTS, err := os.ReadFile(filepath.Join(src2, "packages", "core", "tsconfig.tsbuildinfo"))
	if err != nil || string(gotTS) != "ts-info" {
		t.Errorf("tsbuildinfo = (%q, %v), want ts-info", string(gotTS), err)
	}
}

func TestStoreRestoreKeysPrefixFallbackNewestMtime(t *testing.T) {
	storeRoot := t.TempDir()
	t0 := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	cur := t0
	st := &Store{Root: storeRoot, Now: func() time.Time { return cur }}
	scope := ScopeID("pi-fork", "program", "pi", "linux/amd64")

	saveWithMarker := func(key, marker string, mt time.Time) {
		cur = mt
		src := t.TempDir()
		if err := os.MkdirAll(filepath.Join(src, "node_modules"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "node_modules", "marker.txt"), []byte(marker), 0o644); err != nil {
			t.Fatal(err)
		}
		res := st.SaveEntry(scope, src, key, []string{"node_modules"})
		if res.Status != "saved" {
			t.Fatalf("SaveEntry(%s) = %+v", key, res)
		}
		id := EntryID(key)
		touchPair(filepath.Join(storeRoot, scope, id+".tar.gz"), filepath.Join(storeRoot, scope, id+".meta.json"), mt)
	}

	saveWithMarker("v1-linux-amd64-aaa", "older", t0)
	saveWithMarker("v1-linux-amd64-bbb", "newer", t0.Add(2*time.Hour))

	cur = t0.Add(5 * time.Hour)
	srcNew := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcNew, "package-lock.json"), []byte("lock-v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	entries := []CacheSpec{{
		Key:         `v1-{{ .Platform }}-{{ checksum "package-lock.json" }}`,
		RestoreKeys: []string{`v1-{{ .Platform }}-`},
		Paths:       []string{"node_modules"},
	}}
	res, err := st.RestoreAll(scope, EvalContext{SrcDir: srcNew, Platform: "linux/amd64"}, entries)
	if err != nil {
		t.Fatalf("RestoreAll: %v", err)
	}
	if res[0].Hit != "prefix" || res[0].MatchedKey != "v1-linux-amd64-bbb" || res[0].ExactExisted {
		t.Fatalf("RestoreAll prefix result = %+v, want prefix match v1-linux-amd64-bbb", res[0])
	}
	got, err := os.ReadFile(filepath.Join(srcNew, "node_modules", "marker.txt"))
	if err != nil || string(got) != "newer" {
		t.Fatalf("restored marker = (%q, %v), want newer", string(got), err)
	}
	// Verify LRU mtime touch on matched snapshot.
	tarInfo, err := os.Stat(filepath.Join(storeRoot, scope, EntryID("v1-linux-amd64-bbb")+".tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	if !tarInfo.ModTime().Equal(cur) {
		t.Errorf("matched tar mtime = %v, want %v", tarInfo.ModTime(), cur)
	}
}

func TestStoreSaveSkipsEmptyAndEnforcesAtomicFirstWriterWins(t *testing.T) {
	storeRoot := t.TempDir()
	st := &Store{Root: storeRoot}
	scope := ScopeID("pi-fork", "program", "pi", "linux/amd64")

	emptySrc := t.TempDir()
	if r := st.SaveEntry(scope, emptySrc, "k-empty", []string{"node_modules"}); r.Status != "skipped-empty" {
		t.Fatalf("empty SaveEntry = %+v, want skipped-empty", r)
	}

	srcA := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcA, "out.txt"), []byte("winner"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := st.SaveEntry(scope, srcA, "k-same", []string{"out.txt"}); r.Status != "saved" {
		t.Fatalf("first SaveEntry = %+v, want saved", r)
	}

	srcB := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcB, "out.txt"), []byte("loser"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := st.SaveEntry(scope, srcB, "k-same", []string{"out.txt"}); r.Status != "concurrent-exists" {
		t.Fatalf("second SaveEntry = %+v, want concurrent-exists", r)
	}

	dst := t.TempDir()
	res, err := st.RestoreAll(scope, EvalContext{SrcDir: dst}, []CacheSpec{{Key: "k-same", Paths: []string{"out.txt"}}})
	if err != nil || res[0].Hit != "exact" {
		t.Fatalf("RestoreAll = (%+v, %v)", res, err)
	}
	got, _ := os.ReadFile(filepath.Join(dst, "out.txt"))
	if string(got) != "winner" {
		t.Errorf("first-writer-wins violated: got %q, want winner", string(got))
	}
}

func TestStoreSaveRefusesEscapingSymlink(t *testing.T) {
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}

	src := t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "node_modules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(src, "node_modules", "leak")); err != nil {
		t.Fatal(err)
	}

	storeRoot := t.TempDir()
	st := &Store{Root: storeRoot}
	scope := ScopeID("pi-fork", "program", "pi", "linux/amd64")

	res := st.SaveEntry(scope, src, "k-escape", []string{"node_modules"})
	if res.Status != "failed" || !strings.Contains(res.Warning, "escapes workspace") {
		t.Fatalf("SaveEntry escaping symlink = %+v, want failed with escape warning", res)
	}
	if _, err := os.Stat(filepath.Join(storeRoot, scope, EntryID("k-escape")+".tar.gz")); !os.IsNotExist(err) {
		t.Fatalf("escaping archive should not exist, err=%v", err)
	}
}

func TestStoreRestoreQuarantinesCorruptAndEscapingArchives(t *testing.T) {
	cases := []struct {
		name      string
		writeFunc func(t *testing.T, tarPath string)
	}{
		{
			name: "corrupt gzip",
			writeFunc: func(t *testing.T, tarPath string) {
				if err := os.WriteFile(tarPath, []byte("not-a-gzip"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "escaping symlink inside tar",
			writeFunc: func(t *testing.T, tarPath string) {
				writeRawTarGz(t, tarPath, []*tar.Header{{
					Name:     "node_modules/leak",
					Typeflag: tar.TypeSymlink,
					Linkname: "../../outside",
					Mode:     0o777,
				}})
			},
		},
		{
			name: "dotdot entry inside tar",
			writeFunc: func(t *testing.T, tarPath string) {
				writeRawTarGz(t, tarPath, []*tar.Header{{
					Name:     "../outside.txt",
					Typeflag: tar.TypeReg,
					Mode:     0o644,
				}})
			},
		},
		{
			name: "hardlink inside tar",
			writeFunc: func(t *testing.T, tarPath string) {
				writeRawTarGz(t, tarPath, []*tar.Header{{
					Name:     "node_modules/hard",
					Typeflag: tar.TypeLink,
					Linkname: "other",
					Mode:     0o644,
				}})
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			storeRoot := t.TempDir()
			st := &Store{Root: storeRoot}
			scope := ScopeID("pi-fork", "program", "pi", "linux/amd64")
			scopeDir := filepath.Join(storeRoot, scope)
			if err := os.MkdirAll(scopeDir, 0o755); err != nil {
				t.Fatal(err)
			}
			key := "k-bad"
			id := EntryID(key)
			tarPath := filepath.Join(scopeDir, id+".tar.gz")
			metaPath := filepath.Join(scopeDir, id+".meta.json")
			tc.writeFunc(t, tarPath)
			if err := os.WriteFile(metaPath, []byte(`{"version":1,"format":"tar+gzip","key":"k-bad"}`), 0o644); err != nil {
				t.Fatal(err)
			}

			src := t.TempDir()
			res, err := st.RestoreAll(scope, EvalContext{SrcDir: src}, []CacheSpec{{Key: key, Paths: []string{"node_modules"}}})
			if err != nil {
				t.Fatalf("RestoreAll failed: %v", err)
			}
			if res[0].Hit != "miss" || res[0].ExactExisted || len(res[0].Warnings) == 0 {
				t.Fatalf("expected quarantine + miss fallback, got %+v", res[0])
			}
			if _, err := os.Stat(tarPath); !os.IsNotExist(err) {
				t.Errorf("corrupt tar not quarantined: %v", err)
			}
			if _, err := os.Stat(metaPath); !os.IsNotExist(err) {
				t.Errorf("corrupt meta not quarantined: %v", err)
			}
		})
	}
}

func TestStorePerScopeLRUCapAndScopeIsolation(t *testing.T) {
	storeRoot := t.TempDir()
	baseTime := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	cur := baseTime
	st := &Store{Root: storeRoot, Now: func() time.Time { return cur }}
	scopeA := ScopeID("pack-a", "program", "pi", "linux/amd64")
	scopeB := ScopeID("pack-b", "program", "pi", "linux/amd64")

	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "f.txt"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}

	keys := []string{"k1", "k2", "k3", "k4", "k5", "k6", "k7"}
	for i, k := range keys {
		mt := baseTime.Add(time.Duration(i) * time.Minute)
		cur = mt
		if r := st.SaveEntry(scopeA, src, k, []string{"f.txt"}); r.Status != "saved" {
			t.Fatalf("SaveEntry(%s) = %+v", k, r)
		}
		id := EntryID(k)
		touchPair(filepath.Join(storeRoot, scopeA, id+".tar.gz"), filepath.Join(storeRoot, scopeA, id+".meta.json"), mt)
	}
	// Save same key k1 into scopeB: must remain isolated.
	if r := st.SaveEntry(scopeB, src, "k1", []string{"f.txt"}); r.Status != "saved" {
		t.Fatalf("SaveEntry scopeB = %+v", r)
	}

	for _, evicted := range []string{"k1", "k2"} {
		if _, err := os.Stat(filepath.Join(storeRoot, scopeA, EntryID(evicted)+".tar.gz")); !os.IsNotExist(err) {
			t.Errorf("expected %s to be LRU-evicted in scopeA", evicted)
		}
	}
	for _, kept := range []string{"k3", "k4", "k5", "k6", "k7"} {
		if _, err := os.Stat(filepath.Join(storeRoot, scopeA, EntryID(kept)+".tar.gz")); err != nil {
			t.Errorf("expected %s to be kept in scopeA: %v", kept, err)
		}
	}
	if _, err := os.Stat(filepath.Join(storeRoot, scopeB, EntryID("k1")+".tar.gz")); err != nil {
		t.Errorf("expected k1 in scopeB to be isolated and kept: %v", err)
	}
}

func writeRawTarGz(t *testing.T, tarPath string, hdrs []*tar.Header) {
	t.Helper()
	f, err := os.Create(tarPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, h := range hdrs {
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
}
