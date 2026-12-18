package cli

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/configedit"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

// callBrokerWriteCellPath parses `<table>.<cell>` against a call broker's declared write cells.
func callBrokerWriteCellPath(cb *loopholedecl.CallBroker, capability string) (table, cell string, ok bool) {
	if cb == nil {
		return "", "", false
	}
	table, cell, hasDot := strings.Cut(capability, ".")
	if !hasDot || table == "" || cell == "" {
		return "", "", false
	}
	for _, c := range cb.Cells {
		if c.IsRead() || c.Name != cell {
			continue
		}
		if slices.Contains(c.Tables, table) {
			return table, cell, true
		}
	}
	return "", "", false
}

// callBrokerCellToken reports whether capability is a valid `[allow.<source>]` cell token
// for a call broker: either `<table>.<cell>` or a bare table (`all`, `working_set`) that at
// least one declared write cell uses.
func callBrokerCellToken(cb *loopholedecl.CallBroker, capability string) bool {
	if cb == nil || capability == "" {
		return false
	}
	if _, _, ok := callBrokerWriteCellPath(cb, capability); ok {
		return true
	}
	for _, c := range cb.Cells {
		if !c.IsRead() && slices.Contains(c.Tables, capability) {
			return true
		}
	}
	return false
}

// callBrokerWriteCellTokens lists every declared `<table>.<cell>` write token in manifest order.
func callBrokerWriteCellTokens(cb *loopholedecl.CallBroker) []string {
	if cb == nil {
		return nil
	}
	var out []string
	for _, c := range cb.Cells {
		if c.IsRead() {
			continue
		}
		for _, table := range c.Tables {
			out = append(out, table+"."+c.Name)
		}
	}
	return out
}

func requestCallBrokerCell(workspace, source, table, cell string, ask, local, dryRun bool, out, errw io.Writer) int {
	if workspace == "" {
		workspace = configEditWorkspace()
	}
	key := "requests." + configKeyComponent(source) + "." + table + "." + cell
	var value any = true
	if ask {
		value = "ask"
	}
	choice := config.EditTargetChoice{Kind: config.EditTargetProject}
	if local {
		choice.Kind = config.EditTargetLocal
	}
	rc := requestNamedVerbEditUnless(workspace, key, configedit.Set, value, choice, dryRun, out, errw)
	if rc == 0 && !dryRun {
		fmt.Fprintf(out, "  Host ceiling needed if not already set:  yolo allow %s on_request %s.%s\n", source, table, cell)
	}
	return rc
}
