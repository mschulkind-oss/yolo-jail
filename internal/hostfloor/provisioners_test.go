package hostfloor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

// lookupOnly is a launch PATH lookup that finds the named programs and nothing else.
func lookupOnly(have ...string) func(string) (string, error) {
	return func(bin string) (string, error) {
		for _, h := range have {
			if h == bin {
				return "/launch/" + bin, nil
			}
		}
		return "", errors.New("not found")
	}
}

// TestOutrankerGivesAProgramToTheManagerTheOrderRanksFirst (PS-D12): a program leaves the floor
// only when the user's order ranks a manager above the pack's recipe AND that manager is on the
// launch PATH with a recipe for it. No order, a manager this PATH lacks, a manager the pack hints
// nothing for, `pack` ranked first, and a fork's program all keep the floor's entry.
func TestOutrankerGivesAProgramToTheManagerTheOrderRanksFirst(t *testing.T) {
	npm := npmProgram("opencode", "opencode", "opencode-ai")
	npm.Install.InstallHints = map[string]string{"brew": "opencode", "pacman": "opencode"}
	fork := Program{Pack: "pi", Install: packdecl.Install{Kind: packdecl.InstallKindSource, Bin: "pi",
		InstallHints: map[string]string{"brew": "pi-coding-agent"}}}
	order := func(o ...string) func(string) []string { return func(string) []string { return o } }
	for _, c := range []struct {
		name  string
		order func(string) []string
		path  []string
		p     Program
		want  string
	}{
		{"brew first, on PATH", order("brew"), []string{"brew"}, npm, "ranks brew first for opencode"},
		{"brew first, absent; pacman next", order("brew", "pacman"), []string{"pacman"}, npm, "ranks pacman first"},
		{"no order", order(), []string{"brew"}, npm, ""},
		{"manager not on PATH", order("brew"), nil, npm, ""},
		{"manager with no recipe", order("apt"), []string{"apt"}, npm, ""},
		{"the pack's recipe first", order("pack", "brew"), []string{"brew"}, npm, ""},
		{"a fork's program", order("brew"), []string{"brew"}, fork, ""},
		// PS-D2: nix ranked first stays in the floor (Outranking returns "", "") because the floor
		// itself builds the flake.lock-pinned nix closure into the program's floor entry.
		{"nix first, on PATH", order("nix", "brew"), []string{"nix", "brew"},
			Program{Pack: "x", Install: packdecl.Install{Kind: "npm", Bin: "x",
				InstallHints: map[string]string{"nix": "x", "brew": "x"}}}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := Outranker(c.order, lookupOnly(c.path...))(c.p)
			if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
				t.Errorf("Outranked = %q, want %q", got, c.want)
			}
		})
	}
}

func TestNixRecipeForAndParseNixPackages(t *testing.T) {
	npm := npmProgram("nixcli", "nixcli", "nixcli-pkg")
	npm.Install.InstallHints = map[string]string{"nix": "nixcli", "brew": "nixcli"}
	fork := Program{Pack: "pi", Install: packdecl.Install{Kind: packdecl.InstallKindSource, Bin: "pi",
		InstallHints: map[string]string{"nix": "pi"}}}
	order := func(o ...string) func(string) []string { return func(string) []string { return o } }

	if got := NixRecipeFor(order("nix", "pack"), lookupOnly("nix"))(npm); got != "nixcli" {
		t.Errorf("NixRecipeFor(nix first) = %q, want nixcli", got)
	}
	if got := NixRecipeFor(order("pack", "nix"), lookupOnly("nix"))(npm); got != "" {
		t.Errorf("NixRecipeFor(pack first) = %q, want empty", got)
	}
	if got := NixRecipeFor(order("nix"), lookupOnly())(npm); got != "" {
		t.Errorf("NixRecipeFor(nix absent) = %q, want empty", got)
	}
	if got := NixRecipeFor(order("nix"), lookupOnly("nix"))(fork); got != "" {
		t.Errorf("NixRecipeFor(fork) = %q, want empty", got)
	}

	if got := ParseNixPackages("nixpkgs#hello ripgrep && echo done"); !reflect.DeepEqual(got, []string{"hello", "ripgrep"}) {
		t.Errorf("ParseNixPackages = %v, want [hello ripgrep]", got)
	}
}

// TestFloorBuildsNixClosureWhenOrderRanksNixFirst (PS-D2): using an injected nix builder,
// verifies that a nix-ranked floor program builds a closure GC-rooted inside Floor.Dir, never
// invokes npm, records Via="nix", becomes Current on subsequent Ensure, and marks Pending when
// the order flips back to pack.
func TestFloorBuildsNixClosureWhenOrderRanksNixFirst(t *testing.T) {
	dir := t.TempDir()
	storeOut := filepath.Join(t.TempDir(), "nix-store-abc-yolo-noncontainer-packages")
	if err := os.MkdirAll(filepath.Join(storeOut, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(storeOut, "bin", "nixcli"), []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	prog := npmProgram("nixpack", "nixcli", "nixcli-pkg")
	prog.Install.InstallHints = map[string]string{"nix": "nixcli"}
	activeOrder := []string{"nix", "pack"}
	var builtPkgs [][]string
	var builtOutLinks []string

	f := &Floor{
		Dir:       dir,
		GOOS:      "linux",
		GOARCH:    "amd64",
		Outranked: Outranker(func(string) []string { return activeOrder }, lookupOnly("nix")),
		NixRecipe: NixRecipeFor(func(string) []string { return activeOrder }, lookupOnly("nix")),
		BuildNixClosure: func(_ context.Context, pkgs []string, outLink string) (string, error) {
			builtPkgs = append(builtPkgs, pkgs)
			builtOutLinks = append(builtOutLinks, outLink)
			if err := os.Symlink(storeOut, outLink); err != nil {
				return "", err
			}
			return storeOut, nil
		},
	}

	st, outcome, err := f.Ensure(context.Background(), prog)
	if err != nil {
		t.Fatalf("Ensure(nix): %v", err)
	}
	if outcome != Installed || st.Disposition != Provisioned || st.Record == nil {
		t.Fatalf("Ensure(nix) = (%v, %+v), want Installed/Provisioned", outcome, st)
	}
	if st.Record.Via != NixProvisioner || st.Record.Declared != "nixcli" {
		t.Errorf("record Via/Declared = (%q, %q), want (nix, nixcli)", st.Record.Via, st.Record.Declared)
	}
	if len(builtPkgs) != 1 || !reflect.DeepEqual(builtPkgs[0], []string{"nixcli"}) {
		t.Errorf("builtPkgs = %v, want [[nixcli]]", builtPkgs)
	}
	if len(builtOutLinks) != 1 || !strings.HasPrefix(builtOutLinks[0], dir+string(filepath.Separator)) {
		t.Errorf("outLink %q must be rooted inside Floor.Dir %q", builtOutLinks, dir)
	}
	launcherBytes, err := os.ReadFile(st.Launcher)
	if err != nil {
		t.Fatalf("read launcher: %v", err)
	}
	if !strings.Contains(string(launcherBytes), filepath.Join(storeOut, "bin", "nixcli")) {
		t.Errorf("launcher does not exec store binary:\n%s", string(launcherBytes))
	}

	// Second Ensure is Current and does not rebuild.
	_, outcome2, err := f.Ensure(context.Background(), prog)
	if err != nil || outcome2 != Current || len(builtPkgs) != 1 {
		t.Fatalf("second Ensure = (%v, %v, builds=%d), want Current with 1 build", outcome2, err, len(builtPkgs))
	}

	// Flipping order back to pack marks Status Pending for npm.
	activeOrder = []string{"pack"}
	stAfter := f.Status(prog)
	if !strings.Contains(stAfter.Pending, "via npm, not nix") {
		t.Errorf("Status after order change: Pending = %q, want mention of npm vs nix", stAfter.Pending)
	}
}
