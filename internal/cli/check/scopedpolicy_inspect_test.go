package check

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

const (
	scopedAWSAuthUser = "packs = [\"aws\", \"aws-auth\"]\n[allow.aws-auth]\nprofile = \"fixture\"\nunnarrowed = true\n"
	scopedUserScopes  = "[scopes.reports]\nsource = \"aws\"\nresource = \"s3://b/reports/\"\n[contexts.finance]\nsource = \"aws\"\nprofile = \"SECRET_PROFILE_VALUE\"\n"
	scopedAskNoRead   = "[scopes.team]\nsource = \"aws\"\nresource = \"s3://b/team/\"\n[scopes.team.requests.working_set]\nput_objects = true\n[scopes.team.requests.all]\nput_objects = true\n"
)

func runScopedCheck(t *testing.T, user, project string) string {
	t.Helper()
	var out bytes.Buffer
	opts := warnChannelFixture(t, &out, "")
	// A private embedded-pack cache: the shared TMPDIR base is released by concurrent test
	// binaries, and a missing pack made the aws source unresolvable under the sharded gate.
	t.Cleanup(packload.OverrideEmbeddedCacheDir(t.TempDir()))
	t.Setenv("PATH", t.TempDir())
	t.Setenv("YOLO_USER_LAYER", "")
	writeCheckFile(t, filepath.Join(os.Getenv("HOME"), ".config", "yolo-jail", "config.toml"), user, 0o600)
	if project != "" {
		writeCheckFile(t, filepath.Join(opts.Workspace, "yolo-jail.toml"), project, 0o600)
	}
	if exit := Check(opts); exit != 0 {
		t.Fatalf("check exit = %d:\n%s", exit, out.String())
	}
	return stripANSI(out.String())
}

func bypassBlock(t *testing.T, got string) string {
	t.Helper()
	const start, end = "[WARN] aws with un-narrowed aws-auth", "access is absent."
	i := strings.Index(got, start)
	j := strings.Index(got, end)
	if i < 0 || j < i {
		t.Fatalf("the aws-auth bypass warning is missing:\n%s", got)
	}
	return got[i : j+len(end)]
}

// F9: aws-auth beside the broker keeps its behavior and its full-check report byte for byte when
// scoped policy is authored: the scoped section adds lines of its own and rewrites none of them.
func TestScopedPolicyLeavesAWSAuthUnchanged(t *testing.T) {
	t.Run("F9", func(t *testing.T) {
		plain := runScopedCheck(t, scopedAWSAuthUser, "")
		scoped := runScopedCheck(t, scopedAWSAuthUser+scopedUserScopes, scopedAskNoRead)
		if bypassBlock(t, plain) != bypassBlock(t, scoped) {
			t.Fatalf("scoped policy changed the aws-auth report:\nplain:\n%s\nscoped:\n%s", bypassBlock(t, plain), bypassBlock(t, scoped))
		}
		if strings.Contains(plain, "asks for writes with no read") {
			t.Fatalf("a config with no scopes got a scoped finding:\n%s", plain)
		}
		for _, want := range []string{"scopes.team asks for writes with no read", "yolo config unset scopes.team.requests --project"} {
			if !strings.Contains(scoped, want) {
				t.Errorf("scoped report lacks %q:\n%s", want, scoped)
			}
		}
		if strings.Contains(scoped, "SECRET_PROFILE_VALUE") {
			t.Errorf("check leaked a context value:\n%s", scoped)
		}
	})
}

func TestCheckReportsInertScopedPolicy(t *testing.T) {
	got := runScopedCheck(t, "packs = []\n"+scopedUserScopes, "")
	for _, want := range []string{"scopes.reports (aws s3://b/reports/) is inert: its source is not selected", "contexts.finance (aws) is inert", "yolo pack add <pack>"} {
		if !strings.Contains(got, want) {
			t.Errorf("check lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "SECRET_PROFILE_VALUE") {
		t.Errorf("check leaked a context value:\n%s", got)
	}
}

// TestCheckReportsActiveSuppressedDuplicateAndPolicyOnlyDefaultRoots pins c2: yolo check names
// active user defaults, the defaults a workspace root covers or duplicates, and policy-only reads.
func TestCheckReportsActiveSuppressedDuplicateAndPolicyOnlyDefaultRoots(t *testing.T) {
	user := scopedAWSAuthUser +
		"[scopes.team]\nsource = \"aws\"\nresource = \"s3://demo-bucket/team/\"\n[scopes.team.allow]\nalways = [\"read\"]\n" +
		"[scopes.nest]\nsource = \"aws\"\nresource = \"s3://other-bucket/\"\n[scopes.nest.allow]\nalways = [\"read\"]\n" +
		"[scopes.open]\nsource = \"aws\"\nresource = \"s3://third-bucket/\"\n[scopes.open.allow]\nalways = [\"read\"]\n" +
		"[scopes.bare]\nsource = \"aws\"\nresource = \"s3://\"\n[scopes.bare.allow]\nalways = [\"read\"]\n"
	got := runScopedCheck(t, user, "packs = [\"aws\", \"aws-auth\"]\n[call_roots]\naws = [\"s3://demo-bucket/\", \"s3://other-bucket/\"]\n")
	for _, want := range []string{
		"aws s3://third-bucket/ (read-only) is a user-derived default root from scopes.open",
		"user default s3://demo-bucket/team/ from scopes.team is suppressed",
		"workspace-approved root s3://demo-bucket/ covers it",
		"workspace-approved root s3://other-bucket/ also matches the user default scopes.nest",
		"scopes.bare (aws s3://) allows read but is policy only, not a default root",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("check lacks %q:\n%s", want, got)
		}
	}
}
