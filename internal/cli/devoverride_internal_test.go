package cli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
)

// TestDevOverrideResolveFlagsPinTheResolverContract pins the resolver's argument handling: a missing bin or
// owner, an empty --home or --generated-bin-dir, and an unexpected argument each exit with the corrupt
// code (the launcher treats it as refused) and name the usage. An absent record exits with the absent code.
func TestDevOverrideResolveFlagsPinTheResolverContract(t *testing.T) {
	home := t.TempDir()
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"missing-owner", []string{"--bin=mybin"}, "--bin and --owner are required"},
		{"empty-home", []string{"--bin=mybin", "--owner=p", "--home="}, "--home must not be empty"},
		{"empty-generated", []string{"--bin=mybin", "--owner=p", "--home=" + home, "--generated-bin-dir="}, "--generated-bin-dir must not be empty"},
		{"unexpected-arg", []string{"--bin=mybin", "--owner=p", "extra"}, "unexpected argument"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errw bytes.Buffer
			if code := runDevOverrideResolve(tc.args, &out, &errw); code != entrypoint.DevOverrideResolveCorrupt {
				t.Fatalf("exit %d, want %d; stderr %q", code, entrypoint.DevOverrideResolveCorrupt, errw.String())
			}
			if !strings.Contains(errw.String(), tc.want) {
				t.Fatalf("stderr %q lacks %q", errw.String(), tc.want)
			}
		})
	}
}

// TestDevOverrideResolveAbsentWithExplicitHome pins that a home with no record exits with the absent code and
// prints no target, so the launcher starts nothing.
func TestDevOverrideResolveAbsentWithExplicitHome(t *testing.T) {
	home := t.TempDir()
	var out, errw bytes.Buffer
	code := runDevOverrideResolve([]string{"--bin=mybin", "--owner=p", "--home=" + home,
		"--generated-bin-dir=" + filepath.Join(home, ".yolo", "bin")}, &out, &errw)
	if code != entrypoint.DevOverrideResolveAbsent {
		t.Fatalf("exit %d, want %d; stderr %q", code, entrypoint.DevOverrideResolveAbsent, errw.String())
	}
	if out.Len() != 0 {
		t.Fatalf("absent record printed %q", out.String())
	}
}
