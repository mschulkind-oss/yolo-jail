package web

import (
	"io/fs"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func read(t *testing.T, name string) string {
	t.Helper()
	b, err := fs.ReadFile(FS(), name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The page may only put request text on the screen as text nodes. A script that never uses a
// markup-parsing or navigation sink cannot turn request text into markup, a link or script.
func TestAppJSUsesNoMarkupOrNavigationSink(t *testing.T) {
	js := read(t, "app.js")
	for _, bad := range []string{
		"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "eval(", "new Function", "Function(",
		"setAttribute", ".href", ".src", ".style", "srcdoc", "createContextualFragment", "DOMParser",
		"document.cookie", "localStorage", "WebSocket", "EventSource", "XMLHttpRequest", "importScripts",
		"window.open", "location.assign", "location.replace", "location.href", "postMessage",
	} {
		if strings.Contains(js, bad) {
			t.Errorf("app.js contains %q", bad)
		}
	}
	for _, want := range []string{"textContent", "sessionStorage", "Authorization", "replaceState", "visibilitychange", "getReader"} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js lacks %q", want)
		}
	}
}

func TestAppJSClearsTheFragmentBeforeTheExchange(t *testing.T) {
	js := read(t, "app.js")
	rs := strings.Index(js, "history.replaceState(null, '', '/')")
	ex := strings.Index(js, "fetch('/api/session'")
	if rs < 0 || ex < 0 || rs > ex {
		t.Fatalf("replaceState at %d must come before the exchange at %d", rs, ex)
	}
	if dc := strings.Index(js, "decodeURIComponent"); dc < rs {
		t.Fatalf("decodeURIComponent at %d runs before replaceState at %d", dc, rs)
	}
	if !strings.Contains(js, "catch (e) {\n        showLinkDead();") {
		t.Fatal("a malformed fragment must show the link-expired message")
	}
	if !strings.Contains(js, "This link was used or expired: press Enter in the queue's terminal for a new one.") {
		t.Fatal("the link-expired message of the trust-boundary doc is missing")
	}
}

// Request-derived strings must reach the DOM only through textContent: every createElement
// class argument must be a literal, never a variable.
func TestClassNamesAreLiteralsOnly(t *testing.T) {
	js := read(t, "app.js")
	for _, m := range regexp.MustCompile(`\bel\('[a-z0-9]+',\s*([^,)]+)`).FindAllStringSubmatch(js, -1) {
		arg := strings.TrimSpace(m[1])
		if !strings.HasPrefix(arg, "'") {
			t.Errorf("el() class argument is not a literal: %q", arg)
		}
	}
	if regexp.MustCompile(`className\s*=\s*[^;]*[+]`).MatchString(js) {
		t.Error("a className is built by concatenation")
	}
}

func TestPageFilesLoadNothingFromElsewhere(t *testing.T) {
	html := read(t, "index.html")
	if regexp.MustCompile(`(?i)(src|href)\s*=\s*"(https?:)?//`).MatchString(html) {
		t.Fatal("index.html loads a remote resource")
	}
	css := read(t, "app.css")
	if strings.Contains(css, "url(") || strings.Contains(css, "@import") {
		t.Fatal("app.css loads a resource")
	}
}

func TestAppJSIsValidJavaScript(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	p, _ := filepath.Abs("app.js")
	if out, err := exec.Command(node, "--check", p).CombinedOutput(); err != nil {
		t.Fatalf("node --check: %v\n%s", err, out)
	}
}

// The race alarm ends every session and makes no new link (the person presses Enter once the cause
// is found), so the page must not tell them a new link is waiting.
func TestTheRaceMessageSendsThePersonToEnterNotToANewLink(t *testing.T) {
	m := regexp.MustCompile(`var LINK_RACE = "([^"]*)"`).FindStringSubmatch(read(t, "app.js"))
	if m == nil {
		t.Fatal("app.js has no LINK_RACE message")
	}
	if strings.Contains(m[1], "new link:") || strings.Contains(m[1], "has a new link") {
		t.Errorf("LINK_RACE promises a link the alarm never makes: %q", m[1])
	}
	if !strings.Contains(m[1], "press Enter") {
		t.Errorf("LINK_RACE does not say how to get a new link: %q", m[1])
	}
}

// History's last-seen requests (docs/reference/request-history-and-privacy.md, RH-D6,
// "Other display rules") are drawn by the same
// card as pending ones, so they take the same per-value masking, and under their own reveal
// keys, so a Show on a pending value never reveals the same value in history.
func TestHistoryRequestsUseThePendingCardAndTheirOwnRevealKeys(t *testing.T) {
	js := read(t, "app.js")
	for _, want := range []string{"requestCard(e.request, true)", "requestCard(p, false)", "argvList((past ? 'h:' : 'p:') + p.id, p.argv)"} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js lacks %q", want)
		}
	}
	if strings.Contains(js, "pendingCard(") {
		t.Error("a second card function would let pending and history masking drift apart")
	}
}

// An elicitation card previews the form with disabled real controls and never builds a control
// or a link out of the caller's words (docs/design/generic-mcp-elicitation.md §3.4).
func TestElicitationCardIsReadOnlyAndMakesNoLinkOrPasswordField(t *testing.T) {
	js := read(t, "app.js")
	for _, bad := range []string{"password", "'a'", "\"a\"", "<a", "type = 'submit'", "'form'", "'textarea'", "api/elicit"} {
		if strings.Contains(js, bad) && !(bad == "password" && strings.Contains(js, "passwords, tokens, or secrets")) {
			t.Errorf("app.js contains %q", bad)
		}
	}
	if strings.Count(js, "fetch(") != 3 { // the session exchange, the stream, and the one decision POST
		t.Errorf("app.js fetches %d times; a card must add no request beyond the decision POST", strings.Count(js, "fetch("))
	}
	// Every typed control is created disabled.
	if n, d := strings.Count(js, "ctl.disabled = true"), strings.Count(js, "cb.disabled = true"); n < 4 || d < 1 {
		t.Errorf("controls not all disabled: ctl %d, cb %d", n, d)
	}
	for _, want := range []string{"ctl.type = 'text'", "ctl.type = 'number'", "ctl.type = 'checkbox'", "el('select')", "el('fieldset'", "navigator.clipboard.writeText",
		"Host Capability Grant", "External MCP Prompt", "In-Jail Client Prompt", "'yolo approve ' + p.id", "Do not enter passwords, tokens, or secrets"} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js lacks %q", want)
		}
	}
	if !strings.Contains(js, "if (p.elicitation) { return elicitationCard(p, past); }") {
		t.Error("pending and history cards must both route an elicitation to its own card")
	}
}
