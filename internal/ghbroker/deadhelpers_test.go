package ghbroker

import (
	"context"
	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
	"github.com/mschulkind-oss/yolo-jail/internal/brokercore"
)

// Helpers with no production caller, kept for tests only.

func repoValuedFlag(path, long string) bool {
	for _, f := range repoFlags[path] {
		if f == long {
			return true
		}
	}
	return false
}

// startOnRequest runs the user's on_request for each request this broker lifetime files
// (BB-D75), when one is set (brokercore.StartOnRequest).
func (b *Broker) startOnRequest(ctx context.Context, command string) <-chan struct{} {
	return brokercore.StartOnRequest(ctx, "github-broker", b.store, b.startID,
		func() (string, error) { return command, nil }, b.log)
}

// notHostFileFlags are file-shaped flags the sweep found that name something other than
// a host path: a file inside a repository or a gist, a search filter, a display switch.
// Reviewed, not assumed; the sweep requires every file-shaped flag to be in one of the two
// lists.
var notHostFileFlags = map[string]string{
	"attestation verify --bundle":              "refused command",
	"attestation verify --custom-trusted-root": "refused command",
	"attestation verify --signer-workflow":     "refused command; a workflow path on GitHub",
	"browse --blame":                           "refused command",
	"codespace cp --expand":                    "refused command",
	"codespace cp --recursive":                 "refused command",
	"codespace create --devcontainer-path":     "refused command; a path in the repository",
	"codespace ssh --debug":                    "refused command",
	"gist create --filename":                   "names the gist file for standard input",
	"gist edit --filename":                     "a file inside the gist",
	"gist edit --remove":                       "a file inside the gist",
	"gist list --include-content":              "a search switch",
	"gist view --filename":                     "a file inside the gist",
	"gist view --files":                        "a display switch",
	"repo create --add-readme":                 "creates a file on GitHub",
	"search code --extension":                  "a search filter",
	"search code --filename":                   "a search filter",
	"search code --match":                      "a search filter",
	"skill install --allow-hidden-dirs":        "refused command",
	"skill install --dir":                      "refused command",
	"skill install --from-local":               "refused command",
	"skill list --dir":                         "refused command",
	"skill preview --allow-hidden-dirs":        "refused command",
	"skill update --dir":                       "refused command",
	"workflow run --ref":                       "a branch or tag on GitHub",
	"workflow view --ref":                      "a branch or tag on GitHub",
	"workflow view --yaml":                     "a display switch",
}

// notHostFilePositionals are commands whose usage line names a file, path or directory
// that is NOT on the host: a path in a repository, a key id, a workflow file on GitHub.
var notHostFilePositionals = map[string]string{
	"cache delete":             "a cache key",
	"config get":               "refused command",
	"config set":               "refused command",
	"alias import":             "refused command",
	"attestation download":     "refused command",
	"attestation trusted-root": "names no positional; a host path only through --tuf-root, a host-file flag",
	"attestation verify":       "refused command",
	"browse":                   "refused command",
	"codespace cp":             "refused command",
	"extension install":        "refused command",
	"gist clone":               "refused command",
	"gist edit":                "a file inside the gist",
	"gist rename":              "files inside the gist",
	"gpg-key add":              "refused command",
	"gpg-key delete":           "a key id",
	"issue transfer":           "a repository",
	"label clone":              "a repository",
	"release upload":           "refused command",
	"release verify-asset":     "refused command",
	"repo archive":             "a repository",
	"repo autolink create":     "a key prefix",
	"repo clone":               "refused command",
	"repo delete":              "a repository",
	"repo deploy-key add":      "refused command",
	"repo deploy-key delete":   "a key id",
	"repo edit":                "a repository",
	"repo fork":                "a repository",
	"repo license view":        "a license key",
	"repo read-dir":            "a path in the repository",
	"repo read-file":           "a path in the repository",
	"repo set-default":         "a repository",
	"repo sync":                "refused command",
	"repo unarchive":           "a repository",
	"repo view":                "a repository",
	"skill install":            "refused command",
	"skill preview":            "refused command",
	"skill publish":            "refused command",
	"ssh-key add":              "refused command",
	"workflow view":            "a workflow file on GitHub",
}

// runRoot is the directory every run dir sits in.
func runRoot() string { return brokercore.RunRoot(Source) }

func (b *Broker) window(parentCtx context.Context, fs *factSession, req Request, jail string, stdout, stderr func([]byte), ev *brokeraudit.Event) (int, string) {
	return b.windowWithScope(parentCtx, fs, req, jail, b.scope, stdout, stderr, ev)
}
