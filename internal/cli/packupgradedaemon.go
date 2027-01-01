package cli

// packupgradedaemon.go implements `yolo internal daemon pack-upgrade`
// (docs/reference/program-delivery/live-pack-program-upgrade.md LPU-D5): the per-launch host daemon fronted by
// svcendpoint.ServeFrontWithOptions at /run/yolo-services/pack-upgrade.endpoint.
//
// It listens on a host-only AF_UNIX socket (--socket), accepts one newline-delimited
// packUpgradeRequest per connection, serializes builds/swaps under the workspace lock,
// and streams packUpgradeStreamEvent JSON lines back to the in-jail `yolo pack upgrade` client.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/pidlock"
)

const packUpgradeDaemonUsage = "usage: yolo internal daemon pack-upgrade --socket PATH --live-dir DIR [--live-files-dir DIR] [--pack-tree PATH] [--workspace DIR] [--runtime RT] [--cname NAME] [--end-with-pid PID]"

type packUpgradeDaemonConfig struct {
	socket       string
	liveDir      string
	liveFilesDir string
	packTreeDir  string
	workspace    string
	rt           string
	cname        string
	endWithPID   int
}

func parsePackUpgradeDaemonArgs(args []string) (packUpgradeDaemonConfig, error) {
	var cfg packUpgradeDaemonConfig
	fs := flag.NewFlagSet("pack-upgrade", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&cfg.socket, "socket", "", "")
	fs.StringVar(&cfg.liveDir, "live-dir", "", "")
	fs.StringVar(&cfg.liveFilesDir, "live-files-dir", "", "")
	fs.StringVar(&cfg.packTreeDir, "pack-tree", "", "")
	fs.StringVar(&cfg.workspace, "workspace", "", "")
	fs.StringVar(&cfg.rt, "runtime", "", "")
	fs.StringVar(&cfg.cname, "cname", "", "")
	fs.IntVar(&cfg.endWithPID, "end-with-pid", 0, "")
	if err := fs.Parse(args); err != nil {
		return cfg, err
	}
	if fs.NArg() > 0 {
		return cfg, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if cfg.socket == "" || cfg.liveDir == "" {
		return cfg, errors.New("--socket and --live-dir are required")
	}
	return cfg, nil
}

func runPackUpgradeDaemon(args []string) int {
	cfg, err := parsePackUpgradeDaemonArgs(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pack-upgrade: %v\n%s\n", err, packUpgradeDaemonUsage)
		return 2
	}
	if err := os.MkdirAll(filepath.Dir(cfg.socket), 0o700); err != nil {
		fmt.Fprintf(os.Stderr, "pack-upgrade: cannot create socket dir: %v\n", err)
		return 1
	}
	_ = os.Remove(cfg.socket)
	ln, err := net.Listen("unix", cfg.socket)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pack-upgrade: listen %s: %v\n", cfg.socket, err)
		return 1
	}
	_ = os.Chmod(cfg.socket, 0o600)
	hostservice.NotifyReady(cfg.socket)
	defer func() {
		_ = ln.Close()
		_ = os.Remove(cfg.socket)
	}()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()
	if cfg.endWithPID > 0 {
		// The keeper that started this daemon ends it too: a keeper killed outright runs no
		// stop(), so the daemon watches its pid (HD-R1) and closes the listener when it is gone.
		hostservice.WatchProcess(cfg.endWithPID, ctx.Done(), func(reason string) {
			fmt.Fprintln(os.Stderr, hostservice.ProcessGoneExitLine("pack-upgrade", reason))
			_ = ln.Close()
		})
	}

	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return 0
			}
			return 0
		}
		go handlePackUpgradeConn(ctx, conn, cfg)
	}
}

func handlePackUpgradeConn(ctx context.Context, conn net.Conn, cfg packUpgradeDaemonConfig) {
	defer conn.Close()

	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var req packUpgradeRequest
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		// Tolerate an svcendpoint connection preamble frame if present.
		var probe struct {
			JailID string   `json:"jail_id"`
			Packs  []string `json:"packs"`
		}
		if err := json.Unmarshal([]byte(line), &probe); err == nil && probe.JailID != "" && len(probe.Packs) == 0 {
			continue
		}
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			writePackUpgradeFinal(conn, packUpgradeResponse{
				Error:    fmt.Sprintf("invalid pack-upgrade request: %v", err),
				ExitCode: 2,
			})
			return
		}
		break
	}
	if err := scanner.Err(); err != nil {
		writePackUpgradeFinal(conn, packUpgradeResponse{
			Error:    fmt.Sprintf("reading pack-upgrade request: %v", err),
			ExitCode: 1,
		})
		return
	}
	if req.All {
		// Defense in depth (OQ-LPU2): only the host CLI fans out across jails.
		writePackUpgradeFinal(conn, packUpgradeResponse{
			Error:    "pack upgrade --all is host-only; a jail may not upgrade sibling jails",
			ExitCode: 2,
		})
		return
	}
	if len(req.Packs) == 0 {
		writePackUpgradeFinal(conn, packUpgradeResponse{
			Error:    "at least one pack name or remote pack reference is required",
			ExitCode: 2,
		})
		return
	}
	for _, ref := range req.Packs {
		if err := validatePackUpgradeRef(ref); err != nil {
			writePackUpgradeFinal(conn, packUpgradeResponse{
				Error:    err.Error(),
				ExitCode: 2,
			})
			return
		}
	}

	// Serialize upgrades under the workspace lock (LPU-D5).
	lockPath := filepath.Join(filepath.Dir(cfg.socket), "pack-upgrade.lock")
	if cfg.cname != "" {
		lockPath = filepath.Join(paths.AgentsDir(), cfg.cname, "pack-upgrade.lock")
	}
	lock, err := pidlock.Acquire(lockPath, pidlock.Mode{Wait: true, Bound: 20 * time.Minute, Cancel: ctx.Done()}, nil)
	if err != nil {
		writePackUpgradeFinal(conn, packUpgradeResponse{
			Error:    fmt.Sprintf("acquiring workspace lock: %v", err),
			ExitCode: 1,
		})
		return
	}
	defer lock.Release()

	progressW := &packUpgradeStreamWriter{conn: conn}
	r := &packUpgradeRunner{
		workspace:    cfg.workspace,
		rt:           cfg.rt,
		platform:     req.Platform,
		liveDir:      cfg.liveDir,
		liveFilesDir: cfg.liveFilesDir,
		packTreeDir:  cfg.packTreeDir,
		force:        req.Force,
		out:          progressW,
		errw:         progressW,
	}
	req.Workspace = cfg.workspace
	req.Runtime = cfg.rt
	resp := r.upgrade(ctx, req)
	writePackUpgradeFinal(conn, resp)
}

type packUpgradeStreamWriter struct {
	conn net.Conn
}

func (w *packUpgradeStreamWriter) Write(p []byte) (int, error) {
	msg := strings.TrimSpace(string(p))
	if msg != "" {
		line, _ := json.Marshal(packUpgradeStreamEvent{Progress: msg})
		_, _ = w.conn.Write(append(line, '\n'))
	}
	return len(p), nil
}

func writePackUpgradeFinal(conn net.Conn, resp packUpgradeResponse) {
	line, _ := json.Marshal(packUpgradeStreamEvent{Final: &resp})
	_, _ = conn.Write(append(line, '\n'))
}
