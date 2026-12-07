package copilotauth

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// DefaultBroker returns the canonical host Broker rooted at DefaultStatePath().
func DefaultBroker() Broker {
	statePath := DefaultStatePath()
	return Broker{
		StatePath: statePath,
		LockPath:  filepath.Join(filepath.Dir(statePath), LockFileName),
		Exchanger: Upstream{},
	}
}

// LoginOptions configures Login.
type LoginOptions struct {
	EnterpriseDomain string
	Broker           Broker
	Exchanger        Exchanger
	DeviceFlow       DeviceFlowClient
	Out              io.Writer
}

// Login runs GitHub Device Flow, verifies Copilot access via
// /copilot_internal/v2/token, and atomically writes credentials.json (0600)
// under refresh.lock. Any existing credentials.json is untouched on error or
// cancellation.
func Login(ctx context.Context, opts LoginOptions) (State, error) {
	domain, err := NormalizeEnterpriseDomain(opts.EnterpriseDomain)
	if err != nil {
		return State{}, err
	}
	exchanger := opts.Exchanger
	if exchanger == nil {
		exchanger = Upstream{}
	}

	githubToken, err := opts.DeviceFlow.RunDeviceFlow(ctx, domain, func(code DeviceCodeResponse) {
		if opts.Out != nil {
			fmt.Fprintf(opts.Out, "To authenticate with GitHub Copilot, open:\n  %s\nand enter code: %s\nWaiting for authorization...\n",
				code.VerificationURI, code.UserCode)
		}
	})
	if err != nil {
		return State{}, err
	}

	tok, err := exchanger.Exchange(ctx, githubToken, domain)
	if err != nil {
		return State{}, fmt.Errorf("verify Copilot subscription access: %w", err)
	}

	return opts.Broker.Replace(githubToken, domain, tok)
}

// ImportOptions configures Import.
type ImportOptions struct {
	FromPath   string
	Candidates []string
	Broker     Broker
	Exchanger  Exchanger
}

// ImportResult reports the source file imported and the resulting canonical State.
type ImportResult struct {
	SourcePath string
	State      State
}

// Import explicitly adopts a "github-copilot" OAuth entry from FromPath (or the
// first matching candidate in Candidates / DefaultImportCandidates()), validates
// it against /copilot_internal/v2/token, and writes credentials.json (0600)
// under refresh.lock without mutating the source auth.json.
func Import(ctx context.Context, opts ImportOptions) (ImportResult, error) {
	sourcePath := strings.TrimSpace(opts.FromPath)
	if sourcePath == "" {
		candidates := opts.Candidates
		if len(candidates) == 0 {
			candidates = DefaultImportCandidates()
		}
		found, ok := FindLegacyPiCopilotAuth(candidates)
		if !ok {
			return ImportResult{}, fmt.Errorf("no \"github-copilot\" OAuth entry found in %s; pass --from <path> or run `yolo copilot-auth login`",
				strings.Join(candidates, " or "))
		}
		sourcePath = found
	}

	entry, domain, err := ReadPiCopilotEntry(sourcePath)
	if err != nil {
		return ImportResult{}, err
	}

	exchanger := opts.Exchanger
	if exchanger == nil {
		exchanger = Upstream{}
	}
	tok, err := exchanger.Exchange(ctx, entry.Refresh, domain)
	if err != nil {
		return ImportResult{}, fmt.Errorf("validate imported GitHub Copilot token from %s: %w", sourcePath, err)
	}

	state, err := opts.Broker.Replace(entry.Refresh, domain, tok)
	if err != nil {
		return ImportResult{}, err
	}
	return ImportResult{SourcePath: sourcePath, State: state}, nil
}

// StatusReport summarizes the host's GitHub Copilot login state with zero
// secret values.
type StatusReport struct {
	LoggedIn         bool
	EnterpriseDomain string
	APIBaseURL       string
	CopilotExpiresAt int64
	Generation       uint64
	LegacyImportPath string
}

// Status reads the canonical store without refreshing or exposing secrets.
// When unauthenticated, it checks candidates (or DefaultImportCandidates()) for
// a legacy "github-copilot" entry in auth.json.
func Status(broker Broker, candidates []string) (StatusReport, error) {
	state, err := broker.Current()
	if errors.Is(err, os.ErrNotExist) {
		if len(candidates) == 0 {
			candidates = DefaultImportCandidates()
		}
		legacyPath, _ := FindLegacyPiCopilotAuth(candidates)
		return StatusReport{
			LoggedIn:         false,
			LegacyImportPath: legacyPath,
		}, nil
	}
	if err != nil {
		return StatusReport{}, err
	}
	domain := state.EnterpriseDomain
	if domain == "" {
		domain = "github.com"
	}
	return StatusReport{
		LoggedIn:         true,
		EnterpriseDomain: domain,
		APIBaseURL:       state.APIBaseURL,
		CopilotExpiresAt: state.CopilotExpiresAt,
		Generation:       state.Generation,
	}, nil
}

// UnloggedInPiNotice returns the one-line launch notice shown when pi and
// copilot-auth are selected but the host copilot-auth store has no login yet.
// When a legacy "github-copilot" entry exists in candidates (or
// DefaultImportCandidates), it leads with `yolo copilot-auth import`;
// otherwise it leads with `yolo copilot-auth login`.
func UnloggedInPiNotice(candidates []string) string {
	if len(candidates) == 0 {
		candidates = DefaultImportCandidates()
	}
	if _, ok := FindLegacyPiCopilotAuth(candidates); ok {
		return "copilot-auth: not logged in on the host; pi will keep using auth.json until you run `yolo copilot-auth import` (or `yolo copilot-auth login`)."
	}
	return "copilot-auth: not logged in on the host; run `yolo copilot-auth login` (or `yolo copilot-auth import`) to route pi through the host broker."
}
