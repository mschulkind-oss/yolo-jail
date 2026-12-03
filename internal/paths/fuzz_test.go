package paths

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// scopeFixture pins HOME once, outside f.Fuzz, to a real, symlink-free directory so the
// lexical oracles below and the rule's resolved comparison agree on spelling.
func scopeFixture(f *testing.F) string {
	h, err := filepath.EvalSymlinks(f.TempDir())
	if err != nil {
		f.Fatal(err)
	}
	f.Setenv("HOME", h)
	return h
}

func underOrEqualLexical(child, base string) bool {
	return child == base || strings.HasPrefix(child, base+string(filepath.Separator))
}

// FuzzWorkspaceScopeBreach asserts the credential-boundary rule never lets through a
// lexically cleaned workspace that is or contains $HOME, ~/.config/yolo-jail or
// ~/.local/share/yolo-jail, or sits inside the latter two outside the captures store, and that
// the writable-source and explicit-home spellings never grant the captures exemption.
func FuzzWorkspaceScopeBreach(f *testing.F) {
	home := scopeFixture(f)
	roots := []string{
		home,
		filepath.Join(home, ".config", "yolo-jail"),
		filepath.Join(home, ".local", "share", "yolo-jail"),
	}
	captures := filepath.Join(roots[2], "captures")

	f.Add(uint8(0), uint8(0), "")
	f.Add(uint8(1), uint8(0), "")
	f.Add(uint8(2), uint8(0), "")
	f.Add(uint8(0), uint8(1), "../..")
	f.Add(uint8(1), uint8(2), "packs/x")
	f.Add(uint8(2), uint8(2), "captures/staging/a")
	f.Add(uint8(2), uint8(2), "captures")
	f.Add(uint8(2), uint8(2), "captures/../approvals")
	f.Add(uint8(2), uint8(2), "./a/../b/")
	f.Add(uint8(1), uint8(2), "a\x00b")

	f.Fuzz(func(t *testing.T, which, mode uint8, suffix string) {
		base := roots[int(which)%len(roots)]
		var ws string
		inside := false
		switch mode % 3 {
		case 0: // the root itself, with a noisy spelling
			ws = filepath.Clean(base + "/./" + suffix + "/..")
			if !underOrEqualLexical(base, ws) {
				return
			}
		case 1: // an ancestor of the root
			ws = base
			for n := len(suffix) % 8; n > 0 && ws != string(filepath.Separator); n-- {
				ws = filepath.Dir(ws)
			}
			ws = filepath.Clean(ws)
		default: // inside the root
			ws = filepath.Clean(base + string(filepath.Separator) + suffix)
			inside = underOrEqualLexical(ws, base)
		}
		contains := false
		for _, r := range roots {
			if underOrEqualLexical(r, ws) {
				contains = true
			}
		}
		insideYolo := inside && base != home
		if !contains && !insideYolo {
			return
		}
		exempt := !contains && underOrEqualLexical(ws, captures)

		if b := WorkspaceScopeBreach(ws); b == nil && !exempt {
			t.Fatalf("WorkspaceScopeBreach(%q) = nil under HOME %q", ws, home)
		}
		if b := WritableSourceScopeBreach(ws); b == nil {
			t.Fatalf("WritableSourceScopeBreach(%q) = nil under HOME %q", ws, home)
		}
		if b := WorkspaceScopeBreachUnder(ws, home); b == nil {
			t.Fatalf("WorkspaceScopeBreachUnder(%q, %q) = nil", ws, home)
		}
	})
}

// FuzzGuestRealHome asserts GuestRealHome ignores a YOLO_DARWIN_REAL_HOME that is not
// absolute, not a directory or not owned by the current effective uid, and accepts the
// cleaned path of one that is. Every fixture lives under the test's own temp dir.
func FuzzGuestRealHome(f *testing.F) {
	f.Add(uint8(0), "")
	f.Add(uint8(0), "relative/dir")
	f.Add(uint8(0), "~")
	f.Add(uint8(0), "\x00")
	f.Add(uint8(1), "name")
	f.Add(uint8(2), "home")
	f.Add(uint8(2), "a/../home")
	f.Add(uint8(3), "")
	f.Add(uint8(4), "missing")

	f.Fuzz(func(t *testing.T, mode uint8, s string) {
		dir := t.TempDir()
		var val, want string
		switch mode % 5 {
		case 0: // arbitrary spelling: only a relative or empty one has a fixed answer
			if filepath.IsAbs(s) || strings.ContainsRune(s, 0) {
				return
			}
			val = s
		case 1: // an absolute path to a regular file
			name := filepath.Base(filepath.Clean("/" + s))
			if name == "/" || strings.ContainsRune(name, 0) {
				return
			}
			val = filepath.Join(dir, name)
			if err := os.WriteFile(val, nil, 0o600); err != nil {
				return
			}
		case 2: // our own directory, spelled with noise
			if strings.ContainsRune(s, 0) {
				return
			}
			sub := filepath.Join(dir, "home")
			if err := os.Mkdir(sub, 0o700); err != nil {
				t.Fatal(err)
			}
			val = sub + "/./"
			want = sub
		case 3: // a directory somebody else owns
			if os.Geteuid() == 0 {
				return
			}
			val = "/"
		default: // an absolute path that does not exist
			name := filepath.Base(filepath.Clean("/" + s))
			if name == "/" || strings.ContainsRune(name, 0) {
				return
			}
			val = filepath.Join(dir, "absent", name)
		}
		t.Setenv(DarwinRealHomeEnv, val)
		if got := GuestRealHome(); got != want {
			t.Fatalf("GuestRealHome() with %s=%q = %q, want %q", DarwinRealHomeEnv, val, got, want)
		}
	})
}
