package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/copilotauth"
)

const copilotAuthUsage = `Usage: yolo copilot-auth <login|import|status|logout>
       yolo copilot-auth token

Manage this machine's GitHub Copilot login: the ONE grant the host broker
holds and that every workspace and every jail on it borrows. Nothing here
prints a token; state, domain, derived api_base_url, and expiry only.

Subcommands:
  token               Print one sensitive JSON object: access_token, token_type
                      (Bearer), expires_at (Unix milliseconds), api_base_url.
                      Only inside an explicitly granted host credentials-only
                      launch; never reads credential files or starts login.
                      Invoke again before expiry to renew through the shared
                      Copilot broker. No github_token.
                      Exit 0: JSON; 1: unavailable/login needed; 2: usage error.
  login [--enterprise <domain>]
                      Run GitHub Device Flow, verify Copilot access, and store
                      the credential in the host broker (credentials.json).
  import [--from <path>]
                      Adopt an existing "github-copilot" OAuth entry from --from
                      (or .pi-shared-credentials/auth.json then ~/.pi/agent/auth.json),
                      validate it, and store it in the host broker without
                      modifying the source auth.json.
  status              Show login state, enterprise domain, derived api_base_url,
                      and Copilot token expiry (no secrets).
  logout              Remove credentials.json from the host broker.

login flags:
  --enterprise <domain>
                      GitHub Enterprise Server domain (default: github.com).

import flags:
  --from <path>       Path to a pi auth.json containing a "github-copilot" entry.

  --help, -h          Show this help.

Examples:
  yolo copilot-auth login
  yolo copilot-auth login --enterprise company.ghe.com
  yolo copilot-auth import
  yolo copilot-auth import --from ~/.pi/agent/auth.json
  yolo copilot-auth status
  yolo copilot-auth logout

login, import, and logout act on the host's broker, so they refuse inside a jail.`

type copilotAuthDeps struct {
	broker     copilotauth.Broker
	exchanger  copilotauth.Exchanger
	deviceFlow copilotauth.DeviceFlowClient
	candidates []string
}

func defaultCopilotAuthDeps() copilotAuthDeps {
	return copilotAuthDeps{
		broker:     copilotauth.DefaultBroker(),
		exchanger:  copilotauth.Upstream{},
		deviceFlow: copilotauth.DeviceFlowClient{},
		candidates: copilotauth.DefaultImportCandidates(),
	}
}

// runCopilotAuth is `yolo copilot-auth`. args is the rewritten argv[1:], so args[0] is the verb.
func runCopilotAuth(args []string) int {
	if answerHelp("copilot-auth", args, os.Stdout) {
		return 0
	}
	return copilotAuthMain(args[1:], config.InJail(), os.Stdout, os.Stderr, defaultCopilotAuthDeps())
}

func copilotAuthMain(args []string, inJail bool, stdout, stderr io.Writer, deps copilotAuthDeps) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, copilotAuthUsage)
		return 2
	}
	switch args[0] {
	case "token":
		return copilotauth.RunToken(args[1:], os.Getenv, stdout, stderr)
	case "login":
		if inJail {
			fmt.Fprintln(stderr, "yolo copilot-auth login: run it on the host. Inside a jail "+
				"credentials.json is not mounted.")
			return 2
		}
		fs := flag.NewFlagSet("copilot-auth login", flag.ContinueOnError)
		fs.SetOutput(stderr)
		enterprise := fs.String("enterprise", "", "GitHub Enterprise Server domain")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if fs.NArg() != 0 {
			fmt.Fprintf(stderr, "yolo copilot-auth login: unexpected argument %q\n", fs.Arg(0))
			return 2
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		state, err := copilotauth.Login(ctx, copilotauth.LoginOptions{
			EnterpriseDomain: *enterprise,
			Broker:           deps.broker,
			Exchanger:        deps.exchanger,
			DeviceFlow:       deps.deviceFlow,
			Out:              stdout,
		})
		if err != nil {
			fmt.Fprintln(stderr, "yolo copilot-auth login:", err)
			return 1
		}
		domain := state.EnterpriseDomain
		if domain == "" {
			domain = "github.com"
		}
		fmt.Fprintf(stdout, "Logged in to GitHub Copilot (%s, api_base_url: %s, expires: %s).\n",
			domain, state.APIBaseURL, formatCopilotExpiry(state.CopilotExpiresAt))
		return 0

	case "import":
		if inJail {
			fmt.Fprintln(stderr, "yolo copilot-auth import: run it on the host. Inside a jail "+
				"credentials.json is not mounted.")
			return 2
		}
		fs := flag.NewFlagSet("copilot-auth import", flag.ContinueOnError)
		fs.SetOutput(stderr)
		from := fs.String("from", "", "Path to auth.json containing a github-copilot entry")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if fs.NArg() != 0 {
			fmt.Fprintf(stderr, "yolo copilot-auth import: unexpected argument %q\n", fs.Arg(0))
			return 2
		}
		res, err := copilotauth.Import(context.Background(), copilotauth.ImportOptions{
			FromPath:   *from,
			Candidates: deps.candidates,
			Broker:     deps.broker,
			Exchanger:  deps.exchanger,
		})
		if err != nil {
			fmt.Fprintln(stderr, "yolo copilot-auth import:", err)
			return 1
		}
		domain := res.State.EnterpriseDomain
		if domain == "" {
			domain = "github.com"
		}
		fmt.Fprintf(stdout, "Imported GitHub Copilot login from %s (%s, api_base_url: %s, expires: %s).\n",
			res.SourcePath, domain, res.State.APIBaseURL, formatCopilotExpiry(res.State.CopilotExpiresAt))
		fmt.Fprintf(stdout, "Next step: remove the legacy %q entry from %s (source file was left untouched).\n",
			copilotauth.PiCopilotProviderKey, res.SourcePath)
		return 0

	case "status":
		report, err := copilotauth.Status(deps.broker, deps.candidates)
		if err != nil {
			fmt.Fprintln(stderr, "yolo copilot-auth status:", err)
			return 1
		}
		if !report.LoggedIn {
			fmt.Fprintln(stdout, "GitHub Copilot: not logged in")
			if report.LegacyImportPath != "" {
				fmt.Fprintf(stdout, "Found a legacy %q entry in %s.\n",
					copilotauth.PiCopilotProviderKey, report.LegacyImportPath)
				fmt.Fprintln(stdout, "Run `yolo copilot-auth import` to adopt it, or `yolo copilot-auth login` to authenticate with GitHub.")
			} else {
				fmt.Fprintln(stdout, "Run `yolo copilot-auth login` to authenticate with GitHub, or `yolo copilot-auth import --from <path>` to adopt an existing auth.json.")
			}
			return 0
		}
		fmt.Fprintln(stdout, "GitHub Copilot: logged in")
		fmt.Fprintf(stdout, "  enterprise_domain: %s\n", report.EnterpriseDomain)
		fmt.Fprintf(stdout, "  api_base_url:      %s\n", report.APIBaseURL)
		fmt.Fprintf(stdout, "  copilot_expires:   %s\n", formatCopilotExpiry(report.CopilotExpiresAt))
		fmt.Fprintf(stdout, "  generation:        %d\n", report.Generation)
		return 0

	case "logout":
		if inJail {
			fmt.Fprintln(stderr, "yolo copilot-auth logout: run it on the host. Inside a jail "+
				"credentials.json is not mounted.")
			return 2
		}
		fmt.Fprintln(stderr, "Logging out removes the MACHINE-WIDE GitHub Copilot login: every "+
			"workspace and every jail lose it until someone runs `yolo copilot-auth login` or `yolo copilot-auth import` again.")
		if err := deps.broker.Logout(); err != nil {
			fmt.Fprintln(stderr, "yolo copilot-auth logout:", err)
			return 1
		}
		fmt.Fprintln(stdout, "Logged out of GitHub Copilot on this machine.")
		return 0

	case "-h", "--help", "help":
		fmt.Fprintln(stdout, copilotAuthUsage)
		return 0

	default:
		fmt.Fprintf(stderr, "yolo copilot-auth: unknown command %q\n\n%s\n", args[0], copilotAuthUsage)
		return 2
	}
}

func formatCopilotExpiry(unixSec int64) string {
	if unixSec <= 0 {
		return "not cached"
	}
	return time.Unix(unixSec, 0).UTC().Format(time.RFC3339)
}
