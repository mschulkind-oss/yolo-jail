package cli

import (
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
	"github.com/mschulkind-oss/yolo-jail/internal/brokercore"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/callbroker"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/ghbroker"
	"github.com/mschulkind-oss/yolo-jail/internal/gitbroker"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
)

// approvalStores joins core-owned authorities, sources declared by the user-scope selected
// packs, and safe on-disk stores whose source is no longer known to be selected. Discovery is a
// host selection prediction, not proof of a request's launch selection; git,
// GitHub and selected call brokers each need their own live core revalidator.
// Legacy or removed sources remain deny-only.
func approvalStores() ([]*brokerstore.Store, []string, error) {
	selected := map[string]*brokerstore.Store{}
	owners := map[string]string{}
	var diagnostics []string
	// causes are the compact "<pack or config>: <error>" forms of each diagnostic, for the one
	// stderr line a hook's failure record keeps (approveCauseMax).
	var causes []string
	// A selected pack the pack store lacks is fetched here, as a launch fetches it, so approvals
	// keep working without a manual fetch; only a failed fetch leaves it skipped, with its error.
	config.EnableMissingPackFetch(os.Stderr)
	packs, skipped, problems, complete := config.UserScopeSelectedPacksWithNotes()
	defer packload.ReleaseEmbedded()
	// A pack whose local source is gone declares nothing, so it leaves the selection complete; it
	// is still named, with the next step, and the sources it cannot touch keep their authority.
	for _, note := range skipped {
		fmt.Fprintln(os.Stderr, "NOTE: "+termsafe.Visible(note))
	}
	if !complete {
		why := "no reason was recorded"
		if len(problems) != 0 {
			why = termsafe.Visible(strings.Join(problems, "; "))
		}
		causes = append(causes, "user-scope pack selection: "+why)
		diagnostics = append(diagnostics, "INCOMPLETE: the user-scope pack selection could not be fully resolved ("+why+"); run `yolo check`, repair or fetch the named packs, then retry. Sources with unknown selection are listed but cannot grant approvals.")
	}
	for _, pack := range packs {
		modules, refusals, warnings, err := packload.ReadableLoopholeModules(pack)
		if err != nil {
			if !pack.Official {
				fmt.Fprintln(os.Stderr, "NOTE: "+termsafe.Visible(fmt.Sprintf("yolo skipped loophole declarations for selected pack %s when checking broker approvals: %v. It adds nothing here and other brokers' grants are unaffected. To repair this, fix the pack or run `yolo pack remove %s`.", pack.Name, err, pack.Name)))
				continue
			}
			causes = append(causes, fmt.Sprintf("%s: %v", pack.Name, err))
			diagnostics = append(diagnostics, fmt.Sprintf("INCOMPLETE: cannot read loophole declarations for selected pack %s: %v; run `yolo check`, repair the pack, then retry.", pack.Name, err))
			continue
		}
		if len(refusals) != 0 || len(warnings) != 0 {
			details := append(append([]string(nil), refusals...), warnings...)
			if !pack.Official {
				fmt.Fprintln(os.Stderr, "NOTE: "+termsafe.Visible(fmt.Sprintf("yolo skipped loophole declarations for selected pack %s when checking broker approvals: %s. It adds nothing here and other brokers' grants are unaffected. To repair this, fix the pack or run `yolo pack remove %s`.", pack.Name, strings.Join(details, "; "), pack.Name)))
				continue
			}
			causes = append(causes, fmt.Sprintf("%s: %s", pack.Name, strings.Join(details, "; ")))
			diagnostics = append(diagnostics, fmt.Sprintf("INCOMPLETE: selected pack %s has unreadable loophole declarations: %s; run `yolo check`, repair the pack, then retry.", pack.Name, strings.Join(details, "; ")))
		}
		for _, module := range modules {
			if module.Decl == nil || module.Decl.Brokered == nil && module.Decl.CallBroker == nil {
				continue
			}
			source := ""
			if module.Decl.CallBroker != nil {
				source = module.Decl.CallBroker.Source
			} else {
				source = module.Decl.Brokered.Source
			}
			if owner, exists := owners[source]; exists {
				// Always recorded: an earlier diagnostic about another cause must not hide this one.
				dup := fmt.Sprintf("INCOMPLETE: source %s is declared by both selected packs %s and %s; repair the duplicate ownership, then retry.", source, owner, pack.Name)
				if !slices.Contains(diagnostics, dup) {
					causes = append(causes, fmt.Sprintf("source %s: declared by both %s and %s", source, owner, pack.Name))
					diagnostics = append(diagnostics, dup)
				}
				continue
			}
			owners[source] = pack.Name
			// Native adapters are authority, not just store format. Require both the source's
			// matching shipped pack identity and loader-established origin; a configured pack
			// can freely use either source label, or even shadow the shipped pack's name.
			if pack.Official && pack.Name == source && source == gitbroker.Source {
				selected[source] = gitbroker.ApprovalStore()
			} else if pack.Official && pack.Name == source && source == ghbroker.Source {
				selected[source] = ghbroker.ApprovalStore()
			} else if module.Decl.CallBroker != nil && source != gitbroker.Source && source != ghbroker.Source {
				store := genericApprovalStore(source)
				store.Revalidate = callbroker.ApprovalAuthority
				// A timed answer (BX-D17), one entry per write, stored all-or-none (BX-D18);
				// a pack answer is never permanent (OQ-BX7).
				store.Entries, store.TimedLimit = callbroker.RequestEntries, callbroker.ApprovalTimedLimit
				store.Audit = callbroker.StoreAudit(brokeraudit.Open(paths.BrokerAuditLog(), nil), source)
				selected[source] = store
			} else {
				selected[source] = genericApprovalStore(source)
			}
		}
	}

	// Direct child source dirs are only store identifiers. Token validation precedes path
	// construction; symlinks and non-directories are ignored, and no contents are executed.
	entries, err := os.ReadDir(paths.BrokerDir())
	if err != nil && !os.IsNotExist(err) {
		return nil, diagnostics, fmt.Errorf("read approval source directories under %s: %w", paths.BrokerDir(), err)
	}
	bySource := make(map[string]*brokerstore.Store, len(selected)+len(entries))
	for source, store := range selected {
		status := "selected"
		if !complete || len(diagnostics) != 0 {
			status = "unknown"
		}
		store.ApprovalStatus = status
		if status == "unknown" {
			store.Revalidate, store.Entries, store.TimedLimit = nil, nil, nil
			store.ApprovalDiagnostic = strings.Join(diagnostics, " ")
			store.ApprovalCause = compactCause(causes)
		}
		bySource[source] = store
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || !loopholedecl.ValidBrokerSourceName(name) {
			continue
		}
		if _, registered := bySource[name]; registered {
			continue
		}
		store := genericApprovalStore(name)
		store.ApprovalStatus = "removed"
		if !complete || len(diagnostics) != 0 {
			store.ApprovalStatus = "unknown"
			store.ApprovalDiagnostic = strings.Join(diagnostics, " ")
			store.ApprovalCause = compactCause(causes)
		}
		bySource[name] = store
	}

	names := make([]string, 0, len(bySource))
	for name := range bySource {
		names = append(names, name)
	}
	sort.Strings(names)
	stores := make([]*brokerstore.Store, 0, len(names))
	for _, name := range names {
		stores = append(stores, bySource[name])
	}
	return stores, diagnostics, nil
}

// genericApprovalStore publishes request outcomes to yolo wait/history and audits decisions
// through the existing source-neutral core event path. Without a source-specific revalidator
// it is deny-only; selected call brokers install their own adapter and redacted audit.
func genericApprovalStore(source string) *brokerstore.Store {
	return &brokerstore.Store{Dir: paths.BrokerSourceDir(source), Source: source, PublishRecords: true,
		Audit: brokercore.StoreAudit(brokeraudit.Open(paths.BrokerAuditLog(), nil), source)}
}

// operationSummaryLines is what `yolo approve` adds under a request that carries a scoped
// operation (brokerstore.Request.CallReads/CallWrites/ContextName): each read subject, each write
// and its candidate cells, and the NAME of the execution context. It prints resource ids the
// request already shows and never a context's field values, a digest or a profile or provider
// setting. These lines are a view of the request, never an authority: the answer binds the
// request's digest, not this text. A pending request's next step is the answer verbs; a refusal's
// is the editing verb, host `yolo config apply` and a relaunch.
func operationSummaryLines(r brokerstore.Request) []string {
	var lines []string
	for _, read := range r.CallReads {
		cell := read.Cell
		if cell == "" {
			cell = "read"
		}
		lines = append(lines, "reads "+cell+" on "+callChainText(read.Chain))
	}
	for _, write := range r.CallWrites {
		line := "writes " + write.Cell + " on " + callChainText(write.Chain)
		if write.Role == brokerstore.RoleWithheldWrite && len(write.Candidates) != 0 {
			line += " (the broker withheld which; candidates: " + strings.Join(write.Candidates, ", ") + ")"
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 && r.ContextName == "" {
		return nil
	}
	if r.ContextName != "" {
		lines = append(lines, "context "+r.ContextName)
	}
	for i := range lines {
		lines[i] = termsafe.Visible(lines[i])
	}
	return lines
}

func callChainText(chain []brokerstore.CallResource) string {
	parts := make([]string, len(chain))
	for i, c := range chain {
		parts[i] = c.Type + ":" + c.ID
	}
	return strings.Join(parts, " > ")
}

// approveCauseMax bounds the compact cause `yolo approve` puts on its final stderr line: the
// line reaches a request's HookFailure through brokerhook.failureLine, which keeps
// FailureLineMax (240) bytes, so the cause sits early and short enough to survive.
const approveCauseMax = 120

// compactCause joins the failing pack or config and its error, cut to approveCauseMax bytes.
func compactCause(causes []string) string {
	c := strings.Join(causes, "; ")
	c = strings.Join(strings.Fields(termsafe.Visible(c)), " ")
	if len(c) > approveCauseMax {
		c = strings.ToValidUTF8(c[:approveCauseMax-3], "") + "..."
	}
	return c
}
