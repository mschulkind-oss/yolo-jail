package awsec2

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
)

func testFence() config.AWSEC2Fence {
	return config.AWSEC2Fence{
		Name:                "bench",
		Tags:                map[string]string{"ManagedBy": "yolo-jail", "Workspace": "bench"},
		InstanceTypes:       []string{"c7i.4xlarge", "r7i.4xlarge"},
		MaxInstances:        2,
		MaxVolumeGB:         100,
		MaxTTL:              4 * time.Hour,
		Subnets:             []string{"subnet-11111111"},
		SecurityGroups:      []string{"sg-22222222"},
		IAMInstanceProfiles: []string{"bench-ssm-profile"},
		AMINamePrefixes:     []string{"bench-ami-"},
		ShutdownBehavior:    "terminate",
		Profile:             "bench-profile",
		Region:              "us-east-1",
	}
}

func fakeDescribeInstances(instances []awsInstance) []byte {
	b, _ := json.Marshal(describeInstancesResp{
		Reservations: []struct {
			Instances []awsInstance `json:"Instances"`
		}{{Instances: instances}},
	})
	return b
}

func TestEnforceRunInstancesInjectsTagsNetworkTTLAndChecksQuota(t *testing.T) {
	fence := testFence()
	now := time.Date(2026, 12, 17, 22, 0, 0, 0, time.UTC)
	runner := func(_ context.Context, argv []string) ([]byte, []byte, int, error) {
		// 1 existing tagged instance -> launching 1 more fits cap 2.
		return fakeDescribeInstances([]awsInstance{{InstanceID: "i-existing1"}}), nil, 0, nil
	}
	res, err := Enforce(context.Background(), fence, []string{
		"ec2", "run-instances",
		"--image-id", "ami-01234567",
		"--instance-type", "c7i.4xlarge",
		"--iam-instance-profile", "Name=bench-ssm-profile",
		"--block-device-mappings", `[{"DeviceName":"/dev/xvda","Ebs":{"VolumeSize":80}}]`,
	}, runner, now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	joined := strings.Join(res.Argv, " ")
	for _, want := range []string{
		"--subnet-id subnet-11111111",
		"--security-group-ids sg-22222222",
		"--instance-initiated-shutdown-behavior terminate",
		"ResourceType=instance,Tags=[{Key=ManagedBy,Value=yolo-jail},{Key=Workspace,Value=bench},{Key=ExpiresAt,Value=2026-12-18T02:00:00Z}]",
		"ResourceType=volume,Tags=[{Key=ManagedBy,Value=yolo-jail},{Key=Workspace,Value=bench},{Key=ExpiresAt,Value=2026-12-18T02:00:00Z}]",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected %q in rewritten argv:\n%s", want, joined)
		}
	}

	// Launching 2 when 1 already exists exceeds max_instances=2.
	_, err = Enforce(context.Background(), fence, []string{
		"ec2", "run-instances", "--image-id", "ami-01234567", "--instance-type", "c7i.4xlarge", "--count", "2",
	}, runner, now)
	if err == nil || !strings.Contains(err.Error(), "max_instances") {
		t.Fatalf("expected max_instances refusal, got %v", err)
	}

	// Disallowed instance type.
	_, err = Enforce(context.Background(), fence, []string{
		"ec2", "run-instances", "--image-id", "ami-01234567", "--instance-type", "p5.48xlarge",
	}, runner, now)
	if err == nil || !strings.Contains(err.Error(), "allowlist") {
		t.Fatalf("expected instance_type allowlist refusal, got %v", err)
	}

	// EBS volume over 100GB cap.
	_, err = Enforce(context.Background(), fence, []string{
		"ec2", "run-instances", "--image-id", "ami-01234567", "--instance-type", "c7i.4xlarge",
		"--block-device-mappings", `[{"DeviceName":"/dev/xvda","Ebs":{"VolumeSize":500}}]`,
	}, runner, now)
	if err == nil || !strings.Contains(err.Error(), "max_volume_gb") {
		t.Fatalf("expected max_volume_gb refusal, got %v", err)
	}

	// Disallowed subnet / SG / IAM profile.
	for _, extra := range [][]string{
		{"--subnet-id", "subnet-deadbeef"},
		{"--security-group-ids", "sg-deadbeef"},
		{"--iam-instance-profile", "Name=admin-profile"},
	} {
		argv := append([]string{"ec2", "run-instances", "--image-id", "ami-01234567", "--instance-type", "c7i.4xlarge"}, extra...)
		if _, err := Enforce(context.Background(), fence, argv, runner, now); err == nil {
			t.Fatalf("expected refusal for %v", extra)
		}
	}
}

func TestEnforceOwnershipTagFenceOnMutationsAndSSM(t *testing.T) {
	fence := testFence()
	owned := awsInstance{
		InstanceID: "i-11111111",
		Tags:       []awsTag{{Key: "ManagedBy", Value: "yolo-jail"}, {Key: "Workspace", Value: "bench"}},
	}
	owned.State.Name = "stopped"
	unowned := awsInstance{
		InstanceID: "i-99999999",
		Tags:       []awsTag{{Key: "ManagedBy", Value: "terraform"}},
	}
	unowned.State.Name = "running"

	runner := func(_ context.Context, argv []string) ([]byte, []byte, int, error) {
		return fakeDescribeInstances([]awsInstance{owned, unowned}), nil, 0, nil
	}

	// Owned instance passes terminate-instances, ssm send-command, and stopped modify-instance-attribute.
	if _, err := Enforce(context.Background(), fence, []string{"ec2", "terminate-instances", "--instance-ids", "i-11111111"}, runner, time.Now()); err != nil {
		t.Fatalf("expected owned terminate to pass, got %v", err)
	}
	if _, err := Enforce(context.Background(), fence, []string{"ssm", "send-command", "--instance-ids", "i-11111111", "--document-name", "AWS-RunShellScript"}, runner, time.Now()); err != nil {
		t.Fatalf("expected owned ssm send-command to pass, got %v", err)
	}
	if _, err := Enforce(context.Background(), fence, []string{"ssm", "start-session", "--target", "i-11111111", "--document-name", "AWS-StartSSHSession", "--parameters", "portNumber=22"}, runner, time.Now()); err != nil {
		t.Fatalf("expected owned ssm start-session to pass, got %v", err)
	}
	if _, err := Enforce(context.Background(), fence, []string{"ec2", "modify-instance-attribute", "--instance-id", "i-11111111", "--instance-type", "Value=r7i.4xlarge"}, runner, time.Now()); err != nil {
		t.Fatalf("expected stopped owned modify-instance-attribute to pass, got %v", err)
	}

	// Unowned instance is REFUSED on terminate-instances, ssm send-command, and ssm start-session.
	if _, err := Enforce(context.Background(), fence, []string{"ec2", "terminate-instances", "--instance-ids", "i-99999999"}, runner, time.Now()); err == nil || !strings.Contains(err.Error(), "ownership tag") {
		t.Fatalf("expected ownership tag refusal for unowned instance, got %v", err)
	}
	if _, err := Enforce(context.Background(), fence, []string{"ssm", "send-command", "--instance-ids", "i-99999999", "--document-name", "AWS-RunShellScript"}, runner, time.Now()); err == nil || !strings.Contains(err.Error(), "ownership tag") {
		t.Fatalf("expected ownership tag refusal for unowned ssm target, got %v", err)
	}
	if _, err := Enforce(context.Background(), fence, []string{"ssm", "start-session", "--target", "i-99999999", "--document-name", "AWS-StartSSHSession"}, runner, time.Now()); err == nil || !strings.Contains(err.Error(), "ownership tag") {
		t.Fatalf("expected ownership tag refusal for unowned ssm start-session target, got %v", err)
	}
	// Disallowed lateral-pivot document is REFUSED on the host even for an owned instance.
	if _, err := Enforce(context.Background(), fence, []string{"ssm", "start-session", "--target", "i-11111111", "--document-name", "AWS-StartPortForwardingSessionToRemoteHost"}, runner, time.Now()); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("expected document refusal for AWS-StartPortForwardingSessionToRemoteHost, got %v", err)
	}

	// create-tags refuses modifying ownership tag keys or ExpiresAt.
	if _, err := Enforce(context.Background(), fence, []string{"ec2", "create-tags", "--resources", "i-11111111", "--tags", "Key=ManagedBy,Value=other"}, runner, time.Now()); err == nil || !strings.Contains(err.Error(), "ownership tag") {
		t.Fatalf("expected ownership tag tamper refusal, got %v", err)
	}
	if _, err := Enforce(context.Background(), fence, []string{"ec2", "create-tags", "--resources", "i-11111111", "--tags", "Key=ExpiresAt,Value=2099-01-01"}, runner, time.Now()); err == nil || !strings.Contains(err.Error(), "ExpiresAt") {
		t.Fatalf("expected ExpiresAt tamper refusal, got %v", err)
	}
}

func TestApplyFenceEnvPinsProfileAndRegion(t *testing.T) {
	base := []string{"PATH=/usr/bin", "AWS_ACCESS_KEY_ID=AKIAOLD", "AWS_SECRET_ACCESS_KEY=OLD", "AWS_SESSION_TOKEN=OLD", "AWS_REGION=eu-west-1"}
	got := ApplyFenceEnv(base, testFence())
	joined := strings.Join(got, "\n")
	if strings.Contains(joined, "AWS_ACCESS_KEY_ID") || strings.Contains(joined, "AWS_SECRET_ACCESS_KEY") || strings.Contains(joined, "AWS_SESSION_TOKEN") {
		t.Fatalf("expected static AWS credentials stripped when profile is pinned, got:\n%s", joined)
	}
	if !strings.Contains(joined, "AWS_PROFILE=bench-profile") || !strings.Contains(joined, "AWS_REGION=us-east-1") {
		t.Fatalf("expected pinned AWS_PROFILE and AWS_REGION, got:\n%s", joined)
	}
}
