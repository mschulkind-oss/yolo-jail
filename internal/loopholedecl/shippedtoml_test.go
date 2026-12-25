package loopholedecl_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

// shippedModules is every loophole module the repository ships, as pack/name pairs.
func shippedModules(t *testing.T) map[string]string {
	t.Helper()
	dirs, err := filepath.Glob(filepath.Join("..", "..", "packs", "*", "loopholes", "*"))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, dir := range dirs {
		if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
			continue
		}
		pack := filepath.Base(filepath.Dir(filepath.Dir(dir)))
		out[pack+"__"+filepath.Base(dir)] = dir
	}
	if len(out) == 0 {
		t.Fatal("no shipped loophole modules found: the equivalence test is not reading the tree it exists for")
	}
	return out
}

// TestEveryShippedLoopholeIsTOMLAndDecodesToWhatItAlwaysDid is RC-D28's equivalence proof. The
// testdata files are each shipped manifest.jsonc as it stood at the conversion (comments removed,
// since a comment decodes to nothing); the module on disk is the loophole.toml that replaced it.
// Both go through the strict decoder and must come out the identical in-memory manifest, every
// field, including declaration order of settings and env keys.
func TestEveryShippedLoopholeIsTOMLAndDecodesToWhatItAlwaysDid(t *testing.T) {
	modules := shippedModules(t)
	// These packs first shipped after the JSONC→TOML conversion, so they have no
	// historical JSONC manifest to compare against. shippedManifestHome's total
	// table still subjects them to strict and tolerant TOML decode tests.
	for _, postConversion := range []string{"mcp-auth__mcp-auth-broker", "copilot-auth__copilot-auth-broker", "telemetry__telemetry", "podman-workloads__podman-workloads"} {
		if _, exists := modules[postConversion]; !exists {
			t.Fatalf("post-conversion module %s is missing; remove its exemption", postConversion)
		}
		delete(modules, postConversion)
	}
	legacy, err := filepath.Glob(filepath.Join("testdata", "legacy-shipped", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(legacy) != len(modules) {
		t.Fatalf("%d legacy fixtures but %d shipped modules: a loophole was added or removed without its fixture", len(legacy), len(modules))
	}
	for _, fixture := range legacy {
		key := strings.TrimSuffix(filepath.Base(fixture), ".json")
		t.Run(key, func(t *testing.T) {
			moduleKey := key
			if key == "aws-s3__aws-s3-broker" {
				moduleKey = "aws__aws-broker"
			}
			dir, ok := modules[moduleKey]
			if !ok {
				t.Fatalf("no shipped module for fixture %s", key)
			}
			if _, err := os.Stat(filepath.Join(dir, loopholedecl.ManifestName)); err == nil {
				t.Fatalf("%s still holds a legacy %s beside its loophole.toml", dir, loopholedecl.ManifestName)
			}
			old, err := os.ReadFile(fixture)
			if err != nil {
				t.Fatal(err)
			}
			legacyDir := dir
			if key == "aws-s3__aws-s3-broker" {
				legacyDir = filepath.Join(filepath.Dir(dir), "aws-s3-broker")
			}
			want, err := loopholedecl.Decode(old, legacyDir)
			if err != nil {
				t.Fatalf("legacy fixture does not decode: %v", err)
			}
			// The one intended delta from the historical JSONC is the github broker's opt-in
			// (GW-D79): its unqualified request lines are for origin. The fixture stays frozen;
			// the expectation names the delta, so deleting or changing the opt-in fails here, and
			// no other module may differ from its history.
			if key == "github__github-broker" {
				if want.Brokered == nil {
					t.Fatal("the github broker's legacy fixture has no brokered block")
				}
				want.Brokered.UnqualifiedRequests = loopholedecl.UnqualifiedRequestsOrigin
				want.Brokered.Grants = []string{"create-pr", "create-issue", "runs", "dispatch-refs", "approve-run", "approve-fork-runs", "releases", "labels", "projects"}
				want.Brokered.KindCapabilities["dispatch-refs"] = "dispatch_refs"
				want.Brokered.KindCapabilities["approve-fork-runs"] = "approve_fork_runs"
				want.Brokered.KindCapabilities["releases"] = "releases"
				want.Brokered.KindCapabilities["labels"] = "labels"
				want.Brokered.KindCapabilities["projects"] = "projects"
				want.Brokered.Cells = []loopholedecl.CallBrokerCell{
					{Name: "comment_prs", Tables: []string{"working_set", "review_requested", "all"}, Default: map[string]bool{"working_set": true}},
					{Name: "comment_issues", Tables: []string{"working_set", "all"}, Default: map[string]bool{"working_set": true}},
					{Name: "edit_prs", Tables: []string{"working_set", "review_requested", "all"}, Default: map[string]bool{"working_set": true}},
					{Name: "edit_issues", Tables: []string{"working_set", "all"}, Default: map[string]bool{"working_set": true}},
					{Name: "approve_prs", Tables: []string{"working_set", "review_requested", "all"}, Default: map[string]bool{}},
					{Name: "merge_prs", Tables: []string{"working_set", "all"}, Default: map[string]bool{}},
				}
			}
			got, err := loopholedecl.LoadDir(dir)
			if err != nil {
				t.Fatalf("loophole.toml does not decode strictly: %v", err)
			}
			// Direct replacement is an explicit historical fixture delta, not a loader alias.
			if key == "aws-s3__aws-s3-broker" {
				want.Name = "aws-broker"
				want.Description = "Run scoped S3 commands and read-only Cost Explorer queries with the host AWS login; financial data is sensitive and AWS requests may be billable. Declared host env values are redacted from output, which can alter returned data."
				want.Access = "read S3 and sensitive Cost Explorer data under declared service roots; AWS requests may be billable; S3 writes ask first"
				want.Grants[0].Text = "read S3 objects/listings and sensitive Cost Explorer financial data under declared service roots; AWS requests may be billable"
				want.CallBroker.Source = "aws"
				want.CallBroker.Classifier = []string{"yolo", "internal", "call-broker-classify", "aws"}
				want.CallBroker.Resources = append(want.CallBroker.Resources,
					loopholedecl.CallBrokerResource{Type: "cost_query", Parent: "location"},
					loopholedecl.CallBrokerResource{Type: "cloudwatch_query", Parent: "location"},
				)
			}
			// U3 adds only these exact matching fields and read cells; historical
			// fixtures and program, credential, resource and write fields stay frozen.
			if key == "aws-s3__aws-s3-broker" {
				want.CallBroker.Scope.Nesting = "segment"
				want.CallBroker.Scope.Separator = "/"
				want.CallBroker.Scope.Anchors = []string{"s3://", "ce://"}
				// root_patterns (AR-D2) is a post-legacy addition: the offline root grammar the
				// user-scope default roots are validated against.
				want.CallBroker.Scope.RootPatterns = []string{
					"^s3://[a-z0-9][a-z0-9.-]{1,61}[a-z0-9](/([A-Za-z0-9._-]+/)*)?$",
					"^ce://host-login$",
					"^ec2://[a-z0-9][a-z0-9._-]{0,62}$",
					"^cloudwatch://(?:host-login|[A-Za-z0-9._:-]+(?:/[A-Za-z0-9._:-]+)*)$",
				}
				for _, name := range []string{"list_objects", "get_objects", "head_objects", "get_cost_and_usage", "get_cost_forecast", "get_dimension_values", "get_tags", "get_metric_statistics", "get_metric_data", "list_metrics"} {
					want.CallBroker.Cells = append(want.CallBroker.Cells, loopholedecl.CallBrokerCell{Name: name, Kind: "read"})
				}
			}
			// U9 adds the AWS declaration's execution context (design 7.3) and nothing else.
			if key == "circleci__circleci-broker" {
				for _, name := range []string{"list_runs", "get_resources"} {
					want.CallBroker.Cells = append(want.CallBroker.Cells, loopholedecl.CallBrokerCell{Name: name, Kind: "read"})
				}
			}
			if key == "aws-s3__aws-s3-broker" {
				want.CallBroker.Context = &loopholedecl.CallBrokerContext{
					Fields:       map[string]string{"profile": "AWS_PROFILE"},
					Unset:        []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN"},
					RouteAnchors: []string{"s3://", "ce://", "cloudwatch://"},
				}
			}
			// The other intended delta is that module's description (GW-D75): the frozen fixture
			// names the retired `brokered.github.repos` and `brokered.github.grants` keys, the
			// shipped text the `[repos.<name>]` table and `yolo allow github read`. The third is the
			// working set's cells (github-write-scopes.md GW-D42): its members' comments and edits run
			// unasked, an approval asks. Only those phrases may differ.
			if key == "aws-auth__aws-auth" && want.HostDaemon != nil {
				// aws-auth gained --launch-input {launch_input} and LaunchInput after the legacy JSON snapshot.
				want.HostDaemon.Cmd = append(append([]string(nil), want.HostDaemon.Cmd...), "--launch-input", "{launch_input}")
				want.HostDaemon.LaunchInput = "provider-model-allowlist"
			}
			if key == "github__github-broker" {
				canonical := strings.NewReplacer(
					"any its config lists under brokered.github.repos", "any its config names in a [repos.<name>] table",
					"a read grant in config (brokered.github.grants;", "a read grant in the user config (yolo allow github read;",
					"and writes to a PR or issue in the workspace's working set", "and comments and edits on a PR or issue in the workspace's working set",
					"run unasked, a merge excepted;", "run unasked, an approval and a merge excepted;",
				).Replace(want.Description)
				if canonical == want.Description || strings.Contains(canonical, "brokered.") {
					t.Fatalf("the github broker's legacy description no longer holds the retired keys this delta names: %s", want.Description)
				}
				want.Description = canonical
			}
			// Shipped loopholes that gained client_bin briefing metadata after the legacy JSON snapshot (LP-D4).
			clientBins := map[string]string{
				"aws-s3__aws-s3-broker":            "aws",
				"cgroup-delegate__cgroup-delegate": "yolo-cglimit",
				"circleci__circleci-broker":        "circleci",
				"git__git-broker":                  "git",
				"github__github-broker":            "gh",
				"host-processes__host-processes":   "yolo-ps",
				"journal__journal":                 "yolo-journalctl",
				"macos-log__macos-log":             "yolo-log",
				"serial__serial":                   "yolo-serial",
			}
			if bin, ok := clientBins[key]; ok {
				want.ClientBin = bin
			}
			// Shipped aws-broker gained host-fenced EC2/SSM operations (YOLO-JAIL-102) and read-only CloudWatch metrics (YOLO-JAIL-118).
			if key == "aws-s3__aws-s3-broker" && want.CallBroker != nil {
				want.Description = "Run scoped S3 commands, read-only Cost Explorer and CloudWatch metric queries, and host-fenced EC2/SSM operations with the host AWS login; financial data is sensitive and AWS requests may be billable. Declared host env values are redacted from output, which can alter returned data."
				want.Access = "read S3, sensitive Cost Explorer data, CloudWatch metrics, and fenced EC2/SSM state under declared service roots; AWS requests may be billable; S3/EC2/SSM writes ask first"
				want.CallBroker.Scope.Anchors = append(want.CallBroker.Scope.Anchors, "ec2://", "cloudwatch://")
				want.CallBroker.Resources = append(want.CallBroker.Resources,
					loopholedecl.CallBrokerResource{Type: "ec2_resource", Parent: "location"},
					loopholedecl.CallBrokerResource{Type: "ec2_instance", Parent: "location"},
					loopholedecl.CallBrokerResource{Type: "ssm_command", Parent: "location"},
				)
				want.CallBroker.Cells = append(want.CallBroker.Cells,
					loopholedecl.CallBrokerCell{Name: "ec2_read", Kind: "read"},
					loopholedecl.CallBrokerCell{Name: "ssm_read", Kind: "read"},
					loopholedecl.CallBrokerCell{Name: "ec2_mutate", Tables: []string{"working_set", "all"}, Default: map[string]bool{}, MaxFor: "1h"},
					loopholedecl.CallBrokerCell{Name: "ssm_send_command", Tables: []string{"working_set", "all"}, Default: map[string]bool{}, MaxFor: "1h"},
					loopholedecl.CallBrokerCell{Name: "ssm_start_session", Tables: []string{"working_set", "all"}, Default: map[string]bool{}, MaxFor: "1h"},
				)
				want.CallBroker.Joins = append(want.CallBroker.Joins,
					loopholedecl.CallBrokerJoin{Cell: "ec2_mutate", Resource: "ec2_instance"},
				)
			}
			// The host-command hints (HCH-D3) are a post-legacy addition: the frozen JSONC snapshot
			// predates them, so each shipped module names its hints here, and a hint added, dropped or
			// reworded fails this test until the delta is written down.
			if hints, ok := hostCommandHintDeltas[key]; ok {
				want.HostCommandHints = hints
			}
			if !reflect.DeepEqual(want, got) {
				wv, gv := reflect.ValueOf(*want), reflect.ValueOf(*got)
				for i := 0; i < wv.NumField(); i++ {
					if !reflect.DeepEqual(wv.Field(i).Interface(), gv.Field(i).Interface()) {
						t.Errorf("%s differs: legacy %+v, TOML %+v", wv.Type().Field(i).Name, wv.Field(i).Interface(), gv.Field(i).Interface())
					}
				}
			}
			tolerant, skipped, err := loopholedecl.LoadDirTolerant(dir)
			if err != nil || len(skipped) != 0 {
				t.Fatalf("tolerant read of loophole.toml: %v, skipped %v", err, skipped)
			}
			if !reflect.DeepEqual(want, tolerant) {
				t.Errorf("the tolerant read of loophole.toml differs from the legacy manifest")
			}
		})
	}
}

// hostCommandHintDeltas is what each shipped module's loophole.toml declares as
// [[host_command_hints]] beyond the legacy snapshot. Only these six name a hint (HCH-D3).
var hostCommandHintDeltas = map[string][]loopholedecl.HostCommandHint{
	"journal__journal": {{
		Commands: []string{"journalctl"}, Rewrite: loopholedecl.RewriteReplaceBin,
		NarrowedNote: "`read` forces `--user` onto every request; `read_all` passes through unchanged.",
	}},
	"host-processes__host-processes": {{
		Commands: []string{"ps", "pgrep", "pstree"}, Rewrite: loopholedecl.RewriteTemplate, Example: "yolo-ps",
		NarrowedNote: "`yolo-ps` shows only processes named by the allowlisted `view` grant; `yolo-ps --tree` also shows the descendants of those granted processes, with their command lines.",
	}},
	"macos-log__macos-log": {{
		Commands: []string{"log"}, Subcommands: []string{"show", "stream"}, Rewrite: loopholedecl.RewriteReplaceBin,
		NarrowedNote: "`read` narrows to entries logged by the macos-user sandbox account; `read_all` passes through unchanged.",
	}},
	"serial__serial": {{
		Commands:     []string{"minicom", "picocom", "cu", "stty", "tio"},
		ArgGlobs:     []string{"/dev/ttyUSB*", "/dev/ttyACM*", "/dev/cu.usb*", "/dev/serial/by-id/*"},
		Rewrite:      loopholedecl.RewriteTemplate,
		Example:      "yolo-serial list",
		NarrowedNote: "`monitor`, `read` and `write` need their grants, and the `devices` glob grant gates which devices yolo-serial lists and opens.",
	}},
	"git__git-broker": {{
		Commands: []string{"git"}, Subcommands: []string{"push", "fetch", "pull", "ls-remote", "clone"},
		Rewrite: loopholedecl.RewriteKeepArgv,
	}},
	"aws-auth__aws-auth": {{
		Commands: []string{"aws"}, Rewrite: loopholedecl.RewriteAdvisory,
		NarrowedNote: "aws-auth serves narrowed AWS SSO credentials to Bedrock SDKs and ships no aws CLI. For scoped S3 and Cost Explorer commands, use the aws-broker loophole (packs/aws). To refresh the host SSO session, run `aws sso login` directly in a host terminal.",
	}},
}
