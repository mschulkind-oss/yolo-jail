package internaldaemon

// sharedartifacts.go is `yolo internal daemon shared-artifacts`: one jail's shared-artifact broker
// (internal/sharedartifacts), served as HTTP on a host-only AF_UNIX socket that yolo's own front
// publishes to the jail over loopback TLS (svcendpoint).
//
// It is JAIL-FACING (sharedartifacts.Broker.JailFacing): the workspace and the jail are its own
// flags, never a request's. It keeps no declaration: each list and ensure reads the workspace's
// config again and validates it, so an edit needs no restart, and a config that does not read or
// validate is that request's error. Nothing here approves a private artifact, so all are refused.

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/sharedartifacts"
)

const sharedArtifactsUsage = "usage: yolo internal daemon shared-artifacts --socket=PATH --workspace=DIR --cname=NAME"

func sharedArtifactsMain(args []string) int {
	var socket, workspace, cname string
	fs := flag.NewFlagSet("shared-artifacts", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&socket, "socket", "", "")
	fs.StringVar(&workspace, "workspace", "", "")
	fs.StringVar(&cname, "cname", "", "")
	err := fs.Parse(args)
	switch {
	case err != nil:
	case fs.NArg() > 0:
		err = fmt.Errorf("unexpected argument %q", fs.Arg(0))
	case socket == "" || !filepath.IsAbs(workspace) || cname == "":
		err = errors.New("--socket, an absolute --workspace and --cname are required")
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "shared-artifacts: %v\n%s\n", err, sharedArtifactsUsage)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := serveSharedArtifacts(ctx, socket, newSharedArtifactsBroker(workspace, cname)); err != nil {
		fmt.Fprintf(os.Stderr, "shared-artifacts: %v\n", err)
		return 1
	}
	return 0
}

// newSharedArtifactsBroker is the broker of the jail cname over workspace.
func newSharedArtifactsBroker(workspace, cname string) *sharedartifacts.Broker {
	b := sharedartifacts.NewBroker(nil, sharedartifacts.TierConfig{DefaultRoot: paths.SharedArtifactsDir()}, nil, nil)
	b.JailID, b.ConsumerID, b.JailFacing = cname, workspace, true
	b.LoadDeclarations = func() ([]sharedartifacts.DeclaredCatalog, []sharedartifacts.DeclaredArtifact, error) {
		return declaredSharedArtifacts(workspace)
	}
	return b
}

// declaredSharedArtifacts is workspace's current, validated declarations. Approved is never set.
func declaredSharedArtifacts(workspace string) ([]sharedartifacts.DeclaredCatalog, []sharedartifacts.DeclaredArtifact, error) {
	cats, arts, err := config.LoadValidatedSharedArtifacts(workspace)
	if err != nil {
		return nil, nil, err
	}
	catalogs := make([]sharedartifacts.DeclaredCatalog, 0, len(cats))
	for _, c := range cats {
		catalogs = append(catalogs, sharedartifacts.DeclaredCatalog{Name: c.Name, URL: c.URL,
			RequiresAuth: c.RequiresAuth, CredentialRef: c.CredentialRef, Headers: c.Headers,
			TrustClass: c.TrustClass, NeedsApproval: c.NeedsApproval})
	}
	artifacts := make([]sharedartifacts.DeclaredArtifact, 0, len(arts))
	for _, a := range arts {
		artifacts = append(artifacts, sharedartifacts.DeclaredArtifact{Ref: a.Ref, URL: a.URL, SHA256: a.SHA256,
			Format: a.Format, Target: a.Target, Mode: a.Mode, TierHint: a.TierHint, RequiresAuth: a.RequiresAuth,
			CredentialRef: a.CredentialRef, Headers: a.Headers, AllowFullCopy: a.AllowFullCopy,
			TrustClass: a.TrustClass, NeedsApproval: a.NeedsApproval})
	}
	return catalogs, artifacts, nil
}

// serveSharedArtifacts serves b on socket until ctx ends.
func serveSharedArtifacts(ctx context.Context, socket string, b *sharedartifacts.Broker) error {
	if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
		return err
	}
	_ = os.Remove(socket)
	ln, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	if err := os.Chmod(socket, 0o600); err != nil {
		_ = ln.Close()
		return err
	}
	// A request's context ends with ctx, so a download in flight stops with the daemon.
	srv := &http.Server{Handler: b.Handler(), ReadHeaderTimeout: 10 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx }}
	unhook := context.AfterFunc(ctx, func() { _ = srv.Close() })
	defer unhook()
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
