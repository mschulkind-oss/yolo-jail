package httpauthproxy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

func realTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks(t.TempDir()): %v", err)
	}
	return dir
}

func TestReadFencedTokenFileValid(t *testing.T) {
	dir := realTempDir(t)
	tokenPath := filepath.Join(dir, "token")
	const secret = "fb_tok_super_secret_value"
	if err := os.WriteFile(tokenPath, []byte(secret), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	got, err := ReadFencedTokenFile(tokenPath)
	if err != nil {
		t.Fatalf("ReadFencedTokenFile(%q): %v", tokenPath, err)
	}
	if got != secret {
		t.Fatalf("got %q, want %q", got, secret)
	}
	if err := ValidateFencedTokenFile(tokenPath); err != nil {
		t.Fatalf("ValidateFencedTokenFile(%q): %v", tokenPath, err)
	}
}

func TestReadFencedTokenFileAcceptsTrailingLineEnding(t *testing.T) {
	dir := realTempDir(t)
	const secret = "fb_tok_super_secret_value"
	for name, suffix := range map[string]string{"lf": "\n", "crlf": "\r\n"} {
		tokenPath := filepath.Join(dir, "token-"+name)
		if err := os.WriteFile(tokenPath, []byte(secret+suffix), 0o600); err != nil {
			t.Fatalf("WriteFile(%q): %v", suffix, err)
		}
		got, err := ReadFencedTokenFile(tokenPath)
		if err != nil {
			t.Fatalf("ReadFencedTokenFile(suffix %q): %v", suffix, err)
		}
		if got != secret {
			t.Fatalf("ReadFencedTokenFile(suffix %q) = %q, want %q", suffix, got, secret)
		}
		if err := ValidateFencedTokenFile(tokenPath); err != nil {
			t.Fatalf("ValidateFencedTokenFile(suffix %q): %v", suffix, err)
		}
	}
}

func TestReadFencedTokenFileTildeExpansion(t *testing.T) {
	home := realTempDir(t)
	t.Setenv("HOME", home)
	sub := filepath.Join(home, ".config", "flapboard")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	tokenPath := filepath.Join(sub, "token")
	const secret = "tok-tilde-123"
	if err := os.WriteFile(tokenPath, []byte(secret), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	got, err := ReadFencedTokenFile("~/.config/flapboard/token")
	if err != nil {
		t.Fatalf("ReadFencedTokenFile(~/...): %v", err)
	}
	if got != secret {
		t.Fatalf("got %q, want %q", got, secret)
	}
}

func TestReadFencedTokenFileRejectsSymlinksAndTOCTOU(t *testing.T) {
	dir := realTempDir(t)
	realFile := filepath.Join(dir, "real-token")
	const secret = "secret-bytes-never-leak"
	if err := os.WriteFile(realFile, []byte(secret), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	// Leaf symlink
	leafLink := filepath.Join(dir, "leaf-link")
	if err := os.Symlink(realFile, leafLink); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	if _, err := ReadFencedTokenFile(leafLink); err == nil {
		t.Fatal("ReadFencedTokenFile accepted leaf symlink")
	} else if strings.Contains(err.Error(), leafLink) || strings.Contains(err.Error(), secret) {
		t.Fatalf("error leaked path or secret: %v", err)
	}

	// Parent directory symlink
	realSub := filepath.Join(dir, "real-sub")
	if err := os.Mkdir(realSub, 0o700); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	subToken := filepath.Join(realSub, "token")
	if err := os.WriteFile(subToken, []byte(secret), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	parentLink := filepath.Join(dir, "parent-link")
	if err := os.Symlink(realSub, parentLink); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	linkTarget := filepath.Join(parentLink, "token")
	if _, err := ReadFencedTokenFile(linkTarget); err == nil {
		t.Fatal("ReadFencedTokenFile accepted parent symlink")
	} else if strings.Contains(err.Error(), linkTarget) || strings.Contains(err.Error(), secret) {
		t.Fatalf("error leaked path or secret: %v", err)
	}

	// TOCTOU race: swap leaf to symlink after parent directory is validated
	raceDir := filepath.Join(dir, "race")
	if err := os.Mkdir(raceDir, 0o700); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	raceToken := filepath.Join(raceDir, "token")
	if err := os.WriteFile(raceToken, []byte(secret), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	_, err := ReadFencedTokenFile(raceToken, func() {
		_ = os.Remove(raceToken)
		if err := os.Symlink(realFile, raceToken); err != nil {
			t.Fatalf("Symlink in TOCTOU hook: %v", err)
		}
	})
	if err == nil {
		t.Fatal("ReadFencedTokenFile accepted TOCTOU symlink swap")
	}
	if strings.Contains(err.Error(), raceToken) || strings.Contains(err.Error(), secret) {
		t.Fatalf("error leaked path or secret: %v", err)
	}
}

func TestReadFencedTokenFileRejectsBadModeTypeSizeAndContent(t *testing.T) {
	dir := realTempDir(t)

	// Wrong permissions (0644, 0400, 0660)
	for _, perm := range []os.FileMode{0o644, 0o400, 0o660} {
		p := filepath.Join(dir, "perm-"+perm.String())
		const secret = "secret-val-999"
		if err := os.WriteFile(p, []byte(secret), perm); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		if err := os.Chmod(p, perm); err != nil {
			t.Fatalf("Chmod: %v", err)
		}
		if _, err := ReadFencedTokenFile(p); err == nil {
			t.Fatalf("ReadFencedTokenFile accepted mode %v", perm)
		} else if strings.Contains(err.Error(), p) || strings.Contains(err.Error(), secret) {
			t.Fatalf("error leaked path or secret: %v", err)
		}
	}

	// Directory instead of regular file
	subDir := filepath.Join(dir, "subdir")
	if err := os.Mkdir(subDir, 0o600); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	if _, err := ReadFencedTokenFile(subDir); err == nil {
		t.Fatal("ReadFencedTokenFile accepted directory")
	}

	// Empty file
	emptyPath := filepath.Join(dir, "empty")
	if err := os.WriteFile(emptyPath, nil, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if _, err := ReadFencedTokenFile(emptyPath); err == nil {
		t.Fatal("ReadFencedTokenFile accepted empty file")
	}

	// Exactly 8 KiB succeeds
	exactPath := filepath.Join(dir, "exact-8k")
	exactBytes := []byte(strings.Repeat("a", MaxTokenFileSize))
	if err := os.WriteFile(exactPath, exactBytes, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if got, err := ReadFencedTokenFile(exactPath); err != nil || len(got) != MaxTokenFileSize {
		t.Fatalf("ReadFencedTokenFile(8 KiB) = len %d, err %v", len(got), err)
	}

	// > 8 KiB rejected
	tooBigPath := filepath.Join(dir, "too-big")
	tooBigBytes := []byte(strings.Repeat("a", MaxTokenFileSize+1))
	if err := os.WriteFile(tooBigPath, tooBigBytes, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if _, err := ReadFencedTokenFile(tooBigPath); err == nil {
		t.Fatal("ReadFencedTokenFile accepted > 8 KiB file")
	} else if strings.Contains(err.Error(), tooBigPath) || strings.Contains(err.Error(), "aaaa") {
		t.Fatalf("error leaked path or secret: %v", err)
	}

	// Control characters rejected (interior/repeated newline, lone CR, NUL, ESC)
	for _, bad := range []string{"secret-val\n\n", "secret\nval", "secret-val\r", "secret-val\x00en", "secret-val\x1ben"} {
		ctrlPath := filepath.Join(dir, "ctrl")
		if err := os.WriteFile(ctrlPath, []byte(bad), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		if _, err := ReadFencedTokenFile(ctrlPath); err == nil {
			t.Fatalf("ReadFencedTokenFile accepted control char in %q", bad)
		} else if strings.Contains(err.Error(), ctrlPath) || strings.Contains(err.Error(), "secret-val") {
			t.Fatalf("error leaked path or secret: %v", err)
		}
	}

	// Relative or traversal path rejected without leaking path
	for _, rel := range []string{"", "relative/token", "/etc/../tmp/token", "~/../token", "~"} {
		if _, err := ReadFencedTokenFile(rel); err == nil {
			t.Fatalf("ReadFencedTokenFile accepted %q", rel)
		} else if rel != "" && strings.Contains(err.Error(), rel) {
			t.Fatalf("error leaked path %q: %v", rel, err)
		}
	}
}

func TestLoadPolicyFromSettingsDefersFencedFileCheckToPerRequestRead(t *testing.T) {
	dir := realTempDir(t)
	const secret = "pfhp-fenced-host-secret-token"

	writeSettings := func(t *testing.T, name, tokenPath string) string {
		t.Helper()
		raw, err := json.Marshal(map[string]any{
			loopholedecl.SettingKeyHTTPProxyURL:       "http://127.0.0.1:18320",
			loopholedecl.SettingKeyHTTPProxyTokenFile: tokenPath,
		})
		if err != nil {
			t.Fatalf("Marshal settings: %v", err)
		}
		p := filepath.Join(dir, name+".json")
		if err := os.WriteFile(p, raw, 0o600); err != nil {
			t.Fatalf("WriteFile settings: %v", err)
		}
		return p
	}

	okToken := filepath.Join(dir, "ok.token")
	if err := os.WriteFile(okToken, []byte(secret+"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile ok token: %v", err)
	}
	wideToken := filepath.Join(dir, "wide.token")
	if err := os.WriteFile(wideToken, []byte(secret+"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile 0644 token: %v", err)
	}
	linkToken := filepath.Join(dir, "link.token")
	if err := os.Symlink(okToken, linkToken); err != nil {
		t.Fatalf("Symlink token: %v", err)
	}

	// Pack-owned HTTP auth-proxy daemons validate token_file syntax at startup and
	// enforce fenced-file permissions/symlinks per request (returning HTTP 502).
	for _, tc := range []struct {
		name string
		path string
	}{
		{"wide_0644", wideToken},
		{"symlink", linkToken},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := LoadPolicyFromSettings(writeSettings(t, tc.name, tc.path), PolicyOverrides{}); err != nil {
				t.Fatalf("LoadPolicyFromSettings(%s) unexpectedly refused daemon startup: %v", tc.name, err)
			}
			if err := ValidateFencedTokenFile(tc.path); err == nil {
				t.Fatalf("ValidateFencedTokenFile(%s) accepted unfenced file", tc.name)
			} else if strings.Contains(err.Error(), secret) {
				t.Fatalf("ValidateFencedTokenFile(%s) leaked secret: %v", tc.name, err)
			}
		})
	}
}
