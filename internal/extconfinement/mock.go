package extconfinement

// Mock is a test Provider that returns configured values and records every
// ExecSpec passed to WallPrefix in Calls.
type Mock struct {
	ProviderName string
	VersionStr   string
	VersionErr   error
	Caps         Capabilities
	Acct         Account
	AcctErr      error
	Prefix       []string
	Calls        []ExecSpec
}

func (m *Mock) Name() string {
	return m.ProviderName
}

func (m *Mock) Version() (string, error) {
	if m.VersionErr != nil {
		return "", m.VersionErr
	}
	if m.VersionStr != "" {
		return m.VersionStr, nil
	}
	return "mock", nil
}

func (m *Mock) Capabilities() Capabilities {
	return m.Caps
}

func (m *Mock) Account() (Account, error) {
	return m.Acct, m.AcctErr
}

func (m *Mock) WallPrefix(spec ExecSpec) []string {
	m.Calls = append(m.Calls, spec)
	if m.Prefix == nil {
		return nil
	}
	out := make([]string, len(m.Prefix))
	copy(out, m.Prefix)
	return out
}
