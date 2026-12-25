package awsclassify

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerpolicy"
	"github.com/mschulkind-oss/yolo-jail/internal/callbroker"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

func TestAWSRunAndShippedScopeMatcherAgreeWithoutWideningAdmission(t *testing.T) {
	declaration, err := loopholedecl.LoadDir(filepath.Join("..", "..", "packs", "aws", "loopholes", "aws-broker"))
	if err != nil {
		t.Fatal(err)
	}
	scope := declaration.CallBroker.Scope
	if scope.Nesting != "segment" || scope.Separator != "/" || len(scope.Anchors) != 4 {
		t.Fatalf("shipped matching metadata missing: %+v", scope)
	}
	matcher, err := brokerpolicy.NewScopeMatcher(scope.Nesting, scope.Separator, scope.Anchors)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, root, address, id string
		admitted                bool
	}{
		{"bucket-empty-key", "s3://bkt", "s3://bkt", "s3://bkt/", true},
		{"bucket-root-slash", "s3://bkt", "s3://bkt/", "s3://bkt/", true},
		{"bucket-nested-key", "s3://bkt", "s3://bkt/team/report/", "s3://bkt/team/report/", true},
		{"bucket-slash-root-empty-key", "s3://bkt/", "s3://bkt", "s3://bkt/", true},
		{"bucket-slash-root-slash", "s3://bkt/", "s3://bkt/", "s3://bkt/", true},
		{"bucket-slash-root-nested-key", "s3://bkt/", "s3://bkt/team/report/", "s3://bkt/team/report/", true},
		{"exact-prefix", "s3://bkt/team/", "s3://bkt/team/", "s3://bkt/team/", true},
		{"nested-prefix", "s3://bkt/team/", "s3://bkt/team/report/", "s3://bkt/team/report/", true},
		{"prefix-without-separator", "s3://bkt/team/", "s3://bkt/team", "s3://bkt/team", false},
		{"prefix-sibling", "s3://bkt/team/", "s3://bkt/team-mate/", "s3://bkt/team-mate/", false},
		{"parent-of-prefix", "s3://bkt/team/", "s3://bkt/", "s3://bkt/", false},
		{"bucket-name-sibling", "s3://bkt", "s3://bkt-other/", "s3://bkt-other/", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := input([]string{tc.root}, "s3", "ls", tc.address)
			request.Version = typedProtocolVersion
			raw, _ := json.Marshal(request)
			var stdout, stderr bytes.Buffer
			if rc := Run([]string{"aws"}, bytes.NewReader(raw), &stdout, &stderr); rc != 0 {
				t.Fatalf("rc=%d stderr=%s", rc, stderr.String())
			}
			var answer callbroker.Answer
			if err := json.Unmarshal(stdout.Bytes(), &answer); err != nil {
				t.Fatal(err)
			}
			if (answer.Classification != nil) != tc.admitted || matcher.Contains(tc.root, tc.id) != tc.admitted {
				t.Fatalf("H9 matcher/admission disagree: root=%q id=%q answer=%+v", tc.root, tc.id, answer)
			}
			if tc.admitted {
				classification := answer.Classification
				chain := classification.Reads[0]
				if classification.Argv[2] != tc.id || chain[0].ID != tc.id || chain[len(chain)-1].ID != tc.root {
					t.Fatalf("H9 canonical address or approved root bytes changed: %+v", classification)
				}
			}
		})
	}
	// Scope-only spellings must not become new parseRoots/admission grammar.
	for _, root := range []string{"s3://", "s3://bkt/team", "ce://"} {
		if err := matcher.ValidateScope(root); err != nil {
			t.Fatalf("scope-only bytes rejected: %q %v", root, err)
		}
		request := input([]string{root}, "s3", "ls", "s3://bkt/team/")
		if answer := Classify(request); answer.Classification != nil {
			t.Fatalf("scope matcher admitted new root grammar: %q", root)
		}
	}
	for _, argv := range [][]string{{"s3", "cp", "s3://bkt/team/x", "-"}, {"s3api", "head-object", "--bucket", "bkt", "--key", "team/x"}} {
		request := input([]string{"s3://bkt/team/"}, argv...)
		request.Version = typedProtocolVersion
		raw, _ := json.Marshal(request)
		var stdout, stderr bytes.Buffer
		if rc := Run([]string{"aws"}, bytes.NewReader(raw), &stdout, &stderr); rc != 0 {
			t.Fatal(stderr.String())
		}
		var answer callbroker.Answer
		if err := json.Unmarshal(stdout.Bytes(), &answer); err != nil || answer.Classification == nil {
			t.Fatalf("object/head row not classified: %v %+v", err, answer)
		}
		chain := answer.Classification.Reads[0]
		if chain[0].ID != "s3://bkt/team/x" || chain[1].ID != "s3://bkt/team/" || !matcher.Contains(chain[1].ID, chain[0].ID) {
			t.Fatal("H9 object/head parity failed")
		}
	}
}

// TestShippedAWSRootPatternsMatchClassifierAdmission pins the shipped packs/aws root_patterns
// (offline AdmitsRootCandidate) against each classifier's own root parser. A root the offline
// grammar admits must be one a parser admits, and a root it refuses must be refused by the parser
// that would otherwise act on it. Known runtime-only divergences are listed explicitly below.
func TestShippedAWSRootPatternsMatchClassifierAdmission(t *testing.T) {
	declaration, err := loopholedecl.LoadDir(filepath.Join("..", "..", "packs", "aws", "loopholes", "aws-broker"))
	if err != nil {
		t.Fatal(err)
	}
	scope := declaration.CallBroker.Scope
	if len(scope.RootPatterns) == 0 {
		t.Fatal("shipped packs/aws declares no root_patterns")
	}
	const ec2Fence = "dev-fence"
	for _, tc := range []struct {
		name, root string
		offline    bool // shipped AdmitsRootCandidate
		parser     bool // the classifier's own parser for this root form admits it
	}{
		// S3 buckets and prefixes: parseRoots is the classifier's grammar.
		{"s3-bucket", "s3://bkt", true, true},
		{"s3-bucket-slash", "s3://bkt/", true, true},
		{"s3-prefix", "s3://bkt/team/", true, true},
		{"s3-nested-prefix", "s3://bkt/team/report/", true, true},
		{"s3-doubled-slash-prefix", "s3://bkt//team/", false, false},
		{"s3-prefix-no-trailing-slash", "s3://bkt/team", false, false},
		{"s3-dot-segment", "s3://bkt/team/../x/", false, false},
		{"s3-uppercase-bucket", "s3://BKT/", false, false},
		// Runtime-only S3 refusals: the offline grammar admits these shapes, parseRoots never does.
		{"s3-dotted-quad-bucket-runtime-only", "s3://192.168.1.1", true, false},
		{"s3-dotdot-bucket-runtime-only", "s3://bu..ck", true, false},
		// CE: classifyCE admits only the host-login root, never a bare anchor or a suffixed root.
		{"ce-host-login", "ce://host-login", true, true},
		{"ce-bare-anchor", "ce://", false, false},
		{"ce-get-tags-suffix", "ce://host-login/get-tags", false, false},
		// EC2: parseEC2FenceRoot accepts the trailing slash but canonicalizes to ec2://<fence>.
		{"ec2-fence", "ec2://dev-fence", true, true},
		{"ec2-trailing-slash-canonicalized", "ec2://dev-fence/", false, true},
		{"ec2-bare-anchor", "ec2://", false, false},
		{"ec2-uppercase-fence", "ec2://Dev-Fence", false, false},
		{"ec2-leading-dash", "ec2://-dev", false, false},
		// CloudWatch: cwMatchRoot admits host-login or an exactly matching namespace.
		{"cw-host-login", "cloudwatch://host-login", true, true},
		{"cw-namespace", "cloudwatch://AWS/Bedrock", true, true},
		{"cw-namespace-trailing-slash", "cloudwatch://AWS/Bedrock/", false, false},
		{"cw-bare-anchor", "cloudwatch://", false, false},
		{"cw-doubled-slash-namespace-runtime-only", "cloudwatch://AWS//Bedrock", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := scope.AdmitsRootCandidate(tc.root); got != tc.offline {
				t.Fatalf("AdmitsRootCandidate(%q) = %v, want %v", tc.root, got, tc.offline)
			}
			var parsed bool
			switch {
			case strings.HasPrefix(tc.root, "s3://"):
				parsed = len(parseRoots([]string{tc.root})) == 1
			case strings.HasPrefix(tc.root, "ce://"):
				parsed = Classify(input([]string{tc.root}, "ce", "get-tags", "--time-period", "Start=2026-01-01,End=2026-02-01")).Classification != nil
			case strings.HasPrefix(tc.root, "ec2://"):
				fence, rootID, errMsg := parseEC2FenceRoot(callbroker.CLIInput{Roots: []string{tc.root}})
				parsed = errMsg == "" && fence == ec2Fence && rootID == "ec2://"+ec2Fence
			case strings.HasPrefix(tc.root, "cloudwatch://"):
				namespace := strings.TrimPrefix(tc.root, "cloudwatch://")
				if namespace == "host-login" {
					_, parsed = cwMatchRoot([]string{tc.root}, nil)
				} else {
					_, parsed = cwMatchRoot([]string{tc.root}, []string{namespace})
				}
			}
			if parsed != tc.parser {
				t.Fatalf("classifier parser admits %q = %v, want %v", tc.root, parsed, tc.parser)
			}
		})
	}
}
