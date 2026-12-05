package config

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerpolicy"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// NativeReadScope retains TOML read policy separately from the shipped native
// write-grant projection. Consumers bind repository admission in later units.
type NativeReadScope struct {
	Name, Source, Repository, Layer, ReadWord, Request string
	Always, OnRequest, Never                           bool
	Origins                                            map[string][]string
}

func anyHostReadPolicy(brokers map[string]ReadableBrokerPolicy) (ReadableBrokerPolicy, error) {
	var policy ReadableBrokerPolicy
	for _, candidate := range brokers {
		if candidate.CallBroker != nil || candidate.RemoteHost != brokerscope.AnyRemoteHost {
			continue
		}
		if policy.Source != "" {
			return policy, fmt.Errorf("this named read matches both %s and %s. Keep only the pack of the source you mean.", policy.Source, candidate.Source)
		}
		policy = candidate
	}
	if policy.Source == "" {
		return policy, fmt.Errorf("no selected pack provides this named read. Select its pack with `yolo pack add` first, then use `yolo config set`.")
	}
	return policy, nil
}

func nativeReadLists(plan *ReadableAllowancePlan, name, line, path string, table *jsonx.OrderedMap, policy ReadableBrokerPolicy, origins map[string][]string) error {
	for _, field := range []string{"always", "on_request", "never"} {
		if err := nativeReadLegacyAliasRefusal(path+"."+field, policy, origins); err != nil {
			return err
		}
	}
	if err := validateScopedCeilingLists(path, table, policy, origins); err != nil {
		return err
	}
	read := NativeReadScope{Name: name, Source: policy.Source, Repository: line, Layer: "ceiling", ReadWord: policy.ReadCapability, Origins: map[string][]string{}}
	for _, field := range []string{"always", "on_request", "never"} {
		tokens, err := readableStringList(readableValue(table, field), path+"."+field)
		if _, has := table.Get(field); !has {
			continue
		}
		if err != nil {
			return err
		}
		// Git's other tokens (push, push_tags, new_branches) sit beside fetch in always and on_request
		// (GW-D76); readableScopedCeiling records them as a ceiling on this name's identity. Never
		// holds the read word alone.
		var reads []string
		for _, token := range tokens {
			switch {
			case token == "read" || token == policy.ReadCapability:
				reads = append(reads, token)
			case field == "never":
				return fmt.Errorf("%s.%s: a named repository's never holds only %s; other Git words are not supported in a never line there", path, field, policy.ReadCapability)
			}
		}
		if len(reads) > 1 {
			return fmt.Errorf("%s.%s: read is listed twice; use yolo config set", path, field)
		}
		holds := len(reads) == 1
		switch field {
		case "always":
			read.Always = holds
		case "on_request":
			read.OnRequest = holds
		case "never":
			read.Never = holds
		}
		read.Origins[field] = cloneOrigins(origins[path+"."+field])
	}
	plan.NativeReads = append(plan.NativeReads, read)
	return nil
}

func retainNativeSourceReadCeiling(plan *ReadableAllowancePlan, policy ReadableBrokerPolicy, table *jsonx.OrderedMap, path string, origins map[string][]string) {
	if policy.CallBroker != nil {
		return
	}
	hasAlias := policy.ReadCapability != "read" && (slices.Contains(stringList(readableValue(table, "always")), "read") || slices.Contains(stringList(readableValue(table, "on_request")), "read"))
	never := slices.Contains(policy.Never, policy.ReadCapability)
	if !hasAlias && !never {
		return
	}
	plan.NativeReads = append(plan.NativeReads, NativeReadScope{Source: policy.Source, Layer: "ceiling", ReadWord: policy.ReadCapability, Always: hasAlias && slices.Contains(stringList(readableValue(table, "always")), "read"), OnRequest: hasAlias && slices.Contains(stringList(readableValue(table, "on_request")), "read"), Never: never, Origins: map[string][]string{"always": cloneOrigins(origins[path+".always"]), "on_request": cloneOrigins(origins[path+".on_request"]), "never": cloneOrigins(origins[path+".never"])}})
}

func nativeReadRequest(plan *ReadableAllowancePlan, name, line, path string, value any, policy ReadableBrokerPolicy, origins map[string][]string) error {
	if err := nativeReadLegacyAliasRefusal(path, policy, origins); err != nil {
		return err
	}
	if err := validateScopedReadRequest(path, value, policy); err != nil {
		return err
	}
	word, err := requestWord(value)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	plan.NativeReads = append(plan.NativeReads, NativeReadScope{Name: name, Source: policy.Source, Repository: line, Layer: "ask", ReadWord: policy.ReadCapability, Request: word, Origins: map[string][]string{"read": cloneOrigins(origins[path])}})
	return nil
}

func stripScopedNativeRead(policy *ReadableBrokerPolicy, plan *ReadableAllowancePlan, name, line, path string, table *jsonx.OrderedMap, origins map[string][]string) error {
	for _, field := range []string{"always", "on_request", "never"} {
		tokens := stringList(readableValue(table, field))
		if field == "never" || slices.Contains(tokens, policy.ReadCapability) || slices.Contains(tokens, "read") {
			if err := nativeReadLegacyAliasRefusal(path+"."+field, *policy, origins); err != nil {
				return err
			}
		}
	}
	read := NativeReadScope{Name: name, Source: policy.Source, Repository: line, Layer: "ceiling", ReadWord: policy.ReadCapability, Always: slices.Contains(stringList(readableValue(table, "always")), policy.ReadCapability) || slices.Contains(stringList(readableValue(table, "always")), "read"), OnRequest: slices.Contains(stringList(readableValue(table, "on_request")), policy.ReadCapability) || slices.Contains(stringList(readableValue(table, "on_request")), "read"), Never: slices.Contains(stringList(readableValue(table, "never")), policy.ReadCapability) || slices.Contains(stringList(readableValue(table, "never")), "read"), Origins: map[string][]string{"always": cloneOrigins(origins[path+".always"]), "on_request": cloneOrigins(origins[path+".on_request"]), "never": cloneOrigins(origins[path+".never"])}}
	if read.Always || read.OnRequest || read.Never {
		plan.NativeReads = append(plan.NativeReads, read)
	}
	policy.Always = slices.DeleteFunc(policy.Always, func(token string) bool { return token == policy.ReadCapability })
	policy.OnRequest = slices.DeleteFunc(policy.OnRequest, func(token string) bool { return token == policy.ReadCapability })
	return nil
}

func nativeReadLegacyAliasRefusal(path string, policy ReadableBrokerPolicy, origins map[string][]string) error {
	for _, file := range origins[policyListOriginPath(path)] {
		if strings.HasSuffix(file, ".jsonc") || strings.HasSuffix(file, ".json") {
			return fmt.Errorf("%s: literal read for %s is TOML-only; use yolo config migrate, then write %s", path, policy.Source, policy.ReadCapability)
		}
	}
	return nil
}

// NativeFetchPolicyRules builds the common brokerpolicy.Policy for a native source's read
// capability (e.g. git's "fetch") for an already-admitted repository identity. Admission
// (exact URL / equivalent endpoint) must be proved by the caller before calling this.
func NativeFetchPolicyRules(source, capability, workspace string, snapshot *brokerscope.PolicySnapshot, grants []brokerscope.Grant, repo string) (brokerpolicy.Policy, error) {
	matcher, err := brokerpolicy.NewScopeMatcher("exact", "", nil)
	if err != nil {
		return brokerpolicy.Policy{}, err
	}
	cells := []brokerpolicy.Cell{{Name: capability, Kind: brokerpolicy.Read}}
	readGrant := brokerscope.HoldsRead(grants) && brokerscope.ReadCovers(grants, repo, func(g, r string) bool { return g == r })

	user, _, err := UserScopeConfigWithSources(true, func(string) {})
	if err != nil {
		return brokerpolicy.Policy{}, err
	}

	var ceilings, asks []brokerpolicy.Rule
	allows, _ := readableTable(user, "allow")
	allowSource, hasAllowSource := asMap(readableValue(allows, source))
	off := allowSource != nil && readableValue(allowSource, "off") == true

	readCeilingValue := func(table *jsonx.OrderedMap) (brokerpolicy.Value, bool) {
		if table == nil {
			return brokerpolicy.Absent, false
		}
		hasCap := func(field string) bool {
			tokens := stringList(readableValue(table, field))
			return slices.Contains(tokens, capability) || (capability != "read" && slices.Contains(tokens, "read"))
		}
		if hasCap("never") {
			return brokerpolicy.Never, true
		}
		if hasCap("always") {
			return brokerpolicy.Always, true
		}
		if hasCap("on_request") {
			return brokerpolicy.OnRequest, true
		}
		return brokerpolicy.Absent, false
	}

	if hasAllowSource {
		if val, ok := readCeilingValue(allowSource); ok {
			ceilings = append(ceilings, brokerpolicy.Rule{Source: source, Kind: brokerpolicy.Read, Cell: capability, Value: val, Origin: "allow." + source})
		}
	} else if readGrant {
		ceilings = append(ceilings, brokerpolicy.Rule{Source: source, Kind: brokerpolicy.Read, Cell: capability, Value: brokerpolicy.Always, Origin: "approved read grant"})
	}

	repoMatches := func(repoLine string) (exact bool, matched bool) {
		line, pattern, err := parseNamedRepo("repo", repoLine)
		if err != nil {
			return false, false
		}
		if !pattern {
			return line == repo, line == repo
		}
		host, owned, ok1 := strings.Cut(repo, "/")
		lHost, lOwned, ok2 := strings.Cut(line, "/")
		if !ok1 || !ok2 || host != lHost {
			return false, false
		}
		return false, brokerscope.Admits(lOwned, owned)
	}

	if reposTable, err := readableTable(user, "repos"); err == nil && reposTable != nil {
		bestExact := false
		var bestVal brokerpolicy.Value
		var bestOrigin string
		for _, name := range reposTable.Keys() {
			named, ok := asMap(readableValue(reposTable, name))
			if !ok {
				continue
			}
			repoLine, ok := readableValue(named, "repo").(string)
			if !ok {
				continue
			}
			exact, matched := repoMatches(repoLine)
			if !matched {
				continue
			}
			allowTable, ok := asMap(readableValue(named, "allow"))
			if !ok {
				continue
			}
			targetTable := allowTable
			if sub, ok := asMap(readableValue(allowTable, source)); ok {
				targetTable = sub
			}
			val, hasVal := readCeilingValue(targetTable)
			if !hasVal {
				continue
			}
			if bestOrigin == "" || (exact && !bestExact) || (exact == bestExact && val == brokerpolicy.Never) {
				bestExact = exact
				bestVal = val
				bestOrigin = "repos." + name + ".allow"
			}
		}
		if bestOrigin != "" {
			ceilings = append(ceilings, brokerpolicy.Rule{Source: source, Scope: repo, Kind: brokerpolicy.Read, Cell: capability, Value: bestVal, Origin: bestOrigin})
		}
	}

	addAsk := func(scope, origin string, val brokerpolicy.Value) {
		asks = append(asks, brokerpolicy.Rule{Source: source, Scope: scope, Kind: brokerpolicy.Read, Cell: capability, Value: val, Origin: origin})
	}
	readAskFromMap := func(m map[string]any) (brokerpolicy.Value, bool) {
		if m == nil {
			return brokerpolicy.Absent, false
		}
		raw, ok := m[capability]
		if !ok && capability != "read" {
			raw, ok = m["read"]
		}
		if !ok {
			return brokerpolicy.Absent, false
		}
		word, err := requestWord(raw)
		if err != nil {
			return brokerpolicy.False, true
		}
		return brokerpolicy.Value(word), true
	}
	readAskFromOrdered := func(m *jsonx.OrderedMap) (brokerpolicy.Value, bool) {
		if m == nil {
			return brokerpolicy.Absent, false
		}
		raw, has := m.Get(capability)
		if !has && capability != "read" {
			raw, has = m.Get("read")
		}
		if !has {
			return brokerpolicy.Absent, false
		}
		word, err := requestWord(raw)
		if err != nil {
			return brokerpolicy.False, true
		}
		return brokerpolicy.Value(word), true
	}

	if snapshot != nil {
		var reqMap map[string]any
		if len(snapshot.Asks.Requests) > 0 {
			if err := json.Unmarshal(snapshot.Asks.Requests, &reqMap); err == nil {
				if val, ok := readAskFromMap(reqMap); ok {
					addAsk("", "snapshot.requests", val)
				}
			}
		}
		if snapshot.Asks.SourceRead == "false" {
			addAsk("", "snapshot.source_read", brokerpolicy.False)
		}
		bestExact := false
		var bestVal brokerpolicy.Value
		var bestOrigin string
		for _, sc := range snapshot.Asks.Scopes {
			exact, matched := repoMatches(sc.Resource)
			if !matched {
				continue
			}
			var sMap map[string]any
			if len(sc.Requests) > 0 && json.Unmarshal(sc.Requests, &sMap) == nil {
				if val, ok := readAskFromMap(sMap); ok {
					if bestOrigin == "" || (exact && !bestExact) || (exact == bestExact && val == brokerpolicy.False) {
						bestExact = exact
						bestVal = val
						bestOrigin = "snapshot.scopes." + sc.Alias
					}
				}
			}
		}
		if bestOrigin != "" {
			addAsk(repo, bestOrigin, bestVal)
		}
	} else {
		gateAskValue := func(val brokerpolicy.Value) (brokerpolicy.Value, bool) {
			switch val {
			case brokerpolicy.False, brokerpolicy.Ask:
				return val, true
			case brokerpolicy.True:
				if readGrant {
					return brokerpolicy.True, true
				}
				return brokerpolicy.Absent, false
			default:
				return brokerpolicy.Absent, false
			}
		}
		if workspace != "" {
			wsRead, err := ReadWorkspaceForGate(workspace)
			if err != nil {
				return brokerpolicy.Policy{}, err
			}
			reqs, _ := readableTable(wsRead.Config, "requests")
			reqSource, _ := asMap(readableValue(reqs, source))
			if val, ok := readAskFromOrdered(reqSource); ok {
				if gated, keep := gateAskValue(val); keep {
					addAsk("", "requests."+source, gated)
				}
			} else if !hasAllowSource && readGrant {
				addAsk("", "approved read grant", brokerpolicy.True)
			}

			if reposTable, err := readableTable(wsRead.Config, "repos"); err == nil && reposTable != nil {
				bestExact := false
				var bestVal brokerpolicy.Value
				var bestOrigin string
				for _, name := range reposTable.Keys() {
					named, ok := asMap(readableValue(reposTable, name))
					if !ok {
						continue
					}
					repoLine, ok := readableValue(named, "repo").(string)
					if !ok {
						continue
					}
					exact, matched := repoMatches(repoLine)
					if !matched {
						continue
					}
					reqTable, ok := asMap(readableValue(named, "requests"))
					if !ok {
						continue
					}
					targetTable := reqTable
					if sub, ok := asMap(readableValue(reqTable, source)); ok {
						targetTable = sub
					}
					val, hasVal := readAskFromOrdered(targetTable)
					if !hasVal {
						continue
					}
					gated, keep := gateAskValue(val)
					if !keep {
						continue
					}
					if bestOrigin == "" || (exact && !bestExact) || (exact == bestExact && gated == brokerpolicy.False) {
						bestExact = exact
						bestVal = gated
						bestOrigin = "repos." + name + ".requests"
					}
				}
				if bestOrigin != "" {
					addAsk(repo, bestOrigin, bestVal)
				}
			}
		} else if readGrant {
			addAsk("", "approved read grant", brokerpolicy.True)
		}
	}

	return brokerpolicy.NewPolicy(source, matcher, cells, true, off, ceilings, asks, nil)
}
