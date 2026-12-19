package config

import (
	"sort"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// rd18LegacyJSONCRoots are the renamed legacy JSONC roots that ValidateConfig still accepts
// (TopLevelConfigKeys) only for JSONC files during the dual-format window (RC-D19), and that
// the TOML reader must refuse with no alias (RC-D18; TestReadableTOMLRejectsLegacyVocabularyWithoutAliases).
// Adding a root here is a change to RC-D18, not to this test.
var rd18LegacyJSONCRoots = []string{
	"brokered", "env_sources", "gpu", "loopholes", "mise_tools",
	"packages", "profile", "profiles", "resources",
}

// rdTOMLLoweredRoots are readable TOML roots that ValidateConfig refuses as raw keys on purpose:
// RC-D73 lowers workspace TOML `call_roots.<source>` to `brokered.<source>.roots` before the
// validator sees the document, so the raw spelling is never a validator key. Listed here so the
// reverse check names the exception instead of silently skipping it; it is not a legacy root.
var rdTOMLLoweredRoots = []string{"call_roots"}

// TestUserScopeTOMLReaderAcceptsEveryLiveValidatorKey pins schema parity between the config
// validator's top-level key set and the strict TOML reader that UserScopeSelection (and so the
// preparation scheduler) reads through. A key the validator accepts must have a readable TOML
// rule, except the exact RC-D18 legacy roots, which must stay refused and stay known.
func TestUserScopeTOMLReaderAcceptsEveryLiveValidatorKey(t *testing.T) {
	legacy := map[string]bool{}
	for _, k := range rd18LegacyJSONCRoots {
		legacy[k] = true
		if _, known := knownTopLevelConfigKeys[k]; !known {
			t.Errorf("RC-D18 legacy root %q is no longer in knownTopLevelConfigKeys; the validator's dual-format window needs it", k)
		}
		if _, ok := readableSchemaRule([]string{k}); ok {
			t.Errorf("RC-D18 legacy root %q is readable in TOML; the TOML reader must refuse it without an alias", k)
		}
	}

	live := TopLevelConfigKeys()
	sort.Strings(live)
	for _, k := range live {
		if legacy[k] {
			continue
		}
		if _, ok := readableSchemaRule([]string{k}); !ok {
			t.Errorf("validator accepts top-level key %q but the TOML reader (UserScopeSelection) has no readable rule for it", k)
		}
	}
}

// TestUserScopeTOMLReaderAcceptsAWSEC2Fences pins the aws_ec2_fences tree at the reader itself:
// every nested path the schema declares resolves to a readable rule.
func TestUserScopeTOMLReaderAcceptsAWSEC2Fences(t *testing.T) {
	for _, path := range []string{
		"aws_ec2_fences", "aws_ec2_fences.bench", "aws_ec2_fences.bench.max_instances",
		"aws_ec2_fences.bench.tags", "aws_ec2_fences.bench.tags.Owner",
		"aws_ec2_fences.bench.instance_types", "aws_ec2_fences.bench.instance_types.0",
		"aws_ec2_fences.bench.region",
	} {
		parts := strings.Split(path, ".")
		if _, ok := readableSchemaRule(parts); !ok {
			t.Errorf("TOML reader has no readable rule for %s", path)
		}
	}
}

// TestUserScopeTOMLReaderRootsAreValidatorKeys pins the reverse direction behaviorally: every
// top-level root the strict TOML reader accepts must be accepted by ValidateConfig, which is
// the validator's own answer, not a set it might not expose. The validator accepts some roots
// (allow, requests, scopes, ...) that TopLevelConfigKeys omits, so comparing the two key sets
// would misreport them. A new readable root the validator refuses fails here by name; the only
// exemptions are the RC-D18 legacy roots and the RC-D73 lowered roots, which are never validated raw.
func TestUserScopeTOMLReaderRootsAreValidatorKeys(t *testing.T) {
	legacy := map[string]bool{}
	for _, k := range append(append([]string{}, rd18LegacyJSONCRoots...), rdTOMLLoweredRoots...) {
		legacy[k] = true
	}
	seen := map[string]bool{}
	checked := 0
	for _, key := range ReadableSchemaKeys() {
		root, _, _ := strings.Cut(key.Path, ".")
		if seen[root] || legacy[root] {
			continue
		}
		seen[root] = true
		checked++
		m := jsonx.NewOrderedMap()
		m.Set(root, jsonx.NewOrderedMap())
		errs, _ := ValidateConfig(m, t.TempDir(), nil)
		for _, e := range errs {
			if strings.Contains(e, "config."+root+": unknown key") {
				t.Errorf("TOML reader accepts top-level root %q but ValidateConfig refuses it as an unknown key", root)
			}
		}
	}
	if checked == 0 {
		t.Fatal("ReadableSchemaKeys declared no top-level roots outside the RC-D18 legacy set")
	}
}
