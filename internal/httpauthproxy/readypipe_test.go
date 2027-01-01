package httpauthproxy

import (
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/testsupport"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

func TestTheBindSignalsItsLaunch(t *testing.T) {
	sock := filepath.Join(testtmp.ShortDir(), "httpauthproxy-ready.sock")
	r := testsupport.InheritReadyPipe(t, hostservice.ReadyFDEnv, hostservice.ReadyPathEnv, sock)
	hostservice.AdoptReadyPipe()
	ready := hostservice.WatchReadyPipe(r)
	ln, err := bindUnixSocket(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if _, ok := <-ready; !ok {
		t.Error("the pipe ended without the daemon's signal")
	}
}
