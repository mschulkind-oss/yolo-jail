package supervisor

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// StartedLinePrefix begins the one line Main writes on its OWN stderr once it holds a payload
// naming at least one valid daemon, just before it starts them: `yolo-jaild supervise:
// supervising <name>, <name> (pid <n>)`.
//
// It is the supervisor's readiness line, and the macos-user launcher is its reader: there the
// guest's supervisor sends its stdout and stderr to supervisor.log beside the daemons' own logs,
// and the launch prints "Started …" only once this line has appeared in it
// (internal/macosuser's startJailDaemons; macos-user-nix-and-features.md JD-8). Reaching it
// proves every layer in front of the supervisor let it run — sudo, sandbox-exec, the env-file
// reader and the exec of this binary. In a container the supervisor's stderr is /dev/null
// (internal/entrypoint's startJailDaemonSupervisor), so the line changes nothing there.
const StartedLinePrefix = "yolo-jaild supervise: supervising "

// stderr is where Main writes its own lines; a variable so the test can read them.
var stderr io.Writer = os.Stderr

// Main is the entry point for the `yolo-jaild supervise` subcommand. It reads
// YOLO_JAIL_DAEMONS from the env and supervises each daemon as a subprocess
// (start, restart-per-policy, log-rotate, SIGTERM/SIGINT teardown). Baked into
// the jail image.
//
// It also reads the eligible additions (paths.JailDaemonAdditionsEnv). It starts none of them, but
// with at least one it opens the control socket and stays running, even with nothing else to do.
//
// argv carries any args after the `supervise` subcommand; the supervisor takes
// no flags (its whole input is those two payloads), so argv is accepted only to
// match the yolo-jaild dispatch signature. inputs reads the entry snapshot a commit names.
//
// Its own stderr carries one line saying what it is doing — the readiness line above, or why it
// is exiting with nothing to do — because a caller that sends that stderr to a file (the
// macos-user guest) has no other way to tell "started" from "exited at once".
func Main(argv []string, inputs InputReader) int {
	raw := strings.TrimSpace(os.Getenv("YOLO_JAIL_DAEMONS"))
	specs := ParseEnv(raw)
	additions, conflicts, problems := ParseAdditions(os.Getenv(paths.JailDaemonAdditionsEnv), specs)
	slog := newSupervisorLogger()
	for _, p := range problems {
		slog.logf("eligible addition dropped: %s", p)
	}
	if len(specs) == 0 && len(additions) == 0 {
		if raw == "" {
			fmt.Fprintln(stderr, "yolo-jaild supervise: YOLO_JAIL_DAEMONS is unset; nothing to supervise")
		} else {
			fmt.Fprintln(stderr, "yolo-jaild supervise: YOLO_JAIL_DAEMONS names no valid daemon; "+
				"nothing to supervise")
		}
		return 0
	}

	var adm *admitter
	var ln net.Listener
	if len(additions) > 0 {
		listener, lock, err := openControl()
		switch {
		case errors.Is(err, errControlHeld):
			// Starting anything would duplicate that supervisor's listeners.
			slog.logf("not starting: %v", err)
			fmt.Fprintf(stderr, "yolo-jaild supervise: %v; starting nothing\n", err)
			return 1
		case err != nil:
			slog.logf("no daemon can be added to this jail: control socket: %v", err)
			fmt.Fprintf(stderr, "yolo-jaild supervise: no daemon can be added to this jail: %v\n", err)
			if len(specs) == 0 {
				return 1
			}
		default:
			defer lock.Close()
			ln, adm = listener, newAdmitter(additions, conflicts, inputs, realClock{})
		}
	}

	stop := make(chan struct{})
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(sigCh)
	var once bool
	go func() {
		<-sigCh
		if !once {
			once = true
			close(stop)
		}
	}()

	// After signal.Notify, so a reader that has seen this line may already signal the supervisor.
	names := make([]string, 0, len(specs))
	for _, s := range specs {
		names = append(names, s.Name)
	}
	if len(names) > 0 {
		fmt.Fprintf(stderr, "%s%s (pid %d)\n", StartedLinePrefix, strings.Join(names, ", "), os.Getpid())
	} else {
		fmt.Fprintf(stderr, "yolo-jaild supervise: nothing to start; %d daemon(s) can be added later (pid %d)\n",
			len(additions), os.Getpid())
	}

	run(specs, adm, ln, stop)
	return 0
}
