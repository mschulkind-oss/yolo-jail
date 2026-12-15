package sharedartifacts

import (
	"strings"
	"testing"
)

const (
	validDigestA = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	validDigestB = "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
)

func TestClassifyArtifactPublicVsPrivate(t *testing.T) {
	t.Run("public https digest-pinned zero credentials", func(t *testing.T) {
		res, err := ClassifyArtifact(ArtifactSource{
			URL:    "https://dl.example.com/android/sysimg-34.tar.gz",
			SHA256: validDigestA,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Class != TrustPublic || res.NeedsApproval {
			t.Fatalf("got %+v, want public with NeedsApproval=false", res)
		}
	})

	t.Run("public http without sha256 fails closed", func(t *testing.T) {
		_, err := ClassifyArtifact(ArtifactSource{
			URL: "https://dl.example.com/model.bin",
		})
		if err == nil || !strings.Contains(err.Error(), "digest-pinned") {
			t.Fatalf("expected digest-pinned error, got %v", err)
		}
	})

	privateCases := []struct {
		name string
		src  ArtifactSource
	}{
		{
			name: "file scheme",
			src:  ArtifactSource{URL: "file:///srv/datasets/private.tar.gz", SHA256: validDigestA},
		},
		{
			name: "s3 scheme",
			src:  ArtifactSource{URL: "s3://corp-bucket/weights.bin", SHA256: validDigestA},
		},
		{
			name: "embedded userinfo",
			src:  ArtifactSource{URL: "https://user:secret@dl.example.com/a.tar.gz", SHA256: validDigestA},
		},
		{
			name: "requires_auth flag",
			src:  ArtifactSource{URL: "https://dl.example.com/a.tar.gz", SHA256: validDigestA, RequiresAuth: true},
		},
		{
			name: "credential_ref",
			src:  ArtifactSource{URL: "https://dl.example.com/a.tar.gz", SHA256: validDigestA, CredentialRef: "github-token"},
		},
		{
			name: "custom headers",
			src:  ArtifactSource{URL: "https://dl.example.com/a.tar.gz", SHA256: validDigestA, Headers: map[string]string{"Authorization": "Bearer x"}},
		},
	}

	for _, tc := range privateCases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := ClassifyArtifact(tc.src)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if res.Class != TrustPrivate || !res.NeedsApproval {
				t.Fatalf("got %+v, want private with NeedsApproval=true", res)
			}
		})
	}
}

func TestClassifyCatalog(t *testing.T) {
	pub, err := ClassifyCatalog(CatalogSource{
		Name: "android",
		URL:  "https://catalogs.example.com/android.toml",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if pub.Class != TrustPublic || pub.NeedsApproval {
		t.Fatalf("got %+v, want public zero-approval", pub)
	}

	priv, err := ClassifyCatalog(CatalogSource{
		Name:          "internal",
		URL:           "https://catalogs.corp.internal/index.toml",
		CredentialRef: "corp-netrc",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if priv.Class != TrustPrivate || !priv.NeedsApproval {
		t.Fatalf("got %+v, want private NeedsApproval=true", priv)
	}
}

func TestValidateCatalogEntries(t *testing.T) {
	// Empty list is a valid no-op (SDA-D8).
	out, err := ValidateCatalogEntries(nil)
	if err != nil || len(out) != 0 {
		t.Fatalf("empty catalog entries: got (%v, %v)", out, err)
	}

	// Duplicate with matching digest collapses.
	deduped, err := ValidateCatalogEntries([]CatalogEntry{
		{Ref: "android/sysimg@34", URL: "https://example.com/a.tar.gz", SHA256: validDigestA},
		{Ref: "android/sysimg@34", URL: "https://mirror.example.com/a.tar.gz", SHA256: validDigestA},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(deduped) != 1 {
		t.Fatalf("expected 1 deduplicated entry, got %d", len(deduped))
	}

	// Duplicate with conflicting digest fails closed before any network call.
	_, err = ValidateCatalogEntries([]CatalogEntry{
		{Ref: "android/sysimg@34", URL: "https://example.com/a.tar.gz", SHA256: validDigestA},
		{Ref: "android/sysimg@34", URL: "https://example.com/b.tar.gz", SHA256: validDigestB},
	})
	if err == nil || !strings.Contains(err.Error(), "conflicting sha256") {
		t.Fatalf("expected conflicting sha256 error, got %v", err)
	}
}
