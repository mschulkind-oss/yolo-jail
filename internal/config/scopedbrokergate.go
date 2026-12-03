package config

import (
	"slices"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

const scopedBrokerPolicyModel = "scoped/1"

func policyModelRecordKey(source string) string { return source + ".policy-model" }

func selectedDeclarationRecordKey(source ScopeSource) string {
	if source.NativeDeclaration {
		return source.Source + ".brokered-declaration"
	}
	return callBrokerScopeRecordKey(source.Source)
}

// PolicyModelApproved reports approval metadata only, never runtime authority or consumption.
func PolicyModelApproved(workspace, source string) bool {
	record, _, err := readScopeRecord(ApprovalScopePath(workspace))
	return err == nil && recordHasPolicyModel(record, source)
}

func recordHasPolicyModel(record scopeRecord, source string) bool {
	return slices.Equal(record[policyModelRecordKey(source)], []string{scopedBrokerPolicyModel})
}

func sourceHasWrites(source ScopeSource) bool {
	return len(source.policyWriteLines) > 0 || slices.ContainsFunc(source.Grants, func(grant brokerscope.Grant) bool { return grant.Kind != brokerscope.KindRead })
}

func nativeDeclarationScope(source *ScopeSource, broker ScopeBroker) {
	if broker.Brokered.Source != broker.Source {
		return
	}
	source.NativeDeclaration = true
	source.DeclarationRequiresApproval = broker.Brokered.ReadMaxFor != ""
	disclosure := []string{"native broker: " + broker.Source,
		"declaration_sha256=" + loopholedecl.BrokeredDeclarationHash(&broker.Brokered)}
	grants := slices.Clone(broker.Brokered.Grants)
	slices.Sort(grants)
	for _, g := range grants {
		if g != "" {
			disclosure = append(disclosure, "grant: "+g)
		}
	}
	if len(broker.Brokered.Cells) > 0 {
		cellNames := make([]string, 0, len(broker.Brokered.Cells))
		for _, c := range broker.Brokered.Cells {
			if c.Name != "" {
				cellNames = append(cellNames, c.Name)
			}
		}
		slices.Sort(cellNames)
		for _, name := range cellNames {
			disclosure = append(disclosure, "cell: "+name)
		}
	}
	if broker.Brokered.UnqualifiedRequests != "" {
		disclosure = append(disclosure, "unqualified_requests="+broker.Brokered.UnqualifiedRequests)
	}
	if broker.Brokered.ReadMaxFor != "" {
		disclosure = append(disclosure, "read_max_for="+broker.Brokered.ReadMaxFor)
	}
	source.Disclosure = disclosure
}

func isDeclarationHashLine(line string) bool {
	return strings.HasPrefix(line, "declaration_sha256=") || strings.HasPrefix(line, "http declaration_sha256=")
}

func declarationHashValue(lines []string) string {
	for _, line := range lines {
		if v, ok := strings.CutPrefix(line, "declaration_sha256="); ok && v != "" {
			return v
		}
	}
	return ""
}

func selectedDeclarationChanged(source ScopeSource, previous []string) bool {
	if source.NativeDeclaration && len(previous) == 0 && !source.DeclarationRequiresApproval {
		return false
	}
	// A native broker's canonical hash covers its entire declaration. If the previously
	// approved record carries the same hash, enriching human-readable disclosure lines
	// does not itself re-prompt.
	if source.NativeDeclaration {
		if prevHash, curHash := declarationHashValue(previous), declarationHashValue(source.Disclosure); prevHash != "" && prevHash == curHash {
			return false
		}
	}
	// A legacy call declaration already disclosed its entire body. Adding the
	// canonical hash does not itself re-prompt or silently rewrite that approval.
	current := source.Disclosure
	if len(previous) > 0 && !slices.ContainsFunc(previous, func(line string) bool { return strings.HasPrefix(line, "declaration_sha256=") }) {
		current = slices.DeleteFunc(slices.Clone(current), func(line string) bool { return strings.HasPrefix(line, "declaration_sha256=") })
	}
	return len(current) > 0 && !sameCallBrokerDisclosure(previous, current)
}

// policyApprovalCheck exposes the legacy-held projection only when the gate is
// already asking, or a caller explicitly records an approval. It is not runtime
// consumption or permission to bypass a native broker's current read floor.
func policyApprovalCheck(check *ScopeCheck) *ScopeCheck {
	if check == nil {
		return nil
	}
	approved := *check
	approved.Sources = slices.Clone(check.Sources)
	for i, source := range approved.Sources {
		if source.policyPending != nil {
			approved.Sources[i] = *source.policyPending
			approved.Sources[i].FirstRead = true
		}
	}
	return &approved
}

func (out *scopeOutcome) publishPolicyApproval(check *ScopeCheck) {
	for _, source := range check.Sources {
		if source.Dormant || !source.concrete() || len(source.Disclosure) == 0 {
			continue
		}
		if !source.NativeDeclaration && len(source.policyWriteLines) == 0 {
			// The marker releases the writes the gate listed. A call-broker source has no
			// listing yet (design 3.7 row 3), so a y for any other change must not release
			// its held write asks unseen.
			continue
		}
		out.next[policyModelRecordKey(source.Source)] = []string{scopedBrokerPolicyModel}
		if len(source.Disclosure) > 0 {
			out.next[selectedDeclarationRecordKey(source)] = slices.Clone(source.Disclosure)
		}
	}
}
