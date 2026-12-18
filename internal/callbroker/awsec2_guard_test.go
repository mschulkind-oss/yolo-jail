package callbroker

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/callbrokerinput"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
)

// TestRunProgramWithFencesPinsAWSEC2CallSite exercises the host-side EC2/SSM fence
// enforcement through CLIHandler.runProgramWithFences with a real fake `aws` script.
// Deleting the hook or bypassing awsec2.Enforce fails this test immediately.
func TestRunProgramWithFencesPinsAWSEC2CallSite(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "aws.log")
	awsBin := filepath.Join(dir, "aws")
	script := `#!/bin/sh
echo "ENV_PROFILE=$AWS_PROFILE ENV_REGION=$AWS_REGION ARGV=$*" >> "` + logPath + `"
if [ "$1" = "ec2" ] && [ "$2" = "describe-instances" ]; then
  if echo "$*" | grep -q "i-99999999"; then
    echo '{"Reservations":[{"Instances":[{"InstanceId":"i-99999999","State":{"Name":"running"},"Tags":[{"Key":"ManagedBy","Value":"terraform"}]}]}]}'
    exit 0
  fi
  echo '{"Reservations":[{"Instances":[{"InstanceId":"i-11111111","State":{"Name":"running"},"Tags":[{"Key":"ManagedBy","Value":"yolo-jail"},{"Key":"Workspace","Value":"bench"}]}]}]}'
  exit 0
fi
echo '{"Instances":[{"InstanceId":"i-new12345"}]}'
`
	if err := os.WriteFile(awsBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	prog, err := pinCLI(awsBin, []string{"PATH"})
	if err != nil {
		t.Fatal(err)
	}
	h := &CLIHandler{
		input:   callbrokerinput.Launch{Source: "aws"},
		program: prog,
		now:     func() time.Time { return time.Date(2026, 12, 17, 22, 0, 0, 0, time.UTC) },
		loadAWSEC2Fences: func() (map[string]config.AWSEC2Fence, error) {
			return map[string]config.AWSEC2Fence{
				"bench": {
					Name:             "bench",
					Tags:             map[string]string{"ManagedBy": "yolo-jail", "Workspace": "bench"},
					InstanceTypes:    []string{"c7i.4xlarge"},
					MaxInstances:     2,
					MaxVolumeGB:      100,
					MaxTTL:           4 * time.Hour,
					Subnets:          []string{"subnet-11111111"},
					SecurityGroups:   []string{"sg-22222222"},
					ShutdownBehavior: "terminate",
					Profile:          "bench-profile",
					Region:           "us-east-1",
				},
			}, nil
		},
	}

	const emptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	// 1. run-instances must run pre-flight describe-instances, inject mandatory tags + TTL + subnet + SG + profile/region.
	runCall := Classification{
		Argv:        []string{"ec2", "run-instances", "--image-id", "ami-01234567", "--instance-type", "c7i.4xlarge"},
		StdinSHA256: emptySHA256,
		Writes: []Write{{
			Cell:  "ec2_mutate",
			Chain: []Resource{{Type: "ec2_resource", ID: "ec2://bench/run-instances"}, {Type: "location", ID: "ec2://bench"}},
		}},
	}
	res, err := h.runProgramWithFences(context.Background(), runCall, nil)
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("expected fenced run-instances to succeed, got res=%+v err=%v", res, err)
	}
	logBytes, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	logText := string(logBytes)
	for _, want := range []string{
		"ENV_PROFILE=bench-profile ENV_REGION=us-east-1 ARGV=ec2 describe-instances",
		"--subnet-id subnet-11111111",
		"--security-group-ids sg-22222222",
		"--instance-initiated-shutdown-behavior terminate",
		"Key=ManagedBy,Value=yolo-jail",
		"Key=ExpiresAt,Value=2026-12-18T02:00:00Z",
	} {
		if !strings.Contains(logText, want) {
			t.Fatalf("expected %q in aws invocation log:\n%s", want, logText)
		}
	}

	// 2. terminate-instances on an unowned instance must be REFUSED before terminate runs.
	termCall := Classification{
		Argv: []string{"ec2", "terminate-instances", "--instance-ids", "i-99999999"},
		Writes: []Write{{
			Cell:  "ec2_mutate",
			Chain: []Resource{{Type: "ec2_resource", ID: "ec2://bench/terminate-instances/i-99999999"}, {Type: "location", ID: "ec2://bench"}},
		}},
	}
	_, err = h.runProgramWithFences(context.Background(), termCall, nil)
	if reason, ok := isAWSEC2FenceRefusal(err); !ok || !strings.Contains(reason, "ownership tag") {
		t.Fatalf("expected ownership tag refusal, got err=%v", err)
	}
	logAfter, _ := os.ReadFile(logPath)
	if strings.Contains(string(logAfter), "terminate-instances") {
		t.Fatalf("terminate-instances should NEVER have executed for unowned instance:\n%s", string(logAfter))
	}

	// 3. Missing fence in user config fails closed.
	missingCall := Classification{
		Argv:  []string{"ec2", "describe-instances"},
		Reads: [][]Resource{{{Type: "ec2_resource", ID: "ec2://unknown/describe-instances"}, {Type: "location", ID: "ec2://unknown"}}},
	}
	_, err = h.runProgramWithFences(context.Background(), missingCall, nil)
	if reason, ok := isAWSEC2FenceRefusal(err); !ok || !strings.Contains(reason, "not defined") {
		t.Fatalf("expected missing fence refusal, got err=%v", err)
	}
}

func TestBoundWriteNamesMissingCellCeilingInsteadOfGenericCheck(t *testing.T) {
	f := selectedOnceFixtureWithStanding(t, true)
	p := f.h.input.EffectiveCells["change"]
	p.Tables["all"] = config.CallBrokerTablePolicy{Request: "absent", Ceiling: "off", Decision: "ask"}
	p.Tables["working_set"] = config.CallBrokerTablePolicy{Request: "absent", Ceiling: "off", Decision: "ask"}
	f.h.input.EffectiveCells["change"] = p
	republishScopedApprovalInput(t, f)

	v, _, err := f.h.serveCLI(context.Background(), "evaluate", "launch", []string{"update", "a1"}, nil)
	if err != nil {
		t.Fatalf("expected policy refusal without internal error, got err=%v verdict=%+v", err, v)
	}
	if v.Verdict != "refused" {
		t.Fatalf("expected refused, got %+v", v)
	}
	if strings.Contains(v.Next, "yolo check") {
		t.Fatalf("must not return generic yolo check message, got: %+v", v)
	}
	if !strings.Contains(v.Next, "yolo allow") || !strings.Contains(v.Next, "all.change") {
		t.Fatalf("expected actionable yolo allow all.change message, got: %+v", v)
	}
}

func TestCallRequestPopulatesAboutHeadlineForAWSEC2Write(t *testing.T) {
	c := Classification{
		Argv: []string{"ec2", "run-instances", "--instance-type", "c7i.4xlarge", "--count", "1", "--image-id", "ami-0123456789abcdef0"},
		Writes: []Write{{
			Cell: "ec2_mutate",
			Chain: []Resource{
				{Type: "ec2_resource", ID: "ec2://wharf-ci-test/run-instances"},
				{Type: "location", ID: "ec2://wharf-ci-test"},
			},
			Description: "ec2 run-instances (c7i.4xlarge, count 1, ami-0123456789abcdef0, 100GB) under host fence wharf-ci-test",
		}},
	}
	q := callRequest("aws", "/ws", "jail1", "start1", "launch1", c, nil)
	s := &brokerstore.Store{Source: "aws"}
	headline := s.Headline(q)
	if headline == "a aws request" || !strings.Contains(headline, "c7i.4xlarge") || !strings.Contains(headline, "wharf-ci-test") {
		t.Fatalf("expected descriptive approval headline, got %q (about=%+v)", headline, q.About)
	}
	if q.About.Target != "ec2://wharf-ci-test/run-instances" {
		t.Fatalf("expected target ec2://wharf-ci-test/run-instances, got %q", q.About.Target)
	}
}

func TestSelectedWriteTableMatchesJoinedEC2InstanceForSSMStartSession(t *testing.T) {
	ws := t.TempDir()
	now := time.Now()
	entries := []brokerstore.WorkingEntry{{
		Workspace: ws,
		Repo:      "aws",
		Kind:      brokerstore.WorkingResourcePrefix + "ec2_instance",
		Resource:  "ec2://wharf-ci-test/instance/i-0b1ad98747b18b350",
		By:        "cell:ec2_mutate",
	}}
	owned := Write{
		Cell: "ssm_start_session",
		Chain: []Resource{
			{Type: "ec2_instance", ID: "ec2://wharf-ci-test/instance/i-0b1ad98747b18b350"},
			{Type: "location", ID: "ec2://wharf-ci-test"},
		},
	}
	if got := selectedWriteTable(owned, entries, ws, "aws", now); got != "working_set" {
		t.Fatalf("owned instance selectedWriteTable = %q, want working_set", got)
	}
	foreign := Write{
		Cell: "ssm_start_session",
		Chain: []Resource{
			{Type: "ec2_instance", ID: "ec2://wharf-ci-test/instance/i-deadbeef000000001"},
			{Type: "location", ID: "ec2://wharf-ci-test"},
		},
	}
	if got := selectedWriteTable(foreign, entries, ws, "aws", now); got != "all" {
		t.Fatalf("non-working-set instance selectedWriteTable = %q, want all", got)
	}
}
