package callbroker

import (
	"context"
	"encoding/json"
	"github.com/mschulkind-oss/yolo-jail/internal/awsec2"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/callbrokerinput"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/frameproto"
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

	// Caller tags must reach the pinned host CLI in the same single flag as fence tags.
	runCall.Argv = append(runCall.Argv, "--tag-specifications=ResourceType=instance,Tags=[{Key=expiration_date,Value=2026-12-21},{Key=Name,Value=my-box}]")
	res, err = h.runProgramWithFences(context.Background(), runCall, nil)
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("expected caller tags to merge, got res=%+v err=%v", res, err)
	}
	mergedLog, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	invocation := string(mergedLog[len(logBytes):])
	if strings.Count(invocation, "--tag-specifications") != 1 {
		t.Fatalf("expected one merged tag flag: %s", invocation)
	}
	for _, want := range []string{`"Key":"expiration_date","Value":"2026-12-21"`, `"Key":"Name","Value":"my-box"`, `"Key":"ManagedBy","Value":"yolo-jail"`, `"Key":"ExpiresAt","Value":"2026-12-18T02:00:00Z"`, `"ResourceType":"volume"`} {
		if !strings.Contains(invocation, want) {
			t.Fatalf("merged tag missing %q: %s", want, invocation)
		}
	}
	for _, raw := range []string{"malformed", `ResourceType=instance,Tags=[{Key=ManagedBy,Value=spoofed}]`} {
		badCall := runCall
		badCall.Argv = append(append([]string(nil), runCall.Argv[:len(runCall.Argv)-1]...), "--tag-specifications", raw)
		if _, err := h.runProgramWithFences(context.Background(), badCall, nil); err == nil {
			t.Fatalf("expected host fence refusal for %q", raw)
		}
		after, err := os.ReadFile(logPath)
		if err != nil || string(after) != string(mergedLog) {
			t.Fatalf("refused tag specs must not execute even preflight: log=%s err=%v", after, err)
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

func TestAWSEC2PreflightNeverStreamsToJailStdout(t *testing.T) {
	dir := t.TempDir()
	awsBin := filepath.Join(dir, "aws")
	script := `#!/bin/sh
if [ "$1" = "ec2" ] && [ "$2" = "describe-instances" ]; then
  echo '{"Reservations":[{"Instances":[{"InstanceId":"i-05d08516bd8339297","State":{"Name":"running"},"Tags":[{"Key":"owner","Value":"wharf-ci-test"}]}]}]}'
  exit 0
fi
printf 'SSH-2.0-OpenSSH_9.6\r\n'
`
	if err := os.WriteFile(awsBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	prog, err := pinCLI(awsBin, []string{"PATH"})
	if err != nil {
		t.Fatal(err)
	}
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()
	var streamedOut []byte
	var sawStreamStdinControl bool
	se := &streamExecution{
		execCtx: context.Background(),
		conn:    serverConn,
		control: func(b []byte) error {
			if strings.Contains(string(b), `"stream_stdin":true`) {
				sawStreamStdinControl = true
				if len(streamedOut) != 0 {
					t.Errorf("stdout already had %d bytes before stream_stdin control frame: %q", len(streamedOut), string(streamedOut))
				}
				// Client signals clean stdin EOF (zero-length StreamStdin frame) once bidirectional streaming is ready.
				go func() {
					_, _ = frameproto.WriteFrame(clientConn, frameproto.StreamStdin, nil)
				}()
			}
			return nil
		},
		stdout: func(p []byte) error {
			streamedOut = append(streamedOut, p...)
			return nil
		},
		stderr: func([]byte) error { return nil },
	}
	h := &CLIHandler{
		input:   callbrokerinput.Launch{Source: "aws"},
		program: prog,
		loadAWSEC2Fences: func() (map[string]config.AWSEC2Fence, error) {
			return map[string]config.AWSEC2Fence{
				"wharf-ci-test": {
					Name:   "wharf-ci-test",
					Region: "us-east-1",
					Tags:   map[string]string{"owner": "wharf-ci-test"},
				},
			}, nil
		},
	}
	const emptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	call := Classification{
		Argv:        []string{"ssm", "start-session", "--target", "i-05d08516bd8339297", "--document-name", "AWS-StartSSHSession", "--parameters", "portNumber=22"},
		StdinSHA256: emptySHA256,
		StreamStdin: true,
		Writes: []Write{{
			Cell: "ssm_start_session",
			Chain: []Resource{
				{Type: "ec2_instance", ID: "ec2://wharf-ci-test/instance/i-05d08516bd8339297"},
				{Type: "location", ID: "ec2://wharf-ci-test"},
			},
		}},
	}
	res, err := h.runProgramWithFences(withStreamExecution(context.Background(), se), call, nil)
	if err != nil {
		t.Fatalf("runProgramWithFences failed: %v", err)
	}
	if !sawStreamStdinControl {
		t.Fatalf("expected stream_stdin control frame for ssm start-session")
	}
	if string(streamedOut) != "SSH-2.0-OpenSSH_9.6\r\n" {
		t.Fatalf("streamed jail stdout = %q, want pure SSH banner with zero describe-instances JSON", string(streamedOut))
	}
	if string(res.Stdout) != "SSH-2.0-OpenSSH_9.6\r\n" {
		t.Fatalf("result stdout = %q, want SSH banner", string(res.Stdout))
	}
}

func TestRunProgramWithFencesEnforcesEBSUploadAndRegisterImage(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "aws.log")
	awsBin := filepath.Join(dir, "aws")
	script := `#!/bin/sh
printf '%s\n' "$*" >> "` + logPath + `"
if [ "$1" = "ec2" ] && [ "$2" = "describe-snapshots" ]; then
 echo '{"Snapshots":[{"SnapshotId":"snap-01234567","Tags":[{"Key":"Workspace","Value":"bench"}]},{"SnapshotId":"snap-22222222","Tags":[{"Key":"Workspace","Value":"foreign"}]}]}'
else
 echo '{"ImageId":"ami-01234567"}'
fi
`
	if err := os.WriteFile(awsBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	prog, err := pinCLI(awsBin, []string{"PATH"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 17, 22, 0, 0, 0, time.UTC)
	fence := config.AWSEC2Fence{Name: "bench", Tags: map[string]string{"Workspace": "bench"}, MaxVolumeGB: 100, MaxTTL: 4 * time.Hour}
	h := &CLIHandler{input: callbrokerinput.Launch{Source: "aws"}, workspace: dir, program: prog, now: func() time.Time { return now }, loadAWSEC2Fences: func() (map[string]config.AWSEC2Fence, error) {
		return map[string]config.AWSEC2Fence{"bench": fence}, nil
	}}
	calls := 0
	h.ebsUpload = func(ctx context.Context, workspace string, gotFence config.AWSEC2Fence, spec awsec2.EBSUploadSpec, tags []awsec2.Tag) (CLIResult, error) {
		calls++
		ctxFence, ok := awsEC2FenceOf(ctx)
		if !ok || ctxFence.Name != "bench" || workspace != dir || gotFence.Name != "bench" || spec.FileRelPath != "disk.raw" || spec.VolumeSizeGiB != 80 || spec.ParentSnapshotID != "snap-01234567" {
			t.Fatalf("incorrect callback input: workspace=%q fence=%+v spec=%+v ctx=%+v", workspace, gotFence, spec, ctxFence)
		}
		if !reflect.DeepEqual(tags, []awsec2.Tag{{Key: "Workspace", Value: "bench"}, {Key: "ExpiresAt", Value: "2026-12-18T02:00:00Z"}}) {
			t.Fatalf("mandatory tags missing: %+v", tags)
		}
		return CLIResult{Stdout: []byte("uploaded")}, nil
	}
	makeCall := func(argv []string) Classification {
		return Classification{Argv: argv, StdinSHA256: "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", Writes: []Write{{Cell: "ec2_mutate", Chain: []Resource{{Type: "ec2_resource", ID: "ec2://bench/new"}, {Type: "location", ID: "ec2://bench"}}}}}
	}
	upload := []string{"ebs", "upload-snapshot", "--file", "disk.raw", "--volume-size", "80", "--parent-snapshot-id", "snap-01234567"}
	res, err := h.runProgramWithFences(context.Background(), makeCall(upload), nil)
	if err != nil || string(res.Stdout) != "uploaded" || calls != 1 {
		t.Fatalf("valid upload: result=%+v calls=%d err=%v", res, calls, err)
	}
	for _, tc := range []struct {
		argv   []string
		reason string
	}{
		{[]string{"ebs", "upload-snapshot", "--file", "disk.raw", "--parent-snapshot-id", "snap-22222222"}, "ownership tag"},
		{[]string{"ebs", "upload-snapshot", "--file", "disk.raw", "--volume-size", "101"}, "max_volume_gb"},
	} {
		_, err := h.runProgramWithFences(context.Background(), makeCall(tc.argv), nil)
		if reason, ok := isAWSEC2FenceRefusal(err); !ok || !strings.Contains(reason, tc.reason) {
			t.Fatalf("expected %s refusal, got %v", tc.reason, err)
		}
		if calls != 1 {
			t.Fatal("refused upload reached callback")
		}
	}
	h.ebsUpload = nil
	t.Setenv("PATH", t.TempDir()) // no host aws binary in default executor test
	defRes, defErr := h.runProgramWithFences(context.Background(), makeCall(upload), nil)
	if defErr != nil || defRes.ExitCode != 1 || len(defRes.Stderr) == 0 {
		t.Fatalf("expected default executor credential error on stderr (exit 1), got res=%+v err=%v", defRes, defErr)
	}
	log, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(log), "ebs upload-snapshot") {
		t.Fatalf("upload incorrectly ran as host CLI: %s", log)
	}

	register := []string{"ec2", "register-image", "--name", "bench-image", "--block-device-mappings", `[{"Ebs":{"SnapshotId":"snap-22222222"}}]`}
	_, err = h.runProgramWithFences(context.Background(), makeCall(register), nil)
	if reason, ok := isAWSEC2FenceRefusal(err); !ok || !strings.Contains(reason, "ownership tag") {
		t.Fatalf("expected register-image ownership refusal, got %v", err)
	}
	log, err = os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(log), "ec2 register-image") {
		t.Fatalf("unowned snapshot reached register-image: %s", log)
	}
	register[len(register)-1] = `[{"Ebs":{"SnapshotId":"snap-01234567"}}]`
	res, err = h.runProgramWithFences(context.Background(), makeCall(register), nil)
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("owned register-image failed: %+v %v", res, err)
	}
	log, err = os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(log), "ec2 register-image") || !strings.Contains(string(log), "ResourceType=image,Tags=[{Key=Workspace,Value=bench},{Key=ExpiresAt,Value=2026-12-18T02:00:00Z}]") {
		t.Fatalf("image mandatory tags missing: %s", log)
	}
}

// Pins the full shipped shim -> frame request -> handler -> real AWS classifier ->
// host fence path, including the no-execution property of access evaluations.
func TestEC2FenceSelectorThroughLiveBroker(t *testing.T) {
	f := newS3E2E(t)
	log := filepath.Join(f.home, "ec2-invocations")
	aws := filepath.Join(f.home, "fenced-aws")
	script := "#!/bin/sh\nprintf '%s|%s|%s\\n' \"$AWS_PROFILE\" \"$YOLO_AWS_FENCE\" \"$*\" >> " + log + "\nprintf '{\"Reservations\":[]}'\n"
	if err := os.WriteFile(aws, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	program, err := pinCLI(aws, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.h.program = program
	scope, err := brokerscope.ReadFile(f.h.scopePath)
	if err != nil {
		t.Fatal(err)
	}
	scope.CallCLIHash, scope.CallCLIPath = program.sha256, program.path
	if _, err := brokerscope.Write(scope); err != nil {
		t.Fatal(err)
	}
	f.h.loadAWSEC2Fences = func() (map[string]config.AWSEC2Fence, error) {
		return map[string]config.AWSEC2Fence{
			"bench": {Name: "bench", Tags: map[string]string{"Workspace": "bench"}, Profile: "bench-profile"},
			"dev":   {Name: "dev", Tags: map[string]string{"Workspace": "dev"}, Profile: "dev-profile"},
		}, nil
	}
	for _, roots := range [][]string{{"ec2://bench"}, {"ec2://bench", "ec2://dev"}} {
		f.roots(roots...)
		for _, selector := range []string{"", "bench", "dev", "unknown", "../bench", "bench\n"} {
			allowed := selector == "bench" || selector == "dev" && len(roots) == 2 || selector == "" && len(roots) == 1
			for _, op := range []string{"act", "evaluate", "ask"} {
				t.Run(strings.Join(roots, ",")+"/"+selector+"/"+op, func(t *testing.T) {
					before, _ := os.ReadFile(log)
					getenv := func(k string) string {
						if k == f.envKey {
							return f.endpoint
						}
						if k == "YOLO_AWS_FENCE" {
							return selector
						}
						return ""
					}
					var out, errOut strings.Builder
					if op == "act" {
						rc := ForwardCLI("aws-broker", op, []string{"ec2", "describe-instances"}, strings.NewReader(""), &out, &errOut, getenv)
						if (rc == 0) != allowed {
							t.Fatalf("allowed=%v exit=%d output=%s %s", allowed, rc, &out, &errOut)
						}
					} else {
						body, rc := ForwardAccess("aws-broker", op, []string{"ec2", "describe-instances"}, nil, getenv, &errOut)
						var v Verdict
						if err := json.Unmarshal(body, &v); err != nil || rc != 0 {
							t.Fatalf("decode=%v exit=%d output=%s %s", err, rc, body, &errOut)
						}
						if (v.Verdict == "runs") != allowed {
							t.Fatalf("allowed=%v verdict=%+v", allowed, v)
						}
						out.Write(body)
					}
					after, _ := os.ReadFile(log)
					if !allowed || op == "evaluate" {
						if string(before) != string(after) {
							t.Fatal("refusal or prediction ran host AWS")
						}
						if !allowed && (!strings.Contains(out.String()+errOut.String(), "bench") || !strings.Contains(out.String()+errOut.String(), "YOLO_AWS_FENCE=bench aws ...")) {
							t.Fatalf("missing configured fence and next step: %s %s", &out, &errOut)
						}
					} else {
						profile := "bench-profile"
						if selector == "dev" {
							profile = "dev-profile"
						}
						invoked := string(after[len(before):])
						if !strings.HasPrefix(invoked, profile+"||ec2 describe-instances") {
							t.Fatalf("wrong fence or selector leaked: %q", invoked)
						}
					}
				})
			}
		}
	}
	// The generated in-jail shim must forward the environment selector too.
	cmd := exec.Command(f.shim, "ec2", "describe-instances")
	cmd.Env = []string{f.envKey + "=" + f.endpoint, "PATH=" + filepath.Dir(f.yolo) + ":/usr/bin:/bin", "YOLO_AWS_FENCE=dev"}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("shipped shim selector: %v %s", err, out)
	}
}

// TestRunProgramWithFencesSerializesParallelQuotaLaunches pins the quota check and the
// launch as one step per fence. The fake describe waits until both calls have counted
// (bounded, so a serialized run still finishes), so without the per-fence lock both see
// zero live instances and both launch past max_instances.
func TestRunProgramWithFencesSerializesParallelQuotaLaunches(t *testing.T) {
	dir := t.TempDir()
	launchedLog := filepath.Join(dir, "launched.log")
	arrivedLog := filepath.Join(dir, "arrived.log")
	awsBin := filepath.Join(dir, "aws")
	script := `#!/bin/sh
dir="` + dir + `"
if [ "$1" = "ec2" ] && [ "$2" = "describe-instances" ]; then
  echo arrived >> "$dir/arrived.log"
  i=0
  while [ "$(wc -l < "$dir/arrived.log" | tr -d ' ')" -lt 2 ] && [ "$i" -lt 40 ]; do sleep 0.05; i=$((i+1)); done
  printf '{"Reservations":[{"Instances":['
  sep=""
  while read -r id; do
    printf '%s{"InstanceId":"%s","State":{"Name":"running"},"Tags":[{"Key":"ManagedBy","Value":"yolo-jail"},{"Key":"Workspace","Value":"bench"}]}' "$sep" "$id"
    sep=","
  done < "$dir/launched.log" 2>/dev/null
  printf ']}]}\n'
  exit 0
fi
echo "i-$$" >> "$dir/launched.log"
echo '{"Instances":[{"InstanceId":"i-new"}]}'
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
					MaxInstances:     1,
					MaxVolumeGB:      100,
					MaxTTL:           4 * time.Hour,
					Subnets:          []string{"subnet-11111111"},
					SecurityGroups:   []string{"sg-22222222"},
					ShutdownBehavior: "terminate",
				},
			}, nil
		},
	}

	const emptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	runCall := Classification{
		Argv:        []string{"ec2", "run-instances", "--image-id", "ami-01234567", "--instance-type", "c7i.4xlarge"},
		StdinSHA256: emptySHA256,
		Writes: []Write{{
			Cell:  "ec2_mutate",
			Chain: []Resource{{Type: "ec2_resource", ID: "ec2://bench/run-instances"}, {Type: "location", ID: "ec2://bench"}},
		}},
	}
	const parallel = 2
	errs := make(chan error, parallel)
	for i := 0; i < parallel; i++ {
		go func() {
			_, err := h.runProgramWithFences(context.Background(), runCall, nil)
			errs <- err
		}()
	}
	refused := 0
	for i := 0; i < parallel; i++ {
		if err := <-errs; err != nil {
			if !strings.Contains(err.Error(), "max_instances") {
				t.Fatalf("expected a quota refusal, got %v", err)
			}
			refused++
		}
	}
	launched := 0
	if data, err := os.ReadFile(launchedLog); err == nil {
		launched = strings.Count(string(data), "\n")
	}
	if launched != 1 || refused != 1 {
		arrived, _ := os.ReadFile(arrivedLog)
		t.Fatalf("parallel launches past max_instances=1: launched=%d refused=%d arrivals=%q", launched, refused, arrived)
	}
}

// TestRunProgramWithFencesKeepsClientTokenUnderFenceGuardrails pins the call site: an
// idempotency token on a fenced run-instances reaches the host AWS CLI unchanged, and the
// fence still injects its mandatory tags, TTL, subnet, security group and shutdown pin.
func TestRunProgramWithFencesKeepsClientTokenUnderFenceGuardrails(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "aws.log")
	awsBin := filepath.Join(dir, "aws")
	script := `#!/bin/sh
echo "ARGV=$*" >> "` + logPath + `"
if [ "$1" = "ec2" ] && [ "$2" = "describe-instances" ]; then
  echo '{"Reservations":[]}'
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
				},
			}, nil
		},
	}
	const token = "wharf-launch_0001"
	const emptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	runCall := Classification{
		Argv:        []string{"ec2", "run-instances", "--image-id", "ami-01234567", "--instance-type", "c7i.4xlarge", "--client-token", token},
		StdinSHA256: emptySHA256,
		Writes: []Write{{
			Cell:  "ec2_mutate",
			Chain: []Resource{{Type: "ec2_resource", ID: "ec2://bench/run-instances"}, {Type: "location", ID: "ec2://bench"}},
		}},
	}
	res, err := h.runProgramWithFences(context.Background(), runCall, nil)
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("expected fenced run-instances with client token to succeed, got res=%+v err=%v", res, err)
	}
	logBytes, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	logText := string(logBytes)
	var launch string
	for _, line := range strings.Split(logText, "\n") {
		if strings.Contains(line, "ARGV=ec2 run-instances") {
			launch = line
		}
	}
	if launch == "" {
		t.Fatalf("no run-instances invocation in aws log:\n%s", logText)
	}
	for _, want := range []string{
		"--client-token " + token,
		"--subnet-id subnet-11111111",
		"--security-group-ids sg-22222222",
		"--instance-initiated-shutdown-behavior terminate",
		"Key=ManagedBy,Value=yolo-jail",
		"Key=ExpiresAt,Value=2026-12-18T02:00:00Z",
	} {
		if !strings.Contains(launch, want) {
			t.Fatalf("expected %q in run-instances invocation %q", want, launch)
		}
	}
}

func TestRunProgramWithFencesPinsIAMInstanceProfileAllowlist(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "aws.log")
	awsBin := filepath.Join(dir, "aws")
	script := `#!/bin/sh
echo "ARGV=$*" >> "` + logPath + `"
if [ "$1" = "ec2" ] && [ "$2" = "describe-instances" ]; then
  echo '{"Reservations":[]}'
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
					Name:                "bench",
					Tags:                map[string]string{"ManagedBy": "yolo-jail", "Workspace": "bench"},
					InstanceTypes:       []string{"c7i.4xlarge"},
					MaxInstances:        2,
					MaxVolumeGB:         100,
					MaxTTL:              4 * time.Hour,
					Subnets:             []string{"subnet-11111111"},
					SecurityGroups:      []string{"sg-22222222"},
					IAMInstanceProfiles: []string{"bench-ssm-profile"},
					ShutdownBehavior:    "terminate",
				},
			}, nil
		},
	}
	const emptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	launch := func(profile string) Classification {
		return Classification{
			Argv:        []string{"ec2", "run-instances", "--image-id", "ami-01234567", "--instance-type", "c7i.4xlarge", "--iam-instance-profile", profile},
			StdinSHA256: emptySHA256,
			Writes: []Write{{
				Cell:  "ec2_mutate",
				Chain: []Resource{{Type: "ec2_resource", ID: "ec2://bench/run-instances"}, {Type: "location", ID: "ec2://bench"}},
			}},
		}
	}
	runInstancesLines := func() []string {
		logBytes, err := os.ReadFile(logPath)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		var out []string
		for _, line := range strings.Split(string(logBytes), "\n") {
			if strings.Contains(line, "ARGV=ec2 run-instances") {
				out = append(out, line)
			}
		}
		return out
	}

	// Allowlisted profile launches and the profile reaches the host-side run-instances argv.
	res, err := h.runProgramWithFences(context.Background(), launch("Name=bench-ssm-profile"), nil)
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("expected allowlisted --iam-instance-profile to launch, got res=%+v err=%v", res, err)
	}
	lines := runInstancesLines()
	if len(lines) != 1 || !strings.Contains(lines[0], "--iam-instance-profile Name=bench-ssm-profile") {
		t.Fatalf("expected one run-instances invocation carrying the profile, got %q", lines)
	}

	// A profile outside the allowlist, a bare name, and a dual-key JSON bypass are refused before any launch.
	for _, profile := range []string{
		"Name=admin-profile",
		"bench-ssm-profile",
		`{"Name":"admin-profile","Arn":"bench-ssm-profile"}`,
	} {
		if _, err := h.runProgramWithFences(context.Background(), launch(profile), nil); err == nil {
			t.Fatalf("expected refusal for --iam-instance-profile %q", profile)
		}
	}
	if lines := runInstancesLines(); len(lines) != 1 {
		t.Fatalf("refused profiles must not reach run-instances; invocations: %q", lines)
	}
}
