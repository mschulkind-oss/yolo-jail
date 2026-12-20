package packload

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packstage"
)

func TestProcessPackDirRetriesWhenLiveSourceChangesDuringStage(t *testing.T) {
	t.Run("transient change", func(t *testing.T) {
		stateHome := t.TempDir()
		t.Setenv("XDG_DATA_HOME", stateHome)

		src := t.TempDir()
		if err := os.WriteFile(filepath.Join(src, "pack.toml"), []byte("name = \"t\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		calls := 0
		origHook := testBeforeProcessPackStage
		t.Cleanup(func() { testBeforeProcessPackStage = origHook })
		testBeforeProcessPackStage = func() {
			calls++
			if calls == 1 {
				_ = os.WriteFile(filepath.Join(src, "added.txt"), []byte("new\n"), 0o644)
			}
		}

		dest, _, err := ProcessPackDir(packstage.Spec{Root: src}, "tillr", src, "")
		if err != nil {
			t.Fatalf("ProcessPackDir failed on transient source change: %v", err)
		}
		if calls < 2 {
			t.Fatalf("expected retry after transient change, calls = %d", calls)
		}
		if _, err := os.Stat(filepath.Join(dest, "added.txt")); err != nil {
			t.Fatalf("staged dir missing added.txt after retry: %v", err)
		}
	})

	t.Run("persistent change", func(t *testing.T) {
		stateHome := t.TempDir()
		t.Setenv("XDG_DATA_HOME", stateHome)

		src := t.TempDir()
		if err := os.WriteFile(filepath.Join(src, "pack.toml"), []byte("name = \"t\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		calls := 0
		origHook := testBeforeProcessPackStage
		t.Cleanup(func() { testBeforeProcessPackStage = origHook })
		testBeforeProcessPackStage = func() {
			calls++
			_ = os.WriteFile(filepath.Join(src, fmt.Sprintf("churn-%d.txt", calls)), []byte("x\n"), 0o644)
		}

		_, _, err := ProcessPackDir(packstage.Spec{Root: src}, "tillr", src, "")
		if err == nil {
			t.Fatal("expected error when source changes on every staging attempt")
		}
		if !strings.Contains(err.Error(), "changed while staging") {
			t.Fatalf("error = %q, want 'changed while staging'", err.Error())
		}
		if strings.Contains(err.Error(), "yolo prune") {
			t.Fatalf("error = %q, must not blame temp dir with 'yolo prune'", err.Error())
		}
		base, err := stagedPackBase()
		if err != nil {
			t.Fatal(err)
		}
		entries, err := os.ReadDir(base)
		if err == nil {
			for _, e := range entries {
				if strings.HasPrefix(e.Name(), ".tmp-") {
					t.Fatalf("leftover temp dir %s in %s", e.Name(), base)
				}
			}
		}
	})
}
