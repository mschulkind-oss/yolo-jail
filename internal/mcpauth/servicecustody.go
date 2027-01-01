package mcpauth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/mschulkind-oss/yolo-jail/internal/httpauthproxy"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/procgroup"
)

// MaxClientSecretSize is the maximum allowed size in bytes for a host-only client_secret
// read from client_secret_file or client_secret_command (GS-D2: 8 KiB).
const MaxClientSecretSize = 8 << 10

// clientSecretCommandTimeout bounds host-only client_secret_command execution (GS-D2: 10s).
const clientSecretCommandTimeout = 10 * time.Second

// ServiceNamePattern matches valid [auth_services.<name>] identifiers (GS-D1).
var ServiceNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// ClientSecretSource describes how the host resolves an optional OAuth client_secret (GS-D2).
// File and Command are mutually exclusive; when neither is set, the service is a public client.
type ClientSecretSource struct {
	File    string
	Command []string
}

// ResolveClientSecret resolves the host-only OAuth client_secret without ever exposing raw
// paths, command output, or secret bytes in error messages (GS-D2).
func ResolveClientSecret(ctx context.Context, src ClientSecretSource) (string, error) {
	if src.File != "" && len(src.Command) > 0 {
		return "", errors.New("mcp-auth: client_secret_file and client_secret_command are mutually exclusive")
	}
	if src.File != "" {
		return readFencedClientSecretFile(src.File)
	}
	if len(src.Command) > 0 {
		return runClientSecretCommand(ctx, src.Command)
	}
	return "", nil
}

func readFencedClientSecretFile(rawPath string) (string, error) {
	// Reuse the exact O_NOFOLLOW/UID/0600/<=8KiB fenced-file boundary from httpauthproxy.
	value, err := httpauthproxy.ReadFencedTokenFile(rawPath)
	if err != nil {
		return "", errors.New("mcp-auth: cannot read host client_secret_file (must be a regular 0600 file owned by the host user, <= 8 KiB, with no symlinks or control characters)")
	}
	return value, nil
}

func runClientSecretCommand(ctx context.Context, argv []string) (string, error) {
	if len(argv) == 0 || argv[0] == "" {
		return "", errors.New("mcp-auth: client_secret_command must be a non-empty command")
	}
	for _, arg := range argv {
		if arg == "" || strings.IndexFunc(arg, unicode.IsControl) >= 0 {
			return "", errors.New("mcp-auth: client_secret_command contains an empty or control-character argument")
		}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, stop := procgroup.InterruptContext(ctx) // Ctrl-C ends the command and its children too
	defer stop()
	runCtx, cancel := context.WithTimeout(ctx, clientSecretCommandTimeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, argv[0], argv[1:]...)
	procgroup.Own(cmd, procgroup.PipeDelay) // a timed-out command's children end with it (GOOD-CITIZEN §4.5)
	var stdout bytes.Buffer
	cmd.Stdout = &limitedWriter{w: &stdout, limit: MaxClientSecretSize + 1}
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return "", errors.New("mcp-auth: client_secret_command timed out")
		}
		return "", errors.New("mcp-auth: client_secret_command failed")
	}
	raw := stdout.Bytes()
	if len(raw) > MaxClientSecretSize {
		return "", errors.New("mcp-auth: client_secret_command output exceeds 8 KiB")
	}
	value := strings.TrimSuffix(string(raw), "\r\n")
	value = strings.TrimSuffix(value, "\n")
	if value == "" || strings.IndexFunc(value, unicode.IsControl) >= 0 {
		return "", errors.New("mcp-auth: client_secret_command produced an empty or control-character secret")
	}
	return value, nil
}

type limitedWriter struct {
	w     *bytes.Buffer
	limit int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	rem := l.limit - l.w.Len()
	if rem > 0 {
		if len(p) > rem {
			l.w.Write(p[:rem])
		} else {
			l.w.Write(p)
		}
	}
	return len(p), nil
}

// ServiceRecord is one host-only [auth_services.<name>] credential record in
// ~/.local/share/yolo-jail/service-auth/records.json (GS-D3). client_secret is never stored
// on disk; it is resolved on demand on the host from ClientSecretSource.
type ServiceRecord struct {
	Service       string `json:"service"`
	Generation    uint64 `json:"generation"`
	State         string `json:"state"`
	Issuer        string `json:"issuer,omitempty"`
	TokenEndpoint string `json:"token_endpoint,omitempty"`
	ClientID      string `json:"client_id,omitempty"`
	Resource      string `json:"resource,omitempty"`
	Audience      string `json:"audience,omitempty"`
	AccessToken   string `json:"access_token,omitempty"`
	RefreshToken  string `json:"refresh_token,omitempty"`
	ExpiresAtMS   int64  `json:"expires_at_ms,omitempty"`
	LifetimeMS    int64  `json:"lifetime_ms,omitempty"`
	RefreshedAt   string `json:"refreshed_at,omitempty"`
}

// ServiceCustodyFile is the versioned on-disk representation of the host-only service
// custody store (GS-D3).
type ServiceCustodyFile struct {
	Version int             `json:"version"`
	Records []ServiceRecord `json:"records"`
}

func validateServiceRecord(r ServiceRecord) error {
	if !ServiceNamePattern.MatchString(r.Service) {
		return fmt.Errorf("mcp-auth: invalid service name %q", r.Service)
	}
	if r.Generation == 0 || (r.State != "live" && r.State != "refreshing" && r.State != "dead") {
		return fmt.Errorf("mcp-auth: invalid service record state or generation for %s", r.Service)
	}
	return nil
}

func validateServiceCustodyFile(file ServiceCustodyFile) error {
	if file.Version != storeVersion {
		return fmt.Errorf("mcp-auth: unsupported service custody store version %d", file.Version)
	}
	seen := make(map[string]bool, len(file.Records))
	for _, r := range file.Records {
		if err := validateServiceRecord(r); err != nil {
			return err
		}
		if seen[r.Service] {
			return fmt.Errorf("mcp-auth: duplicate service custody record %q", r.Service)
		}
		seen[r.Service] = true
	}
	return nil
}

// ServiceCustodyStore serializes host-only reads and writes of service-auth/records.json
// using records.lock and 0600 permissions (GS-D3).
type ServiceCustodyStore struct {
	Dir      string
	Filename string
	LockName string
	Wait     time.Duration
}

// NewServiceCustodyStore opens (creating dir at 0700 if needed) the host-only service
// custody store at dir (typically paths.ServiceAuthDir()).
func NewServiceCustodyStore(dir string) (*ServiceCustodyStore, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	root, err := paths.OpenStateDirRoot(dir)
	if err != nil {
		return nil, err
	}
	root.Close()
	return &ServiceCustodyStore{
		Dir:      dir,
		Filename: "records.json",
		LockName: "records.lock",
		Wait:     10 * time.Second,
	}, nil
}

// WithLock executes fn while holding records.lock and atomically persists changes at 0600.
func (s *ServiceCustodyStore) WithLock(fn func(*ServiceCustodyFile) error) error {
	return s.withLock(true, false, fn)
}

// WithReadLock executes fn while holding records.lock without writing.
func (s *ServiceCustodyStore) WithReadLock(fn func(*ServiceCustodyFile) error) error {
	return s.withLock(false, false, fn)
}

// Read returns a consistent snapshot of the service custody store.
func (s *ServiceCustodyStore) Read() (ServiceCustodyFile, error) {
	var snapshot ServiceCustodyFile
	err := s.withLock(false, false, func(file *ServiceCustodyFile) error {
		snapshot = *file
		snapshot.Records = append([]ServiceRecord(nil), file.Records...)
		return nil
	})
	return snapshot, err
}

// Delete removes the record for service under records.lock and atomically persists the
// remaining records at 0600. It reports whether a record was removed; (false, nil) means
// no record existed (GS-D3). Sibling records and client_secret_file / config are untouched.
func (s *ServiceCustodyStore) Delete(service string) (bool, error) {
	if !ServiceNamePattern.MatchString(service) {
		return false, fmt.Errorf("mcp-auth: invalid service name %q", service)
	}
	removed := false
	err := s.WithLock(func(file *ServiceCustodyFile) error {
		kept := file.Records[:0:0]
		for _, r := range file.Records {
			if r.Service == service {
				removed = true
				continue
			}
			kept = append(kept, r)
		}
		if removed {
			file.Records = kept
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	return removed, nil
}

// LockRefresh acquires the per-service refresh lock so concurrent consumers coalesce to a
// single token refresh per window (GS-D3).
func (s *ServiceCustodyStore) LockRefresh(service string) (func() error, error) {
	if s.Wait <= 0 {
		return nil, errors.New("mcp-auth: lock wait must be positive")
	}
	if !ServiceNamePattern.MatchString(service) {
		return nil, fmt.Errorf("mcp-auth: invalid service name %q", service)
	}
	name := strings.TrimSuffix(s.Filename, ".json") + "." + service + ".refresh.lock"
	root, err := paths.OpenStateDirRoot(s.Dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	file, err := paths.OpenLockFileBeneath(root, name)
	if err != nil {
		return nil, err
	}
	lock, err := lockFile(file, s.Wait)
	if err != nil {
		file.Close()
		return nil, err
	}
	return lock.Close, nil
}

func (s *ServiceCustodyStore) withLock(persist, strictRead bool, fn func(*ServiceCustodyFile) error) error {
	if s.Wait <= 0 {
		return errors.New("mcp-auth: lock wait must be positive")
	}
	if !validLeaf(s.Filename) || !validLeaf(s.LockName) {
		return fmt.Errorf("mcp-auth: service custody store and lock names must be single path components")
	}
	root, err := paths.OpenStateDirRoot(s.Dir)
	if err != nil {
		return err
	}
	defer root.Close()
	var lockFileHandle *os.File
	if strictRead {
		lockFileHandle, err = paths.OpenRegularFileBeneath(root, s.LockName)
	} else {
		lockFileHandle, err = paths.OpenLockFileBeneath(root, s.LockName)
	}
	if err != nil {
		return err
	}
	if strictRead {
		info, statErr := lockFileHandle.Stat()
		if statErr != nil || info.Mode().Perm() != 0o600 {
			lockFileHandle.Close()
			return errors.New("mcp-auth: service custody status lock is unavailable or unsafe")
		}
	}
	lock, err := lockFileWithWait(lockFileHandle, s.Wait)
	if err != nil {
		lockFileHandle.Close()
		return err
	}
	defer lock.Close()

	state, err := readServiceCustody(root, s.Filename, strictRead)
	if err != nil {
		return err
	}
	if err := fn(&state); err != nil {
		return err
	}
	if !persist {
		return nil
	}
	return writeServiceCustody(root, s.Filename, state)
}

func readServiceCustody(root *os.Root, filename string, strict bool) (ServiceCustodyFile, error) {
	f, err := paths.OpenRegularFileBeneath(root, filename)
	if errors.Is(err, fs.ErrNotExist) {
		return ServiceCustodyFile{Version: storeVersion, Records: []ServiceRecord{}}, nil
	}
	if err != nil {
		return ServiceCustodyFile{}, err
	}
	if strict {
		info, err := f.Stat()
		if err != nil {
			f.Close()
			return ServiceCustodyFile{}, err
		}
		if info.Mode().Perm() != 0o600 {
			f.Close()
			return ServiceCustodyFile{}, errors.New("mcp-auth: service custody store has unsafe mode")
		}
	} else if err := f.Chmod(0o600); err != nil {
		f.Close()
		return ServiceCustodyFile{}, err
	}
	data, readErr := io.ReadAll(f)
	closeErr := f.Close()
	if readErr != nil {
		return ServiceCustodyFile{}, readErr
	}
	if closeErr != nil {
		return ServiceCustodyFile{}, closeErr
	}
	var file ServiceCustodyFile
	if err := json.Unmarshal(data, &file); err != nil {
		return ServiceCustodyFile{}, fmt.Errorf("mcp-auth: parse service custody store: %w", err)
	}
	if err := validateServiceCustodyFile(file); err != nil {
		return ServiceCustodyFile{}, err
	}
	return file, nil
}

func writeServiceCustody(root *os.Root, filename string, file ServiceCustodyFile) error {
	if err := validateServiceCustodyFile(file); err != nil {
		return err
	}
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	// GS-D3: write-and-rename, so a reader or crash never sees a torn records.json.
	return renameInto(root, filename, data)
}

// ServiceBroker manages host-only token refresh for [auth_services.<name>] registrations
// reusing OnceBroker's refresh schedule, transient backoff, and definitive quarantine (GS-D3).
type ServiceBroker struct {
	Custody *ServiceCustodyStore
	Client  TokenClient
	Now     func() time.Time
	Audit   func(Event)
	Warn    func(string)

	refused map[string]bool
	retry   map[string]retryState
}

func (b *ServiceBroker) now() time.Time {
	if b.Now != nil {
		return b.Now()
	}
	return time.Now()
}

func (b *ServiceBroker) audit(action, service string, generation uint64) {
	if b.Audit != nil {
		b.Audit(Event{Action: action, Server: service, Generation: generation})
	}
}

func (b *ServiceBroker) warn(format string, args ...any) {
	if b.Warn != nil {
		b.Warn(fmt.Sprintf(format, args...))
	}
}

func (b *ServiceBroker) retryReady(service string) bool {
	state, ok := b.retry[service]
	return !ok || !b.now().Before(state.next)
}

func (b *ServiceBroker) backOff(service string) {
	if b.retry == nil {
		b.retry = map[string]retryState{}
	}
	state := b.retry[service]
	idx := state.attempts
	if idx >= len(retryDelays) {
		idx = len(retryDelays) - 1
	}
	b.retry[service] = retryState{attempts: state.attempts + 1, next: b.now().Add(retryDelays[idx])}
}

func (b *ServiceBroker) clearBackoff(service string) {
	delete(b.retry, service)
}

// EnsureFresh returns a current, unexpired access token for service, refreshing on the host
// under LockRefresh if needed. It never returns client_secret or refresh_token.
func (b *ServiceBroker) EnsureFresh(ctx context.Context, service string, secretSrc ClientSecretSource) (string, error) {
	if b.Custody == nil {
		return "", errors.New("mcp-auth: service custody store is not configured")
	}
	if !ServiceNamePattern.MatchString(service) {
		return "", fmt.Errorf("mcp-auth: invalid service name %q", service)
	}
	unlock, err := b.Custody.LockRefresh(service)
	if err != nil {
		return "", err
	}
	defer func() { _ = unlock() }()

	snap, err := b.Custody.Read()
	if err != nil {
		return "", err
	}
	rec, found := findServiceRecord(snap.Records, service)
	if !found {
		return "", fmt.Errorf("mcp-auth: service %q is not signed in; run `yolo auth login %s` on the host", service, service)
	}
	nowMS := b.now().UnixMilli()
	marginMS := refreshMargin(rec.LifetimeMS).Milliseconds()
	if rec.State == "live" && rec.AccessToken != "" && rec.ExpiresAtMS > nowMS+marginMS {
		return rec.AccessToken, nil
	}
	unexpiredAccess := ""
	if rec.State == "live" && rec.AccessToken != "" && rec.ExpiresAtMS > nowMS {
		unexpiredAccess = rec.AccessToken
	}

	if rec.RefreshToken == "" || rec.TokenEndpoint == "" || rec.State == "dead" {
		if unexpiredAccess != "" {
			return unexpiredAccess, nil
		}
		return "", fmt.Errorf("mcp-auth: service %q requires re-authentication; run `yolo auth login %s` on the host", service, service)
	}
	if b.refused[tokenHash(rec.RefreshToken)] {
		if unexpiredAccess != "" {
			return unexpiredAccess, nil
		}
		return "", fmt.Errorf("mcp-auth: service %q refresh token was rejected; run `yolo auth login %s` on the host", service, service)
	}
	if !b.retryReady(service) {
		if unexpiredAccess != "" {
			return unexpiredAccess, nil
		}
		return "", fmt.Errorf("mcp-auth: service %q refresh is in backoff; check `yolo auth status %s`", service, service)
	}

	secret, err := ResolveClientSecret(ctx, secretSrc)
	if err != nil {
		b.warn("service %s: host client_secret resolution failed; check `yolo auth status %s`", service, service)
		if unexpiredAccess != "" {
			return unexpiredAccess, nil
		}
		return "", fmt.Errorf("mcp-auth: service %q failed to resolve host client_secret; check `yolo auth status %s`: %w", service, service, err)
	}

	tokens, err := b.Client.RefreshWithParams(ctx, Discovery{
		Issuer:        rec.Issuer,
		TokenEndpoint: rec.TokenEndpoint,
	}, RefreshParams{
		ClientID:     rec.ClientID,
		ClientSecret: secret,
		RefreshToken: rec.RefreshToken,
		Resource:     rec.Resource,
		Audience:     rec.Audience,
	})
	if err != nil {
		var rerr *RefreshError
		if errors.As(err, &rerr) && rerr.Definitive {
			if b.refused == nil {
				b.refused = map[string]bool{}
			}
			b.refused[tokenHash(rec.RefreshToken)] = true
			_ = b.Custody.WithLock(func(file *ServiceCustodyFile) error {
				for i := range file.Records {
					if file.Records[i].Service == service {
						file.Records[i].State = "dead"
						file.Records[i].Generation++
					}
				}
				return nil
			})
			b.audit("service_refresh_definitive_failure", service, rec.Generation+1)
			return "", fmt.Errorf("mcp-auth: service %q refresh rejected (%s); run `yolo auth login %s` on the host", service, rerr.Code, service)
		}
		b.backOff(service)
		b.warn("service %s: transient refresh failure; retrying with backoff", service)
		if unexpiredAccess != "" {
			return unexpiredAccess, nil
		}
		return "", fmt.Errorf("mcp-auth: service %q refresh failed transiently; check `yolo auth status %s`", service, service)
	}

	b.clearBackoff(service)
	lifetime := time.Duration(tokens.ExpiresIn) * time.Second
	if lifetime <= 0 {
		lifetime = defaultLifetime
	}
	newExpiresAt := b.now().Add(lifetime).UnixMilli()
	newRefresh := rec.RefreshToken
	if tokens.RefreshToken != "" {
		newRefresh = tokens.RefreshToken
	}
	var newGen uint64
	if err := b.Custody.WithLock(func(file *ServiceCustodyFile) error {
		for i := range file.Records {
			if file.Records[i].Service == service {
				file.Records[i].AccessToken = tokens.AccessToken
				file.Records[i].RefreshToken = newRefresh
				file.Records[i].ExpiresAtMS = newExpiresAt
				file.Records[i].LifetimeMS = lifetime.Milliseconds()
				file.Records[i].RefreshedAt = b.now().UTC().Format(time.RFC3339)
				file.Records[i].State = "live"
				file.Records[i].Generation++
				newGen = file.Records[i].Generation
				return nil
			}
		}
		return fmt.Errorf("mcp-auth: service %q record disappeared during refresh", service)
	}); err != nil {
		return "", err
	}
	b.audit("service_refreshed", service, newGen)
	return tokens.AccessToken, nil
}

func findServiceRecord(records []ServiceRecord, service string) (ServiceRecord, bool) {
	for _, r := range records {
		if r.Service == service {
			return r, true
		}
	}
	return ServiceRecord{}, false
}
