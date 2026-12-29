package awsclassify

import (
	"reflect"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/callbroker"
)

func ec2Input(roots []string, argv ...string) callbroker.CLIInput {
	return callbroker.CLIInput{
		Version: typedProtocolVersion,
		Front:   "cli",
		Argv:    argv,
		Roots:   roots,
	}
}

func TestClassifyEC2AndSSMOperations(t *testing.T) {
	roots := []string{"ec2://bench"}

	t.Run("ec2 describe-instances read", func(t *testing.T) {
		ans := Classify(ec2Input(roots, "ec2", "describe-instances", "--filters", "Name=tag:ManagedBy,Values=yolo-jail"))
		if ans.Refused != nil || ans.Classification == nil {
			t.Fatalf("expected run, got %+v", ans)
		}
		if len(ans.Classification.ReadDescriptors) != 1 || ans.Classification.ReadDescriptors[0].Cell != "ec2_read" {
			t.Fatalf("unexpected classification: %+v", ans.Classification)
		}
	})

	t.Run("ec2 run-instances write", func(t *testing.T) {
		ans := Classify(ec2Input(roots, "ec2", "run-instances", "--image-id", "ami-0123456789abcdef0", "--instance-type", "c7i.4xlarge", "--count", "1"))
		if ans.Refused != nil || ans.Classification == nil {
			t.Fatalf("expected run, got %+v", ans)
		}
		if len(ans.Classification.Writes) != 1 || ans.Classification.Writes[0].Cell != "ec2_mutate" {
			t.Fatalf("unexpected classification: %+v", ans.Classification)
		}
	})

	t.Run("ssm send-command requires instance-ids and refuses targets", func(t *testing.T) {
		okAns := Classify(ec2Input(roots, "ssm", "send-command", "--instance-ids", "i-0123456789abcdef0", "--document-name", "AWS-RunShellScript", "--parameters", `commands=["uname -a"]`))
		if okAns.Refused != nil || okAns.Classification == nil || len(okAns.Classification.Writes) != 1 || okAns.Classification.Writes[0].Cell != "ssm_send_command" {
			t.Fatalf("expected ssm_send_command, got %+v", okAns)
		}
		badAns := Classify(ec2Input(roots, "ssm", "send-command", "--targets", "Key=tag:Env,Values=prod", "--document-name", "AWS-RunShellScript"))
		if badAns.Refused == nil {
			t.Fatalf("expected refusal for --targets, got %+v", badAns)
		}
	})

	t.Run("ssm start-session requires target instance-id, restricts documents, and sets StreamStdin", func(t *testing.T) {
		okSSH := Classify(ec2Input(roots, "ssm", "start-session", "--target", "i-0123456789abcdef0", "--document-name", "AWS-StartSSHSession", "--parameters", "portNumber=22"))
		if okSSH.Refused != nil || okSSH.Classification == nil || len(okSSH.Classification.Writes) != 1 || okSSH.Classification.Writes[0].Cell != "ssm_start_session" || !okSSH.Classification.StreamStdin {
			t.Fatalf("expected ssm_start_session with StreamStdin=true, got %+v", okSSH)
		}
		okPF := Classify(ec2Input(roots, "ssm", "start-session", "--target", "i-0123456789abcdef0", "--document-name", "AWS-StartPortForwardingSession", "--parameters", "portNumber=8080,localPortNumber=18080"))
		if okPF.Refused != nil || okPF.Classification == nil || okPF.Classification.Writes[0].Cell != "ssm_start_session" || !okPF.Classification.StreamStdin {
			t.Fatalf("expected port-forwarding ssm_start_session, got %+v", okPF)
		}
		okDefault := Classify(ec2Input(roots, "ssm", "start-session", "--target", "i-0123456789abcdef0"))
		if okDefault.Refused != nil || okDefault.Classification == nil || okDefault.Classification.Writes[0].Cell != "ssm_start_session" || !okDefault.Classification.StreamStdin {
			t.Fatalf("expected default shell ssm_start_session, got %+v", okDefault)
		}
		// Lateral VPC pivot document must be refused.
		badRemote := Classify(ec2Input(roots, "ssm", "start-session", "--target", "i-0123456789abcdef0", "--document-name", "AWS-StartPortForwardingSessionToRemoteHost", "--parameters", "host=10.0.0.5,portNumber=5432"))
		if badRemote.Refused == nil {
			t.Fatalf("expected refusal for AWS-StartPortForwardingSessionToRemoteHost, got %+v", badRemote)
		}
		// Non-EC2 target ID must be refused.
		badTarget := Classify(ec2Input(roots, "ssm", "start-session", "--target", "mi-0123456789abcdef0", "--document-name", "AWS-StartSSHSession"))
		if badTarget.Refused == nil {
			t.Fatalf("expected refusal for non-EC2 managed instance target, got %+v", badTarget)
		}
	})

	t.Run("refuses global profile/region/endpoint flags", func(t *testing.T) {
		for _, flag := range []string{"--profile=prod", "--region=eu-west-1", "--endpoint-url=http://127.0.0.1:9999"} {
			ans := Classify(ec2Input(roots, "ec2", "describe-instances", flag))
			if ans.Refused == nil || ans.Refused.Class != "credential" {
				t.Fatalf("expected credential refusal for %s, got %+v", flag, ans)
			}
		}
	})

	t.Run("refuses file:// URI and IAM/VPC/SG mutations", func(t *testing.T) {
		for _, argv := range [][]string{
			{"ec2", "run-instances", "--image-id", "ami-01234567", "--instance-type", "c7i.4xlarge", "--user-data", "file:///etc/passwd"},
			{"ec2", "authorize-security-group-ingress", "--group-id", "sg-12345678"},
			{"iam", "create-role", "--role-name", "pwn"},
			{"ec2", "create-vpc", "--cidr-block", "10.0.0.0/16"},
		} {
			ans := Classify(ec2Input(roots, argv...))
			if ans.Refused == nil {
				t.Fatalf("expected refusal for %v, got %+v", argv, ans)
			}
		}
	})

	t.Run("refuses missing or ambiguous ec2:// roots", func(t *testing.T) {
		ansNone := Classify(ec2Input([]string{"s3://my-bucket/"}, "ec2", "describe-instances"))
		if ansNone.Refused == nil || ansNone.Refused.Class != "scope" {
			t.Fatalf("expected scope refusal with no ec2:// root, got %+v", ansNone)
		}
		ansTwo := Classify(ec2Input([]string{"ec2://a", "ec2://b"}, "ec2", "describe-instances"))
		if ansTwo.Refused == nil || !strings.Contains(ansTwo.Refused.Reason, "multiple") {
			t.Fatalf("expected ambiguity refusal with two ec2:// roots, got %+v", ansTwo)
		}
	})
}

func TestClassifyEC2InstanceMutationsFormatting(t *testing.T) {
	for _, sub := range []string{"terminate-instances", "stop-instances", "start-instances"} {
		t.Run(sub, func(t *testing.T) {
			for _, flags := range [][]string{
				{"--output", "json"}, {"--output=json"},
				{"--output", "text"}, {"--output", "table"},
				{"--output", "yaml"}, {"--output", "yaml-stream"},
				{"-o", "json"}, {"-o=text"},
				{"--no-cli-pager"},
				{"--query", "TerminatingInstances[*].CurrentState.Name"},
				{"--query=TerminatingInstances[*].CurrentState.Name"},
				{"--output", "json", "--query", "TerminatingInstances[*].CurrentState.Name", "--no-cli-pager"},
			} {
				t.Run(strings.Join(flags, " "), func(t *testing.T) {
					for _, ids := range [][]string{{"i-01234567"}, {"i-01234567", "i-89abcdef"}} {
						base := append([]string{"ec2", sub, "--instance-ids"}, ids...)
						baseline := Classify(ec2Input([]string{"ec2://bench"}, base...))
						if baseline.Refused != nil || baseline.Classification == nil {
							t.Fatalf("baseline refused: %+v", baseline)
						}
						// Formatting must work on either side of the instance list.
						for _, argv := range [][]string{
							append(append([]string{}, base...), flags...),
							append(append([]string{"ec2", sub}, flags...), base[2:]...),
						} {
							ans := Classify(ec2Input([]string{"ec2://bench"}, argv...))
							if ans.Refused != nil || ans.Classification == nil {
								t.Fatalf("argv=%q refused: %+v", argv, ans.Refused)
							}
							// Only host argv may change; all authorization metadata stays identical.
							want := *baseline.Classification
							want.Argv = append(append([]string{}, base...), canonicalEC2FormattingForTest(flags)...)
							if !reflect.DeepEqual(*ans.Classification, want) {
								t.Fatalf("argv=%q classification=%+v, want %+v", argv, ans.Classification, want)
							}
						}
					}
				})
			}
		})
	}
}

func canonicalEC2FormattingForTest(flags []string) []string {
	var canon []string
	for _, flag := range flags {
		name, value, eq := strings.Cut(flag, "=")
		if name == "-o" {
			name = "--output"
		}
		canon = append(canon, name)
		if eq {
			canon = append(canon, value)
		}
	}
	return canon
}

func TestClassifyEC2InstanceMutationsRejectUnexpectedArgs(t *testing.T) {
	for _, sub := range []string{"terminate-instances", "stop-instances", "start-instances"} {
		t.Run(sub, func(t *testing.T) {
			for _, extra := range [][]string{
				{"--unknown", "value"}, {"--force"}, {"--dry-run"}, {"--tags", "Key=Env,Value=prod"},
				{"extra"}, {"--output", "json", "extra"}, {"--output", "json", "i-89abcdef"},
				{"--cli-input-json", "{}"}, {"--cli-input-json={}"},
				{"--cli-input-yaml", "Instances: []"}, {"--cli-input-yaml=Instances: []"},
				{"--generate-cli-skeleton"}, {"--generate-cli-skeleton=output"},
				{"--endpoint-url", "https://example.com"}, {"--endpoint-url=https://example.com"},
				{"--profile", "prod"}, {"--profile=prod"},
				{"--region", "eu-west-1"}, {"--region=eu-west-1"},
				{"--output"}, {"--query"}, {"-o"},
				{"--output="}, {"--query="}, {"-o="},
				{"--output", ""}, {"--query", ""},
				{"--output", "--no-cli-pager"}, {"--query", "--no-cli-pager"},
				{"--output", "xml"}, {"--output", "file://format"},
				{"--query", "file://query"}, {"--query", "fileb://query"}, {"--query", "x\x00y"},
				{"--no-cli-pager=true"}, {"--no-cli-pager", "true"},
				{"--output", "json", "--output", "text"}, {"-o", "json", "--output", "text"},
				{"--query", "Instances", "--query", "Instances"}, {"--no-cli-pager", "--no-cli-pager"},
				{"--instance-ids", "i-89abcdef"}, {"-x"}, {"--"},
			} {
				t.Run(strings.Join(extra, " "), func(t *testing.T) {
					argv := append([]string{"ec2", sub, "--instance-ids", "i-01234567"}, extra...)
					ans := Classify(ec2Input([]string{"ec2://bench"}, argv...))
					if ans.Refused == nil || ans.Classification != nil {
						t.Fatalf("argv=%q must be refused: %+v", argv, ans)
					}
				})
			}
			for _, args := range [][]string{
				{}, {"--output", "json"}, {"--instance-ids", "--output", "json"},
				{"--instance-ids=i-123", "--output", "json"},
				{"--instance-ids", "i-01234567", "--instance-ids", "--output", "json"},
			} {
				ans := Classify(ec2Input([]string{"ec2://bench"}, append([]string{"ec2", sub}, args...)...))
				if ans.Refused == nil || ans.Classification != nil {
					t.Fatalf("args=%q must be refused: %+v", args, ans)
				}
			}
		})
	}
}

func TestClassifyEC2InstanceMutationsEqualsInstanceIDs(t *testing.T) {
	for _, sub := range []string{"terminate-instances", "stop-instances", "start-instances"} {
		ans := Classify(ec2Input([]string{"ec2://bench"}, "ec2", sub, "--instance-ids=i-01234567", "--output=json"))
		want := []string{"ec2", sub, "--instance-ids", "i-01234567", "--output", "json"}
		if ans.Refused != nil || ans.Classification == nil || !reflect.DeepEqual(ans.Classification.Argv, want) {
			t.Fatalf("sub=%s expected canonical argv %q, got %+v", sub, want, ans)
		}
	}
}

func TestClassifyEC2InstanceMutationFormattingDoesNotWidenDeletionFlags(t *testing.T) {
	for _, argv := range [][]string{
		{"ec2", "deregister-image", "--image-id", "ami-01234567"},
		{"ec2", "delete-snapshot", "--snapshot-id", "snap-01234567"},
	} {
		if ans := Classify(ec2Input([]string{"ec2://bench"}, argv...)); ans.Refused != nil || ans.Classification == nil {
			t.Fatalf("baseline argv=%q refused: %+v", argv, ans)
		}
		for _, flags := range [][]string{{"--output", "json"}, {"--query", "State"}, {"--no-cli-pager"}, {"-o", "json"}} {
			withFlags := append(append([]string{}, argv...), flags...)
			if ans := Classify(ec2Input([]string{"ec2://bench"}, withFlags...)); ans.Refused == nil || ans.Classification != nil {
				t.Fatalf("argv=%q must remain refused: %+v", withFlags, ans)
			}
		}
	}
}

func FuzzClassifyEC2InstanceMutations(f *testing.F) {
	f.Add("--instance-ids\x00i-01234567\x00--output\x00json")
	f.Add("--instance-ids=i-01234567\x00--query=TerminatingInstances[*].CurrentState.Name\x00--no-cli-pager")
	f.Add("--instance-ids\x00i-01234567\x00--output\x00--profile\x00prod")
	f.Fuzz(func(t *testing.T, raw string) {
		for _, sub := range []string{"terminate-instances", "stop-instances", "start-instances"} {
			argv := append([]string{"ec2", sub}, strings.Split(raw, "\x00")...)
			ans := Classify(ec2Input([]string{"ec2://bench"}, argv...))
			if ans.Refused != nil {
				if ans.Classification != nil {
					t.Fatal("refused command has a classification")
				}
				continue
			}
			if ans.Classification == nil || len(ans.Classification.Writes) == 0 {
				t.Fatal("accepted mutation has no instance writes")
			}
			canonical := Classify(ec2Input([]string{"ec2://bench"}, ans.Classification.Argv...))
			if !reflect.DeepEqual(ans, canonical) {
				t.Fatalf("canonical classification changed: original=%+v canonical=%+v", ans, canonical)
			}
		}
	})
}

func TestClassifyS3APIPutAndDeleteObject(t *testing.T) {
	roots := []string{"s3://my-bucket/scratch/"}
	putAns := Classify(ec2Input(roots, "s3api", "put-object", "--bucket", "my-bucket", "--key", "scratch/out.json"))
	if putAns.Refused != nil || putAns.Classification == nil || len(putAns.Classification.Writes) != 1 || putAns.Classification.Writes[0].Cell != "put_objects" {
		t.Fatalf("expected put_objects, got %+v", putAns)
	}
	if !strings.Contains(strings.Join(putAns.Classification.Argv, " "), "--body /dev/stdin") {
		t.Fatalf("expected --body /dev/stdin in canonical argv, got %v", putAns.Classification.Argv)
	}
	delAns := Classify(ec2Input(roots, "s3api", "delete-object", "--bucket", "my-bucket", "--key", "scratch/out.json"))
	if delAns.Refused != nil || delAns.Classification == nil || len(delAns.Classification.Writes) != 1 || delAns.Classification.Writes[0].Cell != "delete_objects" {
		t.Fatalf("expected delete_objects, got %+v", delAns)
	}
	outOfScopeAns := Classify(ec2Input(roots, "s3api", "put-object", "--bucket", "my-bucket", "--key", "readonly/file.json"))
	if outOfScopeAns.Refused == nil || outOfScopeAns.Refused.Class != "scope" {
		t.Fatalf("expected out-of-scope refusal, got %+v", outOfScopeAns)
	}
}

func TestClassifyEC2AndSSMKeepTypedProtocolVersionOnV1Probe(t *testing.T) {
	roots := []string{"ec2://wharf-ci-test"}
	for _, argv := range [][]string{
		{"ec2", "describe-instances"},
		{"ssm", "list-command-invocations"},
		{"ec2", "run-instances", "--image-id", "ami-0123456789abcdef0", "--instance-type", "c7i.4xlarge", "--subnet-id", "subnet-0123456789abcdef0", "--security-group-ids", "sg-0123456789abcdef0", "--count", "1"},
	} {
		in := ec2Input(roots, argv...)
		in.Version = protocolVersion
		ans := Classify(in)
		if ans.Refused != nil {
			t.Fatalf("argv=%v refused on v1 probe: %+v", argv, ans.Refused)
		}
		if ans.Version != typedProtocolVersion {
			t.Fatalf("argv=%v version=%q on v1 probe, want %q so callbroker upgrades to typed v2", argv, ans.Version, typedProtocolVersion)
		}
	}
}

func TestClassifyEC2RunInstancesJoinsWorkingSetAndMatchesSSMStartSession(t *testing.T) {
	roots := []string{"ec2://wharf-ci-test"}
	runIn := ec2Input(roots, "ec2", "run-instances", "--image-id", "ami-0123456789abcdef0", "--instance-type", "m7i.4xlarge", "--count", "1")
	runIn.Execution = &callbroker.ExecutionOutput{
		ExitCode: 0,
		Stdout:   `{"Instances":[{"InstanceId":"i-0b1ad98747b18b350"}]}`,
	}
	joinedAns := Classify(runIn)
	if joinedAns.Refused != nil || len(joinedAns.Joined) != 1 {
		t.Fatalf("expected 1 joined ec2_instance from JSON run-instances, got %+v", joinedAns)
	}
	wantID := "ec2://wharf-ci-test/instance/i-0b1ad98747b18b350"
	if joinedAns.Joined[0].Cell != "ec2_mutate" || len(joinedAns.Joined[0].Chain) != 2 ||
		joinedAns.Joined[0].Chain[0].Type != "ec2_instance" || joinedAns.Joined[0].Chain[0].ID != wantID {
		t.Fatalf("unexpected joined resource: %+v", joinedAns.Joined[0])
	}

	// Text/query output fallback also extracts the launched instance ID.
	runTextIn := ec2Input(roots, "ec2", "run-instances", "--image-id", "ami-0123456789abcdef0", "--instance-type", "m7i.4xlarge", "--output", "text")
	runTextIn.Execution = &callbroker.ExecutionOutput{
		ExitCode: 0,
		Stdout:   "i-0b1ad98747b18b350\n",
	}
	joinedTextAns := Classify(runTextIn)
	if len(joinedTextAns.Joined) != 1 || joinedTextAns.Joined[0].Chain[0].ID != wantID {
		t.Fatalf("expected text fallback to join %q, got %+v", wantID, joinedTextAns)
	}

	// Subsequent ssm start-session and ssm send-command emit matching ec2_instance chains.
	ssmAns := Classify(ec2Input(roots, "ssm", "start-session", "--target", "i-0b1ad98747b18b350", "--document-name", "AWS-StartSSHSession", "--parameters", "portNumber=22"))
	if ssmAns.Refused != nil || ssmAns.Classification == nil || len(ssmAns.Classification.Writes) != 1 {
		t.Fatalf("expected ssm_start_session classification, got %+v", ssmAns)
	}
	w := ssmAns.Classification.Writes[0]
	if w.Chain[0].Type != "ec2_instance" || w.Chain[0].ID != wantID {
		t.Fatalf("ssm start-session leaf = %+v, want ec2_instance %q", w.Chain[0], wantID)
	}

	// Multi-instance terminate-instances emits one write per instance so an unowned
	// instance cannot piggyback on a working-set instance.
	termAns := Classify(ec2Input(roots, "ec2", "terminate-instances", "--instance-ids", "i-0b1ad98747b18b350", "i-deadbeef000000001"))
	if termAns.Refused != nil || termAns.Classification == nil || len(termAns.Classification.Writes) != 2 {
		t.Fatalf("expected 2 per-instance writes, got %+v", termAns)
	}
	if termAns.Classification.Writes[0].Chain[0].ID != wantID ||
		termAns.Classification.Writes[1].Chain[0].ID != "ec2://wharf-ci-test/instance/i-deadbeef000000001" {
		t.Fatalf("unexpected terminate-instances chains: %+v", termAns.Classification.Writes)
	}
}

func TestClassifyEBSUploadSnapshot(t *testing.T) {
	valid := []string{"ebs", "upload-snapshot", "--file", "./images/disk.raw", "--changed-from", "images/base.raw", "--parent-snapshot-id", "snap-01234567", "--volume-size", "80", "--concurrency", "4", "--timeout", "60", "--description", "disk", "--output", "json"}
	ans := Classify(ec2Input([]string{"ec2://bench"}, valid...))
	if ans.Refused != nil || ans.Classification == nil {
		t.Fatalf("expected classification: %+v", ans)
	}
	c := ans.Classification
	if strings.Join(c.Argv, "\x00") != strings.Join(valid, "\x00") || len(c.Writes) != 1 || c.Writes[0].Cell != "ec2_mutate" || c.Writes[0].Chain[0].ID != "ec2://bench/ebs-upload/images/disk.raw" {
		t.Fatalf("unexpected upload classification: %+v", c)
	}
	for _, args := range [][]string{
		{}, {"--file", "../escape"}, {"--file", "a/../disk"}, {"--file", "/etc/passwd"}, {"--file", "file://disk"}, {"--file", "disk\x00raw"}, {"--file", ""}, {"--file", "."},
		{"--file", "disk", "--unknown", "x"}, {"--file", "disk", "extra"}, {"--file", "disk", "--changed-from", "../base"},
		{"--file", "disk", "--parent-snapshot-id", "ami-01234567"}, {"--file", "disk", "--volume-size", "0"}, {"--file", "disk", "--concurrency", "-1"}, {"--file", "disk", "--timeout", "bad"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			ans := Classify(ec2Input([]string{"ec2://bench"}, append([]string{"ebs", "upload-snapshot"}, args...)...))
			if ans.Refused == nil {
				t.Fatalf("expected refusal: %+v", ans)
			}
		})
	}
}

func TestClassifyEC2RegisterImage(t *testing.T) {
	for _, mapping := range []string{`[{"DeviceName":"/dev/xvda","Ebs":{"SnapshotId":"snap-01234567"}}]`, "DeviceName=/dev/xvda,Ebs={SnapshotId=snap-01234567}"} {
		argv := []string{"ec2", "register-image", "--name", "bench-image", "--block-device-mappings", mapping, "--architecture", "x86_64", "--ena-support", "--output", "json"}
		ans := Classify(ec2Input([]string{"ec2://bench"}, argv...))
		if ans.Refused != nil || ans.Classification == nil {
			t.Fatalf("expected classification: %+v", ans)
		}
		c := ans.Classification
		if len(c.Writes) != 1 || c.Writes[0].Cell != "ec2_mutate" || c.Writes[0].Chain[0].ID != "ec2://bench/register-image/bench-image" {
			t.Fatalf("unexpected image classification: %+v", c)
		}
	}
	for _, args := range [][]string{
		{"--block-device-mappings", "Ebs={SnapshotId=snap-01234567}"}, {"--name", "bench-image"},
		{"--name", "bench-image", "--block-device-mappings", "Ebs={SnapshotId=snap-01234567}", "--unknown", "x"},
		{"--name", "bench-image", "--block-device-mappings", "file://mappings.json"},
		{"--name", "bench-image", "--block-device-mappings"},
	} {
		ans := Classify(ec2Input([]string{"ec2://bench"}, append([]string{"ec2", "register-image"}, args...)...))
		if ans.Refused == nil {
			t.Fatalf("expected refusal for %q: %+v", args, ans)
		}
	}
}

func FuzzClassifyImageUpload(f *testing.F) {
	f.Add("ebs", "upload-snapshot", "--file", "disk.raw")
	f.Add("ebs", "upload-snapshot", "--file", "../escape")
	f.Add("ec2", "register-image", "--block-device-mappings", `[{"Ebs":{"SnapshotId":"snap-01234567"}}]`)
	f.Fuzz(func(t *testing.T, service, sub, flag, value string) {
		ans := Classify(ec2Input([]string{"ec2://bench"}, service, sub, flag, value))
		if ans.Classification != nil && ans.Refused != nil {
			t.Fatal("classified a refused request")
		}
	})
}

func TestEC2FenceSelector(t *testing.T) {
	for _, argv := range [][]string{
		{"ec2", "describe-instances"},
		{"ssm", "list-command-invocations", "--command-id", "12345678-1234-1234-1234-123456789abc"},
		{"ssm", "start-session", "--target", "i-0123456789abcdef0"},
		{"ebs", "upload-snapshot", "--file", "disk.raw", "--volume-size", "8"},
	} {
		for _, tc := range []struct {
			name     string
			roots    []string
			selector string
			want     string
		}{
			{"single default", []string{"ec2://bench"}, "", "bench"},
			{"single explicit", []string{"ec2://bench/"}, "bench", "bench"},
			{"single mismatch", []string{"ec2://bench"}, "prod", ""},
			{"multiple missing", []string{"ec2://bench", "ec2://dev"}, "", ""},
			{"multiple first", []string{"ec2://bench", "ec2://dev"}, "bench", "bench"},
			{"multiple second", []string{"s3://bucket", "ec2://bench", "ec2://dev/"}, "dev", "dev"},
			{"unknown", []string{"ec2://bench", "ec2://dev"}, "prod", ""},
			{"invalid", []string{"ec2://bench", "ec2://dev"}, "../bench", ""},
			{"whitespace", []string{"ec2://bench", "ec2://dev"}, " bench", ""},
			{"duplicate", []string{"ec2://bench", "ec2://bench/"}, "", "bench"},
		} {
			t.Run(argv[0]+"/"+argv[1]+"/"+tc.name, func(t *testing.T) {
				input := ec2Input(tc.roots, argv...)
				input.AWSFence = tc.selector
				ans := Classify(input)
				if tc.want == "" {
					if ans.Refused == nil {
						t.Fatalf("selector %q unexpectedly allowed: %+v", tc.selector, ans)
					}
					if !strings.Contains(ans.Refused.Reason, "bench") || (len(tc.roots) > 1 && !strings.Contains(ans.Refused.Reason, "dev")) || !strings.Contains(ans.Refused.NextStep, "YOLO_AWS_FENCE=bench aws ...") {
						t.Fatalf("refusal lacks configured choices and exact next step: %+v", ans.Refused)
					}
					return
				}
				if ans.Refused != nil || ans.Classification == nil {
					t.Fatalf("selector %q: %+v", tc.selector, ans)
				}
				name, ok := selectedEC2Location(*ans.Classification)
				if !ok || name != "ec2://"+tc.want {
					t.Fatalf("selected %q, want %q", name, tc.want)
				}
			})
		}
	}
}

func selectedEC2Location(c callbroker.Classification) (string, bool) {
	for _, w := range c.Writes {
		for _, r := range w.Chain {
			if r.Type == "location" {
				return r.ID, true
			}
		}
	}
	for _, rd := range c.ReadDescriptors {
		for _, r := range rd.Chain {
			if r.Type == "location" {
				return r.ID, true
			}
		}
	}
	return "", false
}

func TestEC2FenceSelectorJoinedResource(t *testing.T) {
	for _, selector := range []string{"", "bench", "dev", "unknown"} {
		input := ec2Input([]string{"ec2://bench", "ec2://dev"}, "ec2", "run-instances")
		input.AWSFence = selector
		input.Execution = &callbroker.ExecutionOutput{Stdout: `{"Instances":[{"InstanceId":"i-0123456789abcdef0"}]}`}
		answer := Classify(input)
		if selector == "bench" || selector == "dev" {
			if len(answer.Joined) != 1 || answer.Joined[0].Chain[0].ID != "ec2://"+selector+"/instance/i-0123456789abcdef0" {
				t.Fatalf("selector=%q joined=%+v", selector, answer.Joined)
			}
		} else if len(answer.Joined) != 0 {
			t.Fatalf("selector=%q widened join: %+v", selector, answer.Joined)
		}
	}
}

func FuzzEC2FenceSelector(f *testing.F) {
	f.Add("bench", "ec2://dev")
	f.Add("../bench", "ec2://dev")
	f.Fuzz(func(t *testing.T, selector, secondRoot string) {
		input := ec2Input([]string{"ec2://bench", secondRoot}, "ec2", "describe-instances")
		input.AWSFence = selector
		name, root, reason := parseEC2FenceRoot(input)
		if reason != "" {
			return
		}
		if root != "ec2://"+name || !ec2FenceNameRE.MatchString(name) {
			t.Fatalf("invalid selected root %q", root)
		}
		if selector != "" && selector != name {
			t.Fatalf("explicit selector %q ignored for %q", selector, name)
		}
		if name != "bench" && (secondRoot != root && secondRoot != root+"/") {
			t.Fatalf("selected unconfigured root %q from %q", root, secondRoot)
		}
	})
}

func TestClassifyEC2RunInstancesClientToken(t *testing.T) {
	roots := []string{"ec2://bench"}
	base := []string{"ec2", "run-instances", "--image-id", "ami-0123456789abcdef0", "--instance-type", "c7i.4xlarge", "--count", "1"}
	withToken := func(extra ...string) []string {
		return append(append([]string(nil), base...), extra...)
	}
	sixtyFour := strings.Repeat("a", 64)

	t.Run("accepts a bounded ASCII token in both forms and keeps it in the argv", func(t *testing.T) {
		for _, extra := range [][]string{
			{"--client-token", "abc-DEF_123"},
			{"--client-token=abc-DEF_123"},
			{"--client-token", sixtyFour},
			{"--client-token=" + sixtyFour},
			{"--client-token", "x"},
		} {
			argv := withToken(extra...)
			ans := Classify(ec2Input(roots, argv...))
			if ans.Refused != nil || ans.Classification == nil {
				t.Fatalf("expected %v accepted, got %+v", extra, ans)
			}
			if len(ans.Classification.Writes) != 1 || ans.Classification.Writes[0].Cell != "ec2_mutate" {
				t.Fatalf("expected ec2_mutate write for %v, got %+v", extra, ans.Classification)
			}
			if !reflect.DeepEqual(ans.Classification.Argv, argv) {
				t.Fatalf("expected canonical argv %v to carry the token unchanged, got %v", argv, ans.Classification.Argv)
			}
		}
	})

	t.Run("refuses malformed, overlong, empty and duplicate tokens", func(t *testing.T) {
		for _, extra := range [][]string{
			{"--client-token=" + strings.Repeat("a", 65)},
			{"--client-token", strings.Repeat("a", 65)},
			{"--client-token="},
			{"--client-token", ""},
			{"--client-token"},
			{"--client-token", "--image-id"},
			{"--client-token", "has space"},
			{"--client-token=tab\tinside"},
			{"--client-token=new\nline"},
			{"--client-token=naïve"},
			{"--client-token=a.b"},
			{"--client-token=a+b"},
			{"--client-token=a/b"},
			{"--client-token=a=b"},
			{"--client-token", "a", "--client-token", "b"},
			{"--client-token=a", "--client-token=a"},
			{"--client-token=a", "--client-token", "b"},
		} {
			ans := Classify(ec2Input(roots, withToken(extra...)...))
			if ans.Refused == nil || ans.Classification != nil {
				t.Fatalf("expected %v refused with no classification, got %+v", extra, ans)
			}
		}
	})

	t.Run("client-token is refused on other EC2 subcommands", func(t *testing.T) {
		for _, argv := range [][]string{
			{"ec2", "describe-instances", "--client-token", "abc"},
			{"ec2", "stop-instances", "--instance-ids", "i-0123456789abcdef0", "--client-token", "abc"},
		} {
			ans := Classify(ec2Input(roots, argv...))
			if ans.Refused == nil || ans.Classification != nil {
				t.Fatalf("expected %v refused with no classification, got %+v", argv, ans)
			}
		}
	})
}

func TestClassifyEC2RunInstancesIAMInstanceProfile(t *testing.T) {
	roots := []string{"ec2://bench"}
	base := []string{"ec2", "run-instances", "--image-id", "ami-0123456789abcdef0", "--instance-type", "c7i.4xlarge", "--count", "1"}
	withProfile := func(extra ...string) []string {
		return append(append([]string(nil), base...), extra...)
	}

	t.Run("accepts Name, Arn and single-key JSON in both forms and keeps it in the argv", func(t *testing.T) {
		for _, extra := range [][]string{
			{"--iam-instance-profile", "Name=bench-ssm-profile"},
			{"--iam-instance-profile=Name=bench-ssm-profile"},
			{"--iam-instance-profile", "Arn=arn:aws:iam::123456789012:instance-profile/bench-ssm@x+y.z_1"},
			{"--iam-instance-profile", `{"Name":"bench-ssm-profile"}`},
			{"--iam-instance-profile", `{"Arn":"arn:aws:iam::123456789012:instance-profile/bench"}`},
			{"--iam-instance-profile=" + `{"Name":"bench"}`},
		} {
			argv := withProfile(extra...)
			ans := Classify(ec2Input(roots, argv...))
			if ans.Refused != nil || ans.Classification == nil {
				t.Fatalf("expected %v accepted, got %+v", extra, ans)
			}
			if len(ans.Classification.Writes) != 1 || ans.Classification.Writes[0].Cell != "ec2_mutate" {
				t.Fatalf("expected ec2_mutate write for %v, got %+v", extra, ans.Classification)
			}
			if !reflect.DeepEqual(ans.Classification.Argv, argv) {
				t.Fatalf("expected canonical argv %v to carry the profile unchanged, got %v", argv, ans.Classification.Argv)
			}
		}
	})

	t.Run("refuses missing, bare, empty, dash-led, URI, metacharacter and malformed profiles", func(t *testing.T) {
		for _, extra := range [][]string{
			{"--iam-instance-profile"},
			{"--iam-instance-profile", "--image-id"},
			{"--iam-instance-profile="},
			{"--iam-instance-profile", ""},
			{"--iam-instance-profile", "bench-ssm-profile"},
			{"--iam-instance-profile=bench-ssm-profile"},
			{"--iam-instance-profile", "Name="},
			{"--iam-instance-profile", "Name=-leading"},
			{"--iam-instance-profile", "Arn=-leading"},
			{"--iam-instance-profile", "Name=file:///etc/passwd"},
			{"--iam-instance-profile", "Name=fileb://x"},
			{"--iam-instance-profile", `{"Name":"file:///etc/passwd"}`},
			{"--iam-instance-profile", `{"Arn":"fileb://x"}`},
			{"--iam-instance-profile", "Name=has space"},
			{"--iam-instance-profile", "Name=a,b"},
			{"--iam-instance-profile", "Name=a;rm"},
			{"--iam-instance-profile", "Name=a$(id)"},
			{"--iam-instance-profile", "Name=tab\tinside"},
			{"--iam-instance-profile", "Name=new\nline"},
			{"--iam-instance-profile", "Name=" + strings.Repeat("a", 129)},
			{"--iam-instance-profile", `{"Name":"a","Arn":"b"}`},
			{"--iam-instance-profile", `{"Name":"a","Other":"b"}`},
			{"--iam-instance-profile", `{"Other":"a"}`},
			{"--iam-instance-profile", `{"Name":"a"`},
			{"--iam-instance-profile", `{"Name":"a"}trailing`},
			{"--iam-instance-profile", `Name=a"}`},
			{"--iam-instance-profile", "Name=a", "--iam-instance-profile", "Name=a"},
			{"--iam-instance-profile=Name=a", "--iam-instance-profile", "Name=a"},
		} {
			ans := Classify(ec2Input(roots, withProfile(extra...)...))
			if ans.Refused == nil || ans.Classification != nil {
				t.Fatalf("expected %v refused with no classification, got %+v", extra, ans)
			}
		}
	})
}

func TestClassifyEC2AndSSMRejectFileURIsInEqualsAndSpaceSeparatedArgs(t *testing.T) {
	roots := []string{"ec2://bench"}
	cases := []struct {
		name string
		argv []string
	}{
		// validateEC2ReadArgs
		{"ec2 describe-instances --filters=file://", []string{"ec2", "describe-instances", "--filters=file:///etc/passwd"}},
		{"ec2 describe-instances --query=file://", []string{"ec2", "describe-instances", "--query=file:///etc/passwd"}},
		{"ec2 describe-instances --query=fileb://", []string{"ec2", "describe-instances", "--query=fileb:///etc/passwd"}},
		{"ec2 describe-instances --output=file://", []string{"ec2", "describe-instances", "--output=file:///etc/passwd"}},

		// validateEC2RunInstancesArgs
		{"ec2 run-instances --user-data=file://", []string{"ec2", "run-instances", "--image-id", "ami-0123456789abcdef0", "--instance-type", "c7i.4xlarge", "--user-data=file:///etc/passwd"}},
		{"ec2 run-instances --user-data=fileb://", []string{"ec2", "run-instances", "--image-id", "ami-0123456789abcdef0", "--instance-type", "c7i.4xlarge", "--user-data=fileb:///etc/passwd"}},
		{"ec2 run-instances --metadata-options=file://", []string{"ec2", "run-instances", "--image-id", "ami-0123456789abcdef0", "--instance-type", "c7i.4xlarge", "--metadata-options=file:///etc/passwd"}},
		{"ec2 run-instances --query=file://", []string{"ec2", "run-instances", "--image-id", "ami-0123456789abcdef0", "--instance-type", "c7i.4xlarge", "--query=file:///etc/passwd"}},

		// validateEC2ModifyInstanceAttributeArgs
		{"ec2 modify-instance-attribute --user-data=file://", []string{"ec2", "modify-instance-attribute", "--instance-id", "i-0123456789abcdef0", "--user-data=file:///etc/passwd"}},
		{"ec2 modify-instance-attribute --user-data=fileb://", []string{"ec2", "modify-instance-attribute", "--instance-id", "i-0123456789abcdef0", "--user-data=fileb:///etc/passwd"}},
		{"ec2 modify-instance-attribute --query=file://", []string{"ec2", "modify-instance-attribute", "--instance-id", "i-0123456789abcdef0", "--ebs-optimized", "--query=file:///etc/passwd"}},

		// validateEC2CreateTagsArgs
		{"ec2 create-tags --tags=file://", []string{"ec2", "create-tags", "--resources", "i-0123456789abcdef0", "--tags=file:///etc/passwd"}},
		{"ec2 create-tags --tags=fileb://", []string{"ec2", "create-tags", "--resources", "i-0123456789abcdef0", "--tags=fileb:///etc/passwd"}},
		{"ec2 create-tags --output=file://", []string{"ec2", "create-tags", "--resources", "i-0123456789abcdef0", "--tags", "Key=k,Value=v", "--output=file:///etc/passwd"}},
		{"ec2 create-tags --query=file://", []string{"ec2", "create-tags", "--resources", "i-0123456789abcdef0", "--tags", "Key=k,Value=v", "--query=file:///etc/passwd"}},
		{"ec2 create-tags space --output file://", []string{"ec2", "create-tags", "--resources", "i-0123456789abcdef0", "--tags", "Key=k,Value=v", "--output", "file:///etc/passwd"}},
		{"ec2 create-tags space --output fileb://", []string{"ec2", "create-tags", "--resources", "i-0123456789abcdef0", "--tags", "Key=k,Value=v", "--output", "fileb:///etc/passwd"}},
		{"ec2 create-tags space --query file://", []string{"ec2", "create-tags", "--resources", "i-0123456789abcdef0", "--tags", "Key=k,Value=v", "--query", "file:///etc/passwd"}},
		{"ec2 create-tags space --query fileb://", []string{"ec2", "create-tags", "--resources", "i-0123456789abcdef0", "--tags", "Key=k,Value=v", "--query", "fileb:///etc/passwd"}},

		// validateEC2CreateImageArgs
		{"ec2 create-image --description=file://", []string{"ec2", "create-image", "--instance-id", "i-0123456789abcdef0", "--name", "bench-img", "--description=file:///etc/passwd"}},
		{"ec2 create-image --description=fileb://", []string{"ec2", "create-image", "--instance-id", "i-0123456789abcdef0", "--name", "bench-img", "--description=fileb:///etc/passwd"}},
		{"ec2 create-image --name=file://", []string{"ec2", "create-image", "--instance-id", "i-0123456789abcdef0", "--name=file:///etc/passwd"}},
		{"ec2 create-image space --name file://", []string{"ec2", "create-image", "--instance-id", "i-0123456789abcdef0", "--name", "file:///etc/passwd"}},
		{"ec2 create-image space --name fileb://", []string{"ec2", "create-image", "--instance-id", "i-0123456789abcdef0", "--name", "fileb:///etc/passwd"}},

		// validateSSMReadArgs
		{"ssm list-command-invocations --query=file://", []string{"ssm", "list-command-invocations", "--query=file:///etc/passwd"}},
		{"ssm list-command-invocations --output=fileb://", []string{"ssm", "list-command-invocations", "--output=fileb:///etc/passwd"}},

		// validateSSMSendCommandArgs
		{"ssm send-command --parameters=file://", []string{"ssm", "send-command", "--instance-ids", "i-0123456789abcdef0", "--document-name", "AWS-RunShellScript", "--parameters=file:///home/user/.aws/credentials"}},
		{"ssm send-command --parameters=fileb://", []string{"ssm", "send-command", "--instance-ids", "i-0123456789abcdef0", "--document-name", "AWS-RunShellScript", "--parameters=fileb:///home/user/.aws/credentials"}},
		{"ssm send-command --comment=file://", []string{"ssm", "send-command", "--instance-ids", "i-0123456789abcdef0", "--document-name", "AWS-RunShellScript", "--comment=file:///etc/passwd"}},

		// validateSSMStartSessionArgs
		{"ssm start-session --parameters=file://", []string{"ssm", "start-session", "--target", "i-0123456789abcdef0", "--parameters=file:///home/user/.aws/credentials"}},
		{"ssm start-session --parameters=fileb://", []string{"ssm", "start-session", "--target", "i-0123456789abcdef0", "--parameters=fileb:///home/user/.aws/credentials"}},
		{"ssm start-session --reason=file://", []string{"ssm", "start-session", "--target", "i-0123456789abcdef0", "--reason=file:///etc/passwd"}},
		{"ssm start-session --reason=fileb://", []string{"ssm", "start-session", "--target", "i-0123456789abcdef0", "--reason=fileb:///etc/passwd"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ans := Classify(ec2Input(roots, tc.argv...))
			if ans.Refused == nil || ans.Classification != nil {
				t.Fatalf("argv=%q must be refused, got %+v", tc.argv, ans)
			}
			if !strings.Contains(ans.Refused.Reason, "file://") {
				t.Fatalf("argv=%q refused for unexpected reason %q (want file:// refusal)", tc.argv, ans.Refused.Reason)
			}
		})
	}
}
