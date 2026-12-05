package compat

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeFileInfo struct {
	name string
}

func (f fakeFileInfo) Name() string       { return f.name }
func (f fakeFileInfo) Size() int64        { return 0 }
func (f fakeFileInfo) Mode() fs.FileMode  { return 0o644 }
func (f fakeFileInfo) ModTime() time.Time { return time.Now() }
func (f fakeFileInfo) IsDir() bool        { return false }
func (f fakeFileInfo) Sys() any           { return nil }

func TestDetect_SandVault(t *testing.T) {
	const user = "alice"
	const home = "/Users/alice"
	const marker = "/Users/alice/.config/codeofhonor/sandvault/install"
	const shared = "/Users/Shared/sv-alice"
	const svBin = "/usr/local/bin/sv"

	t.Run("present when marker, account, and shared workspace all exist", func(t *testing.T) {
		files := map[string][]byte{
			marker: []byte("installed\n"),
			svBin:  []byte("#!/bin/bash\nreadonly VERSION=\"1.32.0\"\n"),
		}
		statSet := map[string]bool{
			marker: true,
			shared: true,
			svBin:  true,
		}

		env := &DetectEnv{
			User:    user,
			HomeDir: home,
			WorkDir: filepath.Join(shared, "myproject"),
			ReadFile: func(path string) ([]byte, error) {
				if d, ok := files[path]; ok {
					return d, nil
				}
				return nil, errors.New("not found")
			},
			Stat: func(path string) (fs.FileInfo, error) {
				if statSet[path] {
					return fakeFileInfo{name: filepath.Base(path)}, nil
				}
				return nil, errors.New("not found")
			},
			LookPath: func(file string) (string, error) {
				if file == "sv" {
					return svBin, nil
				}
				return "", errors.New("not found")
			},
			DSCLUserExists: func(account string) (bool, error) {
				if account == "sandvault-alice" {
					return true, nil
				}
				return false, nil
			},
		}

		det, err := Detect(env)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if det.SandVault.Presence != PresencePresent {
			t.Errorf("got Presence %v, want Present", det.SandVault.Presence)
		}
		if det.SandVault.Version != "1.32.0" {
			t.Errorf("got Version %q, want 1.32.0", det.SandVault.Version)
		}
	})

	t.Run("partial when marker exists but account missing", func(t *testing.T) {
		env := &DetectEnv{
			User:    user,
			HomeDir: home,
			WorkDir: shared,
			Stat: func(path string) (fs.FileInfo, error) {
				if path == marker || path == shared {
					return fakeFileInfo{name: filepath.Base(path)}, nil
				}
				return nil, errors.New("not found")
			},
			DSCLUserExists: func(account string) (bool, error) {
				return false, nil
			},
		}

		det, err := Detect(env)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if det.SandVault.Presence != PresencePartial {
			t.Errorf("got Presence %v, want Partial", det.SandVault.Presence)
		}
		if !strings.Contains(det.SandVault.PartialReason, "missing account sandvault-alice") {
			t.Errorf("got PartialReason %q, want naming missing account", det.SandVault.PartialReason)
		}
	})

	t.Run("partial when account exists but shared workspace missing", func(t *testing.T) {
		env := &DetectEnv{
			User:    user,
			HomeDir: home,
			WorkDir: "/tmp",
			Stat: func(path string) (fs.FileInfo, error) {
				if path == marker {
					return fakeFileInfo{name: filepath.Base(path)}, nil
				}
				return nil, errors.New("not found")
			},
			DSCLUserExists: func(account string) (bool, error) {
				return true, nil
			},
		}

		det, err := Detect(env)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if det.SandVault.Presence != PresencePartial {
			t.Errorf("got Presence %v, want Partial", det.SandVault.Presence)
		}
		if !strings.Contains(det.SandVault.PartialReason, "missing shared workspace") {
			t.Errorf("got PartialReason %q, want naming missing shared workspace", det.SandVault.PartialReason)
		}
	})

	t.Run("absent when neither marker nor account exist", func(t *testing.T) {
		env := &DetectEnv{
			User:    user,
			HomeDir: home,
			WorkDir: "/tmp",
			Stat: func(path string) (fs.FileInfo, error) {
				return nil, errors.New("not found")
			},
			DSCLUserExists: func(account string) (bool, error) {
				return false, nil
			},
		}

		det, err := Detect(env)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if det.SandVault.Presence != PresenceAbsent {
			t.Errorf("got Presence %v, want Absent", det.SandVault.Presence)
		}
	})
}

func TestDetect_Safehouse(t *testing.T) {
	const workdir = "/Users/alice/projects/webapp"
	const home = "/Users/alice"
	const safehouseBin = "/usr/local/bin/safehouse"

	t.Run("present from .safehouse file in workdir", func(t *testing.T) {
		dotSafehouse := filepath.Join(workdir, ".safehouse")
		env := &DetectEnv{
			HomeDir: home,
			WorkDir: workdir,
			Stat: func(path string) (fs.FileInfo, error) {
				if path == dotSafehouse {
					return fakeFileInfo{name: ".safehouse"}, nil
				}
				return nil, errors.New("not found")
			},
			LookPath: func(file string) (string, error) {
				if file == "safehouse" {
					return safehouseBin, nil
				}
				return "", errors.New("not found")
			},
			ReadFile: func(path string) ([]byte, error) {
				if path == safehouseBin {
					return []byte("#!/bin/bash\nVERSION=\"0.12.0\"\n"), nil
				}
				return nil, errors.New("not found")
			},
		}

		det, err := Detect(env)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if det.Safehouse.Presence != PresencePresent {
			t.Errorf("got Presence %v, want Present", det.Safehouse.Presence)
		}
		if det.Safehouse.Version != "0.12.0" {
			t.Errorf("got Version %q, want 0.12.0", det.Safehouse.Version)
		}
	})

	t.Run("present from SAFEHOUSE_* env var", func(t *testing.T) {
		env := &DetectEnv{
			HomeDir: home,
			WorkDir: workdir,
			Environ: func() []string {
				return []string{"PATH=/usr/bin", "SAFEHOUSE_ADD_DIRS=/extra"}
			},
			Stat: func(path string) (fs.FileInfo, error) {
				return nil, errors.New("not found")
			},
		}

		det, err := Detect(env)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if det.Safehouse.Presence != PresencePresent {
			t.Errorf("got Presence %v, want Present", det.Safehouse.Presence)
		}
	})

	t.Run("present from trusted-workdirs", func(t *testing.T) {
		trustedFile := filepath.Join(home, ".config", "safehouse", "trusted-workdirs")
		env := &DetectEnv{
			HomeDir: home,
			WorkDir: workdir,
			ReadFile: func(path string) ([]byte, error) {
				if path == trustedFile {
					return []byte("/other/dir\n" + workdir + "\n"), nil
				}
				return nil, errors.New("not found")
			},
			Stat: func(path string) (fs.FileInfo, error) {
				return nil, errors.New("not found")
			},
		}

		det, err := Detect(env)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if det.Safehouse.Presence != PresencePresent {
			t.Errorf("got Presence %v, want Present", det.Safehouse.Presence)
		}
	})

	t.Run("present from argv passed", func(t *testing.T) {
		env := &DetectEnv{
			HomeDir: home,
			WorkDir: workdir,
			Argv:    []string{"--enable=chromium-headless", "claude"},
			Stat: func(path string) (fs.FileInfo, error) {
				return nil, errors.New("not found")
			},
		}

		det, err := Detect(env)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if det.Safehouse.Presence != PresencePresent {
			t.Errorf("got Presence %v, want Present", det.Safehouse.Presence)
		}
	})

	t.Run("partial when safehouse is on PATH but no triggers", func(t *testing.T) {
		env := &DetectEnv{
			HomeDir: home,
			WorkDir: workdir,
			Stat: func(path string) (fs.FileInfo, error) {
				return nil, errors.New("not found")
			},
			LookPath: func(file string) (string, error) {
				if file == "safehouse" {
					return safehouseBin, nil
				}
				return "", errors.New("not found")
			},
			ReadFile: func(path string) ([]byte, error) {
				if path == safehouseBin {
					return []byte("#!/bin/bash\nVERSION=\"0.12.0\"\n"), nil
				}
				return nil, errors.New("not found")
			},
		}

		det, err := Detect(env)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if det.Safehouse.Presence != PresencePartial {
			t.Errorf("got Presence %v, want Partial", det.Safehouse.Presence)
		}
		if !det.Safehouse.IsPartial {
			t.Errorf("expected IsPartial=true")
		}
	})
}

func TestDetect_BothDetected(t *testing.T) {
	const user = "alice"
	const home = "/Users/alice"
	const marker = "/Users/alice/.config/codeofhonor/sandvault/install"
	const shared = "/Users/Shared/sv-alice"
	const workdir = "/Users/Shared/sv-alice/myproject"
	dotSafehouse := filepath.Join(workdir, ".safehouse")

	env := &DetectEnv{
		User:    user,
		HomeDir: home,
		WorkDir: workdir,
		Stat: func(path string) (fs.FileInfo, error) {
			if path == marker || path == shared || path == dotSafehouse {
				return fakeFileInfo{name: filepath.Base(path)}, nil
			}
			return nil, errors.New("not found")
		},
		DSCLUserExists: func(account string) (bool, error) {
			return account == "sandvault-alice", nil
		},
	}

	det, err := Detect(env)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !det.BothDetected() {
		t.Fatalf("expected BothDetected=true")
	}
	err = det.RefusalIfBoth("import")
	if err == nil {
		t.Fatalf("expected refusal when both detected, got nil")
	}
	refusal, ok := err.(*RefusalError)
	if !ok || !strings.Contains(refusal.NextStep, "yolo import sandvault") {
		t.Errorf("expected NextStep naming both spellings, got %v", refusal.NextStep)
	}
}
