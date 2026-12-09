package prune

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func makeFakeGoCache(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "README"), []byte("This directory holds cached build artifacts from the Go build system.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "trim.txt"), []byte("1700000000"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, b := range []string{"00", "0a", "ff"} {
		if err := os.MkdirAll(filepath.Join(dir, b), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func writeGoCacheEntry(t *testing.T, cacheDir, bucket, name string, size int, modTime time.Time) string {
	t.Helper()
	p := filepath.Join(cacheDir, bucket, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, bytes.Repeat([]byte("x"), size), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, modTime, modTime); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestTrimGoCacheUnderBudgetNoOp(t *testing.T) {
	dir := makeFakeGoCache(t)
	now := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	p1 := writeGoCacheEntry(t, dir, "00", "00aaa-a", 100, now.Add(-2*time.Hour))
	p2 := writeGoCacheEntry(t, dir, "00", "00aaa-d", 200, now.Add(-1*time.Hour))

	rep, err := TrimGoCache(dir, 500, false)
	if err != nil {
		t.Fatalf("TrimGoCache: %v", err)
	}
	if rep.TotalBefore != 300 || rep.TotalAfter != 300 || rep.Reclaimed != 0 {
		t.Errorf("unexpected bytes: %+v", rep)
	}
	if rep.FilesRemoved != 0 || rep.GroupsRemoved != 0 || rep.FilesKept != 2 {
		t.Errorf("unexpected counts: %+v", rep)
	}
	for _, p := range []string{p1, p2} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("under-budget file %s was removed: %v", p, err)
		}
	}
}

func TestTrimGoCacheDryRunDoesNotDelete(t *testing.T) {
	dir := makeFakeGoCache(t)
	now := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	oldA := writeGoCacheEntry(t, dir, "00", "00old-a", 200, now.Add(-3*time.Hour))
	oldD := writeGoCacheEntry(t, dir, "00", "00old-d", 300, now.Add(-3*time.Hour))
	newA := writeGoCacheEntry(t, dir, "ff", "ffnew-a", 100, now.Add(-1*time.Hour))
	newD := writeGoCacheEntry(t, dir, "ff", "ffnew-d", 200, now.Add(-1*time.Hour))

	rep, err := TrimGoCache(dir, 400, true)
	if err != nil {
		t.Fatalf("TrimGoCache dry-run: %v", err)
	}
	if !rep.DryRun {
		t.Error("expected DryRun=true")
	}
	if rep.TotalBefore != 800 || rep.Reclaimed != 500 || rep.TotalAfter != 300 {
		t.Errorf("unexpected bytes: %+v", rep)
	}
	if rep.FilesRemoved != 2 || rep.GroupsRemoved != 1 || rep.FilesKept != 2 {
		t.Errorf("unexpected counts: %+v", rep)
	}
	for _, p := range []string{oldA, oldD, newA, newD} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("dry-run deleted %s: %v", p, err)
		}
	}
}

func TestTrimGoCacheLRUEvictionOrderAndPairAtomicity(t *testing.T) {
	dir := makeFakeGoCache(t)
	now := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)

	// Pair 1 (oldest): mtime -5h, total 400 bytes -> must be evicted first.
	p1A := writeGoCacheEntry(t, dir, "00", "00111-a", 100, now.Add(-5*time.Hour))
	p1D := writeGoCacheEntry(t, dir, "00", "00111-d", 300, now.Add(-5*time.Hour))

	// Pair 2 (middle): mtime -3h, total 400 bytes -> must be evicted second.
	p2A := writeGoCacheEntry(t, dir, "0a", "0a222-a", 150, now.Add(-3*time.Hour))
	p2D := writeGoCacheEntry(t, dir, "0a", "0a222-d", 250, now.Add(-3*time.Hour))

	// Pair 3 (mixed mtimes: -a is very old at -10h, but -d is fresh at -1h).
	// Because grouping uses the NEWEST mtime of the pair, pair 3 must be kept intact!
	p3A := writeGoCacheEntry(t, dir, "ff", "ff333-a", 100, now.Add(-10*time.Hour))
	p3D := writeGoCacheEntry(t, dir, "ff", "ff333-d", 200, now.Add(-1*time.Hour))

	// Extra non-bucket entries (README, trim.txt, fuzz/) must never be touched.
	fuzzFile := filepath.Join(dir, "fuzz", "corpus")
	if err := os.MkdirAll(filepath.Dir(fuzzFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fuzzFile, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Total in buckets = 400 + 400 + 300 = 1100. Cap at 350 -> evict Pair 1 and Pair 2, keep Pair 3 (300).
	rep, err := TrimGoCache(dir, 350, false)
	if err != nil {
		t.Fatalf("TrimGoCache: %v", err)
	}
	if rep.TotalBefore != 1100 || rep.Reclaimed != 800 || rep.TotalAfter != 300 {
		t.Errorf("unexpected bytes: %+v", rep)
	}
	if rep.FilesRemoved != 4 || rep.GroupsRemoved != 2 || rep.FilesKept != 2 {
		t.Errorf("unexpected counts: %+v", rep)
	}

	for _, gone := range []string{p1A, p1D, p2A, p2D} {
		if _, err := os.Stat(gone); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("expected %s to be deleted, stat err = %v", gone, err)
		}
	}
	for _, kept := range []string{
		p3A, p3D,
		filepath.Join(dir, "README"),
		filepath.Join(dir, "trim.txt"),
		fuzzFile,
	} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("expected %s to remain, stat err = %v", kept, err)
		}
	}
}

func TestTrimGoCacheRefusesNonGoCacheDirectories(t *testing.T) {
	t.Run("missing README", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, "00"), 0o755); err != nil {
			t.Fatal(err)
		}
		sentinel := filepath.Join(dir, "00", "important.txt")
		if err := os.WriteFile(sentinel, []byte("do not delete"), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := TrimGoCache(dir, 0, false)
		if !errors.Is(err, ErrNotGoBuildCache) {
			t.Fatalf("expected ErrNotGoBuildCache, got %v", err)
		}
		if _, statErr := os.Stat(sentinel); statErr != nil {
			t.Errorf("file in refused directory was deleted: %v", statErr)
		}
	})

	t.Run("README without hex buckets", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "README"), []byte("hello"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
			t.Fatal(err)
		}
		_, err := TrimGoCache(dir, 0, false)
		if !errors.Is(err, ErrNotGoBuildCache) {
			t.Fatalf("expected ErrNotGoBuildCache, got %v", err)
		}
	})

	t.Run("regular file instead of directory", func(t *testing.T) {
		f := filepath.Join(t.TempDir(), "notadir")
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := TrimGoCache(f, 0, false)
		if !errors.Is(err, ErrNotGoBuildCache) {
			t.Fatalf("expected ErrNotGoBuildCache, got %v", err)
		}
	})

	t.Run("negative maxBytes", func(t *testing.T) {
		dir := makeFakeGoCache(t)
		if _, err := TrimGoCache(dir, -1, false); err == nil {
			t.Fatal("expected error for negative maxBytes")
		}
	})
}

func TestMeasureGoCache(t *testing.T) {
	dir := makeFakeGoCache(t)
	now := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	writeGoCacheEntry(t, dir, "00", "00aaa-a", 123, now)
	writeGoCacheEntry(t, dir, "ff", "ffbbb-d", 456, now)

	bytes, files, err := MeasureGoCache(dir)
	if err != nil {
		t.Fatalf("MeasureGoCache: %v", err)
	}
	if bytes != 579 || files != 2 {
		t.Errorf("got (%d bytes, %d files), want (579, 2)", bytes, files)
	}
}

func TestResolveGoCacheDir(t *testing.T) {
	envOf := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}

	cases := []struct {
		name   string
		env    map[string]string
		goos   string
		want   string
		wantOK bool
	}{
		{
			name:   "GOCACHE=off disables cache",
			env:    map[string]string{"GOCACHE": "off", "HOME": "/h"},
			goos:   "linux",
			want:   "",
			wantOK: false,
		},
		{
			name:   "explicit absolute GOCACHE wins",
			env:    map[string]string{"GOCACHE": "/custom/go-build", "HOME": "/h"},
			goos:   "linux",
			want:   "/custom/go-build",
			wantOK: true,
		},
		{
			name:   "linux XDG_CACHE_HOME fallback",
			env:    map[string]string{"XDG_CACHE_HOME": "/xdg", "HOME": "/h"},
			goos:   "linux",
			want:   "/xdg/go-build",
			wantOK: true,
		},
		{
			name:   "linux HOME default",
			env:    map[string]string{"HOME": "/h"},
			goos:   "linux",
			want:   "/h/.cache/go-build",
			wantOK: true,
		},
		{
			name:   "darwin Library/Caches default",
			env:    map[string]string{"HOME": "/Users/dev"},
			goos:   "darwin",
			want:   "/Users/dev/Library/Caches/go-build",
			wantOK: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ResolveGoCacheDir(envOf(tc.env), tc.goos)
			if ok != tc.wantOK || got != tc.want {
				t.Errorf("ResolveGoCacheDir = (%q, %v), want (%q, %v)", got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestParseByteSize(t *testing.T) {
	good := []struct {
		in   string
		want int64
	}{
		{"0", 0},
		{"1024", 1024},
		{"1024B", 1024},
		{"1K", 1 << 10},
		{"1KiB", 1 << 10},
		{"1KB", 1000},
		{"20G", 20 << 30},
		{"20GiB", 20 << 30},
		{"20gib", 20 << 30},
		{"20GB", 20_000_000_000},
		{"1.5GiB", (1 << 30) + (512 << 20)},
		{"512M", 512 << 20},
		{"1TiB", 1 << 40},
	}
	for _, tc := range good {
		got, err := ParseByteSize(tc.in)
		if err != nil {
			t.Errorf("ParseByteSize(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseByteSize(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}

	for _, bad := range []string{"", "   ", "-10G", "abc", "20XB", "20GiB extra"} {
		if _, err := ParseByteSize(bad); err == nil {
			t.Errorf("ParseByteSize(%q) succeeded, want error", bad)
		}
	}
}

// TestPruneRunGoCacheOffByDefault pins OQ-BF11: default `yolo prune` never reads or
// trims the unowned host GOCACHE.
func TestPruneRunGoCacheOffByDefault(t *testing.T) {
	o, _ := baseOpts(t)
	called := false
	o.GoCacheDir = func() (string, bool) { called = true; return "", false }
	var buf bytes.Buffer
	o.Out = &buf
	Run(o)
	if called {
		t.Error("GoCacheDir must not be called when --go-cache is off")
	}
	if bytes.Contains(buf.Bytes(), []byte("Go build cache")) {
		t.Errorf("Go build cache section must be absent by default:\n%s", buf.String())
	}
}

// TestPruneRunGoCacheDryRunAndApply verifies that `prune.Run` trims GOCACHE only when
// opted in, previews in dry-run, and deletes oldest entries on --apply.
func TestPruneRunGoCacheDryRunAndApply(t *testing.T) {
	dir := makeFakeGoCache(t)
	now := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	oldFile := writeGoCacheEntry(t, dir, "00", "00old-a", 400, now.Add(-2*time.Hour))
	newFile := writeGoCacheEntry(t, dir, "ff", "ffnew-a", 200, now.Add(-1*time.Hour))

	// Dry-run: reports what would be trimmed and deletes nothing.
	o, _ := baseOpts(t)
	o.GoCache = true
	o.GoCacheMaxBytes = 300
	o.GoCacheDir = func() (string, bool) { return dir, true }
	var dryBuf bytes.Buffer
	o.Out = &dryBuf
	Run(o)
	if !bytes.Contains(dryBuf.Bytes(), []byte("would trim 400 B across 1 file(s)")) {
		t.Errorf("expected dry-run trim summary:\n%s", dryBuf.String())
	}
	if _, err := os.Stat(oldFile); err != nil {
		t.Errorf("dry-run deleted %s: %v", oldFile, err)
	}

	// Apply: deletes the oldest file and keeps the newest.
	o.Apply = true
	var applyBuf bytes.Buffer
	o.Out = &applyBuf
	Run(o)
	if !bytes.Contains(applyBuf.Bytes(), []byte("trimmed 400 B across 1 file(s)")) {
		t.Errorf("expected apply trim summary:\n%s", applyBuf.String())
	}
	if _, err := os.Stat(oldFile); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected oldest file to be deleted, err = %v", err)
	}
	if _, err := os.Stat(newFile); err != nil {
		t.Errorf("expected newest file to be kept, err = %v", err)
	}
}
