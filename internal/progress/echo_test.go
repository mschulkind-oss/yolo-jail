package progress

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

type ttyTee struct {
	f   *os.File
	log bytes.Buffer
}

func (t *ttyTee) Write(p []byte) (int, error) {
	t.log.Write(p)
	return t.f.Write(p)
}
func (t *ttyTee) WriteTransient(p []byte) (int, error) { return t.f.Write(p) }
func (t *ttyTee) TerminalFile() *os.File               { return t.f }

func TestLiveLineSuppressesEchoOnTTYAndRestoresOnDoneAndAbandon(t *testing.T) {
	master, slave := openPty(t)
	orig := getLflag(t, slave) | unix.ECHO | unix.ECHONL | unix.ISIG
	setLflag(t, slave, orig)

	// Drain master asynchronously so slave writes never block.
	var masterOut bytes.Buffer
	masterDone := make(chan struct{})
	go func() {
		defer close(masterDone)
		buf := make([]byte, 4096)
		for {
			n, err := master.Read(buf)
			if n > 0 {
				masterOut.Write(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()

	cfg, clk := newCfg(true)
	cfg.Immediate = true
	cfg.Plain = true
	cfg.Width = func() int { return 60 }

	tee := &ttyTee{f: slave}
	l := cfg.Start(tee, "Building")

	during := getLflag(t, slave)
	if during&(unix.ECHO|unix.ECHONL) != 0 {
		t.Errorf("ECHO/ECHONL still set while live line active: %#x", during)
	}
	if during&unix.ISIG == 0 {
		t.Errorf("ISIG cleared while live line active: %#x", during)
	}

	// Open a Tail and simulate pressing Enter while multi-line redraws happen.
	tail := l.Tail("a")
	fmt.Fprint(tail, "step 1\nstep 2\n")
	if _, err := master.Write([]byte("\n")); err != nil {
		t.Fatalf("write Enter to master: %v", err)
	}
	clk.advance(time.Second)
	l.Tick()

	l.Done("")
	if after := getLflag(t, slave); after != orig {
		t.Errorf("Lflag after Done = %#x, want %#x", after, orig)
	}

	// Also verify Abandon restores termios.
	l2 := cfg.Start(slave, "Checking")
	if getLflag(t, slave)&(unix.ECHO|unix.ECHONL) != 0 {
		t.Errorf("ECHO/ECHONL not suppressed on second live line")
	}
	l2.Abandon()
	if after := getLflag(t, slave); after != orig {
		t.Errorf("Lflag after Abandon = %#x, want %#x", after, orig)
	}

	_ = slave.Close()
	_ = master.Close()
	<-masterDone

	// Feed the master output into vt; no stray blank rows from Enter echo.
	var v vt
	v.feed(strings.ReplaceAll(masterOut.String(), "\r\n", "\n"))
	for _, row := range v.screen() {
		if strings.Contains(row, "step 1") || strings.Contains(row, "step 2") {
			t.Errorf("stale tail row left on screen after Done: %q", v.screen())
		}
	}
}

func TestConcurrentLiveLinesRefcountEchoSuppression(t *testing.T) {
	master, slave := openPty(t)
	orig := getLflag(t, slave) | unix.ECHO | unix.ECHONL | unix.ISIG
	setLflag(t, slave, orig)
	go func() { _, _ = io.Copy(io.Discard, master) }()

	cfg, _ := newCfg(true)
	cfg.Immediate = true

	l1 := cfg.Start(slave, "First")
	l2 := cfg.Start(slave, "Second")

	l1.Done("")
	if during := getLflag(t, slave); during&(unix.ECHO|unix.ECHONL) != 0 {
		t.Errorf("ECHO restored while second live line still active: %#x", during)
	}

	l2.Done("")
	if after := getLflag(t, slave); after != orig {
		t.Errorf("Lflag after both lines finished = %#x, want %#x", after, orig)
	}
}

func TestLiveLineWithinGraceDoesNotSuppressEcho(t *testing.T) {
	master, slave := openPty(t)
	orig := getLflag(t, slave) | unix.ECHO | unix.ECHONL | unix.ISIG
	setLflag(t, slave, orig)
	go func() { _, _ = io.Copy(io.Discard, master) }()

	cfg, _ := newCfg(true)
	l := cfg.Start(slave, "Quick")
	if got := getLflag(t, slave); got != orig {
		t.Errorf("ECHO modified before grace elapsed: %#x != %#x", got, orig)
	}
	l.Done("")
	if got := getLflag(t, slave); got != orig {
		t.Errorf("Lflag changed after quick step: %#x != %#x", got, orig)
	}
}

func TestNonTTYWriterGuardsEchoSuppressionCleanly(t *testing.T) {
	cfg, _ := newCfg(true)
	cfg.Immediate = true

	var buf bytes.Buffer
	l := cfg.Start(&buf, "Buffer")
	l.Done("")

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	defer r.Close()
	defer w.Close()
	go func() { _, _ = io.Copy(io.Discard, r) }()

	l2 := cfg.Start(w, "Pipe")
	l2.Done("")
}

func TestRestoreEchoRestoresActiveLineOnSignalPath(t *testing.T) {
	master, slave := openPty(t)
	orig := getLflag(t, slave) | unix.ECHO | unix.ECHONL | unix.ISIG
	setLflag(t, slave, orig)
	go func() { _, _ = io.Copy(io.Discard, master) }()

	cfg, _ := newCfg(true)
	cfg.Immediate = true
	l := cfg.Start(slave, "Interrupted")

	if getLflag(t, slave)&(unix.ECHO|unix.ECHONL) != 0 {
		t.Fatal("expected ECHO/ECHONL suppressed while active")
	}

	RestoreEcho()
	if after := getLflag(t, slave); after != orig {
		t.Errorf("Lflag after RestoreEcho = %#x, want %#x", after, orig)
	}
	l.Done("")
}
