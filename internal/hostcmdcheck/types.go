// Package hostcmdcheck is the zero-side-effect host-command checker (HCH-D1..D8). It is split
// into a pure core (this file, catalog.go, evaluate.go, envelope.go, render.go) that does no I/O,
// reads no env and no clock, and a read-only collector (collect.go) that builds the CheckSnapshot
// the core consumes. The core never writes; the collector only reads.
package hostcmdcheck

// The executable and advisory rewrite shapes a hint declares (mirrors loopholedecl, HCH-D3).
const (
	RewriteReplaceBin = "replace_bin"
	RewriteKeepArgv   = "keep_argv"
	RewriteTemplate   = "template"
	RewriteAdvisory   = "advisory"
)

// Match states (HCH-D5) and their multi-match ranks (HCH-D6).
const (
	StateEnabledReady         = "enabled_ready"
	StateEnabledNeedsGrant    = "enabled_needs_grant"
	StateEnabledAdvisory      = "enabled_advisory"
	StateAvailableNotSelected = "available_not_selected"
)

// Hint is one matcher: which argv a loophole answers and how (a decoded [[host_command_hints]]).
type Hint struct {
	Commands     []string
	Subcommands  []string
	ArgGlobs     []string
	Rewrite      string
	Example      string
	NarrowedNote string
}

// CatalogEntry is one loophole in the shipped or selected catalog, decoded in memory.
type CatalogEntry struct {
	Pack      string
	Loophole  string
	Access    string
	ClientBin string
	// CallProgram is call_broker.program, "" when the loophole has none.
	CallProgram string
	// Platforms is empty when the loophole runs on every host OS.
	Platforms []string
	Hints     []Hint
	// Grants maps each grant kind to its standing ("requestable", "granted", ...). Empty when the
	// loophole declares no grant table.
	Grants map[string]string
}

// BrokerPrediction is the outcome of the one live broker evaluate probe (HCH-D5).
type BrokerPrediction struct {
	Loophole string
	// Decision is the broker's answer: "allow", "ask" or "deny". Empty with Timeout means no answer.
	Decision string
	Timeout  bool
}

// CheckSnapshot is everything the pure core needs about this process and its jail. Collected by
// CollectSnapshot; tests build it directly.
type CheckSnapshot struct {
	HostOS        string
	InJail        bool
	HostDir       string
	HostDirSet    bool
	SnapshotState string // "present", "absent" or "unreadable"
	// Selected is each loophole that is selected in this jail.
	Selected map[string]bool
	// Live is each loophole whose endpoint env is non-empty.
	Live map[string]bool
	// Inert and NoGrant mark loopholes the launch disabled or left ungranted.
	Inert, NoGrant map[string]bool
	// AppleUnadmitted marks loopholes Apple Container does not run host services for.
	AppleUnadmitted map[string]bool
	// Grants is each selected loophole's grant standings from the launch snapshot.
	Grants  map[string]map[string]string
	Catalog []CatalogEntry
	// Warnings are degraded-collection notes (e.g. the live probe timed out), never fabricated state.
	Warnings []string
}

// Action is one `agent_next` or `human_next` entry. Kind says which caller-derived string it is, so
// ProjectEnvelope knows the fallback when a bypass token forces a substitution.
type Action struct {
	Text string
	Kind string // "in_jail", "host_run", "host_cmd", "text"
}

// Match is one catalog entry the command matched, in the order the core ranked them.
type Match struct {
	Pack, Loophole string
	State          string
	Rank           int
	Advisory       bool
	ClientBin      string
	Access         string
	InJailCommand  string
	NarrowedNote   string
	GrantStanding  map[string]string
	EnableCommands []string
}

// CheckResult is the pure verdict. ProjectEnvelope and RenderHuman both read only this.
type CheckResult struct {
	Argv          []string
	HadSudo       bool
	InJail        bool
	HostOS        string
	HostDirSet    bool
	SnapshotState string
	Kind          string // "yolo_verb", "gh_credential", "match", "unmatched", "host"

	Decision, Layer, Actor, Standing, Why                string
	AgentNext, HumanNext                                 []Action
	Matches                                              []Match
	InJailCommand, HostCommand, HostRunLine, WaitCommand string
	Warnings                                             []string
}
