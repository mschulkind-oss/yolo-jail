package entrypoint

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestConfigureScratchPermissionsDirs(t *testing.T) {
	dir := t.TempDir()
	readOnlyDir := filepath.Join(dir, "scratch")
	// Start with mode 0555, mimicking Nix derivation directories.
	if err := os.Mkdir(readOnlyDir, 0o555); err != nil {
		t.Fatal(err)
	}

	configureScratchPermissionsDirs(testEnv(t), readOnlyDir)

	fi, err := os.Stat(readOnlyDir)
	if err != nil {
		t.Fatal(err)
	}
	if got := fi.Mode().Perm(); got != 0o777 {
		t.Errorf("dir perm = %o, want 777", got)
	}
	if fi.Mode()&os.ModeSticky == 0 {
		t.Errorf("dir mode = %v, want sticky bit set", fi.Mode())
	}
}

func TestConfigureScratchPermissionsDirsIgnoresMissing(t *testing.T) {
	// Must not panic or error on non-existent directories.
	configureScratchPermissionsDirs(testEnv(t), "/nonexistent/path/that/does/not/exist")
}

// The boot writer must run once, with explicit paths that bypass the interactive
// wrapper defaults. A failure remains best-effort but must expose its exit status.
func TestGenerateLdCacheSingleWriterAndFailure(t *testing.T) {
	for _, status := range []int{0, 23} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			dir := t.TempDir()
			calls := filepath.Join(dir, "calls")
			t.Setenv("LDCONFIG_CALLS", calls)
			fakeBin(t, "ldconfig", `printf 'call\n' >> "$LDCONFIG_CALLS"
printf '<%s>\n' "$@" >> "$LDCONFIG_CALLS"
exit `+strconv.Itoa(status))
			extra := filepath.Join(dir, "extra")
			if err := os.Mkdir(extra, 0o755); err != nil {
				t.Fatal(err)
			}
			regular := filepath.Join(dir, "regular")
			if err := os.WriteFile(regular, nil, 0o644); err != nil {
				t.Fatal(err)
			}
			e, stderr, logOnly := loudEnv(t)
			generateLdCache(e, extra, filepath.Join(dir, "missing"), regular)
			got, err := os.ReadFile(calls)
			if err != nil {
				t.Fatal(err)
			}
			want := "call\n<-C>\n</run/ld.so.cache>\n<-f>\n</etc/ld.so.conf>\n<" + extra + ">\n"
			if string(got) != want {
				t.Errorf("writer calls/arguments = %q, want %q", got, want)
			}
			if status == 0 {
				if stderr.Len() != 0 {
					t.Errorf("successful writer warned: %s", stderr)
				}
				mustContain(t, "successful cache writer", logOnly, "ldconfig (populate /run/ld.so.cache): ok")
			} else {
				mustContain(t, "failed cache writer", stderr, "ldconfig (populate /run/ld.so.cache)", "failed", "exit status 23", "boot continues")
				if strings.Contains(logOnly.String(), "ldconfig (populate /run/ld.so.cache): ok") {
					t.Error("failed writer recorded success")
				}
			}
		})
	}
}
