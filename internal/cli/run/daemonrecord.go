package run

// daemonrecord.go is the CANONICAL DAEMON RECORD (docs/design/attach-daemon-activation.md §4.2):
// for one running jail, the caller token and served address of every daemon an attach has added to
// it. The shared channel file carries both too, but each entry rewrites that file; this one only
// grows, so a daemon nobody selects now keeps the identity the next entry that selects it needs.
//
// The host is its only writer, under the workspace launch lock. It sits in the per-agent env
// directory beside the entry snapshots, so the jail's known-gone cleanup removes it with them
// (clearAgentEnvFiles). On Apple Container that directory is in the jail's own home, so it is read
// as data in the channel's restricted grammar, refusing links, and never sourced.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// daemonRecordFile is the record's name in the per-agent env directory. No agent's file can take
// it: those end in .sh or start with the agent's name and a dot (writeAgentEnvFiles).
const daemonRecordFile = ".added-daemons"

// recordedDaemon is one added daemon's settled identity. Token is "" for one that demands none.
type recordedDaemon struct {
	Name    string `json:"name"`
	Listen  string `json:"listen,omitempty"`
	Address string `json:"address,omitempty"`
	Token   string `json:"-"`
}

// daemonRecord is the record of the jail instance names, by daemon name.
type daemonRecord struct {
	instance string
	daemons  map[string]recordedDaemon
}

// daemonRecordPath is the record's path beneath wsState on rt.
func daemonRecordPath(rt string) string {
	if rt == "container" { // parity: HonoredBy — Apple Container's agent files are written in the home it binds, at their in-jail path (deliverChannel), and so is the record
		return filepath.Join(entrypoint.AgentEnvDirRel, daemonRecordFile)
	}
	return filepath.Join(agentEnvStateDir, daemonRecordFile)
}

// readDaemonRecord is the record of the jail instance. One that is absent, or that another jail
// left, is an empty record: it says nothing about this jail. One that names this jail and does not
// parse is an error, since adding to it would lose identities running daemons hold.
func readDaemonRecord(wsState, rt, instance string) (daemonRecord, error) {
	rec := daemonRecord{instance: instance, daemons: map[string]recordedDaemon{}}
	data, err := readRegularFileIn(wsState, daemonRecordPath(rt))
	if errors.Is(err, fs.ErrNotExist) {
		return rec, nil
	}
	if err != nil {
		return rec, err
	}
	values := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		if k, v, def, ok := entrypoint.ParseExportLine(line); ok && !def {
			values[k] = v
		}
	}
	if values[paths.LaunchIDEnv] != instance {
		return rec, nil
	}
	var list []recordedDaemon
	if err := json.Unmarshal([]byte(values[paths.JailDaemonAdditionsEnv]), &list); err != nil {
		return rec, fmt.Errorf("%s is damaged: %w", filepath.Join(wsState, daemonRecordPath(rt)), err)
	}
	tokens := entrypoint.ParseScopedCallerTokens(data)
	for _, d := range list {
		_, repeated := rec.daemons[d.Name]
		if d.Name == "" || repeated || (d.Listen == "") != (d.Address == "") ||
			d.Listen != "" && (loopholedecl.ListenAddressProblem(d.Listen) != "" ||
				loopholedecl.ListenAddressProblem(d.Address) != "") {
			return rec, fmt.Errorf("%s is damaged at daemon %q", filepath.Join(wsState, daemonRecordPath(rt)), d.Name)
		}
		if v := paths.ServiceCallerTokenEnv(d.Name); v != "" {
			d.Token = tokens[v]
		}
		rec.daemons[d.Name] = d
	}
	return rec, nil
}

// errRecordedIdentity is an addition whose settled identity is not the recorded one.
type errRecordedIdentity struct{ name string }

func (e errRecordedIdentity) Error() string {
	return "the " + e.name + " service was already added to this jail with another address or token"
}

// add puts each of ds in the record. One already there must be the same: an identity a running
// client may hold never changes.
func (r *daemonRecord) add(ds []recordedDaemon) error {
	for _, d := range ds {
		if old, ok := r.daemons[d.Name]; ok && old != d {
			return errRecordedIdentity{d.Name}
		}
	}
	for _, d := range ds {
		r.daemons[d.Name] = d
	}
	return nil
}

// write replaces the record's file whole, by rename, and reads it back.
func (r daemonRecord) write(wsState, rt string) error {
	list := make([]recordedDaemon, 0, len(r.daemons))
	for _, d := range r.daemons {
		list = append(list, d)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	data, err := json.Marshal(list)
	if err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("# yolo's record of the daemons added to this running jail. yolo writes it; nothing sources it.\n")
	b.WriteString(exportPlain(paths.LaunchIDEnv, r.instance))
	b.WriteString(exportPlain(paths.JailDaemonAdditionsEnv, string(data)))
	b.WriteString(entrypoint.EntryChannelSectionHeader + "\n")
	for _, d := range list {
		if d.Token != "" {
			b.WriteString(entrypoint.ScopedCallerTokenRecord(paths.ServiceCallerTokenEnv(d.Name), d.Token))
		}
	}
	root, err := openStateRoot(wsState)
	if err != nil {
		return err
	}
	defer root.Close()
	final := daemonRecordPath(rt)
	if err := agentEnvDirBeneath(root, filepath.Dir(final)); err != nil {
		return err
	}
	tmp := final + ".tmp"
	if err := writeBeneath(root, tmp, agentEnvFileMode, agentEnvFileMode, writeBytes([]byte(b.String()))); err != nil {
		return err
	}
	if err := root.Rename(tmp, final); err != nil {
		_ = root.Remove(tmp)
		return err
	}
	back, err := readDaemonRecord(wsState, rt, r.instance)
	if err != nil {
		return err
	}
	for name, d := range r.daemons {
		if back.daemons[name] != d {
			return fmt.Errorf("%s did not read back as written", filepath.Join(wsState, final))
		}
	}
	return nil
}

// tokens is the recorded caller tokens, by variable.
func (r daemonRecord) tokens() map[string]string {
	out := map[string]string{}
	for name, d := range r.daemons {
		if d.Token != "" {
			out[paths.ServiceCallerTokenEnv(name)] = d.Token
		}
	}
	return out
}
