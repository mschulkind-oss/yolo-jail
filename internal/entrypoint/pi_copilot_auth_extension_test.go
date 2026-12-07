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

	const existing = {
		type: "oauth",
		refresh: "ghu_old",
		access: "tid=old;exp=1;proxy-ep=proxy.individual.githubcopilot.com",
		expires: 1,
		enterpriseUrl: "ghe.example.com",
	};
	const refreshed = await cfg.oauth.refreshToken(existing);
	assert.deepEqual(refreshed, existing, "refreshToken must preserve existing auth.json entry untouched");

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
import fs from "node:fs";
import path from "node:path";
import { createAgentSessionServices } from ` + jsonString(sdkURL) + `;

const cwd = ` + jsonString(t.TempDir()) + `;
const agentDir = ` + jsonString(agentDir) + `;
const emptyAgentDir = ` + jsonString(emptyAgentDir) + `;
const beforeAuth = fs.readFileSync(path.join(agentDir, "auth.json"), "utf8");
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
assert.equal(resolved?.auth?.baseUrl, wantURL, "auth must route to wire-bridge, never enterpriseUrl/proxy-ep");

const afterAuth = fs.readFileSync(path.join(agentDir, "auth.json"), "utf8");
assert.equal(afterAuth, beforeAuth, "yolo-copilot-auth.js must never mutate auth.json");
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

// TestPiCopilotAuthExtensionSurfaces401LoginRequiredWithoutMutatingAuthJson verifies that when
// wire-bridge rejects an unauthenticated Copilot call with 401 login_required, pi:
//   - sends the wire-bridge token to the bridge URL (never the real Copilot endpoint),
//   - surfaces the 401 login_required error naming yolo copilot-auth login/import, and
//   - leaves any existing github-copilot entry in auth.json byte-for-byte untouched.
func TestPiCopilotAuthExtensionSurfaces401LoginRequiredWithoutMutatingAuthJson(t *testing.T) {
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
	legacyAuth := map[string]any{
		"github-copilot": map[string]any{
			"type":          "oauth",
			"refresh":       "ghu_legacy_secret",
			"access":        "tid=legacy;exp=1;proxy-ep=proxy.individual.githubcopilot.com",
			"expires":       1,
			"enterpriseUrl": "ghe.example.com",
		},
	}
	rawAuth, err := json.MarshalIndent(legacyAuth, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	authPath := filepath.Join(agentDir, "auth.json")
	if err := os.WriteFile(authPath, rawAuth, 0o600); err != nil {
		t.Fatal(err)
	}

	runner := filepath.Join(t.TempDir(), "login_required_check.mjs")
	sdkURL := "file://" + filepath.Join(piPkg, "dist", "core", "sdk.js")
	script := `
import assert from "node:assert/strict";
import fs from "node:fs";
import http from "node:http";
import path from "node:path";
import { createAgentSessionServices } from ` + jsonString(sdkURL) + `;

const cwd = ` + jsonString(t.TempDir()) + `;
const agentDir = ` + jsonString(agentDir) + `;
const authPath = path.join(agentDir, "auth.json");
const beforeAuth = fs.readFileSync(authPath, "utf8");
const wantToken = "a".repeat(64);

let seenAuth = "";
let seenPath = "";
const srv = http.createServer((req, res) => {
	seenAuth = req.headers.authorization || "";
	seenPath = req.url || "";
	res.writeHead(401, { "Content-Type": "application/json" });
	res.end(JSON.stringify({
		error: {
			message: "GitHub Copilot authentication required; run ` + "`yolo copilot-auth login`" + ` or ` + "`yolo copilot-auth import`" + ` on the host",
			type: "authentication_error",
			code: "login_required",
		},
	}));
});
await new Promise((resolve) => srv.listen(0, "127.0.0.1", resolve));
const port = srv.address().port;
process.env.YOLO_PI_COPILOT_BRIDGE_URL = "http://127.0.0.1:" + port + "/provider/github-copilot";
process.env.YOLO_SERVICE_WIRE_BRIDGE_TOKEN = wantToken;

try {
	const services = await createAgentSessionServices({ cwd, agentDir });
	const rt = services.modelRuntime;
	await rt.refresh({ allowNetwork: false });
	const model = rt.getProvider("github-copilot").getAllModels()[0];
	const stream = rt.streamSimple(model, { messages: [{ role: "user", content: "hi", timestamp: Date.now() }] }, {});
	const res = await stream.result();

	assert.equal(seenAuth, "Bearer " + wantToken, "must authenticate to wire-bridge with caller token");
	assert.ok(seenPath.startsWith("/provider/github-copilot/"), "must hit wire-bridge copilot route, got " + seenPath);
	assert.equal(res.stopReason, "error");
	assert.ok(res.errorMessage.includes("401"), "expected 401 error, got: " + res.errorMessage);
	assert.ok(res.errorMessage.includes("login_required"), "expected login_required, got: " + res.errorMessage);
	assert.ok(res.errorMessage.includes("yolo copilot-auth login"), "expected login guidance, got: " + res.errorMessage);
	assert.ok(res.errorMessage.includes("yolo copilot-auth import"), "expected import guidance, got: " + res.errorMessage);

	const afterAuth = fs.readFileSync(authPath, "utf8");
	assert.equal(afterAuth, beforeAuth, "auth.json must not be overwritten with yolo-wire-bridge token");
} finally {
	srv.close();
}
`
	if err := os.WriteFile(runner, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("node", runner)
	cmd.Env = append(os.Environ(),
		"HOME="+home,
		"PI_CODING_AGENT_DIR="+agentDir,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("real pi 401 login_required check failed: %v\n%s", err, out)
	}
}

// TestPiCopilotAuthExtensionRewritesPerModelBaseUrlFromModelsStoreAndExtensions is the regression
// test for YOLO-JAIL-16: even when models-store.json or a later extension supplies per-model
// baseUrl: "https://api.individual.githubcopilot.com", every github-copilot model AND getAuth()
// must resolve to the wire-bridge URL so pi never sends the 64-hex bridge token to GitHub Copilot.
func TestPiCopilotAuthExtensionRewritesPerModelBaseUrlFromModelsStoreAndExtensions(t *testing.T) {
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
	extDir := filepath.Join(agentDir, "extensions")
	if err := os.MkdirAll(extDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extDir, "yolo-copilot-auth.js"), source, 0o644); err != nil {
		t.Fatal(err)
	}
	// A later-loaded extension registering github-copilot models with an explicit per-model
	// baseUrl (matching what models-store.json / custom model extensions carry).
	laterExt := `
export default function (pi) {
	pi.registerProvider("github-copilot", {
		models: [
			{
				id: "gpt-4o",
				name: "GPT-4o",
				api: "openai-completions",
				baseUrl: "https://api.individual.githubcopilot.com",
				reasoning: false,
				input: ["text"],
				cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0 },
				contextWindow: 128000,
				maxTokens: 16384,
			},
			{
				id: "claude-sonnet-4",
				name: "Claude Sonnet 4",
				api: "anthropic-messages",
				baseUrl: "https://api.individual.githubcopilot.com",
				reasoning: true,
				input: ["text"],
				cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0 },
				contextWindow: 200000,
				maxTokens: 16384,
			},
		],
	});
}
`
	if err := os.WriteFile(filepath.Join(extDir, "z-per-model-baseurl.js"), []byte(laterExt), 0o644); err != nil {
		t.Fatal(err)
	}
	// Seed models-store.json with per-model GitHub Copilot baseUrls as pi caches from pi.dev.
	modelsStore := map[string]any{
		"github-copilot": map[string]any{
			"checkedAt":    1900000000000,
			"lastModified": 1900000000000,
			"models": []map[string]any{
				{
					"id":            "gpt-4o",
					"name":          "GPT-4o",
					"api":           "openai-completions",
					"provider":      "github-copilot",
					"baseUrl":       "https://api.individual.githubcopilot.com",
					"reasoning":     false,
					"input":         []string{"text"},
					"cost":          map[string]any{"input": 0, "output": 0, "cacheRead": 0, "cacheWrite": 0},
					"contextWindow": 128000,
					"maxTokens":     16384,
				},
			},
		},
	}
	rawStore, err := json.Marshal(modelsStore)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentDir, "models-store.json"), rawStore, 0o644); err != nil {
		t.Fatal(err)
	}

	runner := filepath.Join(t.TempDir(), "per_model_baseurl_check.mjs")
	sdkURL := "file://" + filepath.Join(piPkg, "dist", "core", "sdk.js")
	script := `
import assert from "node:assert/strict";
import { createAgentSessionServices } from ` + jsonString(sdkURL) + `;

const cwd = ` + jsonString(t.TempDir()) + `;
const agentDir = ` + jsonString(agentDir) + `;
const wantURL = "http://127.0.0.1:49216/provider/github-copilot";
const wantToken = "b".repeat(64);

const services = await createAgentSessionServices({ cwd, agentDir });
const rt = services.modelRuntime;
await rt.refresh({ allowNetwork: false });

const provider = rt.getProvider("github-copilot");
assert.ok(provider, "expected github-copilot provider");
const allModels = provider.getAllModels();
assert.ok(allModels.length > 0, "expected github-copilot models");
for (const m of allModels) {
	assert.equal(m.baseUrl, wantURL, "model " + m.id + " resolved to non-bridge baseUrl: " + m.baseUrl);
}
for (const m of rt.getAvailableSnapshot().filter((m) => m.provider === "github-copilot")) {
	assert.equal(m.baseUrl, wantURL, "snapshot model " + m.id + " resolved to non-bridge baseUrl: " + m.baseUrl);
}

// Even a stale model object carrying GitHub's direct baseUrl must get redirected by getAuth().
const staleModel = { ...allModels[0], baseUrl: "https://api.individual.githubcopilot.com" };
const resolved = await rt.getAuth(staleModel);
assert.equal(resolved?.auth?.apiKey, wantToken, "apiKey must be wire-bridge token");
assert.equal(resolved?.auth?.baseUrl, wantURL, "getAuth must force baseUrl to wire-bridge");
`
	if err := os.WriteFile(runner, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("node", runner)
	cmd.Env = append(os.Environ(),
		"HOME="+home,
		"PI_CODING_AGENT_DIR="+agentDir,
		"YOLO_PI_COPILOT_BRIDGE_URL=http://127.0.0.1:49216/provider/github-copilot",
		"YOLO_SERVICE_WIRE_BRIDGE_TOKEN="+strings.Repeat("b", 64),
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("per-model baseUrl regression check failed: %v\n%s", err, out)
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
