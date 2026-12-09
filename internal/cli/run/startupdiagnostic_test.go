package run

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func TestAWSUnnarrowedRoutineDisclosureDoesNotSuppressOtherPackDisclosures(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	emptyLoopholeDirs(t)

	awsPath := filepath.Join("..", "..", "..", "packs", "aws-auth", "loopholes", "aws-auth", "loophole.toml")
	awsManifest, err := loopholedecl.LoadDir(filepath.Dir(awsPath))
	if err != nil {
		t.Fatal(err)
	}
	settingsMap := jsonx.NewOrderedMap()
	for _, setting := range awsManifest.Settings {
		decl := jsonx.NewOrderedMap()
		decl.Set("type", setting.Type)
		decl.Set("scope", setting.Scope)
		decl.Set("default", setting.Default)
		if setting.Description != "" {
			decl.Set("description", setting.Description)
		}
		if setting.Disclose != "" {
			decl.Set("disclose", setting.Disclose)
		}
		settingsMap.Set(setting.Key, decl)
	}
	settingsJSON, err := jsonx.DumpsCompact(settingsMap)
	if err != nil {
		t.Fatal(err)
	}
	awsPack := writeRealLoopholePack(t, "aws-auth", "aws-auth", fmt.Sprintf(
		`{"name":"aws-auth","transport":"none","settings":%s,
		"host_daemon":{"cmd":[%q,"-front-upstream-child","line","{socket}"],"publishes":"socket"}}`,
		settingsJSON, os.Args[0]))
	otherPack := writeRealLoopholePack(t, "independent", "independent", fmt.Sprintf(`{
		"name":"independent","transport":"none",
		"settings":{"notice":{"type":"bool","scope":"user","default":false,
			"disclose":"an independent pack setting is enabled"}},
		"host_daemon":{"cmd":[%q,"-front-upstream-child","line","{socket}"],"publishes":"socket"}
	}`, os.Args[0]))
	startingLoopholePacks(awsPack, otherPack)

	configAWSSettings := jsonx.NewOrderedMap()
	configAWSSettings.Set("profile", "fixture-profile")
	configAWSSettings.Set("unnarrowed", true)
	awsEntry := jsonx.NewOrderedMap()
	awsEntry.Set("enabled", true)
	awsEntry.Set("settings", configAWSSettings)
	otherSettings := jsonx.NewOrderedMap()
	otherSettings.Set("notice", true)
	otherEntry := jsonx.NewOrderedMap()
	otherEntry.Set("enabled", true)
	otherEntry.Set("settings", otherSettings)
	loopCfg := jsonx.NewOrderedMap()
	loopCfg.Set("aws-auth", awsEntry)
	loopCfg.Set("independent", otherEntry)
	cfg := newConfig()
	cfg.Set("loopholes", loopCfg)
	set := loopholes.NewHostSet(loopCfg)
	if enabled := set.Enabled(); len(enabled) != 2 {
		t.Fatalf("enabled fixture loopholes = %+v, want AWS and independent", enabled)
	}

	cname := "yolo-aws-disclosure-regression-" + t.Name()
	var output strings.Builder
	o := &Options{Workspace: t.TempDir()}
	fillDefaults(o)
	o.Stdout, o.Stderr = &output, &output
	o.PathExists = func(string) bool { return false }
	o.ServiceReadyTimeout = readyFixtureBudget(t)
	handles, _ := o.startLoopholesDisclosed(cname, "podman", cfg,
		[]*packload.Pack{awsPack, otherPack}, nil)
	if len(handles) != 2 {
		t.Fatalf("started %d services, want AWS and independent fixtures: %s", len(handles), output.String())
	}
	t.Cleanup(func() { o.stopLoopholes(handles, hostServiceSocketsDir(cname, false), cname, "podman") })

	got := output.String()
	if !strings.Contains(got, "This launch runs pack code on your machine") {
		t.Errorf("removing the AWS mode notice also removed unrelated selected-pack trust banners:\n%s", got)
	}
	if !strings.Contains(got, "an independent pack setting is enabled") {
		t.Errorf("removing AWS's routine notice suppressed an unrelated pack disclosure:\n%s", got)
	}
	for _, forbidden := range []string{"UN-NARROWED", "serving UN-NARROWED", "unnarrowed is true"} {
		if strings.Contains(got, forbidden) {
			t.Errorf("a valid explicit AWS permission-set choice produced a routine launch warning %q:\n%s", forbidden, got)
		}
	}
}

// A host daemon of the launch's own (HD-R1; this pinned the machine-wide singleton before) whose
// startup-reason record refuses reaches the selected launch as the typed refusal.
func TestHostDaemonStartupRefusalReachesSelectedLaunch(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	emptyLoopholeDirs(t)
	isolatePackModules(t)

	script := `import json, os, socket, struct
record = {"version":1,"service":"host-singleton-fixture","attempt":os.environ["YOLO_HOST_SERVICE_ATTEMPT"],"class":"configuration","reason":"The host singleton rejected this setting.","remedy":"Correct the user-scoped setting and retry."}
data = json.dumps(record, separators=(",", ":")).encode()
s = socket.socket(fileno=3)
s.sendall(struct.pack(">I", len(data)) + data)
`
	manifest := `{
		"name":"host-singleton-fixture", "transport":"loopback-tls",
		"host_daemon":{"cmd":["python3","{loophole_dir}/daemon.py","--socket","{socket}"],
			"publishes":"socket","startup_reason":true}
	}`
	p := writeRealLoopholePack(t, "fixture", "host-singleton-fixture", manifest)
	program := filepath.Join(p.Root, "loopholes", "host-singleton-fixture", "daemon.py")
	if err := os.WriteFile(program, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	startingLoopholePacks(p)

	entry := jsonx.NewOrderedMap()
	entry.Set("enabled", true)
	loopCfg := jsonx.NewOrderedMap()
	loopCfg.Set("host-singleton-fixture", entry)
	cfg := newConfig()
	cfg.Set("loopholes", loopCfg)

	cname := "yolo-host-startup-diagnostic-" + t.Name()
	var output bytes.Buffer
	o := &Options{Workspace: t.TempDir()}
	fillDefaults(o)
	o.Stderr, o.Stdout = &output, &output
	o.PathExists = func(string) bool { return false }
	// The wait returns the moment the refusal record arrives, so the deadline only bounds a
	// broken run; it must outlast a python3 cold start on a slow CI runner (250ms did not on macOS).
	o.ServiceReadyTimeout = 5 * time.Second
	handles, refused := o.startLoopholesDisclosed(cname, "podman", cfg, []*packload.Pack{p}, nil)
	if refused == nil || refused.startup == nil {
		t.Fatalf("host singleton refusal was not returned through the selected launch: handles=%v output=%s",
			handles, output.String())
	}
	output.WriteString(refused.markup("Refusing this launch"))
	got := output.String()
	for _, want := range []string{"The host singleton rejected this setting.", "Correct the user-scoped setting and retry."} {
		if !strings.Contains(got, want) {
			t.Errorf("host singleton launch output lacks attempt-specific %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "did not bind its socket") || strings.Contains(got, "cannot reach it. Expected ") {
		t.Errorf("typed refusal was replaced by the derived socket symptom:\n%s", got)
	}
}

// This crosses the selected pack's real startLoopholesDisclosed boundary. The fixture
// reports only this spawn's refusal on the declared startup channel; a contradictory
// shared historical log is deliberately irrelevant.
func TestAWSStartupRefusalRendersSafeCauseWithoutProfileOrPolicyValues(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	emptyLoopholeDirs(t)
	isolatePackModules(t)
	profile := "SENTINEL_AWS_PROFILE_STARTUP_DO_NOT_RENDER"
	policyKey := "SENTINEL_AWS_POLICY_KEY_STARTUP_DO_NOT_RENDER"
	policyValue := "SENTINEL_AWS_POLICY_VALUE_STARTUP_DO_NOT_RENDER"
	policy := `{"Statement":[{"Effect":"Allow","Action":["` + policyKey + `"],"Resource":"` + policyValue + `"}]}`
	stateFile := filepath.Join(t.TempDir(), "state.json")
	manifest := fmt.Sprintf(`{
		"name":"aws-auth", "transport":"none",
		"settings":{
			"profile":{"type":"string","scope":"user","default":""},
			"role_arn":{"type":"string","scope":"user","default":""},
			"session_policy":{"type":"string","scope":"user","default":""},
			"unnarrowed":{"type":"bool","scope":"user","default":false}},
		"host_daemon":{"cmd":[%q,"-aws-auth-refusal-child","--socket","{socket}",
			"--state-file",%q,"--settings","{settings}"],"publishes":"socket","startup_reason":true}
	}`, os.Args[0], stateFile)
	p := writeRealLoopholePack(t, "aws-auth", "aws-auth", manifest)
	startingLoopholePacks(p)
	settings := jsonx.NewOrderedMap()
	settings.Set("profile", profile)
	settings.Set("role_arn", "")
	settings.Set("session_policy", policy)
	settings.Set("unnarrowed", false)
	entry := jsonx.NewOrderedMap()
	entry.Set("enabled", true)
	entry.Set("settings", settings)
	loopCfg := jsonx.NewOrderedMap()
	loopCfg.Set("aws-auth", entry)
	cfg := newConfig("loopholes", loopCfg)
	cname := "yolo-aws-safe-startup-" + t.Name()
	t.Cleanup(func() { _ = os.RemoveAll(hostServiceSocketsDir(cname, false)) })
	var output bytes.Buffer
	o := &Options{Workspace: t.TempDir()}
	fillDefaults(o)
	o.Stderr, o.Stdout = &output, &output
	o.PathExists = func(string) bool { return false }
	o.ServiceReadyTimeout = readyFixtureBudget(t)
	handles, refused := o.startLoopholesDisclosed(cname, "podman", cfg, []*packload.Pack{p}, nil)
	if refused == nil || refused.startup == nil || len(handles) != 0 {
		t.Fatalf("actual AWS daemon refusal did not reach the launch caller: refusal=%v handles=%v output=%s",
			refused, handles, output.String())
	}
	output.WriteString(refused.markup("Refusing this launch"))
	rendered := output.String()
	for _, want := range []string{"A session policy is configured without a role to assume.",
		"allow.aws-auth.role_arn", "Refusing this launch"} {
		if !strings.Contains(rendered, want) {
			t.Errorf("rendered AWS startup cause lacks %q:\n%s", want, rendered)
		}
	}
	for _, secret := range []string{profile, policyKey, policyValue} {
		if strings.Contains(rendered, secret) {
			t.Errorf("rendered AWS launch refusal leaked %q:\n%s", secret, rendered)
		}
	}
	if strings.Contains(rendered, "did not bind its socket") {
		t.Errorf("AWS typed refusal was replaced by a generic readiness symptom:\n%s", rendered)
	}
}

func TestSelectedServiceStartupRefusalReachesLaunchOutput(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	emptyLoopholeDirs(t)
	isolatePackModules(t)

	script := `import json, os, socket, struct
record = {"version":1,"service":"diagnostic-fixture","attempt":os.environ["YOLO_HOST_SERVICE_ATTEMPT"],"class":"configuration","reason":"The requested credential scope is missing.","remedy":"Set the credential scope in user config."}
data = json.dumps(record, separators=(",", ":")).encode()
s = socket.socket(fileno=3)
s.sendall(struct.pack(">I", len(data)) + data)
`
	manifest := `{
		"name":"diagnostic-fixture", "transport":"none",
		"settings":{"value":{"type":"string","scope":"user","default":"valid"}},
		"host_daemon":{"cmd":["python3","{loophole_dir}/daemon.py","--settings","{settings}"],
			"settings_check":["/bin/test","-s","{settings}"],
			"publishes":"socket","startup_reason":true}
	}`
	p := writeRealLoopholePack(t, "fixture", "diagnostic-fixture", manifest)
	program := filepath.Join(p.Root, "loopholes", "diagnostic-fixture", "daemon.py")
	if err := os.WriteFile(program, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	startingLoopholePacks(p)

	logPath := filepath.Join(home, ".local", "share", "yolo-jail", "logs", "host-service-diagnostic-fixture.log")
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logPath, []byte("OLD CONTRADICTORY FAILURE: unrelated historic attempt\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cname := "yolo-startup-diagnostic-" + t.Name()
	t.Cleanup(func() { _ = os.RemoveAll(hostServiceSocketsDir(cname, false)) })
	var output bytes.Buffer
	o := &Options{}
	fillDefaults(o)
	o.Stderr, o.Stdout = &output, &output
	o.PathExists = func(string) bool { return false }
	// This checks refusal propagation, not Python cold-start speed under the whole-tree gate.
	// Keep the production's bounded 5s allowance; deadline behavior is tested separately.
	o.ServiceReadyTimeout = 5 * time.Second
	loopCfg := jsonx.NewOrderedMap()
	settings := jsonx.NewOrderedMap()
	settings.Set("value", "fixture-only")
	entry := jsonx.NewOrderedMap()
	entry.Set("enabled", true)
	entry.Set("settings", settings)
	loopCfg.Set("diagnostic-fixture", entry)
	cfg := newConfig("loopholes", loopCfg)
	set := loopholes.NewHostSet(loopCfg)
	allow := func(name string) bool { return name == "diagnostic-fixture" }
	o.discloseSettingsCheckHostExec([]*packload.Pack{p}, set, cfg, allow)
	if !o.prepareLoopholeSettingsForStart(set, cfg, allow) {
		t.Fatalf("generic fixture settings check refused: refusal=%+v outcomes=%+v\noutput:\n%s",
			o.startupRefusal, o.startupOutcomes, output.String())
	}
	handles, refused := o.startLoopholesDisclosed(cname, "podman", cfg, []*packload.Pack{p}, nil)
	if refused == nil || refused.startup == nil || len(handles) != 0 {
		log, logErr := os.ReadFile(logPath)
		t.Fatalf("selected service refusal was not returned through the start boundary: refusal=%+v handles=%v outcomes=%+v\noutput:\n%s\nfixture daemon log (read error %v):\n%s",
			refused, handles, o.startupOutcomes, output.String(), logErr, log)
	}
	output.WriteString(refused.markup("Refusing this launch"))

	got := output.String()
	for _, want := range []string{"The requested credential scope is missing.", "Set the credential scope in user config."} {
		if !strings.Contains(got, want) {
			t.Errorf("launch output lacks attempt-specific %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "OLD CONTRADICTORY FAILURE") {
		t.Fatalf("a historical shared log changed the current launch result:\n%s", got)
	}
}

func TestNonConfigurationCooperativeStartupReasonSurfacedInLaunchOutput(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	emptyLoopholeDirs(t)
	isolatePackModules(t)

	script := `import json, os, socket, struct, sys
record = {"version":1,"service":"mcp-auth-fixture","attempt":os.environ["YOLO_HOST_SERVICE_ATTEMPT"],"class":"internal","reason":"existing sign-in could not be adopted before readiness: symlink refused","remedy":"Repair the named workspace store or lock and retry."}
data = json.dumps(record, separators=(",", ":")).encode()
s = socket.socket(fileno=3)
s.sendall(struct.pack(">I", len(data)) + data)
sys.exit(1)
`
	manifest := `{
		"name":"mcp-auth-fixture", "transport":"none",
		"host_daemon":{"cmd":["python3","{loophole_dir}/daemon.py"],
			"publishes":"socket","startup_reason":true,"detach":true}
	}`
	p := writeRealLoopholePack(t, "fixture", "mcp-auth-fixture", manifest)
	program := filepath.Join(p.Root, "loopholes", "mcp-auth-fixture", "daemon.py")
	if err := os.WriteFile(program, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	startingLoopholePacks(p)

	cname := "yolo-nonconfig-diagnostic-" + t.Name()
	t.Cleanup(func() { _ = os.RemoveAll(hostServiceSocketsDir(cname, false)) })
	var output bytes.Buffer
	o := &Options{}
	fillDefaults(o)
	o.Stderr, o.Stdout = &output, &output
	o.PathExists = func(string) bool { return false }
	o.ServiceReadyTimeout = 5 * time.Second
	loopCfg := jsonx.NewOrderedMap()
	entry := jsonx.NewOrderedMap()
	entry.Set("enabled", true)
	loopCfg.Set("mcp-auth-fixture", entry)
	cfg := newConfig("loopholes", loopCfg)

	handles, refused := o.startLoopholesDisclosed(cname, "podman", cfg, []*packload.Pack{p}, nil)
	if refused != nil || len(handles) != 0 {
		t.Fatalf("non-configuration refusal: refused=%+v handles=%d\n%s", refused, len(handles), output.String())
	}
	got := output.String()
	for _, want := range []string{
		"refused startup: existing sign-in could not be adopted before readiness: symlink refused",
		"Fix: Repair the named workspace store or lock and retry.",
		"cannot reach it",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("launch output lacks %q:\n%s", want, got)
		}
	}
	if strings.Index(got, "refused startup:") > strings.Index(got, "cannot reach it") {
		t.Errorf("startup refusal appeared after reachability warning:\n%s", got)
	}
}
