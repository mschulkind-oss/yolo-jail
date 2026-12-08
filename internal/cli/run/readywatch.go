package run

// pathWatcher notifies a readiness wait when the target path's directory
// observes a filesystem change that may have created or replaced the target.
type pathWatcher interface {
	events() <-chan struct{}
	close()
}
