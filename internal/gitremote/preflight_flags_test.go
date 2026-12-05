package gitremote

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestPreparePushAcceptsForceFlagsAndBareBranches(t *testing.T) {
	for _, tc := range []struct {
		name      string
		args      []string
		tag       string // a tag created with the branch's name
		wantError string
	}{
		{name: "force-with-lease", args: []string{"--force-with-lease", "main:refs/heads/main"}},
		{name: "force-with-lease-value", args: []string{"--force-with-lease=main", "main:refs/heads/main"}},
		{name: "force", args: []string{"--force", "main:refs/heads/main"}},
		{name: "short-force", args: []string{"-f", "main:refs/heads/main"}},
		{name: "bare-branch", args: []string{"patch/pi"}},
		{name: "bare-branch-plus", args: []string{"+patch/pi"}},
		{name: "missing-branch", args: []string{"nope"}, wantError: "ambiguous or not supported"},
		{name: "ambiguous-with-tag", args: []string{"patch/pi"}, tag: "patch/pi", wantError: "ambiguous or not supported"},
		{name: "full-ref-without-colon", args: []string{"refs/heads/main"}, wantError: "ambiguous or not supported"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			work, _, remote, endpoint, shimDir, packets := gitPreflightFixture(t)
			t.Setenv("YOLO_TEST_GIT_HELPER", "1")
			t.Setenv(EndpointEnv, endpoint)
			t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
			t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
			t.Setenv("PATH", shimDir+string(os.PathListSeparator)+os.Getenv("PATH"))
			git := func(args ...string) {
				t.Helper()
				c := exec.Command("git", args...)
				c.Dir = work
				if b, e := c.CombinedOutput(); e != nil {
					t.Fatalf("git %v: %v: %s", args, e, b)
				}
			}
			git("branch", "patch/pi")
			if tc.tag != "" {
				git("tag", tc.tag)
			}
			args := tc.args
			got, err := PreparePush(remote, args, work)
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("want %s, got %+v %v", tc.wantError, got, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			wantRef := "refs/heads/main"
			if strings.Contains(tc.name, "bare") {
				wantRef = "refs/heads/patch/pi"
			}
			if len(got.Commands) != 1 || got.Commands[0].Ref != wantRef {
				t.Fatalf("candidate %+v, want ref %s", got, wantRef)
			}
			<-packets
			<-packets
		})
	}
}

func TestPrepareAccessProposalAcceptsForceFlags(t *testing.T) {
	for _, flag := range []string{"--force-with-lease", "--force-with-lease=main", "--force", "-f"} {
		if !isForcePushFlag(flag) {
			t.Errorf("%s is not accepted", flag)
		}
	}
	if isForcePushFlag("--tags") || isForcePushFlag("--force-with") {
		t.Error("an unsupported flag was accepted")
	}
}

func TestResolveBareBranchRefusesAmbiguousAndUnsupportedNames(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir = dir
		c.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
			"GIT_AUTHOR_NAME=f", "GIT_AUTHOR_EMAIL=f@example.invalid", "GIT_COMMITTER_NAME=f", "GIT_COMMITTER_EMAIL=f@example.invalid")
		if b, e := c.CombinedOutput(); e != nil {
			t.Fatalf("git %v: %v: %s", args, e, b)
		}
	}
	git("init", "-q")
	git("commit", "-q", "--allow-empty", "-m", "first")
	git("branch", "patch/pi")
	git("branch", "both")
	git("tag", "both")
	for spec, want := range map[string]string{
		"patch/pi":     "refs/heads/patch/pi:refs/heads/patch/pi",
		"+patch/pi":    "+refs/heads/patch/pi:refs/heads/patch/pi",
		"both":         "",
		"missing":      "",
		"refs/heads/x": "",
		"patch/*":      "",
		"-f":           "",
		"HEAD":         "",
	} {
		got, err := resolveBareBranch(context.Background(), dir, spec)
		if err != nil || got != want {
			t.Errorf("%q: got %q, %v; want %q", spec, got, err, want)
		}
	}
}
