package integration

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// TestMCPAuthBrokerSeedsButDoesNotAdoptUnprovedCodexSignIn crosses the selected pack, core launch
// producer, real host daemon and jailed Codex-shaped file with no agent or API call.
func TestMCPAuthBrokerSeedsButDoesNotAdoptUnprovedCodexSignIn(t *testing.T) {
	requireJail(t)
	if detectRuntime() != "podman" || goruntime.GOOS != "linux" {
		t.Skip("Codex MCP sharing slice is Linux podman only")
	}
	configText := "packs = [\"codex\"]\n[active_provider]\ncodex = \"codex\"\n[mcp_servers.linear]\nurl = \"https://mcp.example.test/mcp\"\n[mcp_servers.env]\nurl = \"https://mcp.example.test/env\"\nrequires_env = [\"YOLO_UNSET_SYNTHETIC_MCP\"]\n[mcp_servers.capability]\nurl = \"https://mcp.example.test/capability\"\nprovides = \"web_search\"\n"
	t.Setenv("YOLO_UNSET_SYNTHETIC_MCP", "")
	home := mcpAuthHome(t, configText)
	workspace := writeProject(t, `{"mcp_servers":{"private":{"url":"https://workspace.example/mcp"}}}`)
	state := loopholes.StateDirFor("mcp-auth-broker")
	canonical, err := mcpauth.NewCanonicalStore(state)
	if err != nil {
		t.Fatal(err)
	}
	url := "https://mcp.example.test/mcp"
	identitySum := sha256.Sum256([]byte(`{"client_id":"","headers":{},"transport":"http","url":"https://mcp.example.test/mcp"}`))
	identity := hex.EncodeToString(identitySum[:])
	keySum := sha256.Sum256([]byte(`{"headers":{},"type":"http","url":"https://mcp.example.test/mcp"}`))
	key := "linear|" + hex.EncodeToString(keySum[:8])
	entry, _ := json.Marshal(map[string]any{"server_url": url, "access_token": "fake-access-seed", "refresh_token": "fake-refresh-seed", "expires_at": time.Now().Add(24 * time.Hour).UnixMilli(), "client_id": "fake-client"})
	record := mcpauth.Record{Server: "linear", Identity: identity, URL: url, Generation: 1, State: "live", Entry: entry, AccessToken: "fake-access-seed", RefreshToken: "fake-refresh-seed"}
	if err := canonical.WithLock(func(file *mcpauth.CanonicalFile) error { file.Records = []mcpauth.Record{record}; return nil }); err != nil {
		t.Fatal(err)
	}
	for _, withheld := range []string{"env", "capability"} {
		withheldURL := "https://mcp.example.test/" + withheld
		identityBytes := sha256.Sum256([]byte(fmt.Sprintf(`{"client_id":"","headers":{},"transport":"http","url":%q}`, withheldURL)))
		withheldEntry, _ := json.Marshal(map[string]any{"server_url": withheldURL, "access_token": "fake-withheld-access", "refresh_token": "fake-withheld-refresh", "expires_at": time.Now().Add(24 * time.Hour).UnixMilli(), "client_id": "fake-client"})
		other := mcpauth.Record{Server: withheld, Identity: hex.EncodeToString(identityBytes[:]), URL: withheldURL, Generation: 1, State: "live", Entry: withheldEntry}
		if err := canonical.WithLock(func(file *mcpauth.CanonicalFile) error { file.Records = append(file.Records, other); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	// The script never runs Codex, prints token bytes, or reaches a remote MCP endpoint.
	script := `python3 - <<'PY'
import hashlib,json,os,fcntl,tomllib
with open(os.path.expanduser('~/.codex/config.toml'),'rb') as config:
 settings=tomllib.load(config)
 print('FILE_STORE='+str(settings.get('mcp_oauth_credentials_store')))
 print('WITHHELD_RENDERED='+str(any(n in settings.get('mcp_servers',{}) for n in ('env','capability'))))
p=os.path.expanduser('~/.codex/.credentials.json')
lock=os.path.expanduser('~/.codex/mcp-oauth-locks/file-store.lock')
key='` + key + `'
with open(lock,'a') as f:
 fcntl.flock(f,fcntl.LOCK_EX)
 with open(p) as src: data=json.load(src)
 print('SEED_ACCESS_HASH='+hashlib.sha256(data[key]['access_token'].encode()).hexdigest())
 print('SEED_HAS_REFRESH='+str('refresh_token' in data[key]))
 print('PRIVATE_SEEDED='+str('private|synthetic' in data))
 print('WITHHELD_STORED='+str(any(n+'|'+hashlib.sha256(json.dumps({'headers':{},'type':'http','url':'https://mcp.example.test/'+n},separators=(',',':'),sort_keys=True).encode()).hexdigest()[:16] in data for n in ('env','capability'))))
 data['private|synthetic']={'refresh_token':'workspace-private-refresh'}
 data[key]['access_token']='fake-access-harvest'
 data[key]['refresh_token']='fake-refresh-harvest'
 with open(p,'w') as dst: json.dump(data,dst)
PY`
	result := runYolo(t, workspace, script, withEnv("YOLO_NO_AUTO_IMAGE_REAP=1"))
	if result.rc != 0 {
		logPath := filepath.Join(paths.GlobalStorageUnder(home), "logs", "host-service-mcp-auth-broker.log")
		daemonLog, _ := os.ReadFile(logPath)
		t.Fatalf("synthetic MCP jail exited %d; daemon: %s; launcher: %s", result.rc, daemonLog, result.stderr)
	}
	// This ordinary selected launch actually traversed keeper publication and
	// the ending reader: neither the token-free result nor its per-generation
	// claim/lease may survive a confirmed last session.
	cname := jailName(workspace)
	owners := filepath.Join(paths.GlobalStorageUnder(home), "owners")
	files, err := os.ReadDir(owners)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if strings.HasPrefix(file.Name(), cname+".mcp-teardown-") {
			t.Fatalf("selected outcome was not retired: %s", file.Name())
		}
	}
	generations, err := os.ReadDir(filepath.Join(owners, cname+".mcp-outcomes"))
	if err != nil || len(generations) != 0 {
		t.Fatalf("selected generation was not retired: %v %v", generations, err)
	}
	accessSum := sha256.Sum256([]byte("fake-access-seed"))
	if kvLine(result.stdout, "FILE_STORE") != "file" || kvLine(result.stdout, "PRIVATE_SEEDED") != "False" || kvLine(result.stdout, "WITHHELD_RENDERED") != "False" || kvLine(result.stdout, "WITHHELD_STORED") != "False" || kvLine(result.stdout, "SEED_ACCESS_HASH") != hex.EncodeToString(accessSum[:]) || kvLine(result.stdout, "SEED_HAS_REFRESH") != "False" {
		t.Fatalf("seed was absent or carried refresh; probe: %s", result.stdout)
	}
	current, err := canonical.Read()
	if err != nil || len(current.Records) != 3 {
		t.Fatalf("unproved native login was promoted to canonical: %v, %+v", err, current)
	}
	for _, record := range current.Records {
		if record.Generation != 1 || record.Server == "linear" && record.RefreshToken != "fake-refresh-seed" {
			t.Fatal("unproved native login changed canonical record")
		}
	}
	data, err := os.ReadFile(filepath.Join(jailHome(workspace), "codex", ".credentials.json"))
	if err != nil {
		t.Fatal(err)
	}
	var values map[string]map[string]any
	if err := json.Unmarshal(data, &values); err != nil {
		t.Fatal(err)
	}
	if values[key]["refresh_token"] != "fake-refresh-harvest" || values["private|synthetic"]["refresh_token"] != "workspace-private-refresh" {
		t.Fatal("unknown native login or unshared entry was modified")
	}
	audit, err := os.ReadFile(filepath.Join(paths.BrokerDir(), "audit.jsonl"))
	if err != nil || !strings.Contains(string(audit), `"event":"seed"`) {
		t.Fatalf("seed audit missing: %v", err)
	}
	if strings.Contains(string(audit), `"event":"adopt"`) || strings.Contains(string(audit), "fake-refresh-") || strings.Contains(string(audit), "fake-access-") {
		t.Fatal("unproved adoption or credential data in audit")
	}
	files, err = os.ReadDir(filepath.Join(state, "replicas"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f.Name(), ".json") {
			t.Fatal("private launch input outlived observed exit")
		}
	}
	if !strings.Contains(result.stderr, "mcp-auth-broker") {
		t.Fatal("selected broker was not disclosed")
	}
}

// TestMcpAuthBrokerPropagatesBetweenRunningJails verifies that a store write in one running
// Codex jail (sign-out) is detected by its broker's directory watch, adopted under canonical
// lock, and propagated live to a second running jail's replica under its liveness and agent locks.
func TestMcpAuthBrokerPropagatesBetweenRunningJails(t *testing.T) {
	requireJail(t)
	if detectRuntime() != "podman" || goruntime.GOOS != "linux" {
		t.Skip("Codex MCP sharing slice is Linux podman only")
	}
	configText := "packs = [\"codex\"]\n[active_provider]\ncodex = \"codex\"\n[mcp_servers.linear]\nurl = \"https://mcp.example.test/mcp\"\n"
	home := mcpAuthHome(t, configText)
	workspaceA := writeProject(t, `{}`)
	workspaceB := writeProject(t, `{}`)

	state := loopholes.StateDirFor("mcp-auth-broker")
	canonical, err := mcpauth.NewCanonicalStore(state)
	if err != nil {
		t.Fatal(err)
	}
	url := "https://mcp.example.test/mcp"
	identitySum := sha256.Sum256([]byte(`{"client_id":"","headers":{},"transport":"http","url":"https://mcp.example.test/mcp"}`))
	identity := hex.EncodeToString(identitySum[:])
	keySum := sha256.Sum256([]byte(`{"headers":{},"type":"http","url":"https://mcp.example.test/mcp"}`))
	key := "linear|" + hex.EncodeToString(keySum[:8])
	entry, _ := json.Marshal(map[string]any{
		"server_url":    url,
		"access_token":  "fake-access-seed",
		"refresh_token": "fake-refresh-seed",
		"expires_at":    time.Now().Add(24 * time.Hour).UnixMilli(),
		"client_id":     "fake-client",
	})
	record := mcpauth.Record{
		Server:       "linear",
		Identity:     identity,
		URL:          url,
		Generation:   1,
		State:        "live",
		Entry:        entry,
		AccessToken:  "fake-access-seed",
		RefreshToken: "fake-refresh-seed",
	}
	if err := canonical.WithLock(func(file *mcpauth.CanonicalFile) error {
		file.Records = []mcpauth.Record{record}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	scriptA := `python3 - <<'PY'
import json, os, fcntl, time
p = os.path.expanduser('~/.codex/.credentials.json')
lock = os.path.expanduser('~/.codex/mcp-oauth-locks/file-store.lock')
with open(lock, 'a') as f:
    fcntl.flock(f, fcntl.LOCK_EX)
    with open(p) as src:
        data = json.load(src)
assert '` + key + `' in data, f"missing key in {data}"
print('SEEDED_A' + '=yes', flush=True)
while not os.path.exists('/workspace/do-signout'):
    time.sleep(0.1)
with open(lock, 'a') as f:
    fcntl.flock(f, fcntl.LOCK_EX)
    os.remove(p)
print('SIGNED_OUT_A' + '=yes', flush=True)
while not os.path.exists('/workspace/stop-a'):
    time.sleep(0.1)
PY`

	scriptB := `python3 - <<'PY'
import json, os, fcntl, time
p = os.path.expanduser('~/.codex/.credentials.json')
lock = os.path.expanduser('~/.codex/mcp-oauth-locks/file-store.lock')
with open(lock, 'a') as f:
    fcntl.flock(f, fcntl.LOCK_EX)
    with open(p) as src:
        data = json.load(src)
assert '` + key + `' in data, f"missing key in {data}"
print('SEEDED_B' + '=yes', flush=True)
while os.path.exists(p):
    time.sleep(0.1)
print('PROPAGATED_B' + '=yes', flush=True)
while not os.path.exists('/workspace/stop-b'):
    time.sleep(0.1)
PY`

	jailA := startYoloBackground(t, "jailA", workspaceA, scriptA, "YOLO_NO_AUTO_IMAGE_REAP=1")
	jailB := startYoloBackground(t, "jailB", workspaceB, scriptB, "YOLO_NO_AUTO_IMAGE_REAP=1")
	t.Cleanup(func() {
		_ = os.WriteFile(filepath.Join(workspaceA, "do-signout"), []byte("go\n"), 0o644)
		_ = os.WriteFile(filepath.Join(workspaceA, "stop-a"), []byte("go\n"), 0o644)
		_ = os.WriteFile(filepath.Join(workspaceB, "stop-b"), []byte("go\n"), 0o644)
	})

	awaitOutput := func(run *bgRun, pattern string) {
		t.Helper()
		re := regexp.MustCompile(pattern)
		deadline := time.Now().Add(jailTimeout())
		for !re.MatchString(run.combined()) {
			select {
			case err := <-run.done:
				daemonLog, _ := os.ReadFile(filepath.Join(paths.GlobalStorageUnder(home), "logs", "host-service-mcp-auth-broker.log"))
				cur, curErr := canonical.Read()
				t.Fatalf("%s exited early (%v) before %s:\n%s\ndaemonLog:\n%s\ncanonical: %+v (%v)", run.name, err, pattern, run.combined(), daemonLog, cur, curErr)
			default:
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s did not emit %s within %s:\n%s", run.name, pattern, jailTimeout(), run.combined())
			}
			time.Sleep(50 * time.Millisecond)
		}
	}

	awaitOutput(jailA, `SEEDED_A=yes`)
	awaitOutput(jailB, `SEEDED_B=yes`)

	if err := os.WriteFile(filepath.Join(workspaceA, "do-signout"), []byte("go\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	awaitOutput(jailA, `SIGNED_OUT_A=yes`)
	awaitOutput(jailB, `PROPAGATED_B=yes`)

	if err := os.WriteFile(filepath.Join(workspaceA, "stop-a"), []byte("go\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspaceB, "stop-b"), []byte("go\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := <-jailA.done; err != nil {
		t.Fatalf("jailA failed: %v\n%s", err, jailA.combined())
	}
	if err := <-jailB.done; err != nil {
		t.Fatalf("jailB failed: %v\n%s", err, jailB.combined())
	}

	current, err := canonical.Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(current.Records) != 0 {
		t.Fatalf("expected canonical records to be empty after sign-out propagation, got %+v", current.Records)
	}
	audit, err := os.ReadFile(filepath.Join(paths.BrokerDir(), "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(audit), `"event":"sign-out"`) || !strings.Contains(string(audit), `"event":"seed-remove"`) {
		t.Fatalf("expected sign-out and seed-remove in audit, got:\n%s", string(audit))
	}
	if strings.Contains(string(audit), "fake-refresh-") || strings.Contains(string(audit), "fake-access-") {
		t.Fatal("credential data leaked into audit")
	}
}

// mcpAuthHome gives an MCP auth test a HOME whose yolo state is its own (the broker's
// canonical store, the keeper records, the daemon logs) and whose user config is exactly
// configTOML, and returns it.
//
// IT KEEPS THE HARNESS'S STORE LINKS, and that is the whole point of it. These tests once
// minted HOME as a bare t.TempDir(), which carries no link to anything. Under yolo's own
// jail podman is root and its graphroot is /var/lib/containers/storage, which no HOME
// moves, so the suite passed here. On a GitHub runner podman is rootless and its graphroot
// is $HOME/.local/share/containers/storage, so every one of these launches loaded the
// whole jail image into the temp HOME (about 40 s each) and left overlay layers owned by
// the runner's subuids, which t.TempDir()'s RemoveAll cannot unlink: all four tests failed
// in cleanup after their assertions passed (CI run 42265513840). packHomeSharedStores
// states that rule; withPrivateFixtureYoloStore honors it and keeps yolo's state private,
// so this only swaps the JSONC config it seeds for the TOML these tests write.
func mcpAuthHome(t *testing.T, configTOML string) string {
	t.Helper()
	home := withPrivateFixtureYoloStore(t)
	configDir := filepath.Join(home, ".config", "yolo-jail")
	// A TOML user config beside a legacy JSONC one is refused, so the seeded one goes.
	if err := os.Remove(filepath.Join(configDir, "config.jsonc")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "config.toml"), []byte(configTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	return home
}
