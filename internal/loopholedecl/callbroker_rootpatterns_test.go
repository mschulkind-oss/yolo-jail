package loopholedecl

import (
	"slices"
	"strings"
	"testing"
)

// rootPatternsManifest is a TOML tasks loophole with a declared-roots scope. scopeBody is the
// [call_broker.scope] table body, so each test states only the keys it pins.
func rootPatternsManifest(scopeBody string) string {
	return `name = "tasks"
transport = "loopback-tls"
lifecycle = "spawned"
[call_broker]
source = "local-tasks"
front = "http"
classifier = ["yolo", "internal", "call-broker-classify", "tasks"]
env_from_host = ["TASKS_TOKEN"]
[call_broker.scope]
nesting = "segment"
separator = "/"
` + scopeBody + `
[[call_broker.resource]]
type = "project"
[[call_broker.cell]]
name = "update"
tables = ["all"]
[call_broker.http]
origin = "https://fixture.example:443"
request_headers = ["Content-Type"]
[call_broker.http.credential]
source = "host_env"
key = "TASKS_TOKEN"
header = "Authorization"
prefix = "Bearer "
`
}

func decodeRootPatterns(scopeBody string) (*Manifest, error) {
	return Decode([]byte(rootPatternsManifest(scopeBody)), "/packs/fixture/loopholes/tasks")
}

// TestCallBrokerRootPatternsAdmitOnlyMatchingRootCandidates pins the offline root grammar: a
// candidate admits only when it is a safe root, not a bare anchor, and matches a declared pattern.
func TestCallBrokerRootPatternsAdmitOnlyMatchingRootCandidates(t *testing.T) {
	m, err := decodeRootPatterns(`roots = "declared"
anchors = ["s3://", "ce://"]
root_patterns = ["^s3://[a-z0-9][a-z0-9.-]{1,61}[a-z0-9](/([A-Za-z0-9._-]+/)*)?$", "^ce://host-login$"]`)
	if err != nil {
		t.Fatalf("decode declared root_patterns: %v", err)
	}
	scope := m.CallBroker.Scope
	if len(scope.RootPatterns) != 2 {
		t.Fatalf("RootPatterns = %q, want the two declared patterns", scope.RootPatterns)
	}
	for _, root := range []string{"s3://demo-bucket", "s3://demo-bucket/", "s3://demo-bucket/team/", "ce://host-login"} {
		if !scope.AdmitsRootCandidate(root) {
			t.Errorf("AdmitsRootCandidate(%q) = false, want true", root)
		}
	}
	for _, scoped := range []string{"s3://", "s3://demo-bucket/team", "ce://", "ce://host-login/get-tags", "s3://demo-bucket//team/"} {
		if scope.AdmitsRootCandidate(scoped) {
			t.Errorf("AdmitsRootCandidate(%q) = true, want false: not a root under the declared grammar", scoped)
		}
	}
}

// TestCallBrokerRootPatternsAbsentKeepsAnchorAndSafetyRules: a declaration without root_patterns
// admits any safe non-anchor candidate, so third-party packs keep the generic rules.
func TestCallBrokerRootPatternsAbsentKeepsAnchorAndSafetyRules(t *testing.T) {
	m, err := decodeRootPatterns(`roots = "declared"
anchors = ["s3://"]`)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	scope := m.CallBroker.Scope
	if !scope.AdmitsRootCandidate("s3://demo-bucket/team") {
		t.Error("without root_patterns, a safe non-anchor candidate should admit")
	}
	if scope.AdmitsRootCandidate("s3://") {
		t.Error("a bare anchor must never admit as a root")
	}
	if scope.AdmitsRootCandidate("s3://../x") {
		t.Error("an unsafe dot segment must never admit as a root")
	}
}

// TestCallBrokerRootPatternsRefuseInvalidDeclarations: a pattern must be anchored and compile, and
// the list is bounded, so a bad manifest fails decode instead of silently admitting nothing.
func TestCallBrokerRootPatternsRefuseInvalidDeclarations(t *testing.T) {
	tooMany := strings.TrimSuffix(strings.Repeat(`"^a$",`, maxCallRootPatterns+1), ",")
	for _, tc := range []struct{ name, patterns, want string }{
		{"unanchored pattern", `["s3://demo"]`, "anchored"},
		{"non-compiling pattern", `["^s3://(unclosed$"]`, "does not compile"},
		{"empty list", `[]`, "root_patterns"},
		{"non-string entry", `[true]`, "root_patterns"},
		{"too many patterns", `[` + tooMany + `]`, "root_patterns"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := decodeRootPatterns("roots = \"declared\"\nroot_patterns = " + tc.patterns)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %v, want %q", err, tc.want)
			}
		})
	}
}

// TestCallBrokerRootPatternsRefuseRemoteRoots: remote-derived roots never take root_patterns, so a
// remotes declaration that names them is refused rather than silently ignoring the grammar.
func TestCallBrokerRootPatternsRefuseRemoteRoots(t *testing.T) {
	_, err := decodeRootPatterns(`roots = "remotes"
remote_host = "github.com"
root_template = "{owner}/{repo}"
root_patterns = ["^a$"]`)
	if err == nil || !strings.Contains(err.Error(), "root_patterns") {
		t.Fatalf("error %v, want a refusal naming root_patterns", err)
	}
}

// legacyRootPatternsManifest is the same call_broker declaration as a legacy JSONC manifest
// (manifest.jsonc), so the legacy decoder is the one that reads the scope table.
func legacyRootPatternsManifest(scopeBody string) string {
	return `{
  "name": "tasks",
  "transport": "loopback-tls",
  "lifecycle": "spawned",
  "call_broker": {
    "source": "local-tasks",
    "front": "http",
    "classifier": ["yolo", "internal", "call-broker-classify", "tasks"],
    "env_from_host": ["TASKS_TOKEN"],
    "scope": {` + scopeBody + `},
    "resource": [{"type": "project"}],
    "cell": [{"name": "update", "tables": ["all"]}],
    "http": {
      "origin": "https://fixture.example:443",
      "request_headers": ["Content-Type"],
      "credential": {"source": "host_env", "key": "TASKS_TOKEN", "header": "Authorization", "prefix": "Bearer "}
    }
  }
}
`
}

// TestCallBrokerScopeRootPatternsRejectedInLegacyJSON: root_patterns is a non-legacy key. A legacy
// JSON manifest that names it is refused by both the strict and the tolerant decoder, while the
// same manifest without it decodes, so the refusal is about root_patterns alone.
func TestCallBrokerScopeRootPatternsRejectedInLegacyJSON(t *testing.T) {
	const dir = "/packs/fixture/loopholes/tasks"
	control := legacyRootPatternsManifest(`"roots": "declared"`)
	if _, err := Decode([]byte(control), dir); err != nil {
		t.Fatalf("control legacy JSON without root_patterns must decode: %v", err)
	}
	withPatterns := legacyRootPatternsManifest(`"roots": "declared", "root_patterns": ["^s3://demo$"]`)
	if _, err := Decode([]byte(withPatterns), dir); err == nil || !strings.Contains(err.Error(), "root_patterns") {
		t.Fatalf("strict Decode of legacy JSON with root_patterns: error %v, want a refusal naming root_patterns", err)
	}
	if _, skipped, err := DecodeTolerant([]byte(withPatterns), dir); err == nil {
		if !slices.ContainsFunc(skipped, func(note string) bool { return strings.Contains(note, "root_patterns") }) {
			t.Fatalf("tolerant decode accepted legacy JSON root_patterns silently; skipped=%q", skipped)
		}
		t.Fatalf("tolerant decode accepted legacy JSON root_patterns; want a refusal naming root_patterns")
	} else if !strings.Contains(err.Error(), "root_patterns") {
		t.Fatalf("tolerant decode error %v, want a refusal naming root_patterns", err)
	}
}

// TestCallBrokerScopeRootPatternsChangeDeclarationHash: root_patterns is part of the declaration,
// so editing only that list changes CallBrokerDeclarationHash, and dropping it changes it too.
func TestCallBrokerScopeRootPatternsChangeDeclarationHash(t *testing.T) {
	hashOf := func(scopeBody string) string {
		m, err := decodeRootPatterns(scopeBody)
		if err != nil {
			t.Fatalf("decode %q: %v", scopeBody, err)
		}
		return CallBrokerDeclarationHash(m.CallBroker)
	}
	base := hashOf("roots = \"declared\"\nanchors = [\"s3://\"]\nroot_patterns = [\"^s3://demo$\"]")
	for _, tc := range []struct{ name, scope string }{
		{"pattern edited", "roots = \"declared\"\nanchors = [\"s3://\"]\nroot_patterns = [\"^s3://other$\"]"},
		{"pattern added", "roots = \"declared\"\nanchors = [\"s3://\"]\nroot_patterns = [\"^s3://demo$\", \"^ce://host-login$\"]"},
		{"pattern dropped", "roots = \"declared\"\nanchors = [\"s3://\"]"},
	} {
		if got := hashOf(tc.scope); got == base {
			t.Errorf("%s: CallBrokerDeclarationHash unchanged when only root_patterns changed", tc.name)
		}
	}
	if again := hashOf("roots = \"declared\"\nanchors = [\"s3://\"]\nroot_patterns = [\"^s3://demo$\"]"); again != base {
		t.Errorf("CallBrokerDeclarationHash not deterministic for identical root_patterns")
	}
}
