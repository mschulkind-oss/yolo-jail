package cli

import (
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
)

const scopedInspectUser = `packs = ["aws"]
[allow.aws]
on_request = ["read", "all.put_objects"]
[scopes.reports]
source = "aws"
resource = "s3://b/reports/"
context = "finance"
[scopes.reports.allow]
always = ["read"]
never = ["all", "working_set"]
[contexts.finance]
source = "aws"
profile = "SECRET_PROFILE_VALUE"
`

const scopedInspectProject = `[call_roots]
aws = ["s3://b"]
[scopes.team]
source = "aws"
resource = "s3://b/team/"
[scopes.team.requests.working_set]
put_objects = true
[scopes.team.requests.all]
put_objects = true
`

func TestConfigWhyScopedPolicyNamesRulesAndNeverValues(t *testing.T) {
	genericFixture(t, scopedInspectUser, configdoc.TOML, scopedInspectProject)
	rc, out, errs := runConfigVerb(t, "why", "scopes.reports")
	if rc != 0 {
		t.Fatalf("why scopes.reports rc=%d out=%s err=%s", rc, out, errs)
	}
	for _, want := range []string{"scope reports: source aws, resource s3://b/reports/, allowed by your user config, selected", "always read", "never all, working_set", "context finance"} {
		if !strings.Contains(out, want) {
			t.Errorf("scopes.reports lacks %q:\n%s", want, out)
		}
	}
	rc, out, errs = runConfigVerb(t, "why", "scopes.team")
	if rc != 0 {
		t.Fatalf("why scopes.team rc=%d out=%s err=%s", rc, out, errs)
	}
	for _, want := range []string{"ask (workspace)", "ask: read not written; writes all.put_objects=true, working_set.put_objects=true", "writes remain after read removal", "yolo config unset scopes.team.requests"} {
		if !strings.Contains(out, want) {
			t.Errorf("scopes.team lacks %q:\n%s", want, out)
		}
	}
	rc, out, errs = runConfigVerb(t, "why", "contexts.finance")
	if rc != 0 {
		t.Fatalf("why contexts.finance rc=%d out=%s err=%s", rc, out, errs)
	}
	if !strings.Contains(out, "context finance: source aws, selected; fields set: profile (values are not shown)") {
		t.Errorf("context line missing:\n%s", out)
	}
	// The key's own value is the user's to read; the inspection lines add names, never values.
	added := out[strings.Index(out, "context finance:"):]
	if strings.Contains(added, "SECRET_PROFILE_VALUE") {
		t.Errorf("the inspection lines leaked a context value:\n%s", added)
	}
}

func TestConfigWhyScopedPolicyInertWhenSourceUnselected(t *testing.T) {
	genericFixture(t, "packs = []\n[scopes.reports]\nsource = \"aws\"\nresource = \"s3://b/reports/\"\n", configdoc.TOML, "")
	rc, out, errs := runConfigVerb(t, "why", "scopes.reports")
	if rc != 0 {
		t.Fatalf("rc=%d out=%s err=%s", rc, out, errs)
	}
	if !strings.Contains(out, "inert (source not selected; add its pack with `yolo pack add <pack>`)") {
		t.Fatalf("inert scope not named:\n%s", out)
	}
}

func TestApproveListSummarizesOperationWithoutContextValues(t *testing.T) {
	r := brokerstore.Request{
		CallReads:   []brokerstore.CallRead{{Cell: "list", Chain: []brokerstore.CallResource{{Type: "bucket", ID: "b"}, {Type: "prefix", ID: "team/"}}}},
		CallWrites:  []brokerstore.CallWrite{{Cell: "put_objects", Chain: []brokerstore.CallResource{{Type: "bucket", ID: "b"}}, Role: brokerstore.RoleWithheldWrite, Candidates: []string{"put_objects", "delete_objects"}}},
		ContextName: "finance", ContextDigest: strings.Repeat("a", 64),
	}
	got := strings.Join(operationSummaryLines(r), "\n")
	for _, want := range []string{"reads list on bucket:b > prefix:team/", "writes put_objects on bucket:b", "candidates: put_objects, delete_objects", "context finance"} {
		if !strings.Contains(got, want) {
			t.Errorf("summary lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, strings.Repeat("a", 64)) {
		t.Errorf("summary leaked the context digest:\n%s", got)
	}
	if operationSummaryLines(brokerstore.Request{}) != nil {
		t.Error("a request with no operation must add no lines")
	}
}

// scopedDefaultsUser authors user-derived default roots: one covered by a workspace root, one
// that duplicates a workspace root, one active, and one bare-bucket read that is policy only.
const scopedDefaultsUser = `packs = ["aws"]
[scopes.team]
source = "aws"
resource = "s3://demo-bucket/team/"
[scopes.team.allow]
always = ["read"]
[scopes.nest]
source = "aws"
resource = "s3://other-bucket/"
[scopes.nest.allow]
always = ["read"]
[scopes.open]
source = "aws"
resource = "s3://third-bucket/"
[scopes.open.allow]
always = ["read"]
[scopes.bare]
source = "aws"
resource = "s3://"
[scopes.bare.allow]
always = ["read"]
`

const scopedDefaultsProject = `[call_roots]
aws = ["s3://demo-bucket/", "s3://other-bucket/"]
`

// TestConfigWhyCallRootsShowsDefaultSuppressedAndPolicyOnlyProvenance pins c3: call_roots.<source>
// keeps the workspace value and adds the user-derived defaults, each with its scope alias and file.
func TestConfigWhyCallRootsShowsDefaultSuppressedAndPolicyOnlyProvenance(t *testing.T) {
	genericFixture(t, scopedDefaultsUser, configdoc.TOML, scopedDefaultsProject)
	rc, out, errs := runConfigVerb(t, "why", "call_roots.aws")
	if rc != 0 {
		t.Fatalf("why call_roots.aws rc=%d out=%s err=%s", rc, out, errs)
	}
	for _, want := range []string{
		"user-default root s3://third-bucket/ (read-only) from scopes.open",
		"suppressed user default s3://demo-bucket/team/ from scopes.team",
		"covered by workspace-approved root s3://demo-bucket/",
		"user default s3://other-bucket/ from scopes.nest",
		"duplicates workspace-approved root s3://other-bucket/",
		"policy-only read scope s3:// from scopes.bare",
		"config.toml:",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("call_roots.aws lacks %q:\n%s", want, out)
		}
	}
}
