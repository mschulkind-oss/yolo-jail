package paths

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTraceStoreRootUsesGlobalLogsWithoutCreatingState(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv(TraceStoreDirEnv, "")
	want := filepath.Join(LogsDir(), "traces")
	if got := TracesDir(); got != want {
		t.Fatalf("TracesDir = %q, want %q", got, want)
	}
	private := filepath.Join(GlobalStorage(), "trace-sources")
	if got := TraceSourcesDir(); got != private {
		t.Fatalf("TraceSourcesDir = %q, want %q", got, private)
	}
	for _, path := range []string{want, private} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("path helper created state: %v", err)
		}
	}
}

func TestTraceStoreDirEnvIsolatesTracesAndSourcesFromSymlinkedGlobalStorage(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	machineStorage := filepath.Join(base, "machine", ".local", "share", "yolo-jail")
	if err := os.MkdirAll(machineStorage, 0o700); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(base, "isolated-home")
	if err := os.MkdirAll(filepath.Join(home, ".local", "share"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(machineStorage, filepath.Join(home, ".local", "share", "yolo-jail")); err != nil {
		t.Fatal(err)
	}
	isolated := filepath.Join(base, "isolated-traces")
	t.Setenv("HOME", home)
	t.Setenv(TraceStoreDirEnv, isolated)

	wantTraces := filepath.Join(isolated, "traces")
	wantSources := filepath.Join(isolated, "trace-sources")
	if got := TracesDir(); got != wantTraces {
		t.Fatalf("TracesDir = %q, want %q", got, wantTraces)
	}
	if got := TraceSourcesDir(); got != wantSources {
		t.Fatalf("TraceSourcesDir = %q, want %q", got, wantSources)
	}
	for _, path := range []string{wantTraces, wantSources} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("path helper created state at %q: %v", path, err)
		}
	}
}
