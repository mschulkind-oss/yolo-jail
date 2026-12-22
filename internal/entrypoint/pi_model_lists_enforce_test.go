package entrypoint

// pi_model_lists_enforce_test.go pins ML-D18 (docs/design/model-lists-and-pickers.md): an enforced
// list whose models span more than one pi api (github-copilot's claude-sol on anthropic-messages
// and gpt-6.1-sol on openai-responses) is refused by the provider pi composes, not by a
// registration's streamSimple, which pi cannot give two apis. The shipped extension wraps
// ModelRuntime.composeProvider; a stand-in runtime with a composeProvider that dispatches each
// model to its api's stream, as pi's composeModelProvider does, stands in for pi, so no pi process
// starts.

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// piComposingRuntimeStub stands in for ModelRuntime with the two methods the wrapper touches: a
// registration lays its keys over the last, and composeProvider builds the provider whose
// streams dispatch by each model's api, stamped from a catalog the stand-in knows.
const piComposingRuntimeStub = `
const catalogApi = { "claude-sol": "anthropic-messages", "gpt-6.1-sol": "openai-responses" };
export class ModelRuntime {
	constructor() { this.providers = new Map(); }
	registerProvider(id, config) {
		const effective = { ...this.providers.get(id) };
		for (const [key, value] of Object.entries(config)) if (value !== undefined) effective[key] = value;
		this.providers.set(id, effective);
	}
	getRegisteredProviderConfig(id) { return this.providers.get(id); }
	composeProvider(id) {
		const cfg = this.providers.get(id);
		if (!cfg) return undefined;
		const models = (cfg.models ?? []).map((m) => ({ ...m, api: m.api ?? catalogApi[m.id], provider: id }));
		return {
			id,
			getModels: () => models,
			streamSimple: (model) => "pi-stream:" + model.api + ":" + model.id,
		};
	}
}
`

// piComposingHarness loads the shipped extension $LOADS times, applies the registrations to one
// runtime, fires session_start, then streams github-copilot's composed provider with every model
// the list registered and with an id it does not hold.
const piComposingHarness = `
import extension from "./extension.mjs";
import { ModelRuntime } from "@earendil-works/pi-coding-agent";
const runtime = new ModelRuntime();
const ours = [], handlers = [], warnings = [];
for (let i = 0; i < Number(process.env.LOADS || "1"); i++) {
	await extension({
		registerProvider(name, config) { ours.push([name, config]); },
		on(event, handler) { if (event === "session_start") handlers.push(handler); },
	});
}
for (const [name, config] of ours) runtime.registerProvider(name, config);
for (const h of handlers) h({}, { hasUI: true, ui: { notify: (message) => warnings.push(message) } });
const composed = runtime.composeProvider("github-copilot");
const attempt = (model) => {
	try {
		return { returned: String(composed.streamSimple(model, { messages: [] }, {})) };
	} catch (e) {
		return { error: e.message };
	}
};
const models = composed.getModels();
console.log(JSON.stringify({
	keys: Object.keys(runtime.getRegisteredProviderConfig("github-copilot")).sort(),
	ids: models.map((m) => m.id),
	listed: Object.fromEntries(models.map((m) => [m.id, attempt(m)])),
	unlisted: attempt({ id: "not-on-the-list", api: "openai-responses", provider: "github-copilot" }),
	warnings,
}));
`

type piComposingRun struct {
	Keys     []string                   `json:"keys"`
	IDs      []string                   `json:"ids"`
	Listed   map[string]piStreamAttempt `json:"listed"`
	Unlisted piStreamAttempt            `json:"unlisted"`
	Warnings []string                   `json:"warnings"`
}

// runPiComposing runs the SHIPPED yolo-model-lists.js through piComposingHarness, with lists at
// the pi/model-lists surface's path and yolo's extension loaded loads times.
func runPiComposing(t *testing.T, lists string, loads string) piComposingRun {
	t.Helper()
	return runPiComposingWith(t, lists, loads, piCompatStub)
}

// runPiComposingWith is runPiComposing with pi's api registry given by compat, so a test can
// leave a list's api with no stream the extension can delegate to.
func runPiComposingWith(t *testing.T, lists string, loads string, compat string) piComposingRun {
	t.Helper()
	p := shippedPiPack(t)
	source, err := os.ReadFile(movedShippedFile(t, p, ".pi/agent/extensions/yolo-model-lists.js"))
	if err != nil {
		t.Fatal(err)
	}
	dir, home := t.TempDir(), t.TempDir()
	dest := filepath.Join(home, filepath.FromSlash(piModelListsRel(t)))
	ai := filepath.Join(dir, "node_modules", "@earendil-works", "pi-ai")
	agent := filepath.Join(dir, "node_modules", "@earendil-works", "pi-coding-agent")
	for _, d := range []string{filepath.Dir(dest), ai, agent} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for path, body := range map[string]string{
		filepath.Join(dir, "extension.mjs"): string(source),
		filepath.Join(dir, "harness.mjs"):   piComposingHarness,
		dest:                                lists,
		filepath.Join(ai, "package.json"): `{"name":"@earendil-works/pi-ai","type":"module",` +
			`"exports":{"./providers/all":"./all.js","./compat":"./compat.js"}}`,
		filepath.Join(ai, "all.js"):          piCopilotCatalogStub,
		filepath.Join(ai, "compat.js"):       compat,
		filepath.Join(agent, "package.json"): `{"name":"@earendil-works/pi-coding-agent","type":"module","exports":{".":"./index.js"}}`,
		filepath.Join(agent, "index.js"):     piComposingRuntimeStub,
	} {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(requireNode(t, "the pi model-lists extension"), "harness.mjs")
	cmd.Dir = dir
	cmd.Env = append(environWithout("PI_CODING_AGENT_DIR"), "HOME="+home, "LOADS="+loads)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("running the shipped extension: %v\n%s", err, out)
	}
	var run piComposingRun
	if err := json.Unmarshal(out, &run); err != nil {
		t.Fatalf("decoding %s: %v", out, err)
	}
	return run
}

// AN ENFORCED MULTI-API LIST IS REFUSED BY THE COMPOSED PROVIDER (ML-D18): an id outside the
// list gets the same refusal a single-api provider gives, a listed model reaches pi's own stream
// for its api with the registration carrying no api or streamSimple of its own, and the switch
// off keeps every stream open. With no earlier registration nothing is said, in either load.
func TestPiEnforcedMultiAPIListIsRefusedByTheComposedProvider(t *testing.T) {
	lists := `{"providers":{"github-copilot":{"models":[{"id":"claude-sol"},{"id":"gpt-6.1-sol"}],"enforce":true}}}`
	for _, loads := range []string{"1", "2"} {
		run := runPiComposing(t, lists, loads)
		if want := []string{"models"}; !reflect.DeepEqual(run.Keys, []string{"models"}) {
			t.Errorf("loads=%s: registration keys = %v, want %v: a two-api list names no api or streamSimple",
				loads, run.Keys, want)
		}
		if want := []string{"claude-sol", "gpt-6.1-sol"}; !reflect.DeepEqual(run.IDs, want) {
			t.Errorf("loads=%s: registered ids = %v, want %v", loads, run.IDs, want)
		}
		if got := run.Listed["claude-sol"].Returned; got != "pi-stream:anthropic-messages:claude-sol" {
			t.Errorf("loads=%s: claude-sol got %+v, want pi's own anthropic-messages stream", loads, run.Listed["claude-sol"])
		}
		if got := run.Listed["gpt-6.1-sol"].Returned; got != "pi-stream:openai-responses:gpt-6.1-sol" {
			t.Errorf("loads=%s: gpt-6.1-sol got %+v, want pi's own openai-responses stream", loads, run.Listed["gpt-6.1-sol"])
		}
		for _, want := range []string{`"github-copilot/not-on-the-list"`, "not on yolo's model list", "claude-sol, gpt-6.1-sol",
			`"enforce_models": false`} {
			if !strings.Contains(run.Unlisted.Error, want) {
				t.Errorf("loads=%s: an unlisted model's refusal = %q, want it to say %s", loads, run.Unlisted.Error, want)
			}
		}
		if len(run.Warnings) != 0 {
			t.Errorf("loads=%s: warnings = %v, want none: pi can refuse this list", loads, run.Warnings)
		}
	}
}

// WITH THE SWITCH OFF a multi-API list refuses nothing: the composed provider streams every model
// pi would have, as before the enforcement wrapper.
func TestPiOpenMultiAPIListRefusesNothing(t *testing.T) {
	lists := `{"providers":{"github-copilot":{"models":[{"id":"claude-sol"},{"id":"gpt-6.1-sol"}],"enforce":false}}}`
	run := runPiComposing(t, lists, "1")
	if run.Unlisted.Error != "" || run.Unlisted.Returned != "pi-stream:openai-responses:not-on-the-list" {
		t.Errorf("an id outside an open list got %+v, want pi's own stream", run.Unlisted)
	}
}

// AN ENFORCED LIST WITH NO SINGLE-API DELEGATE IS REFUSED BY THE COMPOSED PROVIDER (ML-D18): a
// list whose api is one pi's built-in provider and api registry both lack has no stream to
// register, though it is one api, so the composed provider refuses an unlisted id and streams a
// listed one, as it does for a multi-api list, rather than falling back to the menu alone.
func TestPiEnforcedListWithoutADelegateIsRefusedByTheComposedProvider(t *testing.T) {
	lists := `{"providers":{"github-copilot":{"models":[{"id":"claude-sol"}],"enforce":true,"api":"unknown-api"}}}`
	noRegistry := `export function getApiProvider() { return undefined; }`
	run := runPiComposingWith(t, lists, "1", noRegistry)
	if !reflect.DeepEqual(run.Keys, []string{"models"}) {
		t.Errorf("registration keys = %v, want [models]: no delegate means no streamSimple of yolo's", run.Keys)
	}
	if got := run.Listed["claude-sol"].Returned; got != "pi-stream:anthropic-messages:claude-sol" {
		t.Errorf("claude-sol got %+v, want pi's own stream", run.Listed["claude-sol"])
	}
	if !strings.Contains(run.Unlisted.Error, `"github-copilot/not-on-the-list"`) {
		t.Errorf("an unlisted model's refusal = %+v, want yolo's refusal", run.Unlisted)
	}
	if len(run.Warnings) != 0 {
		t.Errorf("warnings = %v, want none: pi can refuse this list", run.Warnings)
	}
}
