package awsec2

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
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

func snapshotOwnershipRunner(t *testing.T, wantIDs ...string) Runner {
	t.Helper()
	return func(_ context.Context, argv []string) ([]byte, []byte, int, error) {
		t.Helper()
		if len(argv) < 8 || strings.Join(argv[:2], " ") != "ec2 describe-snapshots" {
			t.Fatalf("unexpected preflight: %q", argv)
		}
		for _, id := range wantIDs {
			if !slices.Contains(argv, id) {
				t.Fatalf("snapshot %q not checked: %q", id, argv)
			}
		}
		return []byte(`{"Snapshots":[{"SnapshotId":"snap-01234567","Tags":[{"Key":"ManagedBy","Value":"yolo-jail"},{"Key":"Workspace","Value":"bench"}]},{"SnapshotId":"snap-22222222","Tags":[{"Key":"ManagedBy","Value":"terraform"}]}]}`), nil, 0, nil
	}
}

func TestEnforceRegisterImage(t *testing.T) {
	now := time.Date(2026, 12, 17, 22, 0, 0, 0, time.UTC)
	for _, mapping := range []string{
		`[{"DeviceName":"/dev/xvda","Ebs":{"SnapshotId":"snap-01234567","VolumeSize":80}}]`,
		`DeviceName=/dev/xvda,Ebs={SnapshotId=snap-01234567,VolumeSize=80}`,
		`DeviceName=/dev/xvda,Ebs={SnapshotId="snap-01234567",VolumeSize=80}`,
	} {
		for _, equal := range []bool{false, true} {
			argv := []string{"ec2", "register-image", "--name", "bench-image", "--block-device-mappings", mapping}
			if equal {
				argv = append(argv[:4], "--block-device-mappings="+mapping)
			}
			res, err := Enforce(context.Background(), testFence(), argv, snapshotOwnershipRunner(t, "snap-01234567"), now)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(strings.Join(res.Argv, " "), "ResourceType=image,Tags=[{Key=ManagedBy,Value=yolo-jail},{Key=Workspace,Value=bench},{Key=ExpiresAt,Value=2026-12-18T02:00:00Z}]") {
				t.Fatalf("mandatory tags missing: %q", res.Argv)
			}
		}
	}
	for _, tc := range []struct{ mapping, want string }{
		{`[{"Ebs":{"SnapshotId":"snap-22222222"}}]`, "ownership tag"},
		{`[{"Ebs":{"SnapshotId":"snap-01234567"}},{"Ebs":{"SnapshotId":"snap-22222222"}}]`, "ownership tag"},
		{`Ebs={SnapshotId=snap-01234567} Ebs={SnapshotId=snap-22222222}`, "ownership tag"},
		{`[{"Ebs":{"SnapshotId":"snap-01234567","VolumeSize":101}}]`, "max_volume_gb"},
		{`Ebs={SnapshotId=snap-01234567,VolumeSize=101}`, "max_volume_gb"},
		{`Ebs={SnapshotId=snap-01234567,VolumeSize = "101"}`, "max_volume_gb"},
		{`[{"Ebs":{"VolumeSize":80}}]`, "at least one SnapshotId"},
		{`[{"Ebs":{"SnapshotId":"snap-99999999"}}]`, "not found"},
	} {
		_, err := Enforce(context.Background(), testFence(), []string{"ec2", "register-image", "--name", "bench-image", "--block-device-mappings", tc.mapping}, snapshotOwnershipRunner(t), now)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("mapping %s: expected %q, got %v", tc.mapping, tc.want, err)
		}
	}
	for _, tag := range []string{"Key=ManagedBy,Value=other", `[{"ResourceType":"image","Tags":[{"Key":"ExpiresAt","Value":"never"}]}]`} {
		_, err := Enforce(context.Background(), testFence(), []string{"ec2", "register-image", "--name", "bench-image", "--block-device-mappings", "Ebs={SnapshotId=snap-01234567}", "--tag-specifications", tag}, nil, now)
		if err == nil || !strings.Contains(err.Error(), "may not set or modify") {
			t.Fatalf("expected reserved tag refusal, got %v", err)
		}
	}
}

func TestEnforceEBSUpload(t *testing.T) {
	now := time.Date(2026, 12, 17, 22, 0, 0, 0, time.UTC)
	argv := []string{"ebs", "upload-snapshot", "--file", "./images/disk.raw", "--changed-from=images/base.raw", "--description", "disk", "--volume-size", "80", "--concurrency", "4", "--timeout", "60", "--output", "json"}
	spec, tags, err := EnforceEBSUpload(context.Background(), testFence(), argv, nil, now)
	want := EBSUploadSpec{FileRelPath: "images/disk.raw", ChangedFromRel: "images/base.raw", Description: "disk", VolumeSizeGiB: 80, Concurrency: 4, TimeoutMinutes: 60}
	if err != nil || spec != want {
		t.Fatalf("spec=%+v want=%+v err=%v", spec, want, err)
	}
	if !reflect.DeepEqual(tags, []Tag{{Key: "ManagedBy", Value: "yolo-jail"}, {Key: "Workspace", Value: "bench"}, {Key: "ExpiresAt", Value: "2026-12-18T02:00:00Z"}}) {
		t.Fatalf("tags=%+v", tags)
	}
	spec, _, err = EnforceEBSUpload(context.Background(), testFence(), append(argv, "--parent-snapshot-id", "snap-01234567"), snapshotOwnershipRunner(t, "snap-01234567"), now)
	if err != nil || spec.ParentSnapshotID != "snap-01234567" {
		t.Fatalf("owned parent failed: %+v %v", spec, err)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--file", "disk", "--parent-snapshot-id", "snap-22222222"}, "ownership tag"},
		{[]string{"--file", "disk", "--volume-size", "101"}, "max_volume_gb"},
		{[]string{"--file", "../escape"}, "traversal"},
		{[]string{"--file", "/etc/passwd"}, "workspace-relative"},
		{[]string{"--file", "file://disk"}, "workspace-relative"},
		{[]string{"--file", "disk", "--changed-from", "a/../base"}, "traversal"},
		{[]string{"--file", "disk", "--unknown", "x"}, "not allowed"},
		{[]string{"--file", "disk", "--timeout", "0"}, "positive integer"},
		{nil, "--file is required"},
	} {
		_, _, err := EnforceEBSUpload(context.Background(), testFence(), append([]string{"ebs", "upload-snapshot"}, tc.args...), snapshotOwnershipRunner(t), now)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%q: expected %q, got %v", tc.args, tc.want, err)
		}
	}
}

func FuzzEnforceImageUpload(f *testing.F) {
	f.Add("--file", "disk.raw", `Ebs={SnapshotId=snap-01234567,VolumeSize=80}`)
	f.Add("--changed-from", "../escape", `[{"Ebs":{"SnapshotId":"snap-22222222"}}]`)
	f.Fuzz(func(t *testing.T, flag, value, mapping string) {
		fence := testFence()
		spec, tags, err := EnforceEBSUpload(context.Background(), fence, []string{"ebs", "upload-snapshot", "--file", "disk.raw", flag, value}, nil, time.Time{})
		if err == nil && (spec.FileRelPath == "" || spec.VolumeSizeGiB > int64(fence.MaxVolumeGB) || len(tags) != len(fence.Tags)+1) {
			t.Fatalf("unsafe upload accepted: %+v %+v", spec, tags)
		}
		// A missing pre-flight runner must never allow registration, regardless of mapping syntax.
		_, err = Enforce(context.Background(), fence, []string{"ec2", "register-image", "--name", "image", "--block-device-mappings", mapping}, nil, time.Time{})
		if err == nil {
			t.Fatal("register-image bypassed snapshot ownership check")
		}
	})
}

func TestEnforceRunInstancesIAMInstanceProfileAllowlist(t *testing.T) {
	now := time.Date(2026, 12, 17, 22, 0, 0, 0, time.UTC)
	runner := func(_ context.Context, argv []string) ([]byte, []byte, int, error) {
		return fakeDescribeInstances(nil), nil, 0, nil
	}
	run := func(fence config.AWSEC2Fence, extra ...string) error {
		argv := append([]string{"ec2", "run-instances", "--image-id", "ami-01234567", "--instance-type", "c7i.4xlarge"}, extra...)
		_, err := Enforce(context.Background(), fence, argv, runner, now)
		return err
	}

	t.Run("accepts allowlisted Name, Arn and single-key JSON forms", func(t *testing.T) {
		fence := testFence()
		fence.IAMInstanceProfiles = []string{"bench-ssm-profile", "arn:aws:iam::123456789012:instance-profile/bench"}
		for _, v := range []string{
			"Name=bench-ssm-profile",
			"Arn=arn:aws:iam::123456789012:instance-profile/bench",
			`{"Name":"bench-ssm-profile"}`,
			`{"Arn":"arn:aws:iam::123456789012:instance-profile/bench"}`,
		} {
			if err := run(fence, "--iam-instance-profile", v); err != nil {
				t.Fatalf("expected %q accepted, got %v", v, err)
			}
		}
	})

	t.Run("refuses profiles outside the allowlist", func(t *testing.T) {
		fence := testFence()
		for _, v := range []string{
			"Name=admin-profile",
			`{"Name":"admin-profile"}`,
			"Arn=arn:aws:iam::123456789012:instance-profile/admin",
		} {
			if err := run(fence, "--iam-instance-profile", v); err == nil || !strings.Contains(err.Error(), "allowlist") {
				t.Fatalf("expected allowlist refusal for %q, got %v", v, err)
			}
		}
	})

	t.Run("refuses bare names and dual-key or extra-key JSON bypasses", func(t *testing.T) {
		fence := testFence()
		for _, v := range []string{
			"bench-ssm-profile",
			`{"Name":"bench-ssm-profile","Arn":"admin"}`,
			`{"Name":"admin-profile","Arn":"bench-ssm-profile"}`,
			`{"Name":"bench-ssm-profile","Other":"x"}`,
			`{"Other":"bench-ssm-profile"}`,
			`{"Name":"admin-profile","Name":"bench-ssm-profile"}`,
			`{"Arn":"bench-ssm-profile","Arn":"bench-ssm-profile"}`,
			`{"Name":"bench-ssm-profile"`,
		} {
			if err := run(fence, "--iam-instance-profile", v); err == nil {
				t.Fatalf("expected refusal for %q", v)
			}
		}
	})

	t.Run("refuses every profile when the fence allowlists none", func(t *testing.T) {
		fence := testFence()
		fence.IAMInstanceProfiles = nil
		if err := run(fence, "--iam-instance-profile", "Name=bench-ssm-profile"); err == nil || !strings.Contains(err.Error(), "iam_instance_profiles") {
			t.Fatalf("expected empty-allowlist refusal, got %v", err)
		}
	})

	t.Run("refuses duplicate --iam-instance-profile flags", func(t *testing.T) {
		fence := testFence()
		for _, extra := range [][]string{
			{"--iam-instance-profile", "Name=bench-ssm-profile", "--iam-instance-profile", "Name=bench-ssm-profile"},
			{"--iam-instance-profile=Name=bench-ssm-profile", "--iam-instance-profile", "Name=admin-profile"},
		} {
			if err := run(fence, extra...); err == nil || !strings.Contains(err.Error(), "duplicate") {
				t.Fatalf("expected duplicate refusal for %v, got %v", extra, err)
			}
		}
	})
}
