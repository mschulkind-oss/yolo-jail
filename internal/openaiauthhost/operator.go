package openaiauthhost

// operator.go is the HUMAN's door to the machine-wide OpenAI grant: `status`, `import` and
// `logout`, run as the host user against the daemon's private socket.
//
// # Why it lives here and not in internal/cli
//
// The two mutations are served on ONE socket — the private 0600 one, by a handler
// serveSockets gives to that path alone (openaiauthdaemon's two handlers; a `Session.JailID`
// check could never do this job, because on that socket the field falls back to the client's
// own self-asserted value). So a caller needs the socket's PATH, and getting it means
// starting a daemon of the operator's own (StartPrivate, HD-R1: no shared daemon is left to
// find). This package already does exactly that for a managed `yolo host -- codex` launch, and
// the client cannot: openaiauthhost imports openauthclient, so the dependency only runs one
// way. One resolver, two callers.
//
// # It is a HIDDEN verb today, and that is a gap rather than a decision
//
// `yolo internal openai-auth <status|import|logout>` is one registry row away from being
// `yolo openai-auth`, and the OpenAI broker plan's step 11 (deleted 2026-10-16) was right that logout is a thing
// users type — a hidden path is not where a destructive, machine-wide operation should be
// discovered. What it costs is three shared tables in internal/cli (the dispatch registry, the
// `--help` list, the subcommand-usage map) plus the self-documenting-CLI standard's tests, and
// that promotion is the remaining half of this row.

import (
	"fmt"
	"io"
	"os"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/openaiauthdaemon"
	"github.com/mschulkind-oss/yolo-jail/internal/openauthclient"
)

// OperatorUsage is the verb's own help, so a mistyped subcommand answers with the
// three that exist rather than with a client-level "unknown command".
//
// EXPORTED, and internal/cli registers THIS string as `yolo openai-auth`'s usage
// rather than holding its own copy. One string reaches both doors — the public
// verb's `--help` and this package's unknown-subcommand path — so a fourth
// subcommand cannot be added in one and missed in the other. A second copy in
// internal/cli would be exactly that drift.
//
// It is written for a reader who has never seen this code, because the verb is
// user-facing now, and the one fact it must leave them with is SCOPE: there is a
// single grant per machine, so every subcommand here acts on every workspace and
// every jail at once.
const OperatorUsage = `Usage: yolo openai-auth <status|import|logout|usage>
       yolo openai-auth token

Manage this machine's OpenAI subscription login: the ONE Codex/ChatGPT grant the
host holds and that every workspace and every jail on it borrows. There is no
per-jail copy, so each subcommand below acts on all of them at once.

Subcommands:
  token               Print one sensitive JSON object: access_token, token_type
                      (Bearer), expires_at (Unix milliseconds), account_id.
                      Only inside an explicitly granted host credentials-only
                      launch; never reads credential files or starts login.
                      Invoke again before expiry to renew through the same
                      subscription broker Pi uses. No refresh or ID token.
                      Exit 0: JSON; 1: unavailable/login needed; 2: usage error.
  usage               Print OpenAI/Codex subscription usage JSON on the host
                      through openai-auth-broker's flock-serialized cache and
                      429 backoff (no tokens exposed). Exit 0: usage JSON;
                      1: 429 cooldown JSON on stdout or unavailable;
                      2: usage error / in-jail.
  status              What the grant is — the account it belongs to, its expiry,
                      generation, last refresh and last error code, plus
                      FINGERPRINTS of the tokens. Never the tokens themselves.
  import --from <f>   Install a Codex login as the machine-wide grant, replacing
                      whatever is there.
  logout              Delete the grant. Every workspace, every jail and this host
                      user lose it until someone logs in again.

import flags:
  --from <path>       ABSOLUTE path of the auth.json a ` + "`codex login`" + ` wrote.
                      Required. A symlink, a non-regular file, a file missing any
                      of the three tokens, and a yolo broker view (whose
                      refresh_token is a generation marker rather than a
                      credential) are each refused rather than installed.

  --help, -h          Show this help.

Examples:
  yolo openai-auth status                          # is there a grant, and whose?
  yolo openai-auth import --from /abs/auth.json    # install a codex login as THE grant
  yolo openai-auth logout                          # drop it, machine-wide

Grant the renewable token capability (requires the codex-auth pack):
  yolo host --credentials-only --with-credentials openai-codex -- tokenbadger
The child invokes ` + "`yolo openai-auth token`" + ` repeatedly and keeps tokens only in memory.
` + "`all`" + ` grants static provider keys only; name openai-codex explicitly for this capability.
Only token uses this launch's restricted socket. The operator commands use the
host's PRIVATE credential socket and are unavailable from inside a jail.`

// RunOperator starts the verb's own OpenAI credential daemon (startPrivate: HD-R1 gives a launch
// with no jail a daemon of its own, which ends with it), states what a mutation is about to do,
// and delegates the wire work to the one client. The grant it acts on is still the machine's
// one: every daemon reads and writes the one credentials file, under its refresh lock.
//
// THE DELEGATION IS THE POINT. It hands openauthclient.Run a getenv that answers with the
// resolved socket and with NOTHING for the jail endpoint, so the request goes through the same
// flag parsing, the same framing, the same JSON compaction and the same exit-code mapping as
// every other client call. Composing the request here instead would be a second client, and
// the first thing it would drift on is which door it dials.
func RunOperator(args []string, stdout, stderr io.Writer) int {
	return runOperator(args, func(w io.Writer) (string, func(), error) { return startPrivate(w, invokedExec, "") },
		stdout, stderr)
}

// runOperator is the body with the daemon's start injected, the seam `prepare` already uses for
// the same dependency: a test must be able to exercise the whole verb — the usage refusals, the
// machine-wide notice, the delegation, the door it dials and the daemon's stop — against a
// socket it served itself, without spawning the host daemon.
func runOperator(args []string, ensure func(io.Writer) (string, func(), error), stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, OperatorUsage)
		return 2
	}
	switch args[0] {
	case "token":
		return openauthclient.RunToken(args[1:], os.Getenv, stdout, stderr)
	case "usage":
		return openaiauthdaemon.RunHostUsage(args[1:], config.InJail(), stdout, stderr)
	case "status", "import", "logout":
	case "-h", "--help", "help":
		fmt.Fprintln(stdout, OperatorUsage)
		return 0
	default:
		fmt.Fprintf(stderr, "yolo openai-auth: unknown command %q\n\n%s\n", args[0], OperatorUsage)
		return 2
	}
	// STATED BEFORE IT HAPPENS, not after — the same rule the launch's exec disclosure
	// follows: after the fact a line is a notification that something already happened. It is
	// a disclosure and not a prompt, because the user typed the verb; what they may not know
	// is that its scope is the whole machine rather than this terminal or this workspace.
	if line := machineWideNotice(args[0]); line != "" {
		fmt.Fprintln(stderr, line)
	}
	socket, stop, err := ensure(stderr)
	if err != nil {
		fmt.Fprintln(stderr, "yolo openai-auth:", err)
		return 1
	}
	// The verb's own daemon ends with the verb. A refresh it began finishes before it exits.
	defer stop()
	return openauthclient.Run(args, func(name string) string {
		if name == openauthclient.HostSocketEnv {
			return socket
		}
		// Deliberately not the endpoint variable, even if this process inherited one: this
		// verb is the HOST's, and a jail's door does not serve it.
		return ""
	}, stdout, stderr)
}

func machineWideNotice(action string) string {
	switch action {
	case "logout":
		return "Logging out removes the MACHINE-WIDE OpenAI grant: every workspace, every jail " +
			"and this host user lose it until someone logs in again."
	case "import":
		return "Importing replaces the MACHINE-WIDE OpenAI grant for every workspace and every " +
			"jail with the credential in the file named below."
	default:
		return ""
	}
}
