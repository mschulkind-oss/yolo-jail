package ghbroker

import (
	"strconv"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
)

// cells.go resolves a classified GitHub write by its cell (docs/design/github-write-scopes.md
// §1 to §5, GW-D41, GW-D42, GW-D57, GW-D59, GW-D81).
//
// A cell is one verb on one kind of item (`comment_prs`, `approve_prs`). §4's steps, here: the
// classifier names the cell (writetarget.go); a write on a working-set item reads the
// `working_set` table and any other item the `all` table, with no fallback; the table's value
// for the cell, read from the live scope file where the config lowered it, decides: false
// refuses and files nothing, "ask" and absent ask, true runs. A user's `always` token that
// covers the cell is lowered into the file as a `true` cell, so it needs no step of its own.
//
// A timed entry, a human's `yolo approve <id> --for`, is not a working-set member and is not
// read through these cells. A timed answer on an approval records its own kind
// (brokerstore.WorkingApprove), which covers that approval alone, as GW-D10 rules; a timed
// answer on any other PR or issue write still covers every comment and edit on the item (the
// rest of GW-D10's per-cell timed grant is a later slice).
//
// One limit of the scope file: it does not say which repositories are named ones with no
// table (§4's last case). A named repository's cells are lowered on its own identity, so one
// with no table has none, and its writes ask unless the user's `always` holds the cell.

// The two tables a cell is read from (§4 step 2): a write on a working-set item reads
// `working_set` alone, any other item reads `all` alone, and neither falls back to the other
// (GW-D57).
const (
	tableWorkingSet      = "working_set"
	tableReviewRequested = "review_requested"
	tableAll             = "all"
)

func isReviewRequestedCell(cell string) bool {
	return cell == "comment_prs" || cell == "edit_prs" || cell == "approve_prs"
}

// shippedWorkingSetCells are the working set's shipped defaults (GW-D42): present and true.
// They are not lowered into the scope file, so the broker holds them (GW-D81).
var shippedWorkingSetCells = map[string]bool{
	"comment_prs":    true,
	"comment_issues": true,
	"edit_prs":       true,
	"edit_issues":    true,
}

// Cell values as the scope file spells them, "" for an absent cell.
const (
	cellTrue  = "true"
	cellAsk   = "ask"
	cellFalse = "false"
)

// cellRes is the table's value for one cell on one repository (§4 step 3): what the live scope
// file says, with the shipped defaults in. Value "" is absent, which asks: the user's `always`
// tokens are lowered into the file as `true` cells, so an `always` token that covers the cell
// has already made it `true` (step 4), and one that does not leaves it absent.
type cellRes struct {
	Table, Cell string
	Value       string
	Shipped     bool   // Value is the shipped default, set by no file
	Config      string // the project's config file name, for a stop that names the line
}

func (r cellRes) path() string { return r.Table + "." + r.Cell }

// line is the config key a stop names (§5): `requests.github.working_set.comment_prs`.
func (r cellRes) line() string { return "requests." + Source + "." + r.path() }

func (r cellRes) runs() bool { return r.Value == cellTrue }

// cellResolution reads table.cell for repo from the live scope file, under the store lock its
// callers hold (b.authority.live(), as userGrantCovers does for create_pr). When several
// cell grants name the cell, the most restrictive wins: false, then "ask", then true. A file
// that cannot be read reads as absent, which asks.
func (b *Broker) cellResolution(repo, table, cell string) cellRes {
	r := cellRes{Table: table, Cell: cell}
	if b.authority == nil {
		return r
	}
	f, err := b.authority.live()
	if err != nil {
		return r
	}
	r.Config = f.ConfigFile
	want := table + "." + cell
	for _, g := range f.Grants {
		if g.Kind != brokerscope.KindCell || g.Cell != want || !grantRepoCovers(g, repo) {
			continue
		}
		if cellRank(g.Value) < cellRank(r.Value) || r.Value == "" {
			r.Value = g.Value
		}
	}
	if r.Value == "" && table == tableWorkingSet && shippedWorkingSetCells[cell] {
		r.Value, r.Shipped = cellTrue, true
	}
	return r
}

// cellRank orders the values most restrictive first.
func cellRank(v string) int {
	switch v {
	case cellFalse:
		return 0
	case cellAsk:
		return 1
	}
	return 2
}

// isMember reports whether a live lasting entry puts t's item in the working set (§3): a
// timed answer is an answer to an ask, not a member.
func isMember(working []brokerstore.WorkingEntry, now time.Time, workspace string, t writeTarget) bool {
	for _, e := range working {
		if e.LiveAt(now) && !e.Timed() && e.Workspace == workspace && e.Repo == t.storeRepo() &&
			e.Resource == t.resource() && (e.Kind == brokerstore.WorkingPR || e.Kind == brokerstore.WorkingIssue) {
			return true
		}
	}
	return false
}

// cellTarget reports whether t is a write the cells govern: a verb on a PR or an issue.
func cellTarget(t writeTarget) bool {
	if t.Verb == "" {
		return false
	}
	switch t.Kind {
	case targetPR, targetIssue, targetIssueOrPR, targetMerge:
		return t.Number > 0
	}
	return false
}

// tableFor is the table a write on t reads (§4 step 2).
func tableFor(member bool) string {
	if member {
		return tableWorkingSet
	}
	return tableAll
}

// entryCovers reports whether live entry e, of one of t's covering kinds, covers t's write: a
// timed approval covers an approval of its PR and nothing else (GW-D10); a timed PR or issue
// entry covers what it covered before the cells, every comment and edit, but no longer an
// approval or a merge; a lasting working-set member only a working-set cell that runs.
func entryCovers(e brokerstore.WorkingEntry, t writeTarget, res cellRes) bool {
	switch {
	case brokerstore.IsCellKind(e.Kind):
		// A timed answer covers its cell on its item and no other cell (GW-D10).
		return e.Timed() && res.Cell != "" && e.Kind == brokerstore.CellKind(res.Cell)
	case e.Kind == brokerstore.WorkingApprove:
		return t.Verb == verbApprove
	case e.Timed() && (e.Kind == brokerstore.WorkingPR || e.Kind == brokerstore.WorkingIssue):
		return t.Verb != verbApprove && t.Verb != verbMerge
	case e.Timed():
		return true
	}
	return t.Verb != "" && res.Table == tableWorkingSet && res.runs()
}

// workingSetCellPath is the cell's path as the audit and a stop name it (GW-D13).
func workingSetCellPath(cell string) string { return tableWorkingSet + "." + cell }

// verbPhrase is the write a verb names, for a human: "approving PR o/r#32".
func verbPhrase(t writeTarget) string {
	switch t.Verb {
	case verbComment:
		return "commenting on " + t.describe()
	case verbApprove:
		return "approving " + t.describe()
	case verbMerge:
		return "merging " + t.describe()
	}
	return "editing " + t.describe()
}

// configName is the project file a stop names for a line it sets.
func (r cellRes) configName() string {
	if r.Config != "" {
		return r.Config
	}
	return "yolo-jail.toml"
}

// cellStopMessage is the stop for a write whose cell does not run (§5), ending with the command
// that lifts it alone on its own line. The request's id and its Allow once menu follow, in the
// pending message, since the request is filed after this is said. A cell set to false is
// refused instead (cellRefusedMessage) and files nothing.
func cellStopMessage(t writeTarget, res cellRes) string {
	lead := "github-broker: " + verbPhrase(t) + " needs the human's approval here: "
	switch {
	case res.Value == cellAsk:
		return lead + res.configName() + " sets " + res.line() + " = \"ask\". To allow it once, answer the request that follows. To lift the line:\n" +
			"yolo config unset " + res.line() + " --project\n"
	case res.Table == tableWorkingSet || res.Table == tableReviewRequested:
		return lead + res.path() + " is not granted. To allow it once, answer the request that follows. To grant it, on the host:\n" +
			"yolo allow " + Source + " on_request " + res.path() + "\nthen here:\n" +
			"yolo request " + Source + " " + res.path() + "\n"
	}
	return lead + "this workspace did not create it, and " + res.path() + " is not granted. To allow it once, answer the request that follows. To let this workspace write to it without asking:\n" +
		"yolo request " + Source + " working-set " + strconv.Itoa(t.Number) + "\n"
}

// cellRefusedMessage is the refusal of a write whose cell is false (§5): no request is filed,
// and the line to remove is named.
func cellRefusedMessage(t writeTarget, res cellRes) string {
	return "github-broker: " + verbPhrase(t) + " is refused here: " + res.configName() + " sets " + res.line() +
		" = false. To allow asking:\nyolo config unset " + res.line() + " --project\n"
}
