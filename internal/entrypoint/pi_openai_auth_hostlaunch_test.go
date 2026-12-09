package entrypoint

// pi_openai_auth_hostlaunch_test.go pins the message fix of docs/reference/host-agent-environment.md
// (item 3 of the measured host pi findings): when pi's delivered OpenAI extension cannot reach yolo's shared login because
// no route is set and it runs OUTSIDE a jail — pi started directly or from an IDE on the host —
// the error tells the user to launch pi through `yolo host -- pi`. Before, it said only
// "openai-auth-client: YOLO_SERVICE_OPENAI_AUTH_BROKER_ENDPOINT is not set", naming a jail's
// variable to someone who has no jail.
//
// The client the extension runs is the REAL one: the `yolo` on the harness's PATH re-executes
// this test binary as `yolo internal openai-auth-client`, which calls openauthclient.Run with
// the extension's own environment. So each case is the real client's routing and the real
// failure text, and the extension's rewrite is checked against what it actually meets. No case
// can reach a broker: none sets an endpoint, and the one host-socket case names a path that
// does not exist.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/openauthclient"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

const openAIClientHelperEnv = "YOLO_TEST_OPENAI_AUTH_CLIENT_HELPER"

// TestPiOpenAIAuthClientHelper is not a test: it is `yolo internal openai-auth-client` for the
// harness below, run when this binary is re-executed with the helper variable set.
func TestPiOpenAIAuthClientHelper(t *testing.T) {
	if os.Getenv(openAIClientHelperEnv) != "1" {
		t.Skip("helper process for the pi OpenAI extension's host-launch tests")
	}
	args := os.Args
	for i, a := range args {
		if a == "--" {
			args = args[i+1:]
			break
		}
	}
	if len(args) < 2 || args[0] != "internal" || args[1] != "openai-auth-client" {
		fmt.Fprintf(os.Stderr, "helper: unexpected argv %q\n", args)
		os.Exit(2)
	}
	os.Exit(openauthclient.Run(args[2:], os.Getenv, os.Stdout, os.Stderr))
}

// hostLaunchCase runs the shipped extension's login and refresh under env, and, when the
// registration is the host route's native provider, its key method's resolve, and returns each
// call's error message, or fails if any call succeeded.
type hostLaunchCase struct {
	// jailHome creates ~/.yolo/bin in the fixture home, the jail witness that survives a
	// scrubbed environment.
	jailHome bool
	// noYolo leaves `yolo` off PATH entirely — a direct launch on a host without it there.
	noYolo bool
	// builtin installs pi's built-in openai-codex provider (piBuiltinProvidersStubJS), which the
	// extension registers natively where the host socket is set.
	builtin bool
	env     []string
}

// piAuthFailures is each failed call's message, by call: login, refresh and, on the host
// route's native provider, resolve.
type piAuthFailures struct {
	Native   bool              `json:"native"`
	Messages map[string]string `json:"messages"`
}

func runPiAuthFailure(t *testing.T, c hostLaunchCase) piAuthFailures {
	t.Helper()
	f := newPiExtensionFixture(t)
	if c.builtin {
		f.builtinStub(t)
	}
	if c.jailHome {
		if err := os.MkdirAll(filepath.Join(f.home, ".yolo", "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	bin := t.TempDir()
	if !c.noYolo {
		self, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		script := "#!/bin/sh\nexec \"$YOLO_TEST_SELF\" -test.run='^TestPiOpenAIAuthClientHelper$' -- \"$@\"\n"
		if err := os.WriteFile(filepath.Join(bin, "yolo"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		c.env = append(c.env, "YOLO_TEST_SELF="+self, openAIClientHelperEnv+"=1")
	}
	harness := piRegistrationViewJS + `
import extension from "./extension.mjs";
let view;
await extension({ registerProvider(...args) { view = registrationView(args); } });
const signal = new AbortController().signal;
const calls = [["login", () => view.login({})], ["refresh", () => view.refresh({ refresh: "yolo-broker:1" }, signal)]];
if (view.native) calls.push(["resolve", () => view.provider.auth.apiKey.resolve({ ctx: {}, signal })]);
const messages = {};
for (const [name, call] of calls) {
	try { await call(); messages[name] = "SUCCEEDED"; } catch (error) { messages[name] = error.message; }
}
console.log(JSON.stringify({ native: view.native, messages }));
`
	if err := os.WriteFile(filepath.Join(f.dir, "harness.mjs"), []byte(harness), 0o644); err != nil {
		t.Fatal(err)
	}
	node := requireNode(t, "the host-launched pi openai-auth extension")
	cmd := exec.Command(node, "harness.mjs")
	cmd.Dir = f.dir
	// A CLEAN environment, never os.Environ(): a developer's jail carries YOLO_VERSION and
	// perhaps a live broker endpoint, and either would decide the case being tested.
	cmd.Env = testtmp.ChildEnv(append([]string{"HOME=" + f.home, "PATH=" + bin}, c.env...))
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("running the extension harness: %v\n%s", err, out)
	}
	var got piAuthFailures
	if err := json.Unmarshal(bytes.TrimSpace(out), &got); err != nil {
		t.Fatalf("decoding the harness output %q: %v", out, err)
	}
	for name, msg := range got.Messages {
		if msg == "SUCCEEDED" {
			t.Fatalf("%s with no route to the broker succeeded: %+v", name, got)
		}
	}
	return got
}

// requireEach reports each call whose message check finds a problem in.
func requireEach(t *testing.T, got piAuthFailures, check func(msg string) string) {
	t.Helper()
	for name, msg := range got.Messages {
		if problem := check(msg); problem != "" {
			t.Errorf("%s: %s\nmessage: %s", name, problem, msg)
		}
	}
}

// A DIRECT OR IDE LAUNCH ON THE HOST: no route, no jail. The message names the launch that
// works, whether or not yolo is on PATH.
func TestPiOpenAIAuthOutsideAJailSaysToLaunchThroughYoloHost(t *testing.T) {
	for name, c := range map[string]hostLaunchCase{
		"yolo on PATH":     {},
		"yolo not on PATH": {noYolo: true},
	} {
		t.Run(name, func(t *testing.T) {
			requireEach(t, runPiAuthFailure(t, c), func(msg string) string {
				if !strings.Contains(msg, "`yolo host -- pi`") {
					return "does not say to launch pi through `yolo host -- pi`"
				}
				return ""
			})
		})
	}
}

// INSIDE A JAIL the advice would be wrong — there is no `yolo host` to launch through — so the
// client's own message stands, naming the jail's variable. Both witnesses count, the second
// for an environment scrubbed of YOLO_VERSION.
func TestPiOpenAIAuthInsideAJailKeepsTheClientsMessage(t *testing.T) {
	for name, c := range map[string]hostLaunchCase{
		"YOLO_VERSION set":      {env: []string{"YOLO_VERSION=0.10.0"}},
		"a jail home, scrubbed": {jailHome: true},
	} {
		t.Run(name, func(t *testing.T) {
			requireEach(t, runPiAuthFailure(t, c), func(msg string) string {
				if strings.Contains(msg, "yolo host") {
					return "tells a jail to launch through `yolo host`"
				}
				if !strings.Contains(msg, openauthclient.EndpointEnv) {
					return "lost the client's own message naming " + openauthclient.EndpointEnv
				}
				return ""
			})
		})
	}
}

// A `yolo host --` LAUNCH WITHOUT THE SOCKET (e.g. `yolo host -p zai -- pi`): YOLO_USE_PROFILES
// is set and no jail witness is present. brokerFailure must not claim pi was not started through
// `yolo host`; it explains that this `yolo host` launch did not expose yolo's shared OpenAI login,
// names launching with a profile that selects `openai-codex`, and keeps the client's detail in
// parentheses.
func TestPiOpenAIAuthYoloHostWithoutSocketAdvisesProfile(t *testing.T) {
	got := runPiAuthFailure(t, hostLaunchCase{
		env: []string{UseProfilesWireEnv + `={"pi":"zai"}`},
	})
	requireEach(t, got, func(msg string) string {
		if strings.Contains(msg, "not started through") {
			return "falsely claims pi was not started through `yolo host`"
		}
		if !strings.Contains(msg, "this `yolo host` launch") || !strings.Contains(msg, "openai-codex") {
			return "does not state that this `yolo host` launch did not expose yolo's shared OpenAI login or name an `openai-codex` profile"
		}
		if !strings.Contains(msg, "("+openauthclient.EndpointEnv+" is not set)") && !strings.Contains(msg, openauthclient.EndpointEnv) {
			return "lost the client's detail in parentheses"
		}
		return ""
	})
}

// THE EXTENSION NAMES THE CLIENT'S TWO ROUTE VARIABLES AND THE HOST-LAUNCH WITNESS, spelled as
// Go spells them: it is JavaScript, so it cannot import the constants, and a renamed variable
// would otherwise leave it testing for a route or witness that no launch sets any more.
func TestPiOpenAIAuthExtensionSpellsTheClientsRouteVariables(t *testing.T) {
	source, err := os.ReadFile(movedShippedFile(t, shippedPiPack(t), ".pi/agent/extensions/yolo-openai-auth.js"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(WireTables(), UseProfilesWireEnv) {
		t.Fatalf("WireTables() = %v, expected %s", WireTables(), UseProfilesWireEnv)
	}
	for _, name := range []string{openauthclient.EndpointEnv, openauthclient.HostSocketEnv, UseProfilesWireEnv} {
		if !strings.Contains(string(source), `"`+name+`"`) {
			t.Errorf("yolo-openai-auth.js does not spell %s, the variable Go sets", name)
		}
	}
}

// A `yolo host --` LAUNCH has a route, so a failure there is something else — here, a broker
// socket that is not there — and the message is the client's, with no launch advice. On both
// registrations the host socket can meet: the ProviderConfig of a pi that exports no built-in,
// and the native provider, whose key method resolves the request's token through the same
// client and so must keep its words too.
func TestPiOpenAIAuthWithAHostRouteKeepsTheClientsMessage(t *testing.T) {
	for name, builtin := range map[string]bool{"a pi with no built-in to register natively": false,
		"the native provider": true} {
		t.Run(name, func(t *testing.T) {
			socket := filepath.Join(t.TempDir(), "absent.sock")
			got := runPiAuthFailure(t, hostLaunchCase{builtin: builtin,
				env: []string{openauthclient.HostSocketEnv + "=" + socket}})
			if got.Native != builtin {
				t.Fatalf("native = %v, want %v", got.Native, builtin)
			}
			if _, resolved := got.Messages["resolve"]; resolved != builtin {
				t.Fatalf("calls = %v: the native provider's resolve must be among them, and only there", got.Messages)
			}
			requireEach(t, got, func(msg string) string {
				if strings.Contains(msg, "yolo host --") {
					return "gives launch advice to a launch that already went through `yolo host`"
				}
				if !strings.Contains(msg, "host OpenAI credential service") {
					return "does not carry the client's own failure"
				}
				return ""
			})
		})
	}
}
