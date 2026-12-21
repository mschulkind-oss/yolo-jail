package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"sort"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

const authUsage = `Usage: yolo auth <login|status|logout> [service]

Manage host-only OAuth sign-ins for user-scope [auth_services.<name>]
registrations. Client secrets and refresh tokens stay strictly in host custody
and never enter any jail.

Subcommands:
  login <service>      Sign in to a registered [auth_services.<service>] on the
                       host using PKCE and a local loopback callback. Refuses
                       inside a jail.
  status [service]     Show token-free registration and custody status for all
                       registered services, or one named service (--json).
  logout <service>     Remove the host custody sign-in record for <service>. Leaves
                       user config and client_secret_file untouched. Refuses
                       inside a jail; logging out of a service that is not signed
                       in is a harmless no-op.

status flags:
  --json               Emit machine-readable JSON status.

  --help, -h           Show this help.

Examples:
  yolo auth login example
  yolo auth status
  yolo auth status --json
  yolo auth logout example`

type authDeps struct {
	httpClient  *http.Client
	openBrowser func(string) error
	custodyDir  string
	now         func() time.Time
}

func defaultAuthDeps() authDeps {
	return authDeps{
		openBrowser: openBrowserURL,
		custodyDir:  paths.ServiceAuthDir(),
		now:         time.Now,
	}
}

func openBrowserURL(rawURL string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", rawURL)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", rawURL)
	default:
		cmd = exec.Command("xdg-open", rawURL)
	}
	return cmd.Start()
}

// runAuth is `yolo auth`. args is the rewritten argv[1:], so args[0] is the verb.
func runAuth(args []string) int {
	if answerHelp("auth", args, os.Stdout) {
		return 0
	}
	return authMain(args[1:], config.InJail(), os.Stdout, os.Stderr, defaultAuthDeps())
}

func authMain(args []string, inJail bool, stdout, stderr io.Writer, deps authDeps) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, authUsage)
		return 2
	}
	if deps.custodyDir == "" {
		deps.custodyDir = paths.ServiceAuthDir()
	}
	if deps.now == nil {
		deps.now = time.Now
	}

	switch args[0] {
	case "login":
		if inJail {
			fmt.Fprintln(stderr, "yolo auth login: run it on the host. Inside a jail, "+
				"host-only client_secret and refresh tokens are not accessible.")
			return 2
		}
		fs := flag.NewFlagSet("auth login", flag.ContinueOnError)
		fs.SetOutput(stderr)
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if fs.NArg() != 1 {
			fmt.Fprintln(stderr, "usage: yolo auth login <service>")
			return 2
		}
		service := fs.Arg(0)
		if !mcpauth.ServiceNamePattern.MatchString(service) {
			fmt.Fprintf(stderr, "yolo auth login: invalid service name %q\n", service)
			return 2
		}

		userCfg, err := config.UserScopeConfig(true, func(msg string) {
			fmt.Fprintln(stderr, "yolo auth login:", msg)
		})
		if err != nil {
			fmt.Fprintln(stderr, "yolo auth login:", err)
			return 1
		}
		svcCfg, found, err := config.ReadAuthService(userCfg, service)
		if err != nil {
			fmt.Fprintln(stderr, "yolo auth login:", err)
			return 1
		}
		if !found {
			fmt.Fprintf(stderr, "yolo auth login: [auth_services.%s] is not registered in your user config; "+
				"register it first with `yolo config set auth_services.%s.type oauth2 --user`\n", service, service)
			return 1
		}
		if svcCfg.Type != "oauth2" {
			fmt.Fprintf(stderr, "yolo auth login: [auth_services.%s] has unsupported type %q (expected \"oauth2\")\n", service, svcCfg.Type)
			return 1
		}

		custody, err := mcpauth.NewServiceCustodyStore(deps.custodyDir)
		if err != nil {
			fmt.Fprintln(stderr, "yolo auth login:", err)
			return 1
		}

		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()

		rec, err := mcpauth.RunServiceLogin(ctx, custody, mcpauth.TokenClient{HTTP: deps.httpClient}, mcpauth.ServiceLoginSpec{
			Service:               service,
			Issuer:                svcCfg.Issuer,
			AuthorizationEndpoint: svcCfg.AuthorizationEndpoint,
			TokenEndpoint:         svcCfg.TokenEndpoint,
			ClientID:              svcCfg.ClientID,
			SecretSource:          svcCfg.ClientSecretSource(),
			Scopes:                svcCfg.Scopes,
			ExtraAuthParams:       svcCfg.ExtraAuthParams,
			CallbackPort:          svcCfg.CallbackPort,
			Resource:              svcCfg.Resource,
			Audience:              svcCfg.Audience,
		}, func(authURL string) {
			fmt.Fprintf(stdout, "Open this URL to sign in to %s:\n  %s\n", service, authURL)
			if deps.openBrowser != nil {
				if openErr := deps.openBrowser(authURL); openErr != nil {
					fmt.Fprintf(stderr, "yolo auth login: could not open browser automatically (%v); open the URL above manually\n", openErr)
				}
			}
		})
		if err != nil {
			fmt.Fprintln(stderr, "yolo auth login:", err)
			return 1
		}
		expires := time.UnixMilli(rec.ExpiresAtMS).UTC().Format(time.RFC3339)
		fmt.Fprintf(stdout, "Signed in to %s (generation %d, expires %s; stored in host custody %s).\n",
			rec.Service, rec.Generation, expires, deps.custodyDir)
		return 0

	case "logout":
		if inJail {
			fmt.Fprintln(stderr, "yolo auth logout: run it on the host. Inside a jail, "+
				"host-only client_secret and refresh tokens are not accessible.")
			return 2
		}
		if len(args) != 2 {
			fmt.Fprintln(stderr, "usage: yolo auth logout <service>")
			return 2
		}
		service := args[1]
		if !mcpauth.ServiceNamePattern.MatchString(service) {
			fmt.Fprintf(stderr, "yolo auth logout: invalid service name %q\n", service)
			return 2
		}
		custody, err := mcpauth.NewServiceCustodyStore(deps.custodyDir)
		if err != nil {
			fmt.Fprintln(stderr, "yolo auth logout:", err)
			return 1
		}
		removed, err := custody.Delete(service)
		if err != nil {
			fmt.Fprintln(stderr, "yolo auth logout:", err)
			return 1
		}
		if !removed {
			fmt.Fprintf(stdout, "%s is not signed in; nothing to remove.\n", service)
			return 0
		}
		fmt.Fprintf(stdout, "Signed out of %s (removed host custody record in %s).\n", service, deps.custodyDir)
		return 0

	case "status":
		fs := flag.NewFlagSet("auth status", flag.ContinueOnError)
		fs.SetOutput(stderr)
		jsonOut := fs.Bool("json", false, "emit machine-readable JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if fs.NArg() > 1 {
			fmt.Fprintln(stderr, "usage: yolo auth status [service] [--json]")
			return 2
		}
		filter := ""
		if fs.NArg() == 1 {
			filter = fs.Arg(0)
			if !mcpauth.ServiceNamePattern.MatchString(filter) {
				fmt.Fprintf(stderr, "yolo auth status: invalid service name %q\n", filter)
				return 2
			}
		}

		userCfg := config.UserScopeConfigOrEmpty()
		services, err := config.ReadAuthServices(userCfg)
		if err != nil {
			fmt.Fprintln(stderr, "yolo auth status:", err)
			return 1
		}
		var snap mcpauth.ServiceCustodyFile
		if !inJail {
			if custody, err := mcpauth.NewServiceCustodyStore(deps.custodyDir); err == nil {
				if readSnap, readErr := custody.Read(); readErr == nil {
					snap = readSnap
				}
			}
		}
		byService := make(map[string]mcpauth.ServiceRecord, len(snap.Records))
		for _, rec := range snap.Records {
			byService[rec.Service] = rec
		}

		names := make([]string, 0, len(services))
		for name := range services {
			if filter == "" || name == filter {
				names = append(names, name)
			}
		}
		sort.Strings(names)

		type statusRow struct {
			Service      string `json:"service"`
			Type         string `json:"type"`
			ClientID     string `json:"client_id,omitempty"`
			SecretSource string `json:"secret_source"`
			Status       string `json:"status"`
			Generation   uint64 `json:"generation,omitempty"`
			ExpiresAt    string `json:"expires_at,omitempty"`
			RefreshedAt  string `json:"refreshed_at,omitempty"`
			NextStep     string `json:"next_step,omitempty"`
		}
		rows := make([]statusRow, 0, len(names))
		nowMS := deps.now().UnixMilli()
		for _, name := range names {
			svc := services[name]
			secretSrc := "public"
			if svc.ClientSecretFile != "" {
				secretSrc = "file"
			} else if len(svc.ClientSecretCommand) > 0 {
				secretSrc = "command"
			}
			row := statusRow{
				Service:      name,
				Type:         svc.Type,
				ClientID:     svc.ClientID,
				SecretSource: secretSrc,
				Status:       "not_signed_in",
				NextStep:     fmt.Sprintf("yolo auth login %s", name),
			}
			if inJail {
				row.Status = "host_custody_hidden"
				row.NextStep = fmt.Sprintf("run `yolo auth status %s` on the host", name)
			} else if rec, ok := byService[name]; ok {
				row.Generation = rec.Generation
				row.RefreshedAt = rec.RefreshedAt
				if rec.ExpiresAtMS > 0 {
					row.ExpiresAt = time.UnixMilli(rec.ExpiresAtMS).UTC().Format(time.RFC3339)
				}
				switch {
				case rec.State == "dead":
					row.Status = "expired_reauth_required"
				case rec.ExpiresAtMS > 0 && rec.ExpiresAtMS <= nowMS:
					if rec.RefreshToken != "" {
						row.Status = "refreshable"
						row.NextStep = ""
					} else {
						row.Status = "expired_reauth_required"
					}
				case rec.State == "live":
					row.Status = "signed_in"
					row.NextStep = ""
				default:
					row.Status = rec.State
				}
			}
			rows = append(rows, row)
		}

		if *jsonOut {
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			if err := enc.Encode(map[string]any{"services": rows}); err != nil {
				fmt.Fprintln(stderr, "yolo auth status:", err)
				return 1
			}
			return 0
		}
		if len(rows) == 0 {
			if filter != "" {
				fmt.Fprintf(stdout, "Service %q is not registered under [auth_services.%s].\n", filter, filter)
				fmt.Fprintf(stdout, "Register it on the host with: yolo config set auth_services.%s.type oauth2 --user\n", filter)
			} else {
				fmt.Fprintln(stdout, "No [auth_services.<name>] registrations found in user config.")
			}
			return 0
		}
		for _, row := range rows {
			line := fmt.Sprintf("%s (%s, client=%s): %s", row.Service, row.SecretSource, row.ClientID, row.Status)
			if row.ExpiresAt != "" {
				line += fmt.Sprintf(" (expires %s)", row.ExpiresAt)
			}
			if row.NextStep != "" {
				line += fmt.Sprintf(" — next: %s", row.NextStep)
			}
			fmt.Fprintln(stdout, line)
		}
		return 0

	case "-h", "--help", "help":
		fmt.Fprintln(stdout, authUsage)
		return 0

	default:
		fmt.Fprintf(stderr, "yolo auth: unknown command %q\n\n%s\n", args[0], authUsage)
		return 2
	}
}
