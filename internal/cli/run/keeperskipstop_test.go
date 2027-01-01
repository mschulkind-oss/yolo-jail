package run

// keeperskipstop_test.go pins CBT-D15: endJail runs no container stop once the channel
// watchContainer returned is closed, and runs one stop when only the client exited, when the probe
// could not answer, or when nothing was armed. Every wait here is on an event (a closed channel),
// never on a sleep.

import (
	"bytes"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestEndJailRunsNoStopWhenTheContainerIsConfirmedEnded: a closed watch channel means the container
// is confirmed ended, so endJail makes no runtime stop, records no stop reason, and still confirms
// the container gone.
func TestEndJailRunsNoStopWhenTheContainerIsConfirmedEnded(t *testing.T) {
	savedAttempts, savedSleep := keeperGoneAttempts, keeperGoneSleep
	keeperGoneAttempts = 2
	keeperGoneSleep = func(time.Duration) {}
	t.Cleanup(func() { keeperGoneAttempts, keeperGoneSleep = savedAttempts, savedSleep })

	var stops, looks atomic.Int32
	k, _ := endJailKeeper(t, t.TempDir(), func() {}, func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
		if len(argv) > 1 && argv[1] == "stop" {
			stops.Add(1)
		}
		if len(argv) > 1 && argv[1] == "ps" {
			looks.Add(1)
		}
		return ExecResult{Ran: true}
	})
	ended := make(chan struct{})
	close(ended)
	k.containerEnded = ended
	k.endJail("test", true)
	if n := stops.Load(); n != 0 {
		t.Errorf("the runtime was asked to stop %d times, want none once the container is confirmed ended", n)
	}
	if looks.Load() == 0 {
		t.Error("confirmGone did not run after the skipped stop")
	}
	if k.stopResult != "" {
		t.Errorf("a skipped stop recorded a result %q", k.stopResult)
	}
	if !strings.Contains(k.sink.log.(*bytes.Buffer).String(), "had already ended") {
		t.Errorf("the log does not say the container had already ended:\n%s", k.sink.log.(*bytes.Buffer).String())
	}
}

// TestEndJailStopsWhenTheContainerIsNotConfirmedEnded: an open channel (the client exited, or the probe
// could not answer), or a channel never armed, means one stop as today.
func TestEndJailStopsWhenTheContainerIsNotConfirmedEnded(t *testing.T) {
	savedAttempts, savedSleep := keeperGoneAttempts, keeperGoneSleep
	keeperGoneAttempts = 2
	keeperGoneSleep = func(time.Duration) {}
	t.Cleanup(func() { keeperGoneAttempts, keeperGoneSleep = savedAttempts, savedSleep })

	cases := map[string]func() <-chan struct{}{
		"never armed": func() <-chan struct{} { return nil },
		// The client exited or the probe could not answer: the watch is armed but not closed.
		"armed and open": func() <-chan struct{} { return make(chan struct{}) },
	}
	for name, armed := range cases {
		t.Run(name, func(t *testing.T) {
			var stops atomic.Int32
			k, _ := endJailKeeper(t, t.TempDir(), func() {}, func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
				if len(argv) > 1 && argv[1] == "stop" {
					stops.Add(1)
				}
				return ExecResult{Ran: true}
			})
			k.containerEnded = armed()
			k.endJail("test", true)
			if n := stops.Load(); n != 1 {
				t.Errorf("the runtime was asked to stop %d times, want one", n)
			}
		})
	}
}
