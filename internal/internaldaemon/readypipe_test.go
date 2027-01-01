package internaldaemon

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/sharedartifacts"
	"github.com/mschulkind-oss/yolo-jail/internal/testsupport"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

func TestTheSharedArtifactsBindSignalsItsLaunch(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	sock := filepath.Join(testtmp.ShortDir(), "sa-ready.sock")
	broker, err := newSharedArtifactsBroker(t.TempDir(), "yolo-test-jail")
	if err != nil {
		t.Fatal(err)
	}
	r := testsupport.InheritReadyPipe(t, hostservice.ReadyFDEnv, hostservice.ReadyPathEnv, sock)
	hostservice.AdoptReadyPipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serveSharedArtifacts(ctx, sock, broker) }()
	if _, ok := <-hostservice.WatchReadyPipe(r); !ok {
		t.Error("the pipe ended without the daemon's signal")
	}
	cancel()
	<-done
}

// Run takes the pipe before the daemon starts, whatever the daemon then does.
func TestRunTakesTheReadyPipe(t *testing.T) {
	testsupport.InheritReadyPipe(t, hostservice.ReadyFDEnv, hostservice.ReadyPathEnv, "/never.sock")
	if rc := Run([]string{sharedartifacts.BrokerName}); rc != 2 {
		t.Fatalf("the daemon with no flags ended %d, want its usage error", rc)
	}
	if v, ok := os.LookupEnv(hostservice.ReadyFDEnv); ok {
		t.Errorf("%s=%q survived Run", hostservice.ReadyFDEnv, v)
	}
}
