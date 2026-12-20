//go:build !unix

package check

import "context"

func probeSIGTERMReaping(_ context.Context, _ string, _ []string, _ *ShutdownCase, add func(Finding)) {
	add(Finding{
		ID:       "gc-sigterm-reaping",
		Level:    0,
		Advisory: true,
		OK:       true,
		Detail:   "SIGTERM process-group reaping probe skipped on non-Unix platform",
	})
}
