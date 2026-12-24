package cli

// mcpservers_verbs.go is `yolo allow mcp_servers <level> <server>` and `yolo request mcp_servers
// <server>` (GS-D5, OQ-GS2 Option B): the default-off grant for a sign_in = "once" MCP server that
// does not bind an auth_service. It mirrors authservices_verbs.go: an allow lands in the user config's
// [allow.mcp_servers.<level>], a request in [requests].mcp_servers, and the gate asks the human.

import (
	"fmt"
	"io"
	"slices"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/configedit"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// mcpServersLevels are the ceiling lists an allow may name (the same three as auth_services).
var mcpServersLevels = []string{"always", "on_request", "never"}

const allowMCPServersUsage = `usage: yolo allow mcp_servers <always|on_request|never> <server> [--dry-run]`

const requestMCPServersUsage = `usage: yolo request mcp_servers <server> [--local] [--dry-run]`

// mcpServerGrantable reports whether the user config registers mcp_servers.<server> as a legacy
// sign_in = "once" server that binds no auth_service: only those take an mcp_servers grant (GS-D5).
// A server with an auth_service takes its grant from [allow.auth_services]; anything else is refused.
func mcpServerGrantable(server string) (bool, error) {
	userCfg, err := config.UserScopeConfig(false, func(string) {})
	if err != nil {
		return false, err
	}
	servers, ok := userCfg.Get("mcp_servers")
	if !ok {
		return false, nil
	}
	table, ok := servers.(*jsonx.OrderedMap)
	if !ok {
		return false, nil
	}
	raw, ok := table.Get(server)
	if !ok {
		return false, nil
	}
	entry, ok := jsonx.Plain(raw).(map[string]any)
	if !ok {
		return false, nil
	}
	if authService, _ := entry["auth_service"].(string); authService != "" {
		return false, nil
	}
	signIn, _ := entry["sign_in"].(string)
	return signIn == config.MCPSignInOnce, nil
}

// mcpServerNotGrantableRefusal names the step that makes the server grantable.
func mcpServerNotGrantableRefusal(verb, server string) string {
	return fmt.Sprintf("yolo %s: mcp_servers.%s is not a user-scope server with sign_in = \"once\" and no auth_service. "+
		"Register it on the host with:\n    yolo config set mcp_servers.%s.sign_in once --user\n"+
		"(a server bound to an auth_service takes its grant from `yolo allow auth_services`).\n", verb, server, server)
}

// allowMCPServersRun is `yolo allow mcp_servers <level> <server>`, args being what follows `mcp_servers`.
func allowMCPServersRun(args []string, dryRun bool, out, errw io.Writer) int {
	if len(args) != 2 {
		fmt.Fprintln(errw, allowMCPServersUsage)
		return 2
	}
	level, server := args[0], args[1]
	if !slices.Contains(mcpServersLevels, level) {
		fmt.Fprintf(errw, "yolo allow: mcp_servers takes always, on_request, or never, not %q.\n\n%s\n", level, allowMCPServersUsage)
		return 2
	}
	// The user config is the host's: a jail cannot write it (as every allow).
	if config.InJail() {
		argv := []string{"yolo", "allow", "mcp_servers", level, server}
		fmt.Fprint(errw, "yolo allow changes the user config, which only the human can change, from the host.\n"+
			hostApprovalStep(shquote.Join(argv)))
		return 1
	}
	grantable, err := mcpServerGrantable(server)
	if err != nil {
		fmt.Fprintf(errw, "yolo allow: yolo could not read your user config (%v).\n", err)
		return 1
	}
	if !grantable {
		fmt.Fprint(errw, mcpServerNotGrantableRefusal("allow", server))
		return 1
	}
	key := "allow.mcp_servers." + level
	seeded := false
	target := config.EditTargetChoice{Kind: config.EditTargetUser}
	if declaring := config.UserMCPServerDeclaringFile(server); declaring != "" {
		target = config.EditTargetChoice{Kind: config.EditTargetFile, File: declaring}
	}
	if rc := namedVerbEditSeeded(allowConvertFirst, configEditWorkspace(), key, configedit.Append, server, nil, &seeded,
		target, dryRun, false, out, errw); rc != 0 {
		return rc
	}
	if dryRun {
		return 0
	}
	return allowOfferApproval(out, errw)
}

// requestMCPServersRun is `yolo request mcp_servers <server> [--local] [--dry-run]`, args being what
// follows `mcp_servers`. It works in a jail too: it writes the project's request, not the user config.
func requestMCPServersRun(workspace string, args []string, local, dryRun bool, out, errw io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(errw, requestMCPServersUsage)
		return 2
	}
	server := args[0]
	if workspace == "" {
		workspace = configEditWorkspace()
	}
	grantable, err := mcpServerGrantable(server)
	if err != nil {
		fmt.Fprintf(errw, "yolo request: yolo could not read your user config (%v).\n", err)
		return 1
	}
	if !grantable {
		fmt.Fprint(errw, mcpServerNotGrantableRefusal("request", server))
		return 1
	}
	if rc := requestAppendValues(workspace, "requests.mcp_servers", []string{server},
		localChoice(local), dryRun, out, errw); rc != 0 {
		return rc
	}
	if !dryRun {
		fmt.Fprintln(out, requestApprovalLine(false))
	}
	return 0
}
