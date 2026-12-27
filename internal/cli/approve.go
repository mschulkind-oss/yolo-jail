package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/mschulkind-oss/yolo-jail/internal/approvalqueue"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/ghbroker"
	"github.com/mschulkind-oss/yolo-jail/internal/gitbroker"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
)

const approveUsage = `Usage: yolo approve [request] [--for <duration> | --deny [--note <text>]]
       yolo approve <prompt> [--accept-json <json> | --decline | --cancel]
       yolo approve --revoke <grant|w-entry|c-entry|all> [--workspace <path>]
       yolo approve --json [--ended]
       yolo approve --watch [--json]
       yolo approve --pick [--jail <id> | --pane <herdr pane id>]
       yolo approve --web [--listen 127.0.0.1:<port>] [--reconcile <duration>] [--assets <dir>] [--no-open] [--ended]

Run on the host. When an agent in a jail asks to do something that needs your
approval, such as pushing a branch or commenting on a PR, it files a request.
This command lists those requests and answers them.

With no flags, ` + "`yolo approve <id>`" + ` allows that exact command once, within 15
minutes. --for <duration> allows it for that long instead. yolo never allows
more than your policy permits. --for allows the whole request, within that
policy and its limit on uses. --deny refuses the request. --note adds a message for the agent, and it only works with --deny. The message
is limited to 500 characters. yolo shows it as feedback and never runs it or
treats it as a grant. Use --note=<text> when the message starts with a dash, for
example yolo approve r-<id> --deny --note=--json.

For a GitHub write, --for <duration> allows that kind of write on its resource
for that long, up to 12 hours. The resource is the PR, the issue, PR or issue
creation, or the repository's other writes. A PR or issue that the agent creates
under a create-pr or create-issue grant, or that you allow with --for or once,
joins the workspace's working set. Later writes to it run unasked until the PR
is merged or you revoke the entry.

A git push request lists each ref it would change, from the old id to the new id.
It marks a ref "needs approval" when no grant or working-set entry covers it.
Then it lists each push option it sends. Allowing once covers that exact push,
every ref and option of it, one time, and a new branch it creates joins the
working set. For a git push, --for <duration> allows every push to the refs that
needed approval for that long, up to 24 hours.

For a branch the agent pushes again, the lasting way is the project's own. The
agent runs ` + "`yolo request git push <branch>`" + ` (or ` + "`push_tags <tag>`" + `) in the jail, and
you run ` + "`yolo config apply`" + ` on the host to approve the change. --add and --remember
are removed. yolo refuses either with exit 2, decides nothing, and names these
answers. Branches, PRs and issues you added with --add before its removal stay in
the working set until you revoke them.

A grant belongs to the request's workspace. Every jail of that project may use
it. It lasts through broker and jail restarts and relaunches until it expires,
its uses run out, or you revoke it.

The working set is what an agent may change without asking again. For git, it is
the branches a workspace's git broker pushes unasked. That is each branch the
agent created under a create-branch grant or an allow once (by the grant's
g-<id>), until the branch is deleted or you revoke the entry (a w-<id> entry). It
also includes each branch that a branch grant declares in the project's config (a
c-<id> line, marked "from config", listed while a jail of that project runs). For
GitHub, it is the PRs and issues the github broker writes unasked. Those are
w-<id> entries, made by create-pr, create-issue, a grant's g-<id>, a timed grant's
w-<id>, or a human through an --add given before its removal. They last until the
PR is merged or you revoke the entry. A GitHub --for is a w-<id> entry too, listed
with its expiry.

--revoke w-<id> ends one entry. --revoke c-<id> refuses with exit 5 and names the
config file to remove the grant from, or exits 4 when no running jail declares
it. --revoke all ends every live grant. --revoke all --workspace <path> ends that
workspace's grants and its recorded working set. It exits 4 when nothing in the
store matched, and names the config file when the workspace's working set holds
only branches declared there. Neither ends a create-branch, branch or tag grant
written in the project's config. To remove one, run
` + "`yolo config unset requests.git.<capability> --project`" + ` in the project (or
` + "`requests.git.push[<n>]`" + ` for one entry of the list), then ` + "`yolo config apply`" + `. A
project still on the legacy JSONC format converts first with ` + "`yolo config migrate`" + `.
Or take the capability out of ` + "`allow.git.on_request`" + ` in your user config
(` + "`brokered.git.grant_kinds`" + ` in one still on JSONC).

--json prints pending requests, live grants and live working-set entries as one
JSON document. --json --ended also includes decided requests, ended grants and
ended working-set entries from the store's 7-day window, along with horizon_days
and horizon_note. Records that a live grant or working-set entry refers to can be
kept longer. A grant's "workspace" is its holder, "jail" is the jail whose request
it answered, and "used_by" is the jail that spent its latest use. A branch
declared in a running jail's config is a working-set entry with "by": "config"
and "file" naming the config that declares it. --watch prints the current state,
then one line per event until you interrupt it. The events are a request filed,
decided or expired, and a grant used, ended or revoked. With --json, --watch
prints one "state" object holding every store, then one JSON object per event,
each on its own line. Every JSON object carries "schema": 1. A request whose
on_request command failed says so in the listing, and as "hook_failure" and
"hook_output" in its JSON. A user interface built outside yolo can use this
output. It must never accept approvals from the jails it approves, because a
jail can reach a port the host listens on.

--web is experimental, read-only and host only. It serves a browser view of the
same state on 127.0.0.1 and cannot allow, deny or revoke anything. Run it in a
terminal. It works only when standard output is a terminal, prints a one-time
link there, and opens your browser on a private launcher file that carries the
link, so the link is never in a process's argv. --no-open skips the browser.
Press Enter for a new link. If a link is used a second time, yolo ends every
session and warns once, makes no new link and opens no browser. Press Enter once
you have found the cause. --listen sets the address (127.0.0.1 only, and the
default is 127.0.0.1:0, a free port). --reconcile sets how often it takes a full
snapshot (default 15s). --assets serves the page's files from a directory, for
development. --ended also lists requests, grants and working-set entries that
ended within the store's 7 days, as --json --ended does. That history stays in
memory only.

A prompt from outside yolo is listed apart, tagged EXTERNAL PROMPT or IN-JAIL PROMPT. Answering
one grants no host capability, and passwords or secrets do not belong in one. Answer it in a
terminal, or with --accept-json <object> ({} for a URL), --decline or --cancel.

Exit codes: 0 done. 1 the store could not be read or written. 2 usage.
3 the request is already decided. 4 no request, grant or entry has that id
(or, with --workspace, that workspace path).
5 refused by policy (beyond what your policy allows, or a revoke of a branch
declared in config). 6 the host can no longer confirm the request, because its
jail's launch is gone or its scope changed, so it cannot be allowed. A request
whose jail stopped normally is already refused, which is 3.

Examples:
  yolo approve
  yolo approve r-<id>
  yolo approve r-<id> --for 15m
  yolo approve r-<id> --deny
  yolo approve r-<id> --deny --note "use the release branch"
  yolo approve r-<id> --deny --note=--json
  yolo approve r-<id> --accept-json '{"name":"x"}'
  yolo approve --revoke w-<id>
  yolo approve --revoke c-<id>       # names the config file to edit instead
  yolo approve --revoke all
  yolo approve --revoke all --workspace ~/code/app
  yolo approve --watch --json
`

// The stable exit codes of `yolo approve` (boundary-broker.md §6.6). A UI keys on these.
const (
	approveExitFailed         = 1
	approveExitUsage          = 2
	approveExitAlreadyDecided = 3
	approveExitUnknownID      = 4
	approveExitPolicy         = 5
	approveExitNotConfirmed   = 6
)

// approveWatchInterval is how often `--watch` polls the store.
var approveWatchInterval = time.Second

// approveWebStart runs the browser queue; a variable so a test can see `yolo approve --web`
// reach it without starting a server.
var approveWebStart = approvalqueue.Main

func runApprove(args []string) int {
	if answerHelp("approve", args, os.Stdout) {
		return 0
	}
	if len(args) > 1 && args[1] == "--web" {
		return approveWeb(args[2:], config.InJail(), approveWebStart, os.Stderr)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if config.InJail() {
		return approveAll(ctx, args[1:], true, nil, os.Stdout, os.Stderr)
	}
	stores, diagnostics, err := approvalStores()
	if err != nil {
		return approveFailure(err, os.Stderr)
	}
	return approveAllWithDiagnostics(ctx, args[1:], false, stores, diagnostics, os.Stdout, os.Stderr)
}

// approveWeb is `yolo approve --web`: the experimental read-only browser queue. It is host-only
// like every other form of yolo approve; start is the queue's entry point, a parameter so a test
// can see the dispatch reach it.
func approveWeb(args []string, inJail bool, start func([]string) int, errs io.Writer) int {
	if inJail {
		fmt.Fprintln(errs, "yolo approve --web is host-only, because the request store is not available in a jail. Run `yolo approve --web` in a terminal on the host.")
		return approveExitUsage
	}
	return start(args)
}

// approveFailure maps a store error to its stable exit code and the next step its message
// names.
func approveFailure(err error, errs io.Writer) int {
	if errors.Is(err, brokerstore.ErrInvalidDuration) {
		fmt.Fprintf(errs, "yolo approve: %v. Run `yolo approve --help` for the flags, or `yolo approve` to list what is waiting.\n", err)
		return approveExitUsage
	}
	code, next := approveExitFailed, "check that the host store under "+paths.BrokerDir()+" is readable and writable, then retry"
	switch {
	case errors.Is(err, brokerstore.ErrAlreadyDecided):
		code, next = approveExitAlreadyDecided, "run `yolo approve` to see its state; the agent re-runs its command to file a new request"
	case errors.Is(err, brokerstore.ErrUnknownID):
		code, next = approveExitUnknownID, "run `yolo approve` to list the current ids; an ended record is kept 7 days"
	case errors.Is(err, brokerstore.ErrRefusedByPolicy):
		code, next = approveExitPolicy, "run `yolo approve <id>` to allow it once, or use a shorter --for"
	case errors.Is(err, brokerstore.ErrNotConfirmed):
		code, next = approveExitNotConfirmed, "deny it with `yolo approve <id> --deny`, or let it expire; if its jail still runs, restart it and have the agent re-run its command to file a new request"
	}
	if code == approveExitPolicy && (strings.Contains(err.Error(), "Next:") || strings.Contains(err.Error(), "yolo approve ")) {
		// The source's own refusal already names the answer that applies.
		fmt.Fprintf(errs, "yolo approve: %s.\n", strings.TrimSuffix(termsafe.Visible(err.Error()), "."))
		return code
	}
	detail := err.Error()
	if code == approveExitNotConfirmed && strings.Contains(detail, "no such file or directory") {
		// The launch's scope file is gone; its path is an internal detail a toast must not carry.
		detail = "the launch that filed this request is gone, so the host can no longer confirm it"
	}
	fmt.Fprintf(errs, "yolo approve: %s. Next: %s.\n", strings.TrimSuffix(termsafe.Visible(detail), "."), next)
	return code
}

// approveVia is who is answering request id, as its record keeps it (docs/reference/jail-history.md
// JH-D11): the request's own on_request hook, whose environment names that request
// (brokerhook.Env sets YOLO_REQUEST_ID, and nothing else does), or the human at a host terminal.
func approveVia(id string, getenv func(string) string) string {
	if id != "" && getenv("YOLO_REQUEST_ID") == id {
		return brokerstore.ViaOnRequest
	}
	return brokerstore.ViaHost
}

// approveMain is approveAll over one store.
func approveMain(ctx context.Context, args []string, inJail bool, s *brokerstore.Store, out, errs io.Writer) int {
	return approveAll(ctx, args, inJail, []*brokerstore.Store{s}, out, errs)
}

// approveAll is `yolo approve` over every store in stores: it lists them all, and finds a
// request, grant or working-set entry by its id in whichever store holds it.
func approveAll(ctx context.Context, args []string, inJail bool, stores []*brokerstore.Store, out, errs io.Writer) int {
	return approveAllWithDiagnostics(ctx, args, inJail, stores, nil, out, errs)
}

func approveAllWithDiagnostics(ctx context.Context, args []string, inJail bool, stores []*brokerstore.Store, diagnostics []string, out, errs io.Writer) int {
	fail := func(err error) int {
		fmt.Fprintf(errs, "yolo approve: %v. Run `yolo approve --help` for the flags, or `yolo approve` to list what is waiting.\n", err)
		return approveExitUsage
	}
	if inJail {
		fmt.Fprintln(errs, "yolo approve is host-only, because the request store is not available in a jail. Run `yolo approve` in a terminal on the host.")
		return approveExitUsage
	}
	var request, revoke, workspace, pickJail, pickPane string
	var acceptJSON string
	acceptSeen, declineSeen, cancelSeen := false, false, false
	var d brokerstore.Decision
	var removed string // the first removed answer flag given (GB-D28, OQ-GW2)
	forSeen, forSession, noteSeen, asJSON, ended, watch, workspaceSeen, pick, jailSeen, paneSeen := false, false, false, false, false, false, false, false, false, false
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, value, eq := strings.Cut(a, "=")
		switch name {
		case "--for", "--revoke", "--workspace", "--jail", "--pane", "--accept-json":
			if !eq {
				i++
				if i >= len(args) {
					return fail(fmt.Errorf("%s needs a value", name))
				}
				value = args[i]
			}
			switch name {
			case "--accept-json":
				if acceptSeen {
					return fail(fmt.Errorf("specify --accept-json only once"))
				}
				acceptSeen, acceptJSON = true, value
				continue
			case "--revoke":
				if revoke != "" || value == "" {
					return fail(fmt.Errorf("name one grant, one working-set entry, or all for --revoke"))
				}
				revoke = value
				continue
			case "--workspace":
				if workspaceSeen || value == "" {
					return fail(fmt.Errorf("give --workspace one workspace path"))
				}
				workspaceSeen, workspace = true, value
				continue
			case "--jail":
				if jailSeen || value == "" {
					return fail(fmt.Errorf("give --jail one jail id"))
				}
				jailSeen, pickJail = true, value
				continue
			case "--pane":
				if paneSeen || value == "" {
					return fail(fmt.Errorf("give --pane one herdr pane id"))
				}
				paneSeen, pickPane = true, value
				continue
			}
			if forSeen {
				return fail(fmt.Errorf("specify --for only once"))
			}
			forSeen = true
			if value == "session" {
				forSession = true
			} else {
				duration, err := time.ParseDuration(value)
				if err != nil || duration <= 0 {
					d.InvalidDuration = true
				} else {
					d.For = duration
				}
			}
		case "--add", "--remember":
			if removed == "" {
				removed = name
			}
		case "--note":
			if noteSeen {
				return fail(fmt.Errorf("specify --note only once"))
			}
			if !eq {
				i++
				if i >= len(args) {
					return fail(fmt.Errorf("the note needs a value"))
				}
				value = args[i]
				if strings.HasPrefix(value, "-") {
					return fail(fmt.Errorf("%s value %q looks like a flag; use --note=<text> for feedback beginning with a dash", name, value))
				}
			}
			if strings.TrimSpace(value) == "" {
				return fail(fmt.Errorf("give --note non-empty human feedback"))
			}
			if !utf8.ValidString(value) || utf8.RuneCountInString(value) > brokerstore.MaxDenialNoteRunes {
				return fail(fmt.Errorf("the note must be at most %d characters; shorten the feedback and try again", brokerstore.MaxDenialNoteRunes))
			}
			noteSeen, d.DenialNote = true, value
		case "--decline", "--cancel":
			if eq {
				return fail(fmt.Errorf("%s takes no value", name))
			}
			if name == "--decline" {
				declineSeen = true
			} else {
				cancelSeen = true
			}
		case "--deny":
			if eq || d.Deny {
				return fail(fmt.Errorf("specify --deny once, without a value"))
			}
			d.Deny = true
		case "--json", "--watch", "--ended", "--pick":
			if eq {
				return fail(fmt.Errorf("%s takes no value", name))
			}
			switch name {
			case "--json":
				asJSON = true
			case "--watch":
				watch = true
			case "--ended":
				ended = true
			case "--pick":
				pick = true
			}
		default:
			if strings.HasPrefix(a, "-") || request != "" {
				return fail(fmt.Errorf("unexpected argument %q", a))
			}
			request = a
		}
	}
	if jailSeen && paneSeen {
		fmt.Fprintln(errs, "yolo approve --pick: pass --jail or --pane, not both")
		return approveExitUsage
	}
	if (jailSeen || paneSeen) && !pick {
		return fail(fmt.Errorf("--jail and --pane are only valid with --pick"))
	}
	if pick && (request != "" || revoke != "" || asJSON || watch || ended || workspaceSeen || forSeen || d.Deny || noteSeen) {
		return fail(fmt.Errorf("--pick runs on its own (with optional --jail or --pane)"))
	}
	if pick {
		return approvePick(ctx, stores, pickJail, pickPane, out, errs)
	}
	if removed != "" {
		return refuseRemovedApproveFlag(removed, request, errs)
	}
	if noteSeen && !d.Deny {
		return fail(fmt.Errorf("a note is only for --deny; remove it or pair it with --deny"))
	}
	// The answers to one request exclude each other: Deny, Allow for a time.
	answers := 0
	for _, seen := range []bool{d.Deny, forSeen, acceptSeen, declineSeen, cancelSeen} {
		if seen {
			answers++
		}
	}
	if answers > 1 || (revoke != "" && (request != "" || answers > 0)) || (answers > 0 && request == "") {
		return fail(fmt.Errorf("choose one request decision, or --revoke"))
	}
	if forSession {
		fmt.Fprintf(errs, "yolo approve: --for session was removed: no grant is scoped to a session. Next: run `yolo approve %s --for 15m`.\n", termsafe.Visible(request))
		return approveExitUsage
	}
	d.Via = approveVia(request, os.Getenv)
	if request != "" && revoke == "" && !watch && !asJSON {
		q, s, found, err := findRequestAny(stores, request)
		if err != nil {
			return approveFailure(err, errs)
		}
		if found && q.IsElicitation() {
			a := elicitAnswer{acceptJSON: acceptJSON, hasJSON: acceptSeen, deny: d.Deny, forSeen: forSeen, note: noteSeen, via: d.Via}
			switch {
			case declineSeen:
				a.action = brokerstore.ActionDecline
			case cancelSeen:
				a.action = brokerstore.ActionCancel
			}
			return approveElicitation(s, q, a, out, errs)
		}
	}
	if acceptSeen || declineSeen || cancelSeen {
		return fail(fmt.Errorf("--accept-json, --decline and --cancel answer a prompt from outside yolo, and %q is not one", request))
	}
	if request != "" && !d.Deny {
		source, found, err := pendingRequestSource(stores, request)
		if err != nil {
			return approveFailure(err, errs)
		}
		if found {
			if s := storeForSource(stores, source); s != nil && (s.Revalidate == nil || (s.ApprovalStatus != "" && s.ApprovalStatus != "selected")) {
				if s.ApprovalDiagnostic != "" {
					fmt.Fprintf(errs, "yolo approve: %s\n", termsafe.Visible(s.ApprovalDiagnostic))
				}
				fmt.Fprintf(errs, "yolo approve:%s this request came from %s, which is %s, so yolo cannot allow it. You can deny it with `yolo approve %s --deny`, or leave it waiting until `yolo check` shows the pack working again.\n", approveCauseClause(s), termsafe.Visible(source), sourceStatusLabel(s), termsafe.Visible(request))
				return approveExitNotConfirmed
			}
		}
	}
	if workspaceSeen && revoke != "all" {
		return fail(fmt.Errorf("the --workspace flag narrows only --revoke all; revoke one grant or entry by its id alone"))
	}
	if (asJSON || watch) && (request != "" || revoke != "") {
		return fail(fmt.Errorf("decide or revoke without --json or --watch, which only list or follow the store"))
	}
	if ended && (!asJSON || watch || request != "" || revoke != "") {
		return fail(fmt.Errorf("ended listings are valid only with --json (and not with --watch or a decision or --revoke)"))
	}
	if request != "" && !d.Deny && revoke == "" && !watch {
		q, s, found, err := pendingRequestIn(stores, request)
		if err != nil {
			return approveFailure(err, errs)
		}
		if found && q.Set == ghbroker.SetWorkingSet {
			if forSeen {
				return refuseHandoverFor(request, errs)
			}
			return approveWorkingSetHandover(s, q, d, out, errs)
		}
	}
	if request != "" && forSeen {
		source, found, err := pendingRequestSource(stores, request)
		if err != nil {
			return approveFailure(err, errs)
		}
		if descriptor, ok := descriptorForSource(stores, source); found && ok && descriptor.allowOnceOnly != "" && !descriptor.perResource {
			fmt.Fprintf(errs, "yolo approve: --for is not available for %s. Next: run `yolo approve %s` with no flags to Allow once.\n", descriptor.allowOnceOnly, termsafe.Visible(request))
			return approveExitPolicy
		}
		if descriptor, ok := descriptorForSource(stores, source); found && ok && descriptor.perResource && perRefStore(stores, source) != nil {
			return approvePerRef(stores, source, request, d, out, errs)
		}
	}
	if watch {
		return approveWatchWithDiagnostics(ctx, stores, diagnostics, asJSON, out, errs)
	}
	if revoke != "" {
		return approveRevoke(ctx, stores, revoke, workspace, out, errs)
	}
	if request != "" {
		var g brokerstore.Grant
		err := eachStore(stores, func(s *brokerstore.Store) error {
			var err error
			g, err = s.Decide(request, "pending", d)
			return err
		})
		if err != nil {
			return approveFailure(err, errs)
		}
		if d.Deny {
			fmt.Fprintf(out, "Denied %s. Run `yolo approve` to list requests and grants.\n", termsafe.Visible(request))
		} else if descriptor, ok := descriptorForSource(stores, g.Set); ok && descriptor.allowOnceOnly == "selected pack calls" {
			approveCallBrokerOnceOutcome(out, request, g)
		} else {
			approveOnceOutcome(out, request, g)
		}
		return 0
	}
	snaps := make([]brokerstore.Snapshot, len(stores))
	for i, s := range stores {
		snap, err := s.Snapshot()
		if err != nil {
			return approveFailure(err, errs)
		}
		snaps[i] = snap
	}
	if asJSON {
		return approveJSON(out, withConfigBranches(ctx, stores, mergedStateWithEnded(stores, snaps, diagnostics, ended)), errs)
	}
	printApprovalDiagnostics(out, diagnostics)
	empty := true
	for i, s := range stores {
		printApprovalSource(out, s)
		printApproveList(out, snaps[i])
		printTimedOffers(out, s, snaps[i])
		printWorkingSet(out, s, snaps[i])
		declared := storeConfigBranches(ctx, s)
		printConfigBranches(out, declared)
		empty = empty && len(snaps[i].Requests) == 0 && len(snaps[i].Grants) == 0 && !anyLive(snaps[i].Working) && len(declared) == 0
	}
	if empty {
		if len(diagnostics) != 0 {
			fmt.Fprintln(out, "INCOMPLETE: no requests were found in readable stores; unresolved source stores may still exist. Next: run `yolo check`, repair or fetch the named packs, then list approvals again.")
		} else {
			fmt.Fprintln(out, "Nothing is waiting for an answer, and nothing you allowed is still active. When an agent asks to push a branch or write to GitHub, its request appears here. Answer it with `yolo approve <id>`.")
		}
	} else if len(diagnostics) != 0 || hasDenyOnlySources(stores) {
		fmt.Fprintln(out, "Each request names the pack it came from. You can only allow requests from packs yolo can confirm. Requests from other packs, or from packs that were removed, can only be denied or revoked. Run `yolo check` to fix a pack, or `yolo approve <id> --deny` to refuse a request.")
		fmt.Fprintln(out, "Revoke a listed `w-` recorded working-set entry with `yolo approve --revoke <w-id>`. A listed `c-` entry is declared in config; run `yolo approve --revoke <c-id>` for the exact config change that removes it.")
	} else {
		fmt.Fprintln(out, "Allow a request once with `yolo approve <id>`, allow it for a while with `yolo approve <id> --for 15m`, or refuse it with `yolo approve <id> --deny`.")
		fmt.Fprintln(out, "Take back something you allowed with `yolo approve --revoke <grant|w-entry|c-entry|all> [--workspace <path>]`.")
		fmt.Fprintln(out, "For a branch the agent will push again, the agent runs `yolo request git push <branch>` and you run `yolo config apply`.")
	}
	return 0
}

// approvalDescriptor carries the source-owned answer capabilities into the common approval
// path. Pack sources get only the generic Allow-once/Deny surface until core has an authority
// adapter; the two existing broker packages keep their established answer semantics.
type approvalDescriptor struct {
	allowOnceOnly string
	perResource   bool
}

func approvalDescriptorForStore(s *brokerstore.Store) approvalDescriptor {
	if s == nil {
		return approvalDescriptor{}
	}
	switch s.SourceName() {
	case ghbroker.Source:
		return approvalDescriptor{allowOnceOnly: "GitHub writes", perResource: s.Entries != nil}
	case gitbroker.Source:
		return approvalDescriptor{perResource: s.Entries != nil}
	default:
		if s.Revalidate != nil && s.ApprovalStatus == "selected" {
			return approvalDescriptor{allowOnceOnly: "selected pack calls", perResource: s.Entries != nil}
		}
		return approvalDescriptor{}
	}
}

func descriptorForSource(stores []*brokerstore.Store, source string) (approvalDescriptor, bool) {
	for _, s := range stores {
		if s.SourceName() == source {
			return approvalDescriptorForStore(s), true
		}
	}
	return approvalDescriptor{}, false
}

// perRefStore is the store of source whose requests take the per-resource answers, or nil.
func perRefStore(stores []*brokerstore.Store, source string) *brokerstore.Store {
	for _, s := range stores {
		if s.SourceName() == source && s.Entries != nil {
			return s
		}
	}
	return nil
}

// approvePerRef answers request id with `--for <duration>` (Allow push to its refs for a
// time): working-set entries per ref, in place of a command grant (GB-D26). The answer that
// added them for good is removed (GB-D28).
func approvePerRef(stores []*brokerstore.Store, source, id string, d brokerstore.Decision, out, errs io.Writer) int {
	if source == ghbroker.Source {
		return approveGitHubPerResource(perRefStore(stores, source), id, d, out, errs)
	}
	if descriptor, _ := descriptorForSource(stores, source); descriptor.allowOnceOnly == "selected pack calls" {
		return approvePackPerResource(perRefStore(stores, source), id, d, out, errs)
	}
	entries, err := perRefStore(stores, source).DecideWorking(id, d)
	if err != nil {
		return approveFailure(err, errs)
	}
	var refs []string
	for _, e := range entries {
		refs = append(refs, termsafe.Visible(e.Resource))
	}
	approveTimedOutcome(out, id, "pushes to "+strings.Join(refs, ", "), entries)
	return 0
}

// approvePackPerResource answers a selected pack call's request id with --for: one timed entry
// per classified write, kind call:<cell> on the write's chain, for at most the smallest max_for
// among its cells (docs/reference/pack-brokers.md BX-D17), stored for every write or none (BX-D18). A pack
// gets the answers yolo's own packs get, so no permanent Add (OQ-BX7).
func approvePackPerResource(s *brokerstore.Store, id string, d brokerstore.Decision, out, errs io.Writer) int {
	entries, err := s.DecideWorking(id, d)
	if err != nil {
		return approveFailure(err, errs)
	}
	var writes []string
	for _, e := range entries {
		writes = append(writes, termsafe.Visible(strings.TrimPrefix(e.Kind, brokerstore.WorkingCallPrefix)+" on "+e.Resource))
	}
	approveTimedOutcome(out, id, "pack writes "+strings.Join(writes, "; "), entries)
	return 0
}

// refuseRemovedApproveFlag refuses `--add` or `--remember`, both removed (git-broker.md GB-D28,
// github-write-scopes.md OQ-GW2), naming the answers that replace them. It decides nothing.
func refuseRemovedApproveFlag(flag, request string, errs io.Writer) int {
	id := "<id>"
	if request != "" {
		id = termsafe.Visible(request)
	}
	what := "an answer no longer adds anything to the working set"
	if flag == "--remember" {
		what = "an answer no longer writes the project's config"
	}
	fmt.Fprintf(errs, "yolo approve: %s was removed: %s. Nothing was decided. "+
		"Next: run `yolo approve %s` to Allow once, or `yolo approve %s --for 15m` to allow it for a while; "+
		"for a git branch to push unasked for good, the agent runs `yolo request git push <branch>` (or `push_tags <tag>`) in the jail "+
		"and you run `yolo config apply` on the host, in the project. "+
		"Entries added with --add before its removal stay in the working set until `yolo approve --revoke w-<id>`.\n", flag, what, id, id)
	return approveExitUsage
}

// pendingRequestSource returns the source owning a currently visible pending request.
func pendingRequestSource(stores []*brokerstore.Store, id string) (string, bool, error) {
	for _, s := range stores {
		snap, err := s.Snapshot()
		if err != nil {
			return "", false, err
		}
		for _, q := range snap.Requests {
			if q.ID == id {
				return s.SourceName(), true, nil
			}
		}
	}
	return "", false, nil
}

func storeForSource(stores []*brokerstore.Store, source string) *brokerstore.Store {
	for _, s := range stores {
		if s.SourceName() == source {
			return s
		}
	}
	return nil
}

// ErrUnknownID, or the last unknown-id error when none holds it.
func eachStore(stores []*brokerstore.Store, fn func(*brokerstore.Store) error) error {
	if len(stores) == 0 {
		return brokerstore.ErrUnknownID
	}
	var err error
	for _, s := range stores {
		if err = fn(s); !errors.Is(err, brokerstore.ErrUnknownID) {
			return err
		}
	}
	return err
}

// approveRevoke is `--revoke <id|all> [--workspace <path>]`.
func approveRevoke(ctx context.Context, stores []*brokerstore.Store, revoke, workspace string, out, errs io.Writer) int {
	if strings.HasPrefix(revoke, configBranchIDPrefix) {
		for _, s := range stores {
			for _, b := range storeConfigBranches(ctx, s) {
				if b.ID == revoke {
					return refuseConfigBranchRevoke(b, errs)
				}
			}
		}
		// No running jail declares it: its jail stopped, or the grant left the config. The store
		// never held it, so the store's "ended record kept 7 days" does not apply.
		fmt.Fprintf(errs, "yolo approve: %s is not listed now. A c- id is a branch your project config lets the agent push, "+
			"and yolo lists it only while that project's jail runs.\n"+
			"Next: to stop allowing the branch, run these in the project:\n"+
			"    yolo config why requests.git.push        (find the branch's position, counting from 0)\n"+
			"    yolo config unset 'requests.git.push[<n>]' --project\n"+
			"    yolo config apply\n"+
			"A stopped jail reads the change at its next launch. If the project config is still in the old format, run `yolo config migrate` first. "+
			"Run `yolo approve` to list the ids of running jails.\n",
			termsafe.Visible(revoke))
		return approveExitUnknownID
	}
	if revoke != "all" {
		if err := eachStore(stores, func(s *brokerstore.Store) error { return s.Revoke(revoke) }); err != nil {
			return approveFailure(err, errs)
		}
		fmt.Fprintf(out, "Revoked %s. Run `yolo approve` to list requests, grants and working sets.\n", termsafe.Visible(revoke))
		return 0
	}
	if workspace == "" {
		for _, s := range stores {
			if err := s.Revoke("all"); err != nil {
				return approveFailure(err, errs)
			}
		}
		fmt.Fprintln(out, "Revoked every live grant; working sets are unchanged (`--revoke all --workspace <path>` ends one workspace's). Run `yolo approve` to list requests, grants and working sets.")
		return 0
	}
	// A workspace is recorded by its host path as the launch resolved it; the path given here
	// is matched both as written (made absolute) and with its symlinks resolved.
	abs, err := filepath.Abs(workspace)
	if err != nil {
		return approveFailure(err, errs)
	}
	forms := []string{filepath.Clean(abs)}
	if real, err := filepath.EvalSymlinks(abs); err == nil && real != forms[0] {
		forms = append(forms, real)
	}
	ended := 0
	for _, s := range stores {
		for _, ws := range forms {
			n, err := s.RevokeIn("all", ws)
			if err != nil {
				return approveFailure(err, errs)
			}
			ended += n
		}
	}
	shown := termsafe.Visible(forms[0])
	var declared []configBranch
	for _, s := range stores {
		for _, b := range storeConfigBranches(ctx, s) {
			if slices.Contains(forms, b.Workspace) {
				declared = append(declared, b)
			}
		}
	}
	if ended == 0 && len(declared) > 0 {
		// Only branches declared in config match: the listing would show the same path again,
		// so name what holds them instead.
		fmt.Fprintf(errs, "yolo approve: nothing in the store to revoke for %s: no live grant or recorded working-set entry. "+
			"It holds only branches and tags declared in config:\n", shown)
		for _, b := range declared {
			fmt.Fprintf(errs, "  %s of %s, declared in config in %s\n", termsafe.Visible(b.ref()), termsafe.Visible(b.Repo), termsafe.Visible(b.File))
		}
		fmt.Fprintln(errs, "Next: for each one,")
		for _, b := range declared {
			fmt.Fprintf(errs, "  %s: %s.\n", termsafe.Visible(b.ref()), configGrantRemoval(b.Workspace, []string{b.File, b.LocalFile}, b.Source, b.Kind, b.Branch))
		}
		fmt.Fprintln(errs, "Or take `push` and `push_tags` out of `allow.git.on_request` in your user config (`branch` and `tag` out of `brokered.git.grant_kinds` in one still on JSONC). The broker reads both at the next push.")
		return approveExitUnknownID
	}
	if ended == 0 {
		fmt.Fprintf(errs, "yolo approve: nothing to revoke for %s: no live grant or working-set entry records that workspace path.\n"+
			"Next: run `yolo approve` to see each working-set entry's workspace (in brackets), then give that path to --workspace.\n", shown)
		return approveExitUnknownID
	}
	fmt.Fprintf(out, "Revoked %d live grant(s) and working-set entr(ies) of %s.\n%s\nRun `yolo approve` to list requests, grants and working sets.\n", ended, shown, configGrantNote(forms[0]))
	return 0
}

// configGrantNote says what `--revoke all --workspace` cannot end: a grant written in config,
// which the launch puts in the scope file and the broker re-reads at every push (ID-9, ID-10),
// and the verb that removes it from workspace's config.
func configGrantNote(workspace string) string {
	project, local := configBranchFiles(workspace, "", "")
	return "A create-branch, branch or tag grant in the project's config stays, so the agent can still create " +
		"a new branch, every branch a branch grant declares stays in the working set, and every tag a tag grant names stays pushable: " +
		configGrantRemoval(workspace, []string{project, local}, gitbroker.Source, "", "") +
		"; or take the capability out of `allow.git.on_request` in your user config (`brokered.git.grant_kinds` in one still on JSONC). Either takes effect at the next push."
}

// configBranch is a working-set branch a `branch` grant declares in a workspace's config, or the
// tags a `tag` grant covers, as the scope file of a running broker holds it
// (docs/reference/git-broker.md GB-D13, GB-D25). Branch is the grant's name, a pattern included, and
// Kind is `branch` or `tag`. It is never in the store: the config holds it, so `yolo approve`
// lists it and cannot revoke it.
type configBranch struct {
	ID, Source, Workspace, Repo, Branch, Kind string
	// File is the workspace's config file, where the grant is declared (or its local file).
	File, LocalFile string
}

// ref is the declared ref, or its pattern, under its namespace: refs/heads/main, refs/tags/v*.
func (b configBranch) ref() string { return brokerscope.RefNamespace(b.Kind) + b.Branch }

// storeConfigBranches is configBranches for the git source's store, the one source whose grants
// declare branches, and none for any other. The scope files sit beside the store, so a store
// anywhere but the source's own directory (a test's) has none.
func storeConfigBranches(ctx context.Context, s *brokerstore.Store) []configBranch {
	if s.SourceName() != gitbroker.Source || filepath.Clean(s.Dir) != filepath.Clean(paths.BrokerSourceDir(gitbroker.Source)) {
		return nil
	}
	return configBranches(ctx, s.SourceName())
}

// configBranchIDPrefix marks a config-declared branch's id, beside a store entry's `w-`.
const configBranchIDPrefix = "c-"

// configBranches is every branch a `branch` grant declares in the scope file of a running broker
// of source, once per workspace, repository and branch. A scope directory it cannot read lists
// none.
func configBranches(ctx context.Context, source string) []configBranch {
	files, err := brokerscope.EveryLiveFile(ctx, source)
	if err != nil {
		return nil
	}
	var out []configBranch
	seen := map[string]bool{}
	for _, lf := range files {
		for _, g := range lf.File.Grants {
			if !brokerscope.GrantTakesRef(g.Kind) {
				continue
			}
			key := lf.File.Workspace + "\x00" + g.Repo + "\x00" + g.Name()
			if g.Kind != brokerscope.KindBranch {
				// A branch grant's id is unchanged since it was the only kind listed.
				key = g.Kind + "\x00" + key
			}
			sum := sha256.Sum256([]byte(key))
			id := configBranchIDPrefix + hex.EncodeToString(sum[:16])
			if seen[id] {
				continue
			}
			seen[id] = true
			file, local := configBranchFiles(lf.File.Workspace, lf.File.ConfigFile, lf.File.LocalFile)
			out = append(out, configBranch{ID: id, Source: source, Workspace: lf.File.Workspace, Repo: g.Repo, Branch: g.Name(), Kind: g.Kind,
				File: file, LocalFile: local})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// printConfigBranches lists the config-declared working-set branches and tag grants, one line
// each, marked as from config and naming the file that declares them. A pattern is shown as
// written, under its namespace, and a repository "*" as written.
func printConfigBranches(out io.Writer, bs []configBranch) {
	for _, b := range bs {
		set := "working set"
		if b.Kind == brokerscope.KindTag {
			set = "tag grant"
		}
		fmt.Fprintf(out, "%s  %s  %s  [%s]  repo %s  %s %s  from config %s\n", b.ID, set,
			termsafe.Visible(b.Source), termsafe.Visible(b.Workspace), termsafe.Visible(b.Repo), b.Kind,
			termsafe.Visible(b.ref()), termsafe.Visible(b.File))
	}
}

// refuseConfigBranchRevoke answers a --revoke naming a config-declared branch: the broker
// recorded nothing to revoke, so it names the file the declaration is removed from.
func refuseConfigBranchRevoke(b configBranch, errs io.Writer) int {
	where := termsafe.Visible(b.File)
	if b.LocalFile != "" {
		where += " (or its local file " + termsafe.Visible(b.LocalFile) + ", if it is declared there)"
	}
	what := "a working-set branch"
	if b.Kind == brokerscope.KindTag {
		what = "a tag grant"
	}
	fmt.Fprintf(errs, "yolo approve: %s is %s declared in config in %s (%s of %s), not one the broker "+
		"recorded, so there is nothing to revoke here.\nNext: %s; the broker reads it at the next push.\n",
		b.ID, what, where, termsafe.Visible(b.ref()), termsafe.Visible(b.Repo),
		configGrantRemoval(b.Workspace, []string{b.File, b.LocalFile}, b.Source, b.Kind, b.Branch))
	return approveExitPolicy
}

func anyLive(ws []brokerstore.WorkingEntry) bool {
	for _, e := range ws {
		if e.LiveAt(time.Now()) {
			return true
		}
	}
	return false
}

func hasDenyOnlySources(stores []*brokerstore.Store) bool {
	for _, s := range stores {
		if s.Revalidate == nil || (s.ApprovalStatus != "" && s.ApprovalStatus != "selected") {
			return true
		}
	}
	return false
}

func sourceStatusLabel(s *brokerstore.Store) string {
	status := s.ApprovalStatus
	label := "selection not supplied by this caller"
	switch status {
	case "selected":
		label = "selected in current user-scope prediction (launch ownership not verified)"
	case "removed":
		label = "removed from current user-scope selection"
	case "unknown":
		label = "selection unknown"
	}
	if s.Revalidate == nil || (status != "" && status != "selected") {
		label += "; deny/revoke only, no active core approval authority"
	}
	return label
}

func printApprovalSource(out io.Writer, s *brokerstore.Store) {
	if s.ApprovalStatus == "" {
		return
	}
	fmt.Fprintf(out, "Source %s — %s.\n", termsafe.Visible(s.SourceName()), sourceStatusLabel(s))
}

func printApprovalDiagnostics(out io.Writer, diagnostics []string) {
	for _, diagnostic := range diagnostics {
		fmt.Fprintf(out, "%s\n", termsafe.Visible(diagnostic))
	}
}

func printTimedOffers(out io.Writer, store *brokerstore.Store, snap brokerstore.Snapshot) {
	if store.TimedLimit == nil {
		return
	}
	for _, q := range snap.Requests {
		if q.State != "pending" || q.IsElicitation() || store.NativeTimedPolicy && !q.HasScopedRoles() {
			continue
		}
		bound, err := store.TimedMaximum(q)
		if err != nil {
			fmt.Fprintf(out, "    %s timed offer unavailable: %s; run yolo check before answering.\n", termsafe.Visible(q.ID), termsafe.Visible(err.Error()))
			continue
		}
		fmt.Fprintf(out, "    %s timed maximum %s (cell %s role %s); use `yolo approve %s --for %s` or Allow once.\n", termsafe.Visible(q.ID), brokerstore.FormatTimedDuration(bound.Maximum), termsafe.Visible(bound.Cell), termsafe.Visible(bound.Role), termsafe.Visible(q.ID), brokerstore.FormatTimedDuration(bound.Maximum))
	}
}

func printApproveList(out io.Writer, snap brokerstore.Snapshot) {
	for _, r := range snap.Requests {
		if r.IsElicitation() {
			continue
		}
		fmt.Fprintf(out, "%s  %s  jail %s  set %s  [%s]  repo %s: %s\n", termsafe.Visible(r.ID), termsafe.Visible(r.State), termsafe.Visible(r.Jail), termsafe.Visible(r.Set), termsafe.Visible(r.Workspace), termsafe.Visible(r.Repo), shquote.JoinDisplay(r.Argv))
		if r.Digest != "" || r.StdinDigest != "" {
			fmt.Fprintf(out, "    action identity: command %s; stdin SHA-256 %s\n", termsafe.Visible(r.Digest), termsafe.Visible(r.StdinDigest))
		}
		printPushRefs(out, r)
		printHandoverRequest(out, r)
		for _, line := range operationSummaryLines(r) {
			fmt.Fprintf(out, "    %s\n", line)
		}
		if r.HookFailure != "" {
			fmt.Fprintf(out, "    your on_request failed, so you may not have been notified: %s (its output: `yolo approve --json`)\n", termsafe.Visible(r.HookFailure))
		}
	}
	printElicitations(out, snap.Requests)
	for _, g := range snap.Grants {
		state := "live"
		if !g.Ended.IsZero() {
			state = "ended"
		}
		coverage := g.Set
		if g.Digest != "" {
			coverage += " (once)"
		}
		fmt.Fprintf(out, "%s  %s  [%s]  set %s  %d use(s)  expires %s\n", termsafe.Visible(g.ID), state, termsafe.Visible(g.Workspace), termsafe.Visible(coverage), g.Uses, g.Expires.Format(time.RFC3339))
	}
}

// printPushRefs lists a git push request's refs, one line each: the ref, its old and new ids
// to 12 hex digits, and whether it is what needs approval or covered already, then each push
// option the push sends, which the approval covers too (GB-D17, GB-D21). Any other request
// prints nothing.
func printPushRefs(out io.Writer, r brokerstore.Request) {
	if r.Set != "push" || len(r.Argv) < 2 || r.Argv[0] != "git-receive-pack" {
		return
	}
	short := func(id string) string {
		if len(id) > 12 {
			return id[:12]
		}
		return id
	}
	for _, line := range r.Argv[1:] {
		if o, ok := strings.CutPrefix(line, "push-option="); ok {
			fmt.Fprintf(out, "    push option: %s\n", termsafe.Visible(o))
			continue
		}
		f := strings.Fields(line)
		if len(f) != 3 {
			continue
		}
		mark := "covered"
		if slices.Contains(r.NeedsApproval, f[2]) {
			mark = "needs approval"
		}
		fmt.Fprintf(out, "    %s  %s -> %s  %s\n", termsafe.Visible(f[2]), termsafe.Visible(short(f[0])), termsafe.Visible(short(f[1])), mark)
	}
}

// printWorkingSet lists the store's live working-set entries, one line each: what a workspace
// may push unasked. An ended entry covers nothing and is not listed.
func printWorkingSet(out io.Writer, s *brokerstore.Store, snap brokerstore.Snapshot) {
	for _, e := range snap.Working {
		if !e.LiveAt(time.Now()) {
			continue
		}
		until := ""
		if e.Timed() {
			until = "  allowed until " + e.Expires.Format(time.RFC3339)
		}
		fmt.Fprintf(out, "%s  working set  %s  [%s]  repo %s  %s %s  by %s  since %s%s\n", termsafe.Visible(e.ID), termsafe.Visible(s.SourceName()), termsafe.Visible(e.Workspace), termsafe.Visible(e.Repo), termsafe.Visible(e.Kind), termsafe.Visible(e.Resource), termsafe.Visible(e.By), e.Added.Format(time.RFC3339), until)
	}
}

// approveJSON writes one object as one line.
func approveJSON(out io.Writer, v any, errs io.Writer) int {
	b, err := json.Marshal(v)
	if err != nil {
		return approveFailure(err, errs)
	}
	if _, err = out.Write(append(b, '\n')); err != nil {
		return approveExitFailed
	}
	return 0
}

// mergedState is every store's state as one view: what `--json` prints, and what `--watch
// --json` opens with as its one "state" object (boundary-broker.md BB-D72).
func mergedState(stores []*brokerstore.Store, snaps []brokerstore.Snapshot, diagnostics []string) brokerstore.StateView {
	return mergedStateWithEnded(stores, snaps, diagnostics, false)
}

func mergedStateWithEnded(stores []*brokerstore.Store, snaps []brokerstore.Snapshot, diagnostics []string, includeEnded bool) brokerstore.StateView {
	v := brokerstore.StateView{Schema: brokerstore.Schema, Sources: []brokerstore.ApprovalSourceView{}, Diagnostics: append([]string(nil), diagnostics...), Requests: []brokerstore.RequestView{}, Grants: []brokerstore.GrantView{}, Working: []brokerstore.WorkingView{}}
	if includeEnded {
		v.IncludesEnded = true
		v.HorizonDays = brokerstore.EndedRetentionDays
		v.HorizonNote = brokerstore.EndedHorizonNote
	}
	for _, s := range stores {
		authority := "deny-only"
		if s.Revalidate != nil && (s.ApprovalStatus == "" || s.ApprovalStatus == "selected") {
			authority = "core"
		}
		v.Sources = append(v.Sources, brokerstore.ApprovalSourceView{Source: s.SourceName(), Status: s.ApprovalStatus,
			Authority: authority, SelectionBasis: "user-scope prediction; request launch selection is not verified"})
	}
	for i, s := range stores {
		var sv brokerstore.StateView
		if includeEnded {
			sv = s.StateViewWithEnded(snaps[i])
		} else {
			sv = s.StateView(snaps[i])
		}
		for j := range sv.Requests {
			sv.Requests[j].Answers = requestAnswersForStore(s, sv.Requests[j].State, sv.Requests[j].Kind)
		}
		v.Requests = append(v.Requests, sv.Requests...)
		v.Grants = append(v.Grants, sv.Grants...)
		v.Working = append(v.Working, sv.Working...)
	}
	return v
}

// requestAnswersForStore returns the live answer keys yolo approve accepts for a request in s
// (HA-D5): "once", "for", "deny". Non-pending requests carry no answers; deny-only sources
// carry only "deny"; allow-once-only sources without per-resource entries omit "for".
//
// A pending elicitation prompt carries none: it grants nothing, so "once", "for" and "deny" do
// not apply, and it is answered by `yolo approve <id>` with --accept-json, --decline or
// --cancel, never from a front end's host-grant keys.
func requestAnswersForStore(s *brokerstore.Store, state, kind string) []string {
	if state != "pending" || kind == brokerstore.KindElicitationForm || kind == brokerstore.KindElicitationURL {
		return nil
	}
	if s == nil || s.Revalidate == nil || (s.ApprovalStatus != "" && s.ApprovalStatus != "selected") {
		return []string{"deny"}
	}
	desc := approvalDescriptorForStore(s)
	if desc.allowOnceOnly != "" && !desc.perResource {
		return []string{"once", "deny"}
	}
	return []string{"once", "for", "deny"}
}

// withConfigBranches adds to v's working set every branch a `branch` grant declares in a running
// jail's config, as the text listing shows them: By "config", with the file that declares it.
func withConfigBranches(ctx context.Context, stores []*brokerstore.Store, v brokerstore.StateView) brokerstore.StateView {
	for _, s := range stores {
		for _, b := range storeConfigBranches(ctx, s) {
			v.Working = append(v.Working, brokerstore.WorkingView{Schema: brokerstore.Schema, ID: b.ID, Source: b.Source,
				Workspace: b.Workspace, Repo: b.Repo, Kind: b.Kind, Resource: b.ref(),
				By: configBranchBy, File: b.File})
		}
	}
	return v
}

// configBranchBy is a config-declared branch's By in `--json`, beside a store entry's
// "create-branch", grant id or "human".
const configBranchBy = "config"

// approveWatchWithDiagnostics is `--watch`: every store's current state, shown once, then each
// event, until ctx ends. It reads every store before showing anything, so `--json` opens with
// exactly one "state" object holding all of them, then follows each store from the snapshot it
// read (brokerstore.Store.WatchFrom), each polled on its own (brokerstore.Store.Watch says why).
func approveWatchWithDiagnostics(ctx context.Context, stores []*brokerstore.Store, diagnostics []string, asJSON bool, out, errs io.Writer) int {
	snaps := make([]brokerstore.Snapshot, len(stores))
	for i, s := range stores {
		snap, err := s.Snapshot()
		if err != nil {
			return approveFailure(err, errs)
		}
		snaps[i] = snap
	}
	if asJSON {
		v := withConfigBranches(ctx, stores, mergedState(stores, snaps, diagnostics))
		v.Event = "state"
		if code := approveJSON(out, v, errs); code != 0 {
			return code
		}
	} else {
		for i, s := range stores {
			printApprovalSource(out, s)
			printApproveList(out, snaps[i])
			printWorkingSet(out, s, snaps[i])
			printConfigBranches(out, storeConfigBranches(ctx, s))
		}
		printApprovalDiagnostics(out, diagnostics)
		fmt.Fprintln(errs, "Watching the store; one line per event. Press Ctrl-C to stop.")
	}

	var mu sync.Mutex
	code := 0
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	emit := func(v any, line string) {
		mu.Lock()
		defer mu.Unlock()
		if code != 0 {
			return
		}
		if asJSON {
			code = approveJSON(out, v, errs)
		} else if _, err := fmt.Fprintln(out, line); err != nil {
			code = approveExitFailed
		}
		if code != 0 {
			cancel() // the reader went away
		}
	}
	var wg sync.WaitGroup
	for i, s := range stores {
		s, prev := s, snaps[i]
		wg.Add(1)
		go func() {
			defer wg.Done()
			warned := false
			s.WatchFrom(ctx, prev, approveWatchInterval, func(ev brokerstore.Event) {
				now := time.Now().UTC()
				evView := s.EventView(ev, now)
				if evView.Request != nil {
					evView.Request.Answers = requestAnswersForStore(s, evView.Request.State, evView.Request.Kind)
				}
				emit(evView, now.Format(time.RFC3339)+" "+s.Summary(ev))
			}, func(err error) {
				mu.Lock()
				defer mu.Unlock()
				if !warned {
					fmt.Fprintf(errs, "yolo approve: reading the store failed: %s; still watching, and retrying every %s.\n", termsafe.Visible(err.Error()), approveWatchInterval)
					warned = true
				}
			})
		}()
	}
	wg.Wait()
	return code
}

// approveCauseClause is " (cause: <pack or config>: <error>)" for a store whose selection could
// not be confirmed, placed at the head of the line, ahead of its source label and trailing advice, so brokerhook.failureLine, which
// keeps the first FailureLineMax bytes, preserves the root cause in Request.HookFailure.
func approveCauseClause(s *brokerstore.Store) string {
	if s.ApprovalCause == "" {
		return ""
	}
	return " (cause: " + termsafe.Visible(s.ApprovalCause) + ")"
}
