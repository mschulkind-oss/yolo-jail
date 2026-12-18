package packdecl

import (
	"strings"
	"testing"
)

func TestIsolatedHomeTOMLAndProjection(t *testing.T) {
	tomlBody := `
name = "fixture"
description = "Fixture with isolated_home"

[[program]]
bin = "fixture"
via = "installer"
url = "https://example.com/install.sh"

[[state]]
at = ".tool"

[isolated_home]
dir = ".tool/sub"
local_dirs = ["brain", "conversations"]
shared = ["auth.json", "settings.json"]
shared_home = [".tool/config"]
`
	m, probs := DecodeTOML([]byte(tomlBody))
	if len(probs) != 0 {
		t.Fatalf("unexpected problems: %v", probs)
	}
	ih := m.IsolatedHome()
	if ih == nil {
		t.Fatal("expected IsolatedHome() != nil")
	}
	if ih.Dir != ".tool/sub" {
		t.Fatalf("Dir = %q, want .tool/sub", ih.Dir)
	}
	if len(ih.LocalDirs) != 2 || ih.LocalDirs[0] != "brain" {
		t.Fatalf("LocalDirs = %v", ih.LocalDirs)
	}
	if len(ih.Shared) != 2 || ih.Shared[0] != "auth.json" {
		t.Fatalf("Shared = %v", ih.Shared)
	}
	if len(ih.SharedHome) != 1 || ih.SharedHome[0] != ".tool/config" {
		t.Fatalf("SharedHome = %v", ih.SharedHome)
	}
	// Defensive copy check
	ih.Shared[0] = "mutated"
	if m.IsolatedHome().Shared[0] != "auth.json" {
		t.Fatal("IsolatedHome() did not return a defensive copy")
	}

	installs := m.InstallContributions()
	if len(installs) != 1 || installs[0].Bin != "fixture" {
		t.Fatalf("InstallContributions = %+v, want [fixture]", installs)
	}
	in := installs[0]
	if in.IsolatedHome == nil || in.IsolatedHome.Dir != ".tool/sub" {
		t.Fatalf("Install.IsolatedHome = %+v, want .tool/sub", in.IsolatedHome)
	}
}

func TestIsolatedHomeValidation(t *testing.T) {
	cases := []struct {
		name    string
		json    string
		wantSub string
	}{
		{
			name:    "empty dir",
			json:    `{"isolated_home":{"dir":""},"contributes":[{"kind":"state","at":".tool"}]}`,
			wantSub: "isolated_home.dir: is required",
		},
		{
			name:    "dir not under state",
			json:    `{"isolated_home":{"dir":".other/sub"},"contributes":[{"kind":"state","at":".tool"}]}`,
			wantSub: "is not under or equal to one of this pack's state dirs",
		},
		{
			name:    "lock file in shared",
			json:    `{"isolated_home":{"dir":".tool/sub","shared":["auth.json.lock"]},"contributes":[{"kind":"state","at":".tool"}]}`,
			wantSub: "is a lock file",
		},
		{
			name:    "shared_home overlaps dir",
			json:    `{"isolated_home":{"dir":".tool/sub","shared_home":[".tool/sub/settings.json"]},"contributes":[{"kind":"state","at":".tool"}]}`,
			wantSub: "overlaps isolated_home.dir",
		},
		{
			name:    "local_dirs collides with shared",
			json:    `{"isolated_home":{"dir":".tool/sub","shared":["cache"],"local_dirs":["cache/"]},"contributes":[{"kind":"state","at":".tool"}]}`,
			wantSub: "collides with isolated_home.shared",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, probs := Decode([]byte(tc.json))
			joined := strings.Join(probs, "\n")
			if !strings.Contains(joined, tc.wantSub) {
				t.Fatalf("problems = %q, want substring %q", joined, tc.wantSub)
			}
		})
	}
}
