package extconfinement

// Capabilities declares which confinement guarantees an external provider
// enforces for a launch.
type Capabilities struct {
	FilesystemConfinement bool
	CredentialOmission    bool
	ReadOnlyPaths         bool
	CustomHome            bool
	CustomEnv             bool
	LoopbackPorts         bool
}

// Request is what one launch asks of the confinement wall, derived from
// config, packs, and the rendered profile.
type Request struct {
	Autonomy      bool
	ReadOnlyPaths bool
	CustomHome    bool
	CustomEnv     bool
	LoopbackPorts bool
}
