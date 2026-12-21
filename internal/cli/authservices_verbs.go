package cli

// authservices_verbs.go is `yolo allow auth_services <level> <service>` and
// `yolo request auth_services <service>` (generalized-service-sign-in.md §6, OQ-GS2 Option B).
// An allow is the user's ceiling: it lands in the user config's [allow.auth_services.<level>] and
// takes effect in a workspace only when the workspace's config-change gate approves it. A request
// is the workspace's ask: it lands in [requests].auth_services, and the gate asks the human to
// approve it on `yolo config apply`.

import (
	"fmt"
	"io"
	"slices"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/configedit"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// authServicesLevels are the ceiling lists an allow may name.
var authServicesLevels = []string{"always", "on_request", "never"}

const allowAuthServicesUsage = `usage: yolo allow auth_services <always|on_request|never> <service> [--dry-run]`

const requestAuthServicesUsage = `usage: yolo request auth_services <service> [--local] [--dry-run]`

// authServiceRegistered reports whether the user config registers [auth_services.<service>]. The
// registration is host-only (only the user config may hold client_secret_file and friends), so a
// name the user config does not register is refused here, before anything is written.
func authServiceRegistered(service string) (bool, error) {
	userCfg, err := config.UserScopeConfig(false, func(string) {})
	if err != nil {
		return false, err
	}
	_, ok, err := config.ReadAuthService(userCfg, service)
	return ok, err
}

// authServiceNotRegisteredRefusal names the host command that registers the service.
func authServiceNotRegisteredRefusal(verb, service string) string {
	return fmt.Sprintf("yolo %s: auth_services.%s is not registered in your user config. Register it on the host with:\n"+
		"    yolo config set auth_services.%s.type oauth2 --user\n", verb, service, service)
}

// allowAuthServicesRun is `yolo allow auth_services <level> <service>`, args being what follows
// `auth_services`.
func allowAuthServicesRun(args []string, dryRun bool, out, errw io.Writer) int {
	if len(args) != 2 {
		fmt.Fprintln(errw, allowAuthServicesUsage)
		return 2
	}
	level, service := args[0], args[1]
	if !slices.Contains(authServicesLevels, level) {
		fmt.Fprintf(errw, "yolo allow: auth_services takes always, on_request, or never, not %q.\n\n%s\n", level, allowAuthServicesUsage)
		return 2
	}
	// The user config is the host's: a jail cannot write it (as every allow).
	if config.InJail() {
		argv := []string{"yolo", "allow", "auth_services", level, service}
		fmt.Fprint(errw, "yolo allow changes the user config, which only the human can change, from the host.\n"+
			hostApprovalStep(shquote.Join(argv)))
		return 1
	}
	registered, err := authServiceRegistered(service)
	if err != nil {
		fmt.Fprintf(errw, "yolo allow: yolo could not read your user config (%v).\n", err)
		return 1
	}
	if !registered {
		fmt.Fprint(errw, authServiceNotRegisteredRefusal("allow", service))
		return 1
	}
	key := "allow.auth_services." + level
	seeded := false
	if rc := namedVerbEditSeeded(allowConvertFirst, configEditWorkspace(), key, configedit.Append, service, nil, &seeded,
		config.EditTargetChoice{Kind: config.EditTargetUser}, dryRun, false, out, errw); rc != 0 {
		return rc
	}
	if dryRun {
		return 0
	}
	return allowOfferApproval(out, errw)
}

// requestAuthServicesRun is `yolo request auth_services <service> [--local] [--dry-run]`,
// args being what follows `auth_services`. It works in a jail too: it writes the project's
// request, not the user config.
func requestAuthServicesRun(workspace string, args []string, local, dryRun bool, out, errw io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(errw, requestAuthServicesUsage)
		return 2
	}
	service := args[0]
	if workspace == "" {
		workspace = configEditWorkspace()
	}
	registered, err := authServiceRegistered(service)
	if err != nil {
		fmt.Fprintf(errw, "yolo request: yolo could not read your user config (%v).\n", err)
		return 1
	}
	if !registered {
		fmt.Fprint(errw, authServiceNotRegisteredRefusal("request", service))
		return 1
	}
	if rc := requestAppendValues(workspace, "requests.auth_services", []string{service},
		localChoice(local), dryRun, out, errw); rc != 0 {
		return rc
	}
	if !dryRun {
		fmt.Fprintln(out, requestApprovalLine(false))
	}
	return 0
}
