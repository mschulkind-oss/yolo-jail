package model

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"
)

// digestFields is the canonical form a request view is hashed over (browser-trust-boundary.md
// §6, step 4): the raw RequestView fields and the source's authority, never the masked or
// escaped display fields, so the server's revalidation from "yolo approve --json" computes the
// same digest the page was shown.
type digestFields struct {
	State         string    `json:"state"`
	Source        string    `json:"source"`
	Authority     string    `json:"authority"`
	Workspace     string    `json:"workspace"`
	Jail          string    `json:"jail"`
	Set           string    `json:"set"`
	Argv          []string  `json:"argv"`
	Repo          string    `json:"repo"`
	CommandDigest string    `json:"command_digest"`
	StdinDigest   string    `json:"stdin_digest"`
	NeedsApproval []string  `json:"needs_approval"`
	Expires       time.Time `json:"expires"`
}

// ViewDigest is the deterministic digest of one request as the server saw it, with the source's
// authority (from StateView.Sources). Two views with equal digests authorize the same thing.
func ViewDigest(r RequestView, authority string) string {
	f := digestFields{
		State: r.State, Source: r.Source, Authority: authority, Workspace: r.Workspace, Jail: r.Jail,
		Set: r.Set, Argv: append([]string{}, r.Argv...), Repo: r.Repo, CommandDigest: r.CommandDigest,
		StdinDigest: r.StdinDigest, NeedsApproval: append([]string{}, r.NeedsApproval...),
		Expires: r.Expires.UTC(),
	}
	b, _ := json.Marshal(f) // a struct of strings, slices and a time never fails to marshal
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
