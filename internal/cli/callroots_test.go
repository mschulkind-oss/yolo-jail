package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/callbroker"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
)

func TestConfigCheckAndAddTOMLCallRoots(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_IN_JAIL", "")
	dir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte("packs=[\"aws\"]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	t.Chdir(ws)
	file := filepath.Join(ws, config.WorkspaceTOMLConfigName)
	if err := os.WriteFile(file, []byte("[call_roots]\naws=[\"s3://bkt\"]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	rc, out, errs := runMainCaptured(t, "config", "check")
	if rc != 0 {
		t.Fatalf("check rc=%d out=%s err=%s", rc, out, errs)
	}
	rc, out, errs = runMainCaptured(t, "config", "add", "call_roots.aws", "ce://host-login", "--project")
	if rc != 0 {
		t.Fatalf("add rc=%d out=%s err=%s", rc, out, errs)
	}
	read, err := config.ReadWorkspaceForGate(ws)
	if err != nil {
		t.Fatal(err)
	}
	roots := read.CallRoots("aws")
	if len(roots) != 2 || roots[1].Repo != "ce://host-login" {
		t.Fatalf("roots=%+v", roots)
	}
	if err := os.WriteFile(file, []byte("[brokered.aws]\nroots=[\"ce://host-login\"]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	rc, out, errs = runMainCaptured(t, "config", "check")
	if rc == 0 || !strings.Contains(out+errs, "call_roots") {
		t.Fatalf("old spelling rc=%d out=%s err=%s", rc, out, errs)
	}
}
func TestRunInternalUnknownAWSServiceAdvice(t *testing.T) {
	for _, argv := range [][]string{{"ec2", "describe-instances"}, {"--version"}} {
		input := callbroker.CLIInput{Version: "yolo.call-broker-classifier/1", Front: "cli", Argv: argv, StdinSHA256: strings.Repeat("a", 64), Roots: []string{"ce://host-login"}}
		data, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		pipeStdin(t, data)
		rc, out, errs := runMainCaptured(t, "internal", "call-broker-classify", "aws")
		if rc != 0 {
			t.Fatalf("rc=%d err=%s", rc, errs)
		}
		var answer callbroker.Answer
		if err := json.Unmarshal([]byte(out), &answer); err != nil {
			t.Fatal(err)
		}
		encoded, _ := json.Marshal(answer)
		if strings.Contains(string(encoded), "S3 broker") || (argv[0] != "--version" && (answer.Refused == nil || !strings.Contains(answer.Refused.NextStep, "ce") || !strings.Contains(answer.Refused.NextStep, "s3api"))) {
			t.Fatalf("advice=%s", encoded)
		}
	}
}

func TestLocalTOMLParentS3RootCoversNestedSubpathThroughClassifier(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_IN_JAIL", "")
	dir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	userCfg := "packs = [\"aws\"]\n" +
		"[scopes.qa-qa-resources]\n" +
		"source = \"aws\"\n" +
		"resource = \"s3://hs-qa-resources/\"\n" +
		"[scopes.qa-qa-resources.allow]\n" +
		"always = [\"read\"]\n"
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(userCfg), 0600); err != nil {
		t.Fatal(err)
	}
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(ws)
	if err := os.WriteFile(filepath.Join(ws, config.WorkspaceLocalTOMLConfigName), []byte("[call_roots]\naws = [\"s3://hs-qa-resources/\"]\n"), 0600); err != nil {
		t.Fatal(err)
	}

	read, err := config.ReadWorkspaceForGate(ws)
	if err != nil {
		t.Fatal(err)
	}
	entries := read.CallRoots("aws")
	if len(entries) != 1 || entries[0].Repo != "s3://hs-qa-resources/" {
		t.Fatalf("CallRoots(aws) = %+v, want [s3://hs-qa-resources/]", entries)
	}
	roots := make([]string, len(entries))
	for i, e := range entries {
		roots[i] = e.Repo
	}

	in := callbroker.CLIInput{
		Version:     "yolo.call-broker-classifier/2",
		Front:       "cli",
		Argv:        []string{"s3", "ls", "s3://hs-qa-resources/AutomationTestFiles/workflows/ccb_script.py"},
		StdinSHA256: strings.Repeat("a", 64),
		Roots:       roots,
	}
	data, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	pipeStdin(t, data)
	rc, out, errs := runMainCaptured(t, "internal", "call-broker-classify", "aws")
	if rc != 0 {
		t.Fatalf("classifier rc=%d err=%s", rc, errs)
	}
	var answer callbroker.Answer
	if err := json.Unmarshal([]byte(out), &answer); err != nil {
		t.Fatal(err)
	}
	if answer.Refused != nil || answer.Classification == nil {
		t.Fatalf("expected nested subpath to be admitted under s3://hs-qa-resources/, got: %+v", answer)
	}
	chain := answer.Classification.Reads[0]
	if got := chain[len(chain)-1]; got.Type != "location" || got.ID != "s3://hs-qa-resources/" {
		t.Fatalf("location = %+v, want s3://hs-qa-resources/", got)
	}
}

func TestConfigAddRefusesRedundantSubpathCoveredByLocalTOMLParentRoot(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_IN_JAIL", "")
	dir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte("packs = [\"aws\"]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(ws)
	if err := os.WriteFile(filepath.Join(ws, config.WorkspaceLocalTOMLConfigName), []byte("[call_roots]\naws = [\"s3://hs-qa-resources/\"]\n"), 0600); err != nil {
		t.Fatal(err)
	}

	rc, out, errs := runMainCaptured(t, "config", "add", "call_roots.aws", "s3://hs-qa-resources/AutomationTestFiles/", "--project")
	combined := out + errs
	if rc == 0 {
		t.Fatalf("expected redundant subpath add to be refused, got rc=0 out=%s err=%s", out, errs)
	}
	for _, want := range []string{
		"s3://hs-qa-resources/AutomationTestFiles/",
		"s3://hs-qa-resources/",
		config.WorkspaceLocalTOMLConfigName,
		"nothing was written",
	} {
		if !strings.Contains(combined, want) {
			t.Fatalf("refusal missing %q:\n%s", want, combined)
		}
	}
	if _, err := os.Stat(filepath.Join(ws, config.WorkspaceTOMLConfigName)); !os.IsNotExist(err) {
		t.Fatalf("yolo-jail.toml should not have been created on refused add (err=%v)", err)
	}

	// A non-overlapping sibling bucket is still accepted.
	rc, out, errs = runMainCaptured(t, "config", "add", "call_roots.aws", "s3://hs-qa-resources-other/", "--project")
	if rc != 0 {
		t.Fatalf("sibling bucket add should succeed: rc=%d out=%s err=%s", rc, out, errs)
	}
}

func TestConfigCheckWarnsOnRedundantSubpathCoveredByLocalTOMLParentRoot(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_IN_JAIL", "")
	dir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte("packs = [\"aws\"]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(ws)
	if err := os.WriteFile(filepath.Join(ws, config.WorkspaceTOMLConfigName), []byte("[call_roots]\naws = [\"s3://hs-qa-resources/AutomationTestFiles/\"]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, config.WorkspaceLocalTOMLConfigName), []byte("[call_roots]\naws = [\"s3://hs-qa-resources/\"]\n"), 0600); err != nil {
		t.Fatal(err)
	}

	rc, out, errs := runMainCaptured(t, "config", "check")
	if rc != 0 {
		t.Fatalf("config check rc=%d out=%s err=%s", rc, out, errs)
	}
	for _, want := range []string{
		"[WARN]",
		config.WorkspaceTOMLConfigName,
		"config.call_roots.aws[0]",
		"s3://hs-qa-resources/AutomationTestFiles/",
		"s3://hs-qa-resources/",
		config.WorkspaceLocalTOMLConfigName,
		"(with 1 warning)",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("config check output missing %q:\n%s", want, out)
		}
	}
}
