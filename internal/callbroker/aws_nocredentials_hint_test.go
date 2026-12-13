package callbroker

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fakeFailingCLI(t *testing.T, bin, stderrText string, exitCode int) pinnedCLI {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, bin)
	body := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' %q >&2\nexit %d\n", stderrText, exitCode)
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	p := pinnedCLI{
		bin:  bin,
		path: script,
		env:  []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")},
	}
	if p.sha256, err = p.checksum(); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAWSNoCredentialsDefaultContextAppendsProfileHint(t *testing.T) {
	p := fakeFailingCLI(t, "aws", `Unable to locate credentials. You can configure credentials by running "aws login".`, 253)
	call := Classification{
		Argv:        []string{"s3api", "list-objects-v2", "--bucket", "acme-forms"},
		StdinSHA256: fmt.Sprintf("%x", sha256.Sum256(nil)),
		Reads:       [][]Resource{{{Type: "location", ID: "s3://acme-forms/invoices/"}}},
	}
	res, err := p.run(context.Background(), call, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.ExitCode != 253 {
		t.Fatalf("exit code = %d, want 253", res.ExitCode)
	}
	got := string(res.Stderr)
	for _, want := range []string{
		"Unable to locate credentials",
		"host's default AWS login had no credentials",
		"no AWS_PROFILE was routed",
		"yolo allow aws read s3://acme-forms/ --profile <name>",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("stderr missing %q:\n%s", want, got)
		}
	}
}

func TestAWSNoCredentialsErrorVariantAndFallbackBucket(t *testing.T) {
	p := fakeFailingCLI(t, "aws", "botocore.exceptions.NoCredentialsError: Unable to locate credentials", 1)
	call := Classification{
		Argv:        []string{"ce", "get-cost-and-usage"},
		StdinSHA256: fmt.Sprintf("%x", sha256.Sum256(nil)),
		Reads:       [][]Resource{{{Type: "location", ID: "ce://host-login"}}},
	}
	res, err := p.run(context.Background(), call, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(string(res.Stderr), "yolo allow aws read s3://<bucket>/ --profile <name>") {
		t.Errorf("expected fallback bucket hint:\n%s", res.Stderr)
	}
}

func TestAWSNoCredentialsRoutedContextNamesContextWithoutLeakingValue(t *testing.T) {
	p := fakeFailingCLI(t, "aws", "NoCredentials: unable to locate credentials", 1)
	rc := &routedContext{
		Name: "work",
		set:  []envPair{{name: "AWS_PROFILE", value: "synthetic-secret-profile-val"}},
	}
	call := Classification{
		Argv:        []string{"s3api", "list-objects-v2", "--bucket", "acme-forms"},
		StdinSHA256: fmt.Sprintf("%x", sha256.Sum256(nil)),
		Reads:       [][]Resource{{{Type: "location", ID: "s3://acme-forms/"}}},
	}
	res, err := p.run(withRoutedContext(context.Background(), rc), call, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got := string(res.Stderr)
	if !strings.Contains(got, `host AWS context "work" had no active credentials`) {
		t.Errorf("missing routed context hint:\n%s", got)
	}
	if strings.Contains(got, "synthetic-secret-profile-val") {
		t.Errorf("leaked routed profile value:\n%s", got)
	}
}

func TestAWSNoCredentialsHintSilentOnOtherErrorsOrPrograms(t *testing.T) {
	awsOther := fakeFailingCLI(t, "aws", "An error occurred (AccessDenied) when calling the ListObjectsV2 operation", 254)
	call := Classification{
		Argv:        []string{"s3api", "list-objects-v2"},
		StdinSHA256: fmt.Sprintf("%x", sha256.Sum256(nil)),
	}
	res, err := awsOther.run(context.Background(), call, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(res.Stderr), "yolo allow aws") {
		t.Errorf("unexpected hint on AccessDenied:\n%s", res.Stderr)
	}

	otherBin := fakeFailingCLI(t, "circleci", "Unable to locate credentials", 1)
	res2, err := otherBin.run(context.Background(), call, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(res2.Stderr), "yolo allow aws") {
		t.Errorf("unexpected hint on non-aws binary:\n%s", res2.Stderr)
	}
}
