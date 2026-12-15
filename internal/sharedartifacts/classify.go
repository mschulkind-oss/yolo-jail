package sharedartifacts

import (
	"fmt"
	"net/url"
	"strings"
)

// TrustClass classifies an artifact or catalog source per OQ-SDA2 and SDA-D2.
type TrustClass string

const (
	// TrustPublic represents an open-network HTTP(S) catalog or digest-pinned
	// artifact fetched with zero host credentials (zero-approval).
	TrustPublic TrustClass = "public"

	// TrustPrivate represents a source requiring host credentials, local host
	// files, or authenticated endpoints (gated via yolo request / yolo allow).
	TrustPrivate TrustClass = "private"
)

// ArtifactSource describes the origin and credential posture of an artifact.
type ArtifactSource struct {
	URL           string            `json:"url"`
	SHA256        string            `json:"sha256"`
	RequiresAuth  bool              `json:"requires_auth,omitempty"`
	CredentialRef string            `json:"credential_ref,omitempty"`
	Headers       map[string]string `json:"headers,omitempty"`
}

// CatalogSource describes the origin and credential posture of an artifact catalog.
type CatalogSource struct {
	Name          string            `json:"name"`
	URL           string            `json:"url"`
	RequiresAuth  bool              `json:"requires_auth,omitempty"`
	CredentialRef string            `json:"credential_ref,omitempty"`
	Headers       map[string]string `json:"headers,omitempty"`
}

// ClassificationResult reports whether a source is public (zero-approval) or
// private (requires yolo request / yolo allow).
type ClassificationResult struct {
	Class         TrustClass `json:"class"`
	NeedsApproval bool       `json:"needs_approval"`
	Reason        string     `json:"reason"`
}

// ValidateDigest checks that digest is a 64-character lowercase hex SHA-256 string.
func ValidateDigest(digest string) error {
	if len(digest) != 64 {
		return fmt.Errorf("invalid sha256 digest %q: expected 64 hex characters, got %d", digest, len(digest))
	}
	for i := 0; i < len(digest); i++ {
		c := digest[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return fmt.Errorf("invalid sha256 digest %q: non-lowercase-hex character %q at index %d", digest, c, i)
		}
	}
	return nil
}

// ClassifyArtifact determines whether an artifact source is public (zero-approval)
// or private (requires yolo request / yolo allow) per OQ-SDA2 and SDA-D2.
func ClassifyArtifact(src ArtifactSource) (ClassificationResult, error) {
	rawURL := strings.TrimSpace(src.URL)
	if rawURL == "" {
		return ClassificationResult{}, fmt.Errorf("artifact URL is required")
	}

	u, err := url.Parse(rawURL)
	if err != nil {
		return ClassificationResult{}, fmt.Errorf("invalid artifact URL %q: %w", src.URL, err)
	}

	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return ClassificationResult{
			Class:         TrustPrivate,
			NeedsApproval: true,
			Reason:        fmt.Sprintf("non-HTTP(S) scheme %q requires explicit host approval (yolo request / yolo allow)", scheme),
		}, nil
	}
	if u.Host == "" {
		return ClassificationResult{}, fmt.Errorf("artifact URL %q must include a host", src.URL)
	}

	if reason := privateCredentialReason(u, src.RequiresAuth, src.CredentialRef, src.Headers); reason != "" {
		return ClassificationResult{
			Class:         TrustPrivate,
			NeedsApproval: true,
			Reason:        reason,
		}, nil
	}

	// OQ-SDA2: public artifacts must be digest-pinned.
	if err := ValidateDigest(strings.TrimSpace(src.SHA256)); err != nil {
		return ClassificationResult{}, fmt.Errorf("public artifact must be digest-pinned: %w", err)
	}

	return ClassificationResult{
		Class:         TrustPublic,
		NeedsApproval: false,
		Reason:        "public digest-pinned HTTP(S) artifact with zero host credentials",
	}, nil
}

// ClassifyCatalog determines whether a catalog source is public (zero-approval)
// or private (requires yolo request / yolo allow) per OQ-SDA2 and SDA-D2.
func ClassifyCatalog(src CatalogSource) (ClassificationResult, error) {
	rawURL := strings.TrimSpace(src.URL)
	if rawURL == "" {
		return ClassificationResult{}, fmt.Errorf("catalog URL is required")
	}

	u, err := url.Parse(rawURL)
	if err != nil {
		return ClassificationResult{}, fmt.Errorf("invalid catalog URL %q: %w", src.URL, err)
	}

	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return ClassificationResult{
			Class:         TrustPrivate,
			NeedsApproval: true,
			Reason:        fmt.Sprintf("non-HTTP(S) catalog scheme %q requires explicit host approval (yolo request / yolo allow)", scheme),
		}, nil
	}
	if u.Host == "" {
		return ClassificationResult{}, fmt.Errorf("catalog URL %q must include a host", src.URL)
	}

	if reason := privateCredentialReason(u, src.RequiresAuth, src.CredentialRef, src.Headers); reason != "" {
		return ClassificationResult{
			Class:         TrustPrivate,
			NeedsApproval: true,
			Reason:        reason,
		}, nil
	}

	return ClassificationResult{
		Class:         TrustPublic,
		NeedsApproval: false,
		Reason:        "public HTTP(S) catalog with zero host credentials",
	}, nil
}

func privateCredentialReason(u *url.URL, requiresAuth bool, credRef string, headers map[string]string) string {
	if u.User != nil {
		return "URL embeds userinfo credentials; requires yolo request / yolo allow"
	}
	if requiresAuth {
		return "source requires authentication; requires yolo request / yolo allow"
	}
	if strings.TrimSpace(credRef) != "" {
		return fmt.Sprintf("source references host credential %q; requires yolo request / yolo allow", credRef)
	}
	if len(headers) > 0 {
		return "source supplies custom request headers; requires yolo request / yolo allow"
	}
	return ""
}

// CatalogEntry represents a declared artifact reference and its digest.
type CatalogEntry struct {
	Ref    string `json:"ref"`
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	Format string `json:"format,omitempty"`
}

// ValidateCatalogEntries deduplicates matching references and fails closed on
// conflicting SHA-256 digests before any network call (SDA-D8).
func ValidateCatalogEntries(entries []CatalogEntry) ([]CatalogEntry, error) {
	if len(entries) == 0 {
		return nil, nil
	}
	seen := make(map[string]CatalogEntry, len(entries))
	out := make([]CatalogEntry, 0, len(entries))
	for _, e := range entries {
		if err := ValidateDigest(e.SHA256); err != nil {
			return nil, fmt.Errorf("entry %q: %w", e.Ref, err)
		}
		key := strings.TrimSpace(e.Ref)
		if key == "" {
			key = strings.TrimSpace(e.URL)
		}
		if prev, ok := seen[key]; ok {
			if prev.SHA256 != e.SHA256 {
				return nil, fmt.Errorf("conflicting sha256 digests for %q: %s vs %s", key, prev.SHA256, e.SHA256)
			}
			continue
		}
		seen[key] = e
		out = append(out, e)
	}
	return out, nil
}
