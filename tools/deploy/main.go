package main

import (
	"flag"
	"fmt"
	"net/http"
	"os"
	"time"
)

var wrapperStartNS = time.Now().UnixNano()

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: deploy <bundle|slot|serve|refresh-herdr-provenance> [args...]")
		os.Exit(2)
	}
	sub := os.Args[1]
	args := os.Args[2:]
	var err error
	switch sub {
	case "bundle":
		err = runBundleCLI(args)
	case "slot":
		err = runSlotCLI(args)
	case "serve":
		err = runServeCLI(args)
	case "refresh-herdr-provenance":
		err = runHerdrCLI(args)
	default:
		err = fmt.Errorf("unknown subcommand %q (expected bundle, slot, serve, refresh-herdr-provenance)", sub)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", sub, err)
		os.Exit(1)
	}
}

func runServeCLI(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	dir := fs.String("dir", ".", "directory to serve")
	addr := fs.String("addr", "127.0.0.1:8765", "listen address")
	if err := fs.Parse(args); err != nil {
		return err
	}
	srv := &http.Server{
		Addr:              *addr,
		Handler:           http.FileServer(http.Dir(*dir)),
		ReadHeaderTimeout: 10 * time.Second,
	}
	return srv.ListenAndServe()
}
