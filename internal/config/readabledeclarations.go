package config

import (
	"fmt"
	"slices"
	"sort"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// ReadableDeclarationsForPacks projects explicit declarations from already loaded selected
// packs. Pack roots must remain leased for the duration of the call; this function never stages
// or resolves packs itself.
func ReadableDeclarationsForPacks(packs []*packload.Pack) ([]ReadableBrokerDeclaration, []ReadablePackDeclaration, error) {
	var brokers []ReadableBrokerDeclaration
	var settings []ReadablePackDeclaration
	seen := make(map[string]bool, len(packs))
	for _, pack := range packs {
		if pack == nil || pack.Decl == nil || pack.Name == "" {
			return nil, nil, fmt.Errorf("readable declarations require loaded named pack declarations")
		}
		if seen[pack.Name] {
			return nil, nil, fmt.Errorf("readable declarations contain pack %q more than once", pack.Name)
		}
		seen[pack.Name] = true
		modules, refusals, warnings, err := packload.ReadableLoopholeModules(pack)
		if err != nil {
			return nil, nil, err
		}
		if len(refusals) != 0 || len(warnings) != 0 {
			return nil, nil, fmt.Errorf("pack %s readable declarations: %v", pack.Name, append(refusals, warnings...))
		}
		for _, module := range modules {
			if module.Decl == nil {
				return nil, nil, fmt.Errorf("pack %s loophole %s has no loaded declaration", pack.Name, module.Name)
			}
			moduleSettings := cloneReadableSettingDecls(module.Decl.Settings)
			settings = append(settings, ReadablePackDeclaration{Pack: pack.Name, Settings: moduleSettings,
				Loophole: module.Name, Access: module.Decl.Access, Grants: append([]loopholedecl.Grant(nil), module.Decl.Grants...),
				CallBroker: cloneReadableCallBroker(module.Decl.CallBroker), HTTPProxy: cloneReadableHTTPProxy(module.Decl.HTTPProxy)})
			if module.Decl.CallBroker != nil {
				brokers = append(brokers, readableCallBrokerDeclaration(pack.Name, module.Name, module.Decl.CallBroker, moduleSettings))
			} else if module.Decl.Brokered != nil {
				brokers = append(brokers, readableBrokerDeclaration(pack.Name, module.Name, *module.Decl.Brokered, moduleSettings))
			}
		}
	}
	return brokers, settings, nil
}

func cloneReadableSettingDecls(settings []loopholedecl.Setting) []loopholedecl.Setting {
	if settings == nil {
		return nil
	}
	cloned := append([]loopholedecl.Setting(nil), settings...)
	for i := range cloned {
		if values, ok := settings[i].Default.([]string); ok && values != nil {
			cloned[i].Default = append(make([]string, 0, len(values)), values...)
		}
	}
	return cloned
}

func readableCallBrokerDeclaration(pack, label string, broker *loopholedecl.CallBroker, settings []loopholedecl.Setting) ReadableBrokerDeclaration {
	return ReadableBrokerDeclaration{Pack: pack, Label: label, CallBroker: cloneReadableCallBroker(broker), Settings: cloneReadableSettingDecls(settings)}
}

// ReadableCallBrokerDeclarationFor exposes the canonical detached projection to collectors.
func ReadableCallBrokerDeclarationFor(pack, label string, broker *loopholedecl.CallBroker, settings []loopholedecl.Setting) ReadableBrokerDeclaration {
	return readableCallBrokerDeclaration(pack, label, broker, settings)
}

// ReadableBrokerDeclarationFor exposes the canonical detached projection to collectors.
func ReadableBrokerDeclarationFor(pack, label string, brokered loopholedecl.Brokered) ReadableBrokerDeclaration {
	return readableBrokerDeclaration(pack, label, brokered, nil)
}

func cloneReadableCallBroker(broker *loopholedecl.CallBroker) *loopholedecl.CallBroker {
	if broker == nil {
		return nil
	}
	cloned := *broker
	cloned.Classifier = append([]string(nil), broker.Classifier...)
	cloned.CredentialPaths = append([]string(nil), broker.CredentialPaths...)
	cloned.EnvFromHost = append([]string(nil), broker.EnvFromHost...)
	cloned.Scope.Anchors = slices.Clone(broker.Scope.Anchors)
	if broker.Context != nil {
		context := *broker.Context
		context.Fields = cloneStringMap(broker.Context.Fields)
		context.Unset = slices.Clone(broker.Context.Unset)
		context.RouteAnchors = slices.Clone(broker.Context.RouteAnchors)
		cloned.Context = &context
	}
	cloned.Resources = append([]loopholedecl.CallBrokerResource(nil), broker.Resources...)
	cloned.Cells = cloneReadableCells(broker.Cells)
	cloned.Lookups = append([]loopholedecl.CallBrokerLookup(nil), broker.Lookups...)
	for i := range cloned.Lookups {
		cloned.Lookups[i].CLI = append([]string(nil), broker.Lookups[i].CLI...)
	}
	cloned.ReadOverPost = slices.Clone(broker.ReadOverPost)
	if broker.HTTP != nil {
		http := *broker.HTTP
		http.RequestHeaders = slices.Clone(broker.HTTP.RequestHeaders)
		cloned.HTTP = &http
	}
	cloned.Joins = append([]loopholedecl.CallBrokerJoin(nil), broker.Joins...)
	if broker.ProgramIdentities != nil {
		cloned.ProgramIdentities = make(map[string]loopholedecl.CallBrokerProgramIdentity, len(broker.ProgramIdentities))
		for name, identity := range broker.ProgramIdentities {
			cloned.ProgramIdentities[name] = identity
		}
	}
	return &cloned
}

// readableBrokerDeclaration projects only explicitly declared canonical metadata. Pending-only
// grant kinds are added to the detached broker value because ResolveReadableAllowance validates
// pending capabilities against its mapped-grant set; the source declaration remains untouched.
func readableBrokerDeclaration(pack, label string, brokered loopholedecl.Brokered, settings []loopholedecl.Setting) ReadableBrokerDeclaration {
	declaration := ReadableBrokerDeclaration{
		Pack:                pack,
		Label:               label,
		Brokered:            brokered,
		ReadCapability:      brokered.ReadCapability,
		KindCapabilities:    cloneStringMap(brokered.KindCapabilities),
		PendingCapabilities: append([]string(nil), brokered.PendingCapabilities...),
		Settings:            cloneReadableSettingDecls(settings),
	}
	declaration.Brokered.CredentialPaths = append([]string(nil), brokered.CredentialPaths...)
	declaration.Brokered.Grants = append([]string(nil), brokered.Grants...)
	declaration.Brokered.PendingCapabilities = append([]string(nil), brokered.PendingCapabilities...)
	declaration.Brokered.KindCapabilities = cloneStringMap(brokered.KindCapabilities)
	declaration.Brokered.Cells = cloneReadableCells(brokered.Cells)
	pending := make(map[string]bool, len(brokered.PendingCapabilities))
	for _, capability := range brokered.PendingCapabilities {
		pending[capability] = true
	}
	var pendingOnlyKinds []string
	for kind, capability := range brokered.KindCapabilities {
		if pending[capability] && !containsString(declaration.Brokered.Grants, kind) {
			pendingOnlyKinds = append(pendingOnlyKinds, kind)
		}
	}
	sort.Strings(pendingOnlyKinds)
	declaration.Brokered.Grants = append(declaration.Brokered.Grants, pendingOnlyKinds...)
	return declaration
}

func cloneReadableCells(cells []loopholedecl.CallBrokerCell) []loopholedecl.CallBrokerCell {
	if len(cells) == 0 {
		return nil
	}
	cloned := append([]loopholedecl.CallBrokerCell(nil), cells...)
	for i := range cloned {
		cloned[i].Tables = append([]string(nil), cells[i].Tables...)
		if cells[i].Default != nil {
			cloned[i].Default = make(map[string]bool, len(cells[i].Default))
			for table, enabled := range cells[i].Default {
				cloned[i].Default[table] = enabled
			}
		}
	}
	return cloned
}
