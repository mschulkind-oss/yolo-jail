package approvalnotify

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
)

func asElicitation(r *brokerstore.RequestView, provenance string) {
	r.Kind, r.Provenance, r.OriginLabel = brokerstore.KindElicitationForm, provenance, "docs-server"
	if provenance == brokerstore.ProvenanceJailClient {
		r.OriginLabel = "in-jail client"
	}
	r.ElicitMessage = "Create the <b>page</b>?\x1b[2J"
	r.Headline, r.Description = "External prompt (docs-server)", "External prompt (docs-server)\nmessage: x"
	r.Set = ""
}

func TestElicitationToastIsDistinctAndOffersNoAccept(t *testing.T) {
	for _, tc := range []struct{ provenance, summary string }{
		{brokerstore.ProvenanceMCPProxy, "yolo: External prompt (docs-server)"},
		{brokerstore.ProvenanceJailClient, "yolo: In-jail prompt (/w)"},
	} {
		f := newNotifierFixture(t)
		asElicitation(f.event.Request, tc.provenance)
		f.start()
		f.signal(":1.7", "ActionInvoked", uint32(41), "once") // a host-grant key is not offered
		f.signal(":1.7", "ActionInvoked", uint32(41), "accept")
		f.signal(":1.7", "ActionInvoked", uint32(41), "decline")
		f.waitDone()
		n := f.bus.notifications[0]
		if n.Summary != tc.summary || strings.Contains(n.Summary, "Approval request") {
			t.Errorf("summary %q", n.Summary)
		}
		if !reflect.DeepEqual(n.Actions, []string{"open", "Open in approval UI", "decline", "Decline"}) {
			t.Errorf("actions %v", n.Actions)
		}
		for _, bad := range []string{"Allow", "Accept", "Deny"} {
			if strings.Contains(strings.Join(n.Actions, "|"), bad) {
				t.Errorf("action %q offered", bad)
			}
		}
		for _, want := range []string{"Not a yolo permission", "yolo approve " + f.event.Request.ID, "Their message:", "&lt;b&gt;page"} {
			if !strings.Contains(n.Body, want) {
				t.Errorf("body lacks %q: %q", want, n.Body)
			}
		}
		if strings.Contains(n.Body, "\x1b") {
			t.Errorf("escape in body %q", n.Body)
		}
		f.assertDecisions([][]string{{"approve", f.event.Request.ID, "--decline"}})
	}
}

func TestElicitationOpenAndDismissAnswerNothing(t *testing.T) {
	f := newNotifierFixture(t)
	asElicitation(f.event.Request, brokerstore.ProvenanceMCPProxy)
	f.start()
	f.signal(":1.7", "NotificationClosed", uint32(41), uint32(2)) // dismissed: not a decline
	f.signal(":1.7", "ActionInvoked", uint32(41), "open")
	f.waitDone()
	f.assertDecisions(nil)
}

func TestHostGrantToastIsUnchangedByElicitationSupport(t *testing.T) {
	f := newNotifierFixture(t)
	f.start()
	f.signal(":1.7", "ActionInvoked", uint32(41), "decline") // not a host-grant key
	f.signal(":1.7", "ActionInvoked", uint32(41), "once")
	f.waitDone()
	if n := f.bus.notifications[0]; n.Summary != "yolo: headline" || len(n.Actions) != 6 {
		t.Errorf("host grant toast changed: %+v", n)
	}
	f.assertDecisions([][]string{{"approve", f.event.Request.ID}})
}

func TestDarwinElicitationOffersOpenAndDeclineOnly(t *testing.T) {
	for _, tc := range []struct {
		name, output string
		want         []string
	}{
		{"decline", "Decline", []string{"approve", "r-0123456789abcdef0123456789abcdef", "--decline"}},
		{"open", "Open in approval UI", nil},
		{"closed", "@CLOSED", nil},
		{"host grant label", "Allow once: this request only", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ev := darwinTestEvent(t)
			asElicitation(ev.Request, brokerstore.ProvenanceMCPProxy)
			logFile := filepath.Join(t.TempDir(), "invocations.log")
			bin := writeFakeTerminalNotifier(t, fakeTNConfig{version: "3.1.0", logFile: logFile, outcomes: []fakeTNOutcome{{stdout: tc.output, rc: 0}, {stdout: tc.output, rc: 0}}})
			var got []string
			var calls atomic.Int32
			err := RunDarwin(context.Background(), ev, DarwinDependencies{Bin: "/fake/yolo", BrokerDir: t.TempDir(),
				LookPath: func(string) (string, error) { return bin, nil },
				Decide: func(_ context.Context, _ string, args []string) (int, string, error) {
					calls.Add(1)
					got = append([]string(nil), args...)
					return 0, "", nil
				},
				Now: func() time.Time { return ev.Request.Expires.Add(-time.Hour) }})
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("decide args %v, want %v", got, tc.want)
			}
			inv, _ := os.ReadFile(logFile)
			line := string(inv)
			for _, want := range []string{"External prompt (docs-server)", "[-action] [Open in approval UI]", "[-action] [Decline]", "Not a yolo permission"} {
				if !strings.Contains(line, want) {
					t.Errorf("invocation lacks %q: %s", want, line)
				}
			}
			for _, bad := range []string{"Allow once", "Allow 15", "[-action] [Deny]", "Accept"} {
				if strings.Contains(line, bad) {
					t.Errorf("invocation offers %q: %s", bad, line)
				}
			}
		})
	}
}

func asURLElicitation(r *brokerstore.RequestView, provenance string) {
	asElicitation(r, provenance)
	r.Kind, r.FormSchema, r.ElicitURL = brokerstore.KindElicitationURL, nil, "https://example.com/login"
}

func TestURLElicitationToastIsDistinctAndOffersNoAccept(t *testing.T) {
	for _, tc := range []struct{ provenance, summary string }{
		{brokerstore.ProvenanceMCPProxy, "yolo: External prompt (docs-server)"},
		{brokerstore.ProvenanceJailClient, "yolo: In-jail prompt (/w)"},
	} {
		f := newNotifierFixture(t)
		asURLElicitation(f.event.Request, tc.provenance)
		f.start()
		f.signal(":1.7", "ActionInvoked", uint32(41), "accept") // a link prompt has no accept
		f.signal(":1.7", "ActionInvoked", uint32(41), "decline")
		f.waitDone()
		n := f.bus.notifications[0]
		if n.Summary != tc.summary {
			t.Errorf("summary %q", n.Summary)
		}
		if !reflect.DeepEqual(n.Actions, []string{"open", "Open in approval UI", "decline", "Decline"}) {
			t.Errorf("actions %v", n.Actions)
		}
		for _, bad := range []string{"Allow", "Accept", "Deny"} {
			if strings.Contains(strings.Join(n.Actions, "|"), bad) {
				t.Errorf("action %q offered", bad)
			}
		}
		for _, want := range []string{"Not a yolo permission", "Open the link", "yolo approve " + f.event.Request.ID} {
			if !strings.Contains(n.Body, want) {
				t.Errorf("body lacks %q: %q", want, n.Body)
			}
		}
		f.assertDecisions([][]string{{"approve", f.event.Request.ID, "--decline"}})
	}
}

func TestDarwinURLElicitationOffersOpenAndDeclineOnly(t *testing.T) {
	ev := darwinTestEvent(t)
	asURLElicitation(ev.Request, brokerstore.ProvenanceJailClient)
	logFile := filepath.Join(t.TempDir(), "invocations.log")
	bin := writeFakeTerminalNotifier(t, fakeTNConfig{version: "3.1.0", logFile: logFile, outcomes: []fakeTNOutcome{{stdout: "Open in approval UI", rc: 0}}})
	var calls atomic.Int32
	err := RunDarwin(context.Background(), ev, DarwinDependencies{Bin: "/fake/yolo", BrokerDir: t.TempDir(),
		LookPath: func(string) (string, error) { return bin, nil },
		Decide: func(_ context.Context, _ string, _ []string) (int, string, error) {
			calls.Add(1)
			return 0, "", nil
		},
		Now: func() time.Time { return ev.Request.Expires.Add(-time.Hour) }})
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 0 {
		t.Errorf("open answered the link prompt %d times", calls.Load())
	}
	inv, _ := os.ReadFile(logFile)
	line := string(inv)
	for _, want := range []string{"In-jail prompt (/workspace/app)", "[-action] [Open in approval UI]", "[-action] [Decline]", "Not a yolo permission"} {
		if !strings.Contains(line, want) {
			t.Errorf("invocation lacks %q: %s", want, line)
		}
	}
	for _, bad := range []string{"Allow once", "Allow 15", "[-action] [Deny]", "Accept"} {
		if strings.Contains(line, bad) {
			t.Errorf("invocation offers %q: %s", bad, line)
		}
	}
}

// vendorNames is the zero-vendor rule's shared 15-name list (see brokerstore's elicitschema_test.go).
var vendorNames = []string{"github", "gitlab", "slack", "jira", "atlassian", "linear", "notion", "google", "openai", "anthropic", "claude", "stripe", "salesforce", "figma", "sentry"}

func TestElicitationSourceNamesNoVendor(t *testing.T) {
	for _, file := range []string{"notifier.go", "terminalnotifier.go"} {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		low := strings.ToLower(withoutImports(string(b)))
		for _, v := range vendorNames {
			if strings.Contains(low, v) {
				t.Errorf("%s names %q", file, v)
			}
		}
	}
}

// withoutImports drops quoted import paths, which name this module's host, not a service.
func withoutImports(src string) string {
	var keep []string
	for _, l := range strings.Split(src, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(l), `"github.com/`) {
			keep = append(keep, l)
		}
	}
	return strings.Join(keep, "\n")
}
