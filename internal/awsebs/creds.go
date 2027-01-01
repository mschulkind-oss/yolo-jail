// Package awsebs uploads confined workspace images through the EBS Direct APIs.
package awsebs

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/awsec2"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/procgroup"
)

type Credentials struct {
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
}

// LoadCredentials resolves credentials using the host AWS CLI and fence pins.
func LoadCredentials(ctx context.Context, baseEnv []string, fence config.AWSEC2Fence) (Credentials, error) {
	out, err := runAWS(ctx, awsec2.ApplyFenceEnv(baseEnv, fence), "configure", "export-credentials", "--format", "process")
	if err != nil {
		return Credentials{}, err
	}
	var exported struct {
		AccessKeyID     string `json:"AccessKeyId"`
		SecretAccessKey string `json:"SecretAccessKey"`
		SessionToken    string `json:"SessionToken"`
	}
	if err := json.Unmarshal(out, &exported); err != nil {
		// Do not include credential-bearing output in diagnostics.
		return Credentials{}, fmt.Errorf("AWS CLI returned invalid credentials JSON; check the fence's AWS profile login")
	}
	if exported.AccessKeyID == "" || exported.SecretAccessKey == "" {
		return Credentials{}, fmt.Errorf("AWS CLI returned incomplete credentials; log in to the fence's AWS profile")
	}
	return Credentials{exported.AccessKeyID, exported.SecretAccessKey, exported.SessionToken}, nil
}

func ResolveRegion(ctx context.Context, baseEnv []string, fence config.AWSEC2Fence) (string, error) {
	if fence.Region != "" {
		return fence.Region, nil
	}
	env := awsec2.ApplyFenceEnv(baseEnv, fence)
	for _, key := range []string{"AWS_REGION", "AWS_DEFAULT_REGION"} {
		for _, entry := range env {
			if value, ok := strings.CutPrefix(entry, key+"="); ok && value != "" {
				return value, nil
			}
		}
	}
	out, err := runAWS(ctx, env, "configure", "get", "region")
	if err != nil {
		return "", err
	}
	region := strings.TrimSpace(string(out))
	if region == "" {
		return "", fmt.Errorf("AWS region is unset; set the fence region or run aws configure set region <region> for its profile")
	}
	return region, nil
}

func runAWS(ctx context.Context, env []string, args ...string) ([]byte, error) {
	ctx, stop := procgroup.InterruptContext(ctx) // Ctrl-C ends aws and its children too
	defer stop()
	cmd := procgroup.Command(ctx, "aws", args...)
	cmd.Env = env
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	// Credential helpers can print secrets on stderr; never return their output.
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("aws %s failed: %w; check the fence's AWS profile login and region", strings.Join(args, " "), err)
	}
	return stdout.Bytes(), nil
}
