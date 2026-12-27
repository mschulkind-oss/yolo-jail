package run

// attachadditions.go is the ATTACH half of docs/design/attach-daemon-activation.md: adding, to a
// running jail, a profile-served daemon its launch froze as eligible (daemonadditions.go). The
// launcher owns the tokens, the composition and the files; the jail's own supervisor owns the
// processes and the ports, and is asked through `yolo-jaild supervise-control`.
//
// THE ORDER IS THE DESIGN (§4.1), all of it under the workspace launch lock and with this session
// already counted: status, prepare (which reserves addresses and starts nothing), compose with the
// returned addresses, the pre-flights, the snapshot and shared files, the canonical record
// (daemonrecord.go), commit, ready. Nothing here stops or restarts anything: a failed addition
// refuses this entry alone (§5.2).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/progress"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
	"github.com/mschulkind-oss/yolo-jail/internal/supervisor"
)

const (
	// additionBudget bounds every control request of one attach together, from the first status.
	additionBudget = 30 * time.Second
	// additionGrace is what a commit is waited for past the budget: the supervisor's five seconds
	// to stop a daemon that never became ready, and one to report it.
	additionGrace = 6 * time.Second
	// additionCancelTimeout bounds the best-effort cancel, which expiry backs up.
	additionCancelTimeout = 5 * time.Second
	// additionStatusRetry spaces status requests while the jail's boot has not started its
	// supervisor yet.
	additionStatusRetry = 250 * time.Millisecond
)

// jailDaemonBinPath is the in-jail daemon binary, by JailEntrypointPath's reasoning.
const jailDaemonBinPath = JailPrefixBinDir + "/yolo-jaild"

// daemonControl is the transaction's seams: one control exec, and the clock its budget runs on. A
// zero field is the real one.
type daemonControl struct {
	exec  func(argv []string, stdin []byte, timeout time.Duration) ExecResult
	now   func() time.Time
	sleep func(time.Duration)
}

func (c daemonControl) filled() daemonControl {
	if c.exec == nil {
		c.exec = execWithStdin
	}
	if c.now == nil {
		c.now = time.Now
	}
	if c.sleep == nil {
		c.sleep = time.Sleep
	}
	return c
}

// execWithStdin runs argv with stdin and a deadline. The runtime client it ends is a messenger
// only: the supervisor carries on with what it was asked.
func execWithStdin(argv []string, stdin []byte, timeout time.Duration) ExecResult {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.WaitDelay = time.Second
	cmd.Stdin = bytes.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	res := ExecResult{Stdout: stdout.String(), Stderr: stderr.String(), Ran: true}
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		res.Timeout = true
	case errors.As(err, &exit):
		res.RC = exit.ExitCode()
	case err != nil:
		res.Ran = false
	}
	return res
}

// attachAddition is one attach's addition of daemons to a running jail.
type attachAddition struct {
	o         *Options
	ctl       daemonControl
	rt, cname string
	sessionID string
	instance  string // the inspected jail's launch id, which its supervisor must answer for
	want      []supervisor.Addition
	started   time.Time
	// recompose composes channel again once an address moved. deliver runs the pre-flights and
	// writes the entry's snapshot and shared files, returning a refusal's exit code.
	recompose func(*packChannel) (*packChannel, error)
	deliver   func(*packChannel) int
}

// additionOutcome is what the transaction left the attach to do.
type additionOutcome struct {
	channel   *packChannel
	delivered bool // the channel is already delivered
	added     []supervisor.DaemonStatus
	refused   bool
	notReady  bool // the readiness failure was disclosed and the explicit hatch permits entry
}

func serviceNames(names []string) string {
	if len(names) == 1 {
		return "the " + names[0] + " service"
	}
	return "the " + strings.Join(names, ", ") + " services"
}

// run is the transaction. It has printed every refusal it returns.
func (a *attachAddition) run(channel *packChannel) (out additionOutcome) {
	a.ctl = a.ctl.filled()
	a.started = a.ctl.now()
	names := make([]string, len(a.want))
	for i, w := range a.want {
		names[i] = w.Name
	}
	a.o.withProgressLine("Checking "+serviceNames(names)+" in the running jail", func(*progress.Line) (bool, string) {
		out = a.transact(channel)
		if out.refused || out.notReady {
			// Both paths print their own diagnostic. In particular, the hatch permits entry but
			// must not turn a failed readiness check into a successful "ready" progress line.
			return false, abandonLine
		}
		return true, "ready"
	})
	return out
}

func (a *attachAddition) transact(channel *packChannel) additionOutcome {
	refused := additionOutcome{refused: true}
	names := make([]string, len(a.want))
	for i, w := range a.want {
		names[i] = w.Name
	}
	// The supervisor is itself part of the activation transaction. Do not send even the
	// read-only status request until this attaching session and the workspace launch lock have
	// been established; an uncounted attach must retain only the ordinary no-addition path.
	if a.o.sessionLock == nil || a.o.launchLock == nil || a.o.launchLock.isClosed() {
		a.refuse(names, "yolo could not lock this workspace and register this session, so another launch could change the jail meanwhile")
		return refused
	}
	status, err := a.status()
	if err != nil {
		a.refuse(names, "yolo could not ask this jail's daemon supervisor what it is running: "+err.Error())
		return refused
	}
	record, err := readDaemonRecord(a.o.homeDir(), a.rt, a.instance)
	if err != nil {
		a.refuse(names, "yolo could not read its record of the services added to this jail: "+err.Error())
		return refused
	}
	// A READY DAEMON THIS HOST RECORDED needs nothing. The rest are asked for by name; one that is
	// ready or starting is joined, never started twice.
	var todo []string
	for _, w := range a.want {
		row, ok := statusRow(status, w.Name)
		if !ok {
			a.refuse([]string{w.Name}, "this jail's daemon supervisor does not know it")
			return refused
		}
		rec, recorded := record.daemons[w.Name]
		if row.State == supervisor.StateReady && recorded && rec.Address == row.Address {
			continue
		}
		todo = append(todo, w.Name)
	}
	if len(todo) == 0 {
		return additionOutcome{channel: channel}
	}

	prepared, err := a.request(supervisor.ControlRequest{Op: supervisor.OpPrepare, Instance: a.instance,
		RequestID: newSessionID(), Daemons: todo}, a.left())
	if err == nil && !prepared.OK {
		err = replyError(prepared)
	}
	if err != nil {
		a.refuse(todo, err.Error())
		return refused
	}
	// Nothing started from this entry's snapshot when it is cancelled, so the snapshot goes too.
	cancel := func() additionOutcome {
		removeSessionSnapshot(a.o.homeDir(), a.rt, a.sessionID)
		_, _ = a.request(supervisor.ControlRequest{Op: supervisor.OpCancel, Instance: a.instance,
			Handle: prepared.Handle}, additionCancelTimeout)
		return refused
	}

	// THE SETTLED IDENTITIES. The address is the supervisor's answer and the token is the one the
	// channel was composed with (the recorded one, else the running channel's, else a fresh one).
	for _, w := range a.want {
		row, ok := statusRow(prepared, w.Name)
		if !ok {
			continue // ready already; its recorded address was adopted with the running jail's
		}
		a.o.settleAddedAddress(w.Listen, row.Address)
	}
	if !channel.callerTokensAgree(a.o.callerTokens) || !channel.servedAddressesAgree(a.o.served.moved) {
		if channel, err = a.recompose(channel); err != nil {
			a.refuse(todo, err.Error())
			return cancel()
		}
	}
	var identities []recordedDaemon
	for _, w := range a.want {
		row, ok := statusRow(prepared, w.Name)
		if !ok {
			continue
		}
		id := recordedDaemon{Name: w.Name, Listen: w.Listen, Address: row.Address}
		if w.CallerToken {
			id.Token = channel.callerTokens[paths.ServiceCallerTokenEnv(w.Name)]
			if id.Token == "" {
				a.refuse([]string{w.Name}, "this entry composed no caller token for it")
				return cancel()
			}
		}
		identities = append(identities, id)
	}
	if err := record.add(identities); err != nil {
		a.refuse(todo, err.Error())
		return cancel()
	}

	if rc := a.deliver(channel); rc != 0 {
		return cancel() // the pre-flight or the writer said why
	}
	// The shared files' writer is best-effort. What the next attach reads its tokens from must hold
	// these before anything starts on them.
	shared := runningCallerTokens(a.o.homeDir())
	for _, id := range identities {
		if id.Token != "" && shared[paths.ServiceCallerTokenEnv(id.Name)] != id.Token {
			a.refuse([]string{id.Name}, "this entry's environment file could not be written under "+a.o.homeDir()+
				"; free the disk or fix that directory's permissions")
			return cancel()
		}
	}
	if err := record.write(a.o.homeDir(), a.rt); err != nil {
		a.refuse(todo, "yolo could not write its record of the services added to this jail: "+err.Error())
		return cancel()
	}
	if a.left() <= 0 {
		a.refuse(todo, fmt.Sprintf("preparing it took longer than %s", additionBudget))
		return cancel()
	}

	done := additionOutcome{channel: channel, delivered: true}
	reply, err := a.request(supervisor.ControlRequest{Op: supervisor.OpCommit, Instance: a.instance,
		Handle: prepared.Handle, Snapshot: a.sessionID}, a.left()+additionGrace)
	switch {
	case err != nil:
		a.refuse(todo, "yolo asked for it and got no answer, so it may still be starting: "+err.Error())
		return refused
	case reply.OK:
		for _, row := range reply.Daemons {
			if before, _ := statusRow(status, row.Name); before.State != supervisor.StateReady {
				done.added = append(done.added, row)
			}
		}
		return done
	case reply.Failure != nil && reply.Failure.Code == supervisor.CodeNotReady:
		done.notReady = true
		if !a.notReady(reply) {
			done.refused = true
			return done
		}
		return done
	default:
		a.refuse(todo, replyError(reply).Error())
		return cancel()
	}
}

// left is what remains of the budget.
func (a *attachAddition) left() time.Duration {
	return additionBudget - a.ctl.now().Sub(a.started)
}

// status asks the supervisor what it runs. An unanswered one is asked again within the budget: an
// attach can arrive while the jail's main boot has not started its supervisor yet.
func (a *attachAddition) status() (supervisor.ControlReply, error) {
	for {
		reply, err := a.request(supervisor.ControlRequest{Op: supervisor.OpStatus}, a.left())
		if err == nil {
			switch {
			case !reply.OK:
				return reply, replyError(reply)
			case reply.Instance != a.instance:
				return reply, errors.New("it answered for another jail instance")
			}
			return reply, nil
		}
		if !errors.Is(err, errNoSupervisor) || a.left() <= additionStatusRetry {
			return reply, err
		}
		a.ctl.sleep(additionStatusRetry)
	}
}

// errNoSupervisor is supervise-control's exit 3: nothing answered on the control socket.
var errNoSupervisor = errors.New("it does not answer")

// request sends one control request, over standard input so that nothing rides argv.
func (a *attachAddition) request(req supervisor.ControlRequest, timeout time.Duration) (supervisor.ControlReply, error) {
	req.Version = supervisor.ControlVersion
	body, err := json.Marshal(req)
	if err != nil {
		return supervisor.ControlReply{}, err
	}
	if timeout <= 0 {
		return supervisor.ControlReply{}, fmt.Errorf("the %s allowed for this ran out", additionBudget)
	}
	argv := append([]string{a.rt, "exec", "-i"}, runtime.DetachKeysArgs(a.rt)...)
	argv = append(argv, a.cname, jailDaemonBinPath, "supervise-control")
	res := a.ctl.exec(argv, body, timeout)
	switch {
	case res.Timeout:
		return supervisor.ControlReply{}, errors.New("it did not answer in time")
	case !res.Ran:
		return supervisor.ControlReply{}, fmt.Errorf("could not run %s exec", a.rt)
	case res.RC == 3:
		return supervisor.ControlReply{}, errNoSupervisor
	}
	var reply supervisor.ControlReply
	if json.Unmarshal([]byte(res.Stdout), &reply) != nil || reply.Version != supervisor.ControlVersion ||
		!reply.OK && reply.Failure == nil {
		why := strings.TrimSpace(res.Stderr)
		if why == "" {
			why = fmt.Sprintf("exit %d", res.RC)
		}
		return supervisor.ControlReply{}, errors.New("it gave no usable answer (" + why + ")")
	}
	return reply, nil
}

func replyError(r supervisor.ControlReply) error {
	if r.Failure.Daemon != "" {
		return errors.New(r.Failure.Daemon + ": " + r.Failure.Message)
	}
	return errors.New(r.Failure.Message)
}

func statusRow(r supervisor.ControlReply, name string) (supervisor.DaemonStatus, bool) {
	i := slices.IndexFunc(r.Daemons, func(d supervisor.DaemonStatus) bool { return d.Name == name })
	if i < 0 {
		return supervisor.DaemonStatus{}, false
	}
	return r.Daemons[i], true
}

// refuse prints why this entry does not start. Everything already running stays as it was.
func (a *attachAddition) refuse(names []string, why string) {
	p := a.o.pr(a.o.Stderr)
	p.printf("[bold red]Refusing to attach: yolo could not add %s to the running jail.[/bold red]",
		richtext.Escape(serviceNames(names)))
	p.printf("  %s", richtext.Escape(why))
	a.remedy(p)
}

func (a *attachAddition) remedy(p printer) {
	p.print("The jail and its other sessions are unchanged. Run the same command again to retry. If it keeps " +
		"failing, close the other sessions and launch again with this profile, which starts the service with the jail.")
}

// notReady reports a commit that did not end ready, each daemon with its log, and whether the
// hatch lets the entry through anyway.
func (a *attachAddition) notReady(reply supervisor.ControlReply) (enter bool) {
	enter = a.o.Getenv(paths.AllowUnreachableServicesEnv) != ""
	p := a.o.pr(a.o.Stderr)
	if enter {
		p.printf("[bold yellow]Attaching although a service this profile needs is not running (%s is set):[/bold yellow]",
			paths.AllowUnreachableServicesEnv)
	} else {
		p.print("[bold red]Refusing to attach: a service this profile needs did not start in the running jail.[/bold red]")
	}
	elapsed := progress.Elapsed(a.ctl.now().Sub(a.started))
	for _, row := range reply.Daemons {
		if row.State == supervisor.StateReady {
			p.printf("  • %s is ready, and stays running", richtext.Escape(row.Name))
			continue
		}
		why := row.Error
		if why == "" {
			why = "it is " + row.State
		}
		p.printf("  • %s, after %s: %s. Its log, inside the jail: %s", richtext.Escape(row.Name), elapsed,
			richtext.Escape(why), richtext.Escape(row.Log))
	}
	if enter {
		p.print("What needs it will fail to connect.")
		return true
	}
	a.remedy(p)
	p.printf("To enter without it, set %s=1.", paths.AllowUnreachableServicesEnv)
	return false
}

// noteAddedDaemons discloses what this attach started, never a token.
func (o *Options) noteAddedDaemons(added []supervisor.DaemonStatus) {
	for _, row := range added {
		at := ""
		if row.Address != "" {
			at = " at " + row.Address
		}
		o.pr(o.Stderr).printf("[dim]Started %s in the running jail%s. It keeps running until the jail stops.[/dim]",
			richtext.Escape(serviceNames([]string{row.Name})), at)
	}
}

// settleAddedAddress makes address where the daemon declared at listen serves, for every
// composition from here on.
func (o *Options) settleAddedAddress(listen, address string) {
	if listen == "" || o.servedAddress(listen) == address {
		return
	}
	moved := maps.Clone(o.served.moved)
	if moved == nil {
		moved = map[string]string{}
	}
	if address == listen {
		delete(moved, listen)
	} else {
		moved[listen] = address
	}
	o.served.moved = moved
}
