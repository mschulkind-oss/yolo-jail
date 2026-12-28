package cli

// artifacts_verbs.go is `yolo allow artifacts <level> <ref>` and `yolo request artifacts <ref>`
// (SDA-D2): the core grant for a private shared artifact (one needing host credentials, local host
// files, or an authenticated endpoint). It mirrors mcpservers_verbs.go: an allow lands in the user
// config's [allow.artifacts.<level>], a request in [requests].artifacts, and the gate asks the human.

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/configedit"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// artifactsLevels are the ceiling lists an allow may name.
var artifactsLevels = []string{"always", "on_request", "never"}

const allowArtifactsUsage = `usage: yolo allow artifacts <always|on_request|never> <ref> [--dry-run]`

const requestArtifactsUsage = `usage: yolo request artifacts <ref> [--local] [--dry-run]`

// artifactKeyArg trims the ref and refuses an empty one: a grant key is never blank.
func artifactKeyArg(raw string) (string, bool) {
	key := strings.TrimSpace(raw)
	return key, key != ""
}

// allowArtifactsRun is `yolo allow artifacts <level> <ref>`, args being what follows `artifacts`.
func allowArtifactsRun(args []string, dryRun bool, out, errw io.Writer) int {
	if len(args) != 2 {
		fmt.Fprintln(errw, allowArtifactsUsage)
		return 2
	}
	level := args[0]
	if !slices.Contains(artifactsLevels, level) {
		fmt.Fprintf(errw, "yolo allow: artifacts takes always, on_request, or never, not %q.\n\n%s\n", level, allowArtifactsUsage)
		return 2
	}
	key, ok := artifactKeyArg(args[1])
	if !ok {
		fmt.Fprintf(errw, "yolo allow: artifacts needs a non-empty ref.\n\n%s\n", allowArtifactsUsage)
		return 2
	}
	// The user config is the host's: a jail cannot write it (as every allow).
	if config.InJail() {
		argv := []string{"yolo", "allow", "artifacts", level, key}
		fmt.Fprint(errw, "yolo allow changes the user config, which only the human can change, from the host.\n"+
			hostApprovalStep(shquote.Join(argv)))
		return 1
	}
	seeded := false
	if rc := namedVerbEditSeeded(allowConvertFirst, configEditWorkspace(), "allow.artifacts."+level, configedit.Append, key, nil, &seeded,
		config.EditTargetChoice{Kind: config.EditTargetUser}, dryRun, false, out, errw); rc != 0 {
		return rc
	}
	if dryRun {
		return 0
	}
	return allowOfferApproval(out, errw)
}

// requestArtifactsRun is `yolo request artifacts <ref> [--local] [--dry-run]`. It works in a jail
// too: it writes the project's request, not the user config.
func requestArtifactsRun(workspace string, args []string, local, dryRun bool, out, errw io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(errw, requestArtifactsUsage)
		return 2
	}
	key, ok := artifactKeyArg(args[0])
	if !ok {
		fmt.Fprintf(errw, "yolo request: artifacts needs a non-empty ref.\n\n%s\n", requestArtifactsUsage)
		return 2
	}
	if workspace == "" {
		workspace = configEditWorkspace()
	}
	if rc := requestAppendValues(workspace, "requests.artifacts", []string{key},
		localChoice(local), dryRun, out, errw); rc != 0 {
		return rc
	}
	if !dryRun {
		fmt.Fprintln(out, requestApprovalLine(false))
	}
	return 0
}
