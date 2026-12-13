package config

import (
	"fmt"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerpolicy"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

// lowerReadableCallRoots moves the format spelling only after workspace layers have merged,
// so readable list resets/unions keep their existing semantics and dual spellings cannot merge.
// Writers move with the value; the gate and validators still consume brokered.<source>.roots.
func lowerReadableCallRoots(values *jsonx.OrderedMap, source *srcNode) (*jsonx.OrderedMap, *srcNode, error) {
	raw, present := values.Get("call_roots")
	if !present {
		return values, source, nil
	}
	roots, ok := asMap(raw)
	if !ok {
		return nil, nil, configErr("config.call_roots: expected an object; use [call_roots] with a list per source")
	}
	brokered, _ := values.Get(brokeredKey)
	brokers, _ := asMap(brokered)
	for _, name := range roots.Keys() {
		if brokers != nil {
			v, _ := brokers.Get(name)
			entry, _ := asMap(v)
			if entry != nil {
				if _, has := entry.Get(brokeredRootsKey); has {
					return nil, nil, configErr("config.call_roots.%s: both call_roots.%s (%s) and brokered.%s.roots (%s) are both set. Keep only one of them for this source, then run `yolo config check`.", name, name,
						strings.Join(source.key("call_roots").key(name).locations(), ", "), name,
						strings.Join(source.key(brokeredKey).key(name).key(brokeredRootsKey).locations(), ", "))
				}
			}
		}
	}
	node := source.key("call_roots")
	source = cloneSourceNode(source)
	for _, name := range roots.Keys() {
		value, _ := roots.Get(name)
		putProjectedReadablePath(values, source, []string{brokeredKey, name, brokeredRootsKey}, value, node.key(name))
	}
	values.Delete("call_roots")
	source = source.without("call_roots")
	return values, source, nil
}

// CoveringCallRoot describes an existing declared call root in effective workspace config
// that already covers a candidate or redundant subpath root.
type CoveringCallRoot struct {
	Root  string
	Files []string
}

// callRootCovers reports whether parent strictly covers child under scope's declared nesting.
// For segment nesting, a single-segment bucket root with a trailing separator (e.g. `s3://bkt/`)
// also covers the bare spelling (`s3://bkt`) and vice versa.
func callRootCovers(matcher brokerpolicy.ScopeMatcher, scope loopholedecl.CallBrokerScope, parent, child string) bool {
	if parent == child {
		return false
	}
	if matcher.Contains(parent, child) {
		return true
	}
	if scope.Nesting == "segment" && len(scope.Separator) == 1 {
		for _, anchor := range scope.Anchors {
			if rest, ok := strings.CutPrefix(child, anchor); ok && rest != "" && !strings.Contains(rest, scope.Separator) {
				if parent == child+scope.Separator {
					return true
				}
			}
		}
	}
	return false
}

// FindCoveringCallRoot checks whether candidate is already covered by a parent root declared
// in the effective workspace config (including yolo-jail.local.toml and includes) for source.
func FindCoveringCallRoot(workspace, source, candidate string) (CoveringCallRoot, bool) {
	if !loopholedecl.ValidCallBrokerRoot(candidate) {
		return CoveringCallRoot{}, false
	}
	selection, _, err := UserScopeSelectedPackResolution()
	if err != nil {
		return CoveringCallRoot{}, false
	}
	bySource, _ := callBrokerInfoBySource(SelectedPackLoopholeResolver(selection.Packs()))
	info, ok := bySource[source]
	if !ok || info.CallBroker == nil || info.CallBroker.Scope.Roots != "declared" {
		return CoveringCallRoot{}, false
	}
	scope := info.CallBroker.Scope
	matcher, err := brokerpolicy.NewScopeMatcher(scope.Nesting, scope.Separator, scope.Anchors)
	if err != nil {
		return CoveringCallRoot{}, false
	}
	read, err := ReadWorkspaceForGate(workspace)
	if err != nil {
		return CoveringCallRoot{}, false
	}
	var best CoveringCallRoot
	found := false
	for _, entry := range read.CallRoots(source) {
		if !callRootCovers(matcher, scope, entry.Repo, candidate) {
			continue
		}
		if !found || len(entry.Repo) < len(best.Root) {
			best = CoveringCallRoot{Root: entry.Repo, Files: entry.Files}
			found = true
		}
	}
	return best, found
}

// RedundantCallRootWarnings reports declared call_roots entries in the effective workspace
// config that are already covered by a parent root for the same source. Each warning leads
// with `config.brokered.<source>.roots[<i>]:` so Sources.Annotate attaches the file/line and
// rewrites TOML paths to `config.call_roots.<source>`.
func RedundantCallRootWarnings(ws *jsonx.OrderedMap, wsSrc *Sources, resolver LoopholeResolver) []string {
	if ws == nil || resolver == nil {
		return nil
	}
	bySource, _ := callBrokerInfoBySource(resolver)
	bv, _ := ws.Get(brokeredKey)
	sources, ok := asMap(bv)
	if !ok {
		return nil
	}
	var warnings []string
	for _, source := range sources.Keys() {
		info, selected := bySource[source]
		if !selected || info.CallBroker == nil || info.CallBroker.Scope.Roots != "declared" {
			continue
		}
		scope := info.CallBroker.Scope
		matcher, err := brokerpolicy.NewScopeMatcher(scope.Nesting, scope.Separator, scope.Anchors)
		if err != nil {
			continue
		}
		sv, _ := sources.Get(source)
		src, ok := asMap(sv)
		if !ok {
			continue
		}
		raw, _ := src.Get(brokeredRootsKey)
		list, ok := raw.([]any)
		if !ok || len(list) < 2 {
			continue
		}
		var node *srcNode
		if wsSrc != nil {
			node = wsSrc.node().key(brokeredKey).key(source).key(brokeredRootsKey)
		}
		for i, rawChild := range list {
			child, ok := rawChild.(string)
			if !ok || !loopholedecl.ValidCallBrokerRoot(child) {
				continue
			}
			bestIdx := -1
			bestParent := ""
			for j, rawParent := range list {
				if j == i {
					continue
				}
				parent, ok := rawParent.(string)
				if !ok || !loopholedecl.ValidCallBrokerRoot(parent) || parent == child {
					continue
				}
				if !callRootCovers(matcher, scope, parent, child) {
					continue
				}
				// For mutually equivalent spellings (e.g. `s3://bkt` and `s3://bkt/`),
				// warn only on the later entry so we don't emit two symmetric warnings.
				if callRootCovers(matcher, scope, child, parent) && j > i {
					continue
				}
				if bestIdx == -1 || len(parent) < len(bestParent) {
					bestIdx = j
					bestParent = parent
				}
			}
			if bestIdx == -1 {
				continue
			}
			var parentFiles []string
			if node != nil {
				for _, writer := range node.elem(bestIdx).writerList() {
					if writer.file == nil {
						continue
					}
					label := writer.file.rel
					if label == "" {
						label = writer.file.label()
					}
					if label != "" && !inList(parentFiles, label) {
						parentFiles = append(parentFiles, label)
					}
				}
			}
			from := ""
			if len(parentFiles) > 0 {
				from = " (from " + strings.Join(parentFiles, ", ") + ")"
			}
			warnings = append(warnings, fmt.Sprintf(
				"config.%s[%d]: %q is already covered by parent root %q%s. Remove the redundant subpath if it is not needed.",
				brokeredRootsPath(source), i, child, bestParent, from))
		}
	}
	return warnings
}
