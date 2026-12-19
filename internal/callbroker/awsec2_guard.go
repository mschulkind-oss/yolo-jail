package callbroker

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/awsec2"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
)

type awsEC2FenceContextKey struct{}

func withAWSEC2Fence(ctx context.Context, fence config.AWSEC2Fence) context.Context {
	return context.WithValue(ctx, awsEC2FenceContextKey{}, fence)
}

func awsEC2FenceOf(ctx context.Context) (config.AWSEC2Fence, bool) {
	if ctx == nil {
		return config.AWSEC2Fence{}, false
	}
	f, ok := ctx.Value(awsEC2FenceContextKey{}).(config.AWSEC2Fence)
	return f, ok
}

// awsEC2FenceRefusalError marks a host-side EC2/SSM tag-fence, quota, or network refusal
// so callers surface the exact guardrail reason to the jail.
type awsEC2FenceRefusalError struct {
	reason string
}

func (e awsEC2FenceRefusalError) Error() string { return e.reason }

func isAWSEC2FenceRefusal(err error) (string, bool) {
	var fe awsEC2FenceRefusalError
	if errors.As(err, &fe) {
		return fe.reason, true
	}
	return "", false
}

func isAWSEC2OrSSMCall(source string, call Classification) bool {
	if source != "aws" || len(call.Argv) < 2 {
		return false
	}
	return call.Argv[0] == "ec2" || call.Argv[0] == "ssm" || (call.Argv[0] == "ebs" && call.Argv[1] == "upload-snapshot")
}

func ec2FenceNameFromCall(call Classification) (string, bool) {
	checkChain := func(chain []Resource) (string, bool) {
		for _, r := range chain {
			if r.Type == "location" && strings.HasPrefix(r.ID, "ec2://") {
				name := strings.TrimSuffix(strings.TrimPrefix(r.ID, "ec2://"), "/")
				if name != "" {
					return name, true
				}
			}
		}
		return "", false
	}
	for _, w := range call.Writes {
		if name, ok := checkChain(w.Chain); ok {
			return name, true
		}
	}
	for _, chain := range call.Reads {
		if name, ok := checkChain(chain); ok {
			return name, true
		}
	}
	for _, rd := range call.ReadDescriptors {
		if name, ok := checkChain(rd.Chain); ok {
			return name, true
		}
	}
	return "", false
}

// runProgramWithFences enforces host-side EC2/SSM fences for `aws` `ec2`/`ssm` calls
// before dispatching the pinned host program. Non-EC2/SSM calls pass straight through.
func (h *CLIHandler) runProgramWithFences(ctx context.Context, call Classification, stdin []byte) (CLIResult, error) {
	if !isAWSEC2OrSSMCall(h.input.Source, call) {
		return h.program.run(ctx, call, stdin)
	}
	fenceName, ok := ec2FenceNameFromCall(call)
	if !ok {
		return CLIResult{}, awsEC2FenceRefusalError{
			reason: "EC2/SSM call has no ec2://<fence> root; refused by host aws-broker",
		}
	}
	loader := h.loadAWSEC2Fences
	if loader == nil {
		loader = config.LoadUserAWSEC2Fences
	}
	fences, err := loader()
	if err != nil {
		return CLIResult{}, awsEC2FenceRefusalError{
			reason: fmt.Sprintf("host aws_ec2_fences config could not be loaded: %v", err),
		}
	}
	fence, exists := fences[fenceName]
	if !exists {
		return CLIResult{}, awsEC2FenceRefusalError{
			reason: fmt.Sprintf("EC2 fence %q is not defined in host user config (`[aws_ec2_fences.%s]`); nothing ran. Ask the human to define it with `yolo config set aws_ec2_fences.%s.* ... --user`", fenceName, fenceName, fenceName),
		}
	}
	fencedCtx := withAWSEC2Fence(ctx, fence)
	preflight := func(pctx context.Context, argv []string) ([]byte, []byte, int, error) {
		// Pre-flight describe calls must never stream to the jail's response writer.
		cleanCtx := withoutStreamExecution(pctx)
		const emptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
		res, runErr := h.program.run(cleanCtx, Classification{Argv: argv, StdinSHA256: emptySHA256}, nil)
		if runErr != nil {
			return nil, nil, -1, runErr
		}
		return res.Stdout, res.Stderr, res.ExitCode, nil
	}
	now := time.Now()
	if h.now != nil {
		now = h.now()
	}
	if call.Argv[0] == "ebs" && call.Argv[1] == "upload-snapshot" {
		spec, tags, err := awsec2.EnforceEBSUpload(fencedCtx, fence, call.Argv, preflight, now)
		if err != nil {
			return CLIResult{}, awsEC2FenceRefusalError{reason: err.Error()}
		}
		if h.ebsUpload == nil {
			return CLIResult{}, errors.New("host ebs upload executor is not configured")
		}
		return h.ebsUpload(fencedCtx, h.workspace, fence, spec, tags)
	}
	enforced, err := awsec2.Enforce(fencedCtx, fence, call.Argv, preflight, now)
	if err != nil {
		return CLIResult{}, awsEC2FenceRefusalError{reason: err.Error()}
	}
	call.Argv = enforced.Argv
	return h.program.run(fencedCtx, call, stdin)
}
