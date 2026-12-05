//go:build !linux && !darwin

package storegc

import "time"

type unsupported struct{}

// DefaultPlatform is none: other systems have no user scheduler yolo manages, so maintenance
// runs on events and at launch only.
func DefaultPlatform(uid int) Platform { return unsupported{} }

func (unsupported) Name() string                                                  { return "none" }
func (unsupported) Files(string) []File                                           { return nil }
func (unsupported) Available(CommandFunc) string                                  { return "no user-level scheduler on this system" }
func (unsupported) Active(CommandFunc) bool                                       { return false }
func (unsupported) Activate(CommandFunc, []File, bool, string) error              { return nil }
func (unsupported) Deactivate(CommandFunc) error                                  { return nil }
func (unsupported) Continue(CommandFunc, FS, string, string, time.Duration) error { return nil }
func (unsupported) ClearContinue(CommandFunc, FS, string) error                   { return nil }
