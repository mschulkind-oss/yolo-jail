package mcpauth

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

const (
	keychainSecurityPath = "/usr/bin/security"
	keychainReadTimeout  = 2 * time.Minute
	keychainStdinCap     = 4032
)

// KeychainSourceStore adapts Claude Code's macOS login-Keychain item as a SourceAdapter.
// It reads and writes through /usr/bin/security while taking Claude's proper-lockfile
// directory lock (<Dir>/<LockDir>) around every read-modify-write.
type KeychainSourceStore struct {
	// Dir is the absolute host directory holding LockDir, opened refusing a link.
	Dir     string
	LockDir string
	Service string
	Account string
	// Stale is proper-lockfile's own `stale`: a lock directory older than this is abandoned.
	Stale time.Duration
	// Wait bounds how long a write waits for the agent's lock before giving up unwritten.
	Wait        time.Duration
	EntriesAt   []string
	Now         func() time.Time
	Sleep       func(time.Duration)
	RunSecurity func(ctx context.Context, args []string, stdin io.Reader) (stdout []byte, exitCode int, err error)

	mu             sync.Mutex
	unavailable    bool
	unavailableErr error
}

func (k *KeychainSourceStore) SourceID() string {
	return "keychain:" + k.Service + "/" + k.Account
}

func (k *KeychainSourceStore) DisplayPath() string {
	return fmt.Sprintf("Claude Code in your login keychain (%s)", k.Service)
}

func (k *KeychainSourceStore) Snapshot() SourceSnapshot {
	snap, _ := k.readSnapshot()
	return snap
}

func (k *KeychainSourceStore) Read() (map[string]json.RawMessage, bool, error) {
	snapshot := k.Snapshot()
	return snapshot.Entries, snapshot.State == SourceParsed, snapshot.Err
}

func (k *KeychainSourceStore) Update(mutate func(entries map[string]json.RawMessage) (bool, error)) error {
	k.mu.Lock()
	if k.unavailable {
		err := k.unavailableErr
		k.mu.Unlock()
		return err
	}
	k.mu.Unlock()

	if !validLeaf(k.LockDir) {
		return fmt.Errorf("%w: mcp-auth: source lock name must be a single path component", fs.ErrInvalid)
	}
	root, err := paths.OpenStateDirRoot(k.Dir)
	if err != nil {
		return err
	}
	defer root.Close()
	release, err := k.lockStore().lock(root)
	if err != nil {
		return err
	}
	defer release()

	snap, doc := k.readSnapshot()
	if snap.State != SourceParsed {
		if snap.Err != nil {
			return snap.Err
		}
		return fmt.Errorf("mcp-auth: keychain source is %s", snap.State)
	}
	changed, err := mutate(snap.Entries)
	if err != nil || !changed {
		return err
	}
	encoded, err := marshalRawObject(snap.Entries)
	if err != nil {
		return err
	}
	if err := setRawAtPath(doc, k.EntriesAt, encoded); err != nil {
		return err
	}
	data, err := marshalRawObject(doc)
	if err != nil {
		return err
	}
	return k.writeData(data)
}

func (k *KeychainSourceStore) lockStore() SourceStore {
	return SourceStore{
		Dir:     k.Dir,
		LockDir: k.LockDir,
		Stale:   k.Stale,
		Wait:    k.Wait,
		Now:     k.Now,
		Sleep:   k.Sleep,
	}
}

func (k *KeychainSourceStore) latchUnavailable(err error) {
	k.mu.Lock()
	k.unavailable = true
	k.unavailableErr = err
	k.mu.Unlock()
}

func (k *KeychainSourceStore) runSecurity(ctx context.Context, args []string, stdin io.Reader) ([]byte, int, error) {
	if k.RunSecurity != nil {
		return k.RunSecurity(ctx, args, stdin)
	}
	return keychainSecurityRunner(ctx, args, stdin)
}

// keychainSecurityRunner is the security command runner used when a KeychainSourceStore leaves
// RunSecurity nil. Tests stand in for /usr/bin/security through SetKeychainSecurityRunnerForTest,
// so no test ever invokes the real binary.
var keychainSecurityRunner = defaultRunKeychainSecurity

// SetKeychainSecurityRunnerForTest overrides the runner used by KeychainSourceStore instances
// whose RunSecurity is nil and returns a restore function.
func SetKeychainSecurityRunnerForTest(fn func(ctx context.Context, args []string, stdin io.Reader) ([]byte, int, error)) func() {
	prev := keychainSecurityRunner
	keychainSecurityRunner = fn
	return func() { keychainSecurityRunner = prev }
}

func defaultRunKeychainSecurity(ctx context.Context, args []string, stdin io.Reader) ([]byte, int, error) {
	cmd := exec.CommandContext(ctx, keychainSecurityPath, args...)
	var out bytes.Buffer
	cmd.Stdin = stdin
	cmd.Stdout = &out
	cmd.Stderr = io.Discard
	err := cmd.Run()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return out.Bytes(), exit.ExitCode(), err
		}
		return nil, 0, err
	}
	return out.Bytes(), 0, nil
}

func (k *KeychainSourceStore) readSnapshot() (SourceSnapshot, map[string]json.RawMessage) {
	k.mu.Lock()
	if k.unavailable {
		err := k.unavailableErr
		k.mu.Unlock()
		return SourceSnapshot{State: SourceUnavailable, Err: err}, nil
	}
	k.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), keychainReadTimeout)
	defer cancel()
	stdout, exitCode, err := k.runSecurity(ctx, []string{"find-generic-password", "-a", k.Account, "-s", k.Service, "-w"}, nil)
	if ctx.Err() != nil {
		uerr := errors.New("mcp-auth: timed out waiting for the keychain")
		k.latchUnavailable(uerr)
		return SourceSnapshot{State: SourceUnavailable, Err: uerr}, nil
	}
	if exitCode == 44 {
		return SourceSnapshot{State: SourceAbsent, Err: errors.New("mcp-auth: keychain item not found")}, nil
	}
	if err != nil || exitCode != 0 {
		var uerr error
		if exitCode != 0 {
			uerr = keychainSecurityExitError(exitCode)
		} else {
			uerr = fmt.Errorf("mcp-auth: could not run %s: %w", keychainSecurityPath, err)
		}
		k.latchUnavailable(uerr)
		return SourceSnapshot{State: SourceUnavailable, Err: uerr}, nil
	}

	entries, doc, perr := parseSourceDocument(bytes.TrimRight(stdout, "\r\n"), k.EntriesAt)
	if perr != nil {
		return SourceSnapshot{State: SourceMalformed, Err: perr}, nil
	}
	return SourceSnapshot{State: SourceParsed, Entries: entries}, doc
}

func (k *KeychainSourceStore) writeData(data []byte) error {
	hexPayload := hex.EncodeToString(data)
	cmdLine := shquote.Join([]string{"add-generic-password", "-U", "-a", k.Account, "-s", k.Service, "-X", hexPayload}) + "\n"

	ctx, cancel := context.WithTimeout(context.Background(), keychainReadTimeout)
	defer cancel()

	var (
		exitCode int
		err      error
	)
	if len(cmdLine) <= keychainStdinCap {
		_, exitCode, err = k.runSecurity(ctx, []string{"-i"}, strings.NewReader(cmdLine))
	} else {
		_, exitCode, err = k.runSecurity(ctx, []string{"add-generic-password", "-U", "-a", k.Account, "-s", k.Service, "-X", hexPayload}, nil)
	}
	if ctx.Err() != nil {
		return errors.New("mcp-auth: timed out writing to the keychain")
	}
	if exitCode != 0 {
		return keychainSecurityExitError(exitCode)
	}
	if err != nil {
		return fmt.Errorf("mcp-auth: could not run %s: %w", keychainSecurityPath, err)
	}
	return nil
}

func keychainSecurityExitError(code int) error {
	switch code {
	case 36: // errSecInteractionNotAllowed, -25308
		return errors.New("macOS refused to let `security` show its keychain access dialog to this process")
	case 51: // errSecAuthFailed, -25293
		return errors.New("the keychain refused the request")
	case 128: // userCanceledErr, -128
		return errors.New("the request was declined")
	}
	return fmt.Errorf("security exited %d", code)
}
