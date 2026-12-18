package awsclassify

import (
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
