package mcpauth

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/mcpsignin"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// WithheldAuthService records an mcp_servers.<server> entry whose auth_service binding
// was withheld from this launch because the workspace lacks a grant (GS-D4 §6).
type WithheldAuthService struct {
	Server  string `json:"server"`
	Service string `json:"service"`
}

// Share is an immutable, host-produced instruction for one launch's selected replicas.
// It carries keys and declarations, never OAuth credentials or agent-written paths.
type Share struct {
	Version   int    `json:"version"`
	Jail      string `json:"jail"`
	Workspace string `json:"workspace"`
	// Home is the launch's workspace home relative to <workspace>/.yolo (paths.HomeStateRel):
	// "setups/<setup>/home", or "" for the legacy "home" (docs/reference/named-setups.md#state-per-setup). Each
	// replica's Root[0] "home" names this directory.
	Home      string    `json:"home,omitempty"`
	WrittenAt time.Time `json:"written_at"`
	Replicas  []Replica `json:"replicas"`
	// Once lists the user's `sign_in = "once"` servers, and Sources the machine-wide agent
	// stores their sign-ins are adopted from and written back to (MA-D17).
	Once                 []OnceServer          `json:"once,omitempty"`
	WithheldAuthServices []WithheldAuthService `json:"withheld_auth_services,omitempty"`
	// WithheldMCPServers names each sign_in = "once" server (no auth_service) this launch withheld
	// because the workspace has no mcp_servers grant (GS-D5).
	WithheldMCPServers []string          `json:"withheld_mcp_servers,omitempty"`
	Sources            []Source          `json:"sources,omitempty"`
	SignIn             *mcpsignin.Launch `json:"sign_in,omitempty"`
}

// KeychainSource identifies a macOS Keychain generic-password item holding an agent's store.
type KeychainSource struct {
	Service string `json:"service"`
	Account string `json:"account"`
}

// Source is a selected pack's sign-in store in an explicit host-owned directory.
// Logical pack provenance, declared Lua adapter and store paths are independent.
type Source struct {
	Pack string `json:"pack"`
	// Adapter is the selected program's exact Lua mcp_auth registration. Pack
	// remains logical provenance/a map key, never a filesystem component.
	// Its absence retains the old leaf-only descriptor behavior.
	Adapter    string           `json:"adapter,omitempty"`
	DeriveFile string           `json:"derive_file"`
	Dir        string           `json:"dir"`
	Store      string           `json:"store"`
	LockDir    string           `json:"lock_dir"`
	Keychain   *KeychainSource  `json:"keychain,omitempty"`
	Decl       packdecl.MCPAuth `json:"decl"`
}

func (s Source) AdapterName() string {
	if s.Adapter != "" {
		return s.Adapter
	}
	if validLeaf(s.Pack) {
		return s.Pack
	}
	return ""
}

func (s Source) Validate() error {
	logical := s.Pack != "" && !filepath.IsAbs(s.Pack) && !strings.ContainsAny(s.Pack, "\x00\r\n")
	for _, part := range strings.Split(s.Pack, "/") {
		logical = logical && validLeaf(part)
	}
	storeValid := validLeaf(s.Store)
	if s.Keychain != nil {
		storeValid = s.Store == "" &&
			s.Keychain.Service != "" && s.Keychain.Account != "" &&
			!strings.ContainsAny(s.Keychain.Service, "\x00\r\n") &&
			!strings.ContainsAny(s.Keychain.Account, "\x00\r\n")
	}
	if !logical || !validLeaf(s.AdapterName()) ||
		!filepath.IsAbs(s.DeriveFile) || filepath.Base(s.DeriveFile) != "derive.lua" ||
		!filepath.IsAbs(s.Dir) || filepath.Clean(s.Dir) != s.Dir || !storeValid || !validLeaf(s.LockDir) ||
		s.Decl.Format != "json" || s.Decl.Lock == nil || s.Decl.Lock.Protocol != "proper-lockfile" || s.Decl.Lock.StaleSeconds <= 0 ||
		s.Decl.Fields.AccessToken == "" || s.Decl.Fields.RefreshToken == "" {
		return errors.New("a pack's MCP sign-in setting is not supported, so the sign-in is not shared. This is a bug in the pack: report it to the pack's author")
	}
	return nil
}

// SourceStore is the source's store with the lock wait the broker uses.
func (s Source) SourceStore(wait time.Duration) SourceAdapter {
	stale := time.Duration(s.Decl.Lock.StaleSeconds) * time.Second
	if s.Keychain != nil {
		return &KeychainSourceStore{
			Dir:       s.Dir,
			LockDir:   s.LockDir,
			Service:   s.Keychain.Service,
			Account:   s.Keychain.Account,
			Stale:     stale,
			Wait:      wait,
			EntriesAt: append([]string(nil), s.Decl.EntriesAt...),
		}
	}
	return SourceStore{Dir: s.Dir, File: s.Store, LockDir: s.LockDir, Stale: stale,
		Wait: wait, EntriesAt: append([]string(nil), s.Decl.EntriesAt...)}
}

// HomeRel is the share's workspace home relative to <workspace>/.yolo: Home, or the legacy
// "home" when the share names none.
func (s Share) HomeRel() string {
	if s.Home == "" {
		return "home"
	}
	return s.Home
}

type ReplicaRoot struct {
	Dir string `json:"dir"`
}

type Replica struct {
	Pack       string               `json:"pack"`
	DeriveFile string               `json:"derive_file"`
	Root       []string             `json:"workspace_state_subdirs,omitempty"`
	RootDir    *ReplicaRoot         `json:"root,omitempty"`
	Store      string               `json:"store"`
	Lock       packdecl.MCPAuthLock `json:"lock"`
	Decl       packdecl.MCPAuth     `json:"decl"`
	Shared     []SharedEntry        `json:"shared"`
}

type SharedEntry struct {
	Name     string `json:"name"`
	Identity string `json:"identity"`
	URL      string `json:"url"`
	Key      string `json:"key"`
	ClientID string `json:"client_id,omitempty"`
}

func (s Share) Validate() error {
	if s.Version != 1 || s.Jail == "" || filepath.Base(s.Jail) != s.Jail || !filepath.IsAbs(s.Workspace) || s.WrittenAt.IsZero() {
		return errors.New("yolo could not use the shared MCP sign-in data for this launch, so the sign-in is not shared. Only a yolo bug causes this: launch again, and if it repeats, report it with the output of yolo --version")
	}
	if s.Home != "" {
		if rel, ok := paths.HomeStateRel(s.Workspace, filepath.Join(paths.WorkspaceStateDir(s.Workspace), s.Home)); !ok || rel != s.Home {
			return errors.New("yolo could not use the shared MCP sign-in data for this launch, so the sign-in is not shared. Only a yolo bug causes this: launch again, and if it repeats, report it with the output of yolo --version")
		}
	}
	for _, r := range s.Replicas {
		if r.Pack == "" || filepath.Base(r.Pack) != r.Pack || r.Pack == "." || r.Pack == ".." || !filepath.IsAbs(r.DeriveFile) || filepath.Base(r.DeriveFile) != "derive.lua" || r.Decl.Format != "json" || r.Lock.Protocol != "flock" || r.Store == "" || r.Decl.Lock == nil || *r.Decl.Lock != r.Lock {
			return errors.New("a pack's MCP sign-in setting is not supported, so the sign-in is not shared. This is a bug in the pack: report it to the pack's author")
		}
		if r.RootDir != nil {
			if len(r.Root) != 0 || r.RootDir.Dir == "" || !filepath.IsAbs(r.RootDir.Dir) || filepath.Clean(r.RootDir.Dir) != r.RootDir.Dir {
				return errors.New("a pack's MCP sign-in setting names an unsafe path, so the sign-in is not shared. This is a bug in the pack: report it to the pack's author")
			}
		} else {
			if len(r.Root) != 2 || r.Root[0] != "home" {
				return errors.New("a pack's MCP sign-in setting is not supported, so the sign-in is not shared. This is a bug in the pack: report it to the pack's author")
			}
			if filepath.Base(r.Root[1]) != r.Root[1] {
				return errors.New("a pack's MCP sign-in setting names an unsafe path, so the sign-in is not shared. This is a bug in the pack: report it to the pack's author")
			}
		}
		for _, part := range append(append([]string(nil), r.Root...), r.Store, r.Lock.Path) {
			if part == "" || filepath.IsAbs(part) || filepath.Clean(part) != part || strings.HasPrefix(part, "../") || part == ".." {
				return errors.New("a pack's MCP sign-in setting names an unsafe path, so the sign-in is not shared. This is a bug in the pack: report it to the pack's author")
			}
		}
		for _, entry := range r.Shared {
			if entry.Name == "" || entry.URL == "" || entry.Key == "" || !validDigest(entry.Identity) {
				return errors.New("yolo could not use the shared MCP sign-in data for this launch, so the sign-in is not shared. Only a yolo bug causes this: launch again, and if it repeats, report it with the output of yolo --version")
			}
		}
	}
	if s.SignIn != nil && s.SignIn.Version != mcpsignin.LaunchVersion {
		return errors.New("yolo and the jail disagree on the MCP sign-in format, so the sign-in is not shared. Restart the jail so its tools match the host's yolo")
	}
	for _, server := range s.Once {
		if server.Transport != "" && server.Transport != "http" && server.Transport != "sse" || strings.ContainsAny(server.ExpectedClientID, "\x00\r\n") {
			return errors.New("yolo could not read the MCP server settings for the shared sign-in, so it is not shared. Check your MCP servers with yolo config check, then start a new jail")
		}
		if server.Name == "" || server.URL == "" || !validDigest(server.Identity) {
			return errors.New("yolo could not use the shared MCP sign-in data for this launch, so the sign-in is not shared. Only a yolo bug causes this: launch again, and if it repeats, report it with the output of yolo --version")
		}
	}
	for _, source := range s.Sources {
		if err := source.Validate(); err != nil {
			return err
		}
	}
	return nil
}

func (r Replica) Servers() []SharedServer {
	servers := make([]SharedServer, 0, len(r.Shared))
	for _, entry := range r.Shared {
		servers = append(servers, SharedServer{Server: entry.Name, Identity: entry.Identity, URL: entry.URL, Key: entry.Key,
			AccessTokenPath: r.Decl.Fields.AccessToken, RefreshTokenPath: r.Decl.Fields.RefreshToken,
			ExpiresAtPath: r.Decl.Fields.ExpiresAt.Path, ExpiresAtUnit: r.Decl.Fields.ExpiresAt.Unit, ClientIDPath: r.Decl.Fields.ClientID, ClientID: entry.ClientID})
	}
	return servers
}

func DecodeShare(data []byte) (Share, error) {
	var s Share
	if err := json.Unmarshal(data, &s); err != nil {
		return Share{}, fmt.Errorf("mcp-auth: parse private launch share: %w", err)
	}
	if err := s.Validate(); err != nil {
		return Share{}, err
	}
	return s, nil
}
