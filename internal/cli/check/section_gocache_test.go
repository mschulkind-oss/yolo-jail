package check

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSectionGoCacheWarnsWhenOversized(t *testing.T) {
	var out bytes.Buffer
	o := baseOptions(t, &out)
	o.Getenv = func(k string) string {
		if k == "GOCACHE" {
			return "/cache/go-build"
		}
		return ""
	}
	o.MeasureGoCache = func(dir string) (int64, int, error) {
		if dir != "/cache/go-build" {
			t.Errorf("measured %q, want /cache/go-build", dir)
		}
		return 64 << 30, 120000, nil // 64 GiB > 50 GiB default
	}

	r := newReporter(&out, false)
	o.sectionGoCache(r)

	got := out.String()
	if r.warned != 1 || r.failed != 0 {
		t.Fatalf("expected 1 warning / 0 failures, got warned=%d failed=%d:\n%s", r.warned, r.failed, got)
	}
	for _, want := range []string{
		"Go build cache (GOCACHE)",
		"/cache/go-build",
		"64.0 GiB",
		"50.0 GiB",
		"-trimpath",
		"yolo prune --go-cache-max 20G --apply",
		"yolo prune --go-cache",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("warning missing %q:\n%s", want, got)
		}
	}
}

func TestSectionGoCacheSilentWhenHealthyOrDisabled(t *testing.T) {
	t.Run("under threshold", func(t *testing.T) {
		var out bytes.Buffer
		o := baseOptions(t, &out)
		o.Getenv = func(k string) string {
			if k == "GOCACHE" {
				return "/cache/go-build"
			}
			return ""
		}
		o.MeasureGoCache = func(string) (int64, int, error) { return 10 << 30, 500, nil }
		r := newReporter(&out, false)
		o.sectionGoCache(r)
		if r.warned != 0 || out.Len() != 0 {
			t.Errorf("expected silent under threshold, got warned=%d:\n%s", r.warned, out.String())
		}
	})

	t.Run("GOCACHE=off", func(t *testing.T) {
		var out bytes.Buffer
		o := baseOptions(t, &out)
		o.Getenv = func(k string) string {
			if k == "GOCACHE" {
				return "off"
			}
			return ""
		}
		called := false
		o.MeasureGoCache = func(string) (int64, int, error) {
			called = true
			return 100 << 30, 1, nil
		}
		r := newReporter(&out, false)
		o.sectionGoCache(r)
		if called {
			t.Error("MeasureGoCache must not be called when GOCACHE=off")
		}
		if r.warned != 0 || out.Len() != 0 {
			t.Errorf("expected silent when GOCACHE=off, got:\n%s", out.String())
		}
	})

	t.Run("missing directory", func(t *testing.T) {
		var out bytes.Buffer
		o := baseOptions(t, &out)
		missing := filepath.Join(t.TempDir(), "does-not-exist")
		o.Getenv = func(k string) string {
			if k == "GOCACHE" {
				return missing
			}
			return ""
		}
		r := newReporter(&out, false)
		o.sectionGoCache(r)
		if r.warned != 0 || out.Len() != 0 {
			t.Errorf("expected silent for missing dir, got:\n%s", out.String())
		}
	})
}

func TestSectionGoCacheRealFilesystemWalk(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "README"), []byte("Go build cache\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "00"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "00", "00abc-d"), bytes.Repeat([]byte("a"), 2048), 0o644); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	o := baseOptions(t, &out)
	o.Getenv = func(k string) string {
		if k == "GOCACHE" {
			return dir
		}
		return ""
	}
	o.GoCacheWarnThreshold = 1024 // 1 KiB threshold; cache holds 2 KiB

	r := newReporter(&out, false)
	o.sectionGoCache(r)

	got := out.String()
	if r.warned != 1 {
		t.Fatalf("expected 1 warning over real Go cache, got %d:\n%s", r.warned, got)
	}
	if !strings.Contains(got, dir) || !strings.Contains(got, "2.0 KiB") {
		t.Errorf("expected path and measured size in warning:\n%s", got)
	}
}
