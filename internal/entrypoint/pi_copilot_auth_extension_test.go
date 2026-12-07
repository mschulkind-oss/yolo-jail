package entrypoint

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

func TestShippedPiPackDeliversCopilotAuthExtension(t *testing.T) {
	p := shippedPiPack(t)
	var found bool
	for _, c := range p.Decl.Contributions() {
		if c.Kind == packdecl.KindFiles && c.Into == ".pi/agent/extensions/yolo-copilot-auth.js" {
			found = true
		}
	}
	if !found {
		t.Fatal("pi pack does not deliver yolo-copilot-auth.js to Pi's extension directory")
	}
	if _, err := os.Stat(movedShippedFile(t, p, ".pi/agent/extensions/yolo-copilot-auth.js")); err != nil {
		t.Fatalf("declared Pi Copilot extension is absent: %v", err)
	}
	home := t.TempDir()
	if _, err := RenderHostFiles(p, home, filesReq(t), false); err != nil {
		t.Fatalf("rendering the shipped Pi extension: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".pi", "agent", "extensions", "yolo-copilot-auth.js")); err != nil {
		t.Fatalf("Pi cannot discover the rendered extension: %v", err)
	}
}

func TestPiCopilotAuthExtensionNoOpWhenEnvUnsetAndFormatsErrors(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	p := shippedPiPack(t)
	extPath := movedShippedFile(t, p, ".pi/agent/extensions/yolo-copilot-auth.js")

	runner := filepath.Join(t.TempDir(), "check.mjs")
	script := `
import assert from "node:assert/strict";
import ext, { formatLoginRequiredError } from ` + jsonString(extPath) + `;

// 1. Bare pi: YOLO_PI_COPILOT_BRIDGE_URL unset -> complete no-op.
delete process.env.YOLO_PI_COPILOT_BRIDGE_URL;
delete process.env.YOLO_SERVICE_WIRE_BRIDGE_TOKEN;
let registered = [];
ext({ registerProvider: (...args) => registered.push(args) });
assert.equal(registered.length, 0, "must be a no-op when bridge URL is unset");

// 2. URL set without token -> no-op.
process.env.YOLO_PI_COPILOT_BRIDGE_URL = "http://127.0.0.1:8216/provider/github-copilot";
registered = [];
ext({ registerProvider: (...args) => registered.push(args) });
assert.equal(registered.length, 0, "must be a no-op when bridge token is unset");

// 3. Both set -> registers github-copilot override.
process.env.YOLO_SERVICE_WIRE_BRIDGE_TOKEN = "bridge-tok-123";
registered = [];
ext({ registerProvider: (...args) => registered.push(args) });
assert.equal(registered.length, 1);
const [id, cfg] = registered[0];
assert.equal(id, "github-copilot");
assert.equal(cfg.baseUrl, "http://127.0.0.1:8216/provider/github-copilot");
assert.equal(cfg.apiKey, "bridge-tok-123");
assert.equal(typeof cfg.oauth?.login, "function");
assert.equal(typeof cfg.oauth?.refreshToken, "function");
assert.equal(typeof cfg.oauth?.getApiKey, "function");
assert.equal(cfg.oauth.getApiKey({}), "bridge-tok-123");

const refreshed = await cfg.oauth.refreshToken({ refresh: "ghu_old", expires: 0 });
assert.equal(refreshed.access, "bridge-tok-123");
assert.ok(refreshed.expires > Date.now());

await assert.rejects(
	() => cfg.oauth.login(),
	(err) => err.message.includes("yolo copilot-auth login") && err.message.includes("yolo copilot-auth import"),
);

const formatted = formatLoginRequiredError({ error: { code: "login_required", message: "not logged in" } });
assert.ok(formatted.includes("yolo copilot-auth login"), formatted);
assert.ok(formatted.includes("yolo copilot-auth import"), formatted);
`
	if err := os.WriteFile(runner, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("node", runner)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node extension check failed: %v\n%s", err, out)
	}
}

func TestPiCopilotAuthExtensionInRealPiRuntimeDefeatsLegacyAuthJson(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	piPkg := installedPiPackage(t)
	p := shippedPiPack(t)
	source, err := os.ReadFile(movedShippedFile(t, p, ".pi/agent/extensions/yolo-copilot-auth.js"))
	if err != nil {
		t.Fatal(err)
	}

	home := t.TempDir()
	agentDir := filepath.Join(home, ".pi", "agent")
	if err := os.MkdirAll(filepath.Join(agentDir, "extensions"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentDir, "extensions", "yolo-copilot-auth.js"), source, 0o644); err != nil {
		t.Fatal(err)
	}
	// Seed a legacy github-copilot OAuth entry in auth.json with an expired token and an
	// enterpriseUrl/proxy-ep that would otherwise overwrite model.baseUrl in model-registry.js.
	legacyAuth := map[string]any{
		"github-copilot": map[string]any{
			"type":          "oauth",
			"refresh":       "ghu_legacy_secret",
			"access":        "tid=legacy;exp=1;proxy-ep=proxy.enterprise.githubcopilot.com",
			"expires":       1,
			"enterpriseUrl": "ghe.example.com",
		},
	}
	rawAuth, err := json.Marshal(legacyAuth)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentDir, "auth.json"), rawAuth, 0o600); err != nil {
		t.Fatal(err)
	}

	runner := filepath.Join(t.TempDir(), "real_pi_check.mjs")
	sdkURL := "file://" + filepath.Join(piPkg, "dist", "core", "sdk.js")
	emptyAgentDir := filepath.Join(t.TempDir(), "empty-agent")
	if err := os.MkdirAll(emptyAgentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	script := `
import assert from "node:assert/strict";
import { createAgentSessionServices } from ` + jsonString(sdkURL) + `;

const cwd = ` + jsonString(t.TempDir()) + `;
const agentDir = ` + jsonString(agentDir) + `;
const emptyAgentDir = ` + jsonString(emptyAgentDir) + `;
const wantURL = "http://127.0.0.1:49216/provider/github-copilot";
const wantToken = "wire-bridge-secret-token";

const baselineServices = await createAgentSessionServices({ cwd, agentDir: emptyAgentDir });
const builtinModels = baselineServices.modelRuntime.getProvider("github-copilot").getAllModels();
const expectedApis = new Set(builtinModels.map((m) => m.api));

const services = await createAgentSessionServices({ cwd, agentDir });
const rt = services.modelRuntime;
await rt.refresh({ allowNetwork: false });

const provider = rt.getProvider("github-copilot");
assert.ok(provider, "expected github-copilot provider");
const allModels = provider.getAllModels();
assert.equal(allModels.length, builtinModels.length, "must preserve full built-in github-copilot model catalog");

for (const m of allModels) {
	assert.equal(m.baseUrl, wantURL, "model " + m.id + " baseUrl was not pointed at wire-bridge (diagnostics=" + JSON.stringify(services.diagnostics ?? []) + ")");
}

const apis = new Set(allModels.map((m) => m.api));
for (const api of expectedApis) {
	assert.ok(apis.has(api), "missing built-in Copilot API " + api + "; got " + [...apis].join(", "));
}

const resolved = await rt.getAuth(allModels[0]);
assert.equal(resolved?.auth?.apiKey, wantToken, "apiKey must be wire-bridge token");
assert.equal(resolved?.auth?.baseUrl, undefined, "auth.json oauth must not inject a baseUrl override");
`
	if err := os.WriteFile(runner, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("node", runner)
	cmd.Env = append(os.Environ(),
		"HOME="+home,
		"PI_CODING_AGENT_DIR="+agentDir,
		"YOLO_PI_COPILOT_BRIDGE_URL=http://127.0.0.1:49216/provider/github-copilot",
		"YOLO_SERVICE_WIRE_BRIDGE_TOKEN=wire-bridge-secret-token",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("real pi runtime check failed: %v\n%s", err, out)
	}
	_ = slices.Contains([]string{}, "")
	_ = strings.Contains("", "")
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
