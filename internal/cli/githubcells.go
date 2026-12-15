package cli

// githubcells.go is what `yolo request` and `yolo allow` share for a broker's write cells
// (docs/design/github-write-scopes.md §2, GW-D44, GW-D46, GW-D77): a cell path is
// `<table>.<cell>`, such as working_set.merge_prs, and a ceiling token may also be a table
// alone, such as all. The words come from the broker's declared cells, never a list here.

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/configedit"
)

// brokerCellPath reports whether token is a cell path the declaration names: `<table>.<cell>` for
// a write cell that lives in that table. A read cell is not requested here.
func brokerCellPath(decl config.ReadableBrokerDeclaration, token string) (table, cell string, ok bool) {
	table, cell, found := strings.Cut(token, ".")
	if !found {
		return "", "", false
	}
	for _, c := range decl.Brokered.Cells {
		if c.IsRead() || c.Name != cell {
			continue
		}
		if slices.Contains(c.Tables, table) {
			return table, cell, true
		}
	}
	return "", "", false
}

// brokerCellToken reports whether token is a ceiling token over write cells: a cell path or a
// table alone.
func brokerCellToken(decl config.ReadableBrokerDeclaration, token string) bool {
	if _, _, ok := brokerCellPath(decl, token); ok {
		return true
	}
	return brokerCellTable(decl, token)
}

// brokerCellTable reports whether token names a table that holds write cells: the ceiling's
// every-cell-in-it token.
func brokerCellTable(decl config.ReadableBrokerDeclaration, token string) bool {
	for _, c := range decl.Brokered.Cells {
		if !c.IsRead() && slices.Contains(c.Tables, token) {
			return true
		}
	}
	return false
}

// brokerCellTokens lists the ceiling tokens the declaration's cells make: each table, then each
// table.cell, in declaration order.
func brokerCellTokens(decl config.ReadableBrokerDeclaration) []string {
	var tables, paths []string
	for _, c := range decl.Brokered.Cells {
		if c.IsRead() {
			continue
		}
		for _, t := range c.Tables {
			if !slices.Contains(tables, t) {
				tables = append(tables, t)
			}
			if p := t + "." + c.Name; !slices.Contains(paths, p) {
				paths = append(paths, p)
			}
		}
	}
	return append(tables, paths...)
}

// cellDeclaredNote is the clause that adds a declaration's cell tokens to a refusal that lists
// what is declared; "" for a broker with no cells.
func cellDeclaredNote(decl config.ReadableBrokerDeclaration) string {
	tokens := brokerCellTokens(decl)
	if len(tokens) == 0 {
		return ""
	}
	return "; cells: " + strings.Join(tokens, ", ")
}

// cellCeilingTokens are the ceiling tokens that cover table.cell: the cell, its table, and for
// working_set the all cell and the all table ( `all.X` covers `working_set.X`, GW-D44).
func cellCeilingTokens(table, cell string) []string {
	tokens := []string{table + "." + cell, table}
	if table == "working_set" || table == "review_requested" {
		tokens = append(tokens, "all."+cell, "all")
	}
	return tokens
}

// requestCellWithinCeiling reports whether the user's broad ceiling lists any token that covers
// table.cell, always or on request. A legacy user config has no `allow` table and counts as within.
func requestCellWithinCeiling(workspace, source, table, cell string) bool {
	for _, token := range cellCeilingTokens(table, cell) {
		if requestWithinCeiling(workspace, source, token) {
			return true
		}
	}
	return false
}

// requestCellEdit writes one cell request: `<key>.<table>.<cell>` set to true, or "ask" with ask.
// alias is "" for the unqualified request, else the repository name it is written under. The
// file is the project's, or the workspace's local one with local.
func requestCell(workspace, alias, source string, decl config.ReadableBrokerDeclaration, path string,
	ask, local, dryRun bool, out, errw io.Writer) int {
	table, cell, _ := brokerCellPath(decl, path)
	prefix := "requests." + configKeyComponent(source)
	keys := []string{"requests", source}
	if alias != "" {
		prefix = "repos." + configKeyComponent(alias) + "." + prefix
		keys = []string{"repos", alias, "requests", source}
	}
	key := prefix + "." + table + "." + cell
	keys = append(keys, table, cell)
	var value any = true
	text := "true"
	if ask {
		value, text = "ask", "ask"
	}
	if workspace == "" {
		workspace = configEditWorkspace()
	}
	choice := config.EditTargetChoice{Kind: config.EditTargetProject}
	if local {
		choice.Kind = config.EditTargetLocal
	}
	rc := requestNamedVerbEditUnless(workspace, key, configedit.Set, value, choice, dryRun, out, errw)
	if dryRun {
		return rc
	}
	if rc != 0 && !requestWritten(workspace, keys, text) {
		return rc
	}
	// "ask" needs no ceiling: nobody's `y` widens it (GW-D38). A `true` outside the ceiling is
	// reported and counts as absent.
	skipped := false
	if !ask {
		skipped = !requestCellWithinCeiling(workspace, source, table, cell)
		if skipped && alias != "" {
			host := decl.Brokered.RemoteHost
			skipped = !coveredByScopedCeiling(workspace, alias, source, host, table, cell)
		}
	}
	if skipped {
		description := path + " = true"
		if alias != "" {
			reportNamedRequestSkipped(out, workspaceRepoLine(workspace, alias), alias, source, path, description)
		} else {
			reportRequestSkipped(out, source, path, description)
		}
	}
	fmt.Fprintln(out, requestApprovalLine(skipped))
	return rc
}

func coveredByScopedCeiling(workspace, alias, source, host, table, cell string) bool {
	identity := workspaceRepoIdentity(workspace, alias, host)
	if identity == "" {
		return false
	}
	for _, token := range cellCeilingTokens(table, cell) {
		if config.ScopedCeilingAllowsRequest(source, identity, token) {
			return true
		}
	}
	return false
}
