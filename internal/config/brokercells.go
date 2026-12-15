package config

import (
	"fmt"
	"slices"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

func isCellCapability(capability string) bool {
	return strings.HasPrefix(capability, "working_set.") || strings.HasPrefix(capability, "review_requested.") || strings.HasPrefix(capability, "all.")
}

func brokerCellByName(cells []loopholedecl.CallBrokerCell, name string) (loopholedecl.CallBrokerCell, bool) {
	for _, c := range cells {
		if c.Name == name {
			return c, true
		}
	}
	return loopholedecl.CallBrokerCell{}, false
}

func isBrokerCellToken(cells []loopholedecl.CallBrokerCell, token string) bool {
	if len(cells) == 0 {
		return false
	}
	for _, c := range cells {
		if c.IsRead() {
			continue
		}
		for _, table := range c.Tables {
			if token == table || token == table+"."+c.Name {
				return true
			}
		}
	}
	return false
}

func brokerCellCeilingAllows(policy ReadableBrokerPolicy, table, cell string) bool {
	for _, capability := range append(append([]string(nil), policy.Always...), policy.OnRequest...) {
		if capability == table || capability == table+"."+cell || ((table == "working_set" || table == "review_requested") && (capability == "all" || capability == "all."+cell)) {
			return true
		}
	}
	return false
}

func scopedBrokerCellCeilingHolds(user *jsonx.OrderedMap, source, table, cell string) bool {
	tables, err := scopedCeilingTables(user, source)
	if err != nil {
		return false
	}
	for _, t := range tables {
		for _, list := range []string{"always", "on_request"} {
			for _, capability := range stringList(readableValue(t.table, list)) {
				if capability == table || capability == table+"."+cell || ((table == "working_set" || table == "review_requested") && (capability == "all" || capability == "all."+cell)) {
					return true
				}
			}
		}
	}
	return false
}

func scopedBrokerCellCeilingAdmitting(ceilings []ReadableScopedCeiling, source string, target ReadableRepository, table, cell string) (ReadableScopedCeiling, string, bool) {
	matches := func(list []string) bool {
		for _, capability := range list {
			if capability == table || capability == table+"."+cell || ((table == "working_set" || table == "review_requested") && (capability == "all" || capability == "all."+cell)) {
				return true
			}
		}
		return false
	}
	for _, c := range ceilings {
		if c.Source != source || !scopedCeilingAdmits(c, target) {
			continue
		}
		if matches(c.Always) {
			return c, "always", true
		}
		if matches(c.OnRequest) {
			return c, "on_request", true
		}
	}
	return ReadableScopedCeiling{}, "", false
}

func refuseNakedOrAsymmetricCellKey(path, source, key string, cells []loopholedecl.CallBrokerCell) error {
	if len(cells) == 0 {
		return nil
	}
	switch key {
	case "approve":
		return fmt.Errorf("%s: there is no approve on its own. To approve any PR:\n  yolo request %s all.approve_prs", path, source)
	case "merge":
		return fmt.Errorf("%s: there is no merge on its own. To merge any PR:\n  yolo request %s all.merge_prs", path, source)
	case "comment":
		return fmt.Errorf("%s: there is no comment on its own; use working_set.comment_prs, working_set.comment_issues, all.comment_prs, or all.comment_issues. To comment on any issue:\n  yolo request %s all.comment_issues", path, source)
	case "edit":
		return fmt.Errorf("%s: there is no edit on its own; use working_set.edit_prs, working_set.edit_issues, all.edit_prs, or all.edit_issues. To edit any PR:\n  yolo request %s all.edit_prs", path, source)
	}
	if strings.HasSuffix(key, "_any") || strings.HasSuffix(key, "_own") {
		suggested := "comment_issues"
		switch {
		case strings.HasPrefix(key, "approve"):
			suggested = "approve_prs"
		case strings.HasPrefix(key, "merge"):
			suggested = "merge_prs"
		case strings.HasPrefix(key, "edit"):
			suggested = "edit_prs"
		case strings.HasPrefix(key, "comment"):
			suggested = "comment_issues"
		}
		return fmt.Errorf("%s: there is no %s; use working_set.<cell> or all.<cell> (comment_prs, comment_issues, edit_prs, edit_issues, approve_prs, merge_prs). For example:\n  yolo request %s all.%s", path, key, source, suggested)
	}
	if _, isBareCell := brokerCellByName(cells, key); isBareCell {
		return fmt.Errorf("%s: %s belongs under working_set or all, not directly under %s; use working_set.%s or all.%s:\n  yolo request %s all.%s", path, key, source, key, key, source, key)
	}
	return nil
}

func validateBrokerCellTable(path, source, table string, raw any, policy ReadableBrokerPolicy, origins map[string][]string, user *jsonx.OrderedMap, selected bool, repoTable, repoName, userRepo string, values map[string]map[string]string, plan *ReadableAllowancePlan) error {
	cells, ok := asMap(raw)
	if !ok {
		return fmt.Errorf("%s: expected a table of the settings %s declares", path, source)
	}
	for _, cellName := range cells.Keys() {
		cellPath := path + "." + cellName
		cell, found := brokerCellByName(policy.Cells, cellName)
		if !found {
			if err := refuseNakedOrAsymmetricCellKey(cellPath, source, cellName, policy.Cells); err != nil {
				return err
			}
			return fmt.Errorf("%s: %s has no setting named %q. Use one it declares, or remove this key", cellPath, source, cellName)
		}
		if !slices.Contains(cell.Tables, table) {
			return fmt.Errorf("%s: %s does not accept %s under %s. Use a table where it accepts it, or remove this key", cellPath, source, cellName, table)
		}
		rawVal := readableValue(cells, cellName)
		var valStr string
		switch typed := rawVal.(type) {
		case bool:
			if typed {
				valStr = "true"
			} else {
				valStr = "false"
			}
		case string:
			if typed != "ask" {
				return fmt.Errorf("%s: expected true, false, or \"ask\"", cellPath)
			}
			valStr = "ask"
		default:
			return fmt.Errorf("%s: expected true, false, or \"ask\"", cellPath)
		}
		if values[cellName] == nil {
			values[cellName] = map[string]string{}
		}
		values[cellName][table] = valStr
		if !selected {
			continue
		}
		capability := table + "." + cellName
		status, reason := ReadableRequestGranted, ""
		if rawVal == true && !cell.Default[table] {
			if !brokerCellCeilingAllows(policy, table, cellName) && !scopedBrokerCellCeilingHolds(user, source, table, cellName) {
				status, reason = ReadableRequestSkipped, outsideCeilingReason(source)
			}
		}
		plan.Requests = append(plan.Requests, ReadableRequestResult{
			Path:           cellPath,
			Files:          cloneOrigins(origins[cellPath]),
			Capability:     capability,
			Value:          rawVal,
			Status:         status,
			Reason:         reason,
			Source:         repoSourceForTable(source, repoTable),
			Table:          repoTable,
			Repository:     repoName,
			UserRepository: userRepo,
		})
	}
	return nil
}

func repoSourceForTable(source, repoTable string) string {
	if repoTable == "" {
		return ""
	}
	return source
}

func checkBrokerCellInvariant(prefix, verbPrefix string, cells []loopholedecl.CallBrokerCell, values map[string]map[string]string) error {
	order := func(v string) int {
		switch v {
		case "false":
			return 0
		case "true":
			return 2
		default: // "ask" or absent
			return 1
		}
	}
	for _, cell := range cells {
		if !slices.Contains(cell.Tables, "working_set") || !slices.Contains(cell.Tables, "all") {
			continue
		}
		wsVal := ""
		allVal := ""
		if m := values[cell.Name]; m != nil {
			wsVal = m["working_set"]
			allVal = m["all"]
		}
		if wsVal == "" {
			if cell.Default["working_set"] {
				wsVal = "true"
			} else {
				wsVal = "absent"
			}
		}
		if allVal == "" {
			if cell.Default["all"] {
				allVal = "true"
			} else {
				allVal = "absent"
			}
		}
		if order(wsVal) >= order(allVal) {
			continue
		}
		if allVal == "true" {
			verb, noun := cellActionWords(cell.Name)
			return fmt.Errorf("%s.all.%s = true but working_set.%s is not true: the agent would %s everyone's %s but its own. Grant it, or make all ask:\n  yolo request %s working_set.%s, or yolo request %s all.%s --ask",
				prefix, cell.Name, cell.Name, verb, noun, verbPrefix, cell.Name, verbPrefix, cell.Name)
		}
		allDesc := "\"ask\""
		if allVal == "absent" {
			allDesc = "absent (read as \"ask\")"
		}
		return fmt.Errorf("%s.working_set.%s = false but all.%s is %s: working_set cannot be stricter than all. Lift working_set, or set all to false:\n  yolo request %s working_set.%s --ask, or yolo request %s all.%s --false",
			prefix, cell.Name, cell.Name, allDesc, verbPrefix, cell.Name, verbPrefix, cell.Name)
	}
	return nil
}

func cellActionWords(cellName string) (verb, noun string) {
	switch cellName {
	case "comment_prs":
		return "comment on", "PRs"
	case "comment_issues":
		return "comment on", "issues"
	case "edit_prs":
		return "edit", "PRs"
	case "edit_issues":
		return "edit", "issues"
	case "approve_prs":
		return "approve", "PRs"
	case "merge_prs":
		return "merge", "PRs"
	default:
		return "act on", cellName
	}
}

func expandCellAlwaysTokens(cells []loopholedecl.CallBrokerCell, tokens []string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, token := range tokens {
		switch token {
		case "working_set", "review_requested", "all":
			for _, cell := range cells {
				if !cell.IsRead() && slices.Contains(cell.Tables, token) {
					add(token + "." + cell.Name)
				}
			}
		default:
			if isCellCapability(token) && isBrokerCellToken(cells, token) {
				add(token)
			}
		}
	}
	return out
}

func narrowerNeverCellLine(plan *ReadableAllowancePlan, source string, target ReadableRepository, cellPath, readWord string) (string, bool) {
	if line, refused := narrowerNeverLine(plan, source, target, cellPath, readWord); refused {
		return line, true
	}
	table, _, _ := strings.Cut(cellPath, ".")
	if line, refused := narrowerNeverLine(plan, source, target, table, readWord); refused {
		return line, true
	}
	return "", false
}

func cellGrantValueString(v any) (string, bool) {
	switch typed := v.(type) {
	case bool:
		if typed {
			return "true", true
		}
		return "false", true
	case string:
		if typed == "ask" {
			return "ask", true
		}
	}
	return "", false
}

func lowerBrokerCellRequests(plan *ReadableAllowancePlan, policy ReadableBrokerPolicy, requestTargets []ReadableRepository, namedRequests map[string]ReadableRepository, requests []ReadableRequestResult, decisions *[]ReadableGrantDecision) map[string]bool {
	explicit := map[string]bool{}
	for i := range requests {
		request := requests[i]
		if request.Status != ReadableRequestGranted || !readableRequestOfSource(request, policy.Source) || !isCellCapability(request.Capability) {
			continue
		}
		valStr, ok := cellGrantValueString(request.Value)
		if !ok {
			continue
		}
		table, cellName, _ := strings.Cut(request.Capability, ".")
		cell, _ := brokerCellByName(policy.Cells, cellName)
		placeOn := requestTargets
		if request.Table != "" {
			placeOn = []ReadableRepository{namedRequests[request.Table]}
		}
		if valStr != "true" || cell.Default[table] {
			for _, target := range placeOn {
				repo := target.RemoteHost + "/" + target.Repository
				if valStr == "true" {
					if _, refused := narrowerNeverCellLine(plan, policy.Source, target, request.Capability, policy.ReadCapability); refused {
						continue
					}
				}
				explicit[strings.ToLower(repo)+"\x00"+request.Capability] = true
				files := append(cloneOrigins(request.Files), target.Files...)
				*decisions = appendReadableGrant(*decisions, brokerscope.Grant{
					Kind:        brokerscope.KindCell,
					Repo:        repo,
					RepoPattern: target.Pattern,
					Cell:        request.Capability,
					Value:       valStr,
				}, request.Path, files)
			}
			continue
		}
		broad := brokerCellCeilingAllows(policy, table, cellName)
		ceilingOrigin, ceilingFiles := "allow."+policy.Source+".on_request", policy.OnRequestOrigins
		if sliceContainsCellToken(policy.Always, table, cellName) {
			ceilingOrigin, ceilingFiles = "allow."+policy.Source+".always", policy.AlwaysOrigins
		}
		admitted, neverRefused, neverLine := false, false, ""
		for _, target := range placeOn {
			if line, refused := narrowerNeverCellLine(plan, policy.Source, target, request.Capability, policy.ReadCapability); refused {
				neverRefused, neverLine = true, line
				continue
			}
			origin, files := ceilingOrigin, cloneOrigins(ceilingFiles)
			if !broad {
				c, list, ok := scopedBrokerCellCeilingAdmitting(plan.ScopedCeilings, policy.Source, target, table, cellName)
				if !ok {
					continue
				}
				origin, files = "repos."+c.Name+".allow."+policy.Source+"."+list, nil
			}
			admitted = true
			repo := target.RemoteHost + "/" + target.Repository
			explicit[strings.ToLower(repo)+"\x00"+request.Capability] = true
			files = append(files, request.Files...)
			files = append(files, target.Files...)
			grant := brokerscope.Grant{
				Kind:        brokerscope.KindCell,
				Repo:        repo,
				RepoPattern: target.Pattern,
				Cell:        request.Capability,
				Value:       "true",
			}
			*decisions = appendReadableGrant(*decisions, grant, origin, files)
			*decisions = appendReadableGrant(*decisions, grant, request.Path, files)
		}
		if neverRefused && !admitted {
			requests[i].Status = ReadableRequestSkipped
			requests[i].Reason = "a narrower never refuses " + request.Capability + " on this repository; remove that line with `yolo config unset " + neverLine + "`, or drop the request"
		} else if !broad && !admitted {
			requests[i].Status = ReadableRequestSkipped
			requests[i].Reason = outsideCeilingReason(policy.Source)
		}
	}
	return explicit
}

func sliceContainsCellToken(list []string, table, cell string) bool {
	for _, token := range list {
		if token == table || token == table+"."+cell || ((table == "working_set" || table == "review_requested") && (token == "all" || token == "all."+cell)) {
			return true
		}
	}
	return false
}

// CellGateNote is the gate's plain-words line for one cell grant, "" for any other grant
// (github-write-scopes.md §1, §5). A cell that runs says what it lets the agent do and on which
// items; one set to "ask" says it asks each time; one set to false says it is refused. An
// approval or a ready that runs adds OQ-GW5's sentence: it is classified by its argv and is not a
// merge, yet can complete an auto-merge a human armed.
func CellGateNote(g brokerscope.Grant) string {
	if g.Kind != brokerscope.KindCell {
		return ""
	}
	table, cell, _ := strings.Cut(g.Cell, ".")
	verb, noun := cellActionWords(cell)
	what := verb + " " + noun
	switch table {
	case "working_set":
		what += " among the items the agent created"
	case "review_requested":
		what += " among the PRs where your review is requested"
	default:
		what += " anywhere in the repository"
	}
	switch g.Value {
	case "ask":
		return what + " asks each time"
	case "false":
		return what + " is refused"
	case "true":
	default:
		return ""
	}
	note := "may " + what + " unasked"
	switch cell {
	case "approve_prs":
		note += "; an approval can complete an auto-merge a human armed and, where branch protection requires a review, is that review"
	case "edit_prs":
		note += "; readying a draft can complete an auto-merge a human armed"
	}
	return note
}
