package journald

import (
	"net"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/testsupport"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

func TestTheJournalBindSignalsItsLaunch(t *testing.T) {
	sock := filepath.Join(testtmp.ShortDir(), "jd-ready.sock")
	r := testsupport.InheritReadyPipe(t, hostservice.ReadyFDEnv, hostservice.ReadyPathEnv, sock)
	hostservice.AdoptReadyPipe()
	stop, done := make(chan struct{}), make(chan error, 1)
	go func() { done <- serveUnixConns(sock, stop, func(c net.Conn) { _ = c.Close() }) }()
	if _, ok := <-hostservice.WatchReadyPipe(r); !ok {
		t.Error("the pipe ended without the daemon's signal")
	}
	close(stop)
	<-done
}
