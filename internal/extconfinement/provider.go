// Package extconfinement defines the provider-neutral contract for delegating
// OS confinement to an external provider and its fail-closed capability gate.
//
// It imports only the Go standard library so callers across the confinement,
// rendering, and run layers can depend on it without import cycles.
package extconfinement

// ExecSpec describes one confined exec invocation wrapped by a Provider.
// yolo retains ownership of env -i pairs and ephemeral env files, so ExecSpec
// carries no secrets or bearer tokens.
type ExecSpec struct {
	Workspace     string
	Home          string
	ReadOnly      []string
	ReadWrite     []string
	LoopbackPorts []int
	Argv          []string // the command after the env -i pairs; yolo composes those
}

// Account identifies the OS account under which an external provider runs
// confined processes, used for host-side ACL grants.
type Account struct {
	User string
	Home string
}

// Provider wraps confined execs in an external sandbox wall.
type Provider interface {
	Name() string // matches setup.Setup.Provider
	Version() (string, error)
	Capabilities() Capabilities
	Account() (Account, error)
	WallPrefix(spec ExecSpec) []string
}
