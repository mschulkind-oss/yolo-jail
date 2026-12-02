package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/tapprograms"
)

func TestHostReadinessActInstallsMissingBrewTapProgramAndKeepsSecretHostOnly(t *testing.T) {
	// Ensure we are treated as host (not in-jail) for this test.
	t.Setenv("YOLO_JAIL", "")

	// Outranking always hands via=brew to brew (PT-D14).
	outrank := hostfloor.Outranking(func(string) []string { return nil }, nil)
	via, remedy := outrank(hostfloor.Program{
		Pack:    "private-tools",
		Install: packdecl.Install{Kind: packdecl.InstallKindBrew, Bin: "swarf", Formula: "mschulkind-oss/tap/swarf"},
	})
	if via != packdecl.ViaBrew || remedy != "brew install mschulkind-oss/tap/swarf" {
		t.Fatalf("Outranking = (%q, %q), want (%q, %q)", via, remedy, packdecl.ViaBrew, "brew install mschulkind-oss/tap/swarf")
	}

	packs := []*packload.Pack{{
		Name: "private-tools",
		Decl: &packdecl.Manifest{
			Contributes: []packdecl.Contribution{
				{Kind: packdecl.KindProgram, Bin: "swarf", Via: packdecl.ViaBrew, Formula: "mschulkind-oss/tap/swarf"},
			},
		},
	}}

	origFetcher := hostBrewTapFetcher
	origLook := hostBrewTapLookPath
	t.Cleanup(func() {
		hostBrewTapFetcher = origFetcher
		hostBrewTapLookPath = origLook
	})

	// Case 1: absent on launch PATH -> runs `brew install mschulkind-oss/tap/swarf` with no --os/--arch.
	var sawArgs []string
	hostBrewTapLookPath = func(string) (string, error) { return "", os.ErrNotExist }
	hostBrewTapFetcher = func() *tapprograms.Fetcher {
		return &tapprograms.Fetcher{
			Dir:      t.TempDir(),
			LookPath: func(string) (string, error) { return "/opt/homebrew/bin/brew", nil },
			Environ:  func() []string { return nil },
			RunCmd: func(_ context.Context, _ string, args []string, _ []string) tapprograms.CmdResult {
				sawArgs = append([]string(nil), args...)
				return tapprograms.CmdResult{}
			},
		}
	}
	var errw bytes.Buffer
	_, rc := hostReadinessAct(packs, []string{"swarf", "--version"}, &errw, &run.ActInterrupt{})
	if rc != 0 {
		t.Fatalf("rc = %d, stderr:\n%s", rc, errw.String())
	}
	if strings.Join(sawArgs, " ") != "install mschulkind-oss/tap/swarf" {
		t.Errorf("brew args = %v, want [install mschulkind-oss/tap/swarf]", sawArgs)
	}

	// Case 2: failure refuses, names YOLO_ALLOW_MISSING_PROGRAMS, and leaks no raw stderr.
	const secret = "ghp_HOST_INSTALL_SECRET_123"
	hostBrewTapFetcher = func() *tapprograms.Fetcher {
		return &tapprograms.Fetcher{
			Dir:      t.TempDir(),
			LookPath: func(string) (string, error) { return "/opt/homebrew/bin/brew", nil },
			Environ:  func() []string { return nil },
			RunCmd: func(_ context.Context, _ string, _ []string, _ []string) tapprograms.CmdResult {
				return tapprograms.CmdResult{
					ExitCode: 1,
					Err:      errors.New("exit 1"),
					Stderr:   []byte("Authorization: Bearer " + secret + "\n"),
				}
			},
		}
	}
	errw.Reset()
	_, rc = hostReadinessAct(packs, []string{"swarf"}, &errw, &run.ActInterrupt{})
	if rc == 0 {
		t.Fatal("expected nonzero exit on failed brew install")
	}
	out := errw.String()
	if strings.Contains(out, secret) {
		t.Fatalf("host readiness refusal leaked brew stderr secret:\n%s", out)
	}
	for _, want := range []string{"mschulkind-oss/tap/swarf", paths.AllowMissingProgramsEnv} {
		if !strings.Contains(out, want) {
			t.Errorf("host readiness refusal missing %q:\n%s", want, out)
		}
	}
}
