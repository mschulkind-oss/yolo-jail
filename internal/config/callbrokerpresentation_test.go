package config

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func TestShippedAWSCallBrokerApprovalPresentationIsCalmAndRecordsCanonicalDeclaration(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(ws, "yolo-jail.local.toml"), `[call_roots]
aws = [
  "s3://bucket-one/",
  "s3://bucket-two/",
  "s3://bucket-three/",
  "s3://bucket-four/",
  "s3://bucket-five/",
]
`)
	read, err := ReadWorkspaceForGate(ws)
	if err != nil {
		t.Fatal(err)
	}

	var awsManifest *loopholedecl.Manifest
	for _, p := range packload.Embedded() {
		if p.Name != "aws" {
			continue
		}
		modules, _, _, err := packload.ReadableLoopholeModules(p)
		if err != nil {
			t.Fatalf("load shipped aws loopholes: %v", err)
		}
		for _, mod := range modules {
			if mod.Decl != nil && mod.Decl.CallBroker != nil {
				awsManifest = mod.Decl
			}
		}
	}
	if awsManifest == nil || awsManifest.CallBroker == nil {
		t.Fatal("shipped aws pack did not provide aws-broker call_broker")
	}

	selected := []SelectedCallBrokerScope{{
		Source:      awsManifest.CallBroker.Source,
		Label:       awsManifest.Name,
		Pack:        "aws",
		Access:      awsManifest.Access,
		Declaration: awsManifest.CallBroker,
	}}
	check := WithCallBrokerDeclarations(nil, ws, selected, read)
	report, err := ScopeChanges(ws, check)
	if err != nil {
		t.Fatal(err)
	}
	if !report.ScopeChanged || !report.NonRepoScope {
		t.Fatalf("expected NonRepoScope change, got %+v", report)
	}
	block := strings.Join(report.ScopeBlock, "\n")

	for _, want := range []string{
		"s3://bucket-one/",
		"s3://bucket-five/",
		"What the aws broker will be allowed to do (shipped pack aws):",
		"Host program: aws",
		"reads run on the approved resources above",
		"writes ask first (put_objects, delete_objects, ec2_mutate, ssm_send_command, ssm_start_session)",
		"yolo pack footprint aws",
	} {
		if !strings.Contains(block, want) {
			t.Errorf("shipped aws approval block missing %q:\n%s", want, block)
		}
	}
	for _, rawPlumbing := range []string{
		"classifier_argv_json=",
		"env_from_host=AWS_ACCESS_KEY_ID",
		"env_from_host=AWS_SECRET_ACCESS_KEY",
		"front=cli",
		"scope nesting=segment",
		"+ resource location",
		"+ cell put_objects",
	} {
		if strings.Contains(block, rawPlumbing) {
			t.Errorf("shipped aws approval block leaked raw manifest plumbing %q:\n%s", rawPlumbing, block)
		}
	}

	// Recording approval still stores the full canonical declaration and stabilizes the gate.
	if err := RecordApproval(ws, read.Config, check); err != nil {
		t.Fatal(err)
	}
	record, _, _, err := readScopeRecords(ws)
	if err != nil {
		t.Fatal(err)
	}
	stored := strings.Join(record[callBrokerScopeRecordKey("aws")], "\n")
	if !strings.Contains(stored, "classifier_argv_json=") || !strings.Contains(stored, "declaration_sha256=") {
		t.Fatalf("approval record lost canonical call-broker disclosure:\n%s", stored)
	}
	after, err := ScopeChanges(ws, check)
	if err != nil || after.ScopeChanged {
		t.Fatalf("approved shipped aws broker re-prompted: %+v %v", after, err)
	}
}
