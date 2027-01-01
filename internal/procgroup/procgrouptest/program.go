package procgrouptest

import (
	"os"
	"testing"
	"time"
)

// WriteProgram writes an executable fake program at path. Its body runs first and may exit, so a
// program can answer a probe before it reaches the held step; otherwise it starts a grandchild
// holding h's FIFO open until the group ends.
func WriteProgram(t *testing.T, path string, h Holder, body string) {
	t.Helper()
	script := "#!/bin/sh\n" + body + "sleep 600 3>'" + h.Path + "' & wait\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

// AwaitGrandchildEnd waits until the grandchild has started, then ends the command with end (a
// context cancel, or a real interrupt), and waits for both the grandchild's FIFO to reach EOF and the
// command's done channel to close. Started proves the grandchild ran before end is called.
func AwaitGrandchildEnd(t *testing.T, h Holder, end func(), done <-chan struct{}) {
	t.Helper()
	select {
	case <-h.Started:
	case <-time.After(30 * time.Second):
		t.Fatal("the fake program never started its grandchild")
	}
	end()
	select {
	case <-h.Ended:
	case <-time.After(30 * time.Second):
		t.Fatal("ending the command left its grandchild running")
	}
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("the command did not return after it was ended")
	}
}
