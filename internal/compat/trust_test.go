package compat

import (
	"strings"
	"testing"
)

func TestParseSafehouseBool(t *testing.T) {
	tests := []struct {
		input   string
		wantVal bool
		wantOk  bool
	}{
		{"1", true, true},
		{"true", true, true},
		{"TRUE", true, true},
		{"  TrUe  ", true, true},
		{"yes", true, true},
		{"YES", true, true},
		{"on", true, true},
		{"ON", true, true},

		{"0", false, true},
		{"false", false, true},
		{"FALSE", false, true},
		{"  FaLsE  ", false, true},
		{"no", false, true},
		{"NO", false, true},
		{"off", false, true},
		{"OFF", false, true},
		{"", false, true},
		{"   ", false, true},

		{"maybe", false, false},
		{"2", false, false},
		{"none", false, false},
		{"enabled", false, false},
	}

	for _, tc := range tests {
		val, ok := ParseSafehouseBool(tc.input)
		if ok != tc.wantOk || val != tc.wantVal {
			t.Errorf("ParseSafehouseBool(%q) = (%v, %v), want (%v, %v)", tc.input, val, ok, tc.wantVal, tc.wantOk)
		}
	}
}

func TestResolveSafehouseTrust(t *testing.T) {
	const testWorkdir = "/workspace/myproject"

	fakeStoredTrust := func(trustedPaths ...string) func(string) (bool, error) {
		set := make(map[string]bool)
		for _, p := range trustedPaths {
			set[p] = true
		}
		return func(p string) (bool, error) {
			return set[p], nil
		}
	}

	fakeEnv := func(kvs map[string]string) func(string) (string, bool) {
		return func(key string) (string, bool) {
			v, ok := kvs[key]
			return v, ok
		}
	}

	t.Run("default untrusted when nothing set", func(t *testing.T) {
		res, err := ResolveSafehouseTrust(testWorkdir, SafehouseTrustFlags{}, nil, fakeStoredTrust())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Trusted || res.Source != "default-untrusted" {
			t.Errorf("got %+v, want untrusted from default-untrusted", res)
		}
	})

	t.Run("stored trust applies when no CLI or env decision", func(t *testing.T) {
		res, err := ResolveSafehouseTrust(testWorkdir, SafehouseTrustFlags{}, nil, fakeStoredTrust(testWorkdir))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !res.Trusted || res.Source != "trusted-workdirs" {
			t.Errorf("got %+v, want trusted from trusted-workdirs", res)
		}
	})

	t.Run("conflict refusal: always=true and trust=false", func(t *testing.T) {
		flags := SafehouseTrustFlags{
			HasAlwaysTrustWorkdirConfig: true,
			RawAlwaysTrustWorkdirConfig: "true",
			HasTrustWorkdirConfig:       true,
			RawTrustWorkdirConfig:       "false",
		}
		_, err := ResolveSafehouseTrust(testWorkdir, flags, nil, fakeStoredTrust(testWorkdir))
		if err == nil {
			t.Fatalf("expected conflict refusal, got nil")
		}
		refusal, ok := err.(*RefusalError)
		if !ok || !strings.Contains(refusal.Message, "conflicting flags") {
			t.Errorf("expected conflict RefusalError, got %v", err)
		}
	})

	t.Run("always=true and trust=true succeeds", func(t *testing.T) {
		flags := SafehouseTrustFlags{
			HasAlwaysTrustWorkdirConfig: true,
			RawAlwaysTrustWorkdirConfig: "true",
			HasTrustWorkdirConfig:       true,
			RawTrustWorkdirConfig:       "true",
		}
		res, err := ResolveSafehouseTrust(testWorkdir, flags, nil, fakeStoredTrust())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !res.Trusted || res.Source != "cli-always" {
			t.Errorf("got %+v, want trusted from cli-always", res)
		}
	})

	t.Run("always=false ignores stored trust without writing file", func(t *testing.T) {
		flags := SafehouseTrustFlags{
			HasAlwaysTrustWorkdirConfig: true,
			RawAlwaysTrustWorkdirConfig: "false",
		}
		res, err := ResolveSafehouseTrust(testWorkdir, flags, nil, fakeStoredTrust(testWorkdir))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Trusted {
			t.Errorf("expected untrusted because always=false ignores stored trust, got %+v", res)
		}
		if !res.IgnoredStored {
			t.Errorf("expected IgnoredStored=true, got %+v", res)
		}
		if !res.UnmirroredPersistence {
			t.Errorf("expected UnmirroredPersistence=true, got %+v", res)
		}
	})

	t.Run("always=false then trust=true wins", func(t *testing.T) {
		flags := SafehouseTrustFlags{
			HasAlwaysTrustWorkdirConfig: true,
			RawAlwaysTrustWorkdirConfig: "false",
			HasTrustWorkdirConfig:       true,
			RawTrustWorkdirConfig:       "true",
		}
		res, err := ResolveSafehouseTrust(testWorkdir, flags, nil, fakeStoredTrust(testWorkdir))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !res.Trusted || res.Source != "cli-trust" {
			t.Errorf("got %+v, want trusted from cli-trust", res)
		}
		if !res.IgnoredStored {
			t.Errorf("expected IgnoredStored=true, got %+v", res)
		}
	})

	t.Run("explicit trust=false beats stored trust", func(t *testing.T) {
		flags := SafehouseTrustFlags{
			HasTrustWorkdirConfig: true,
			RawTrustWorkdirConfig: "false",
		}
		res, err := ResolveSafehouseTrust(testWorkdir, flags, nil, fakeStoredTrust(testWorkdir))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Trusted || res.Source != "cli-trust" {
			t.Errorf("got %+v, want untrusted from cli-trust", res)
		}
	})

	t.Run("empty value after equals is false and beats stored trust", func(t *testing.T) {
		flags := SafehouseTrustFlags{
			HasTrustWorkdirConfig: true,
			RawTrustWorkdirConfig: "",
		}
		res, err := ResolveSafehouseTrust(testWorkdir, flags, nil, fakeStoredTrust(testWorkdir))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Trusted || res.Source != "cli-trust" {
			t.Errorf("got %+v, want untrusted from cli-trust", res)
		}
	})

	t.Run("invalid CLI boolean refuses", func(t *testing.T) {
		flags := SafehouseTrustFlags{
			HasTrustWorkdirConfig: true,
			RawTrustWorkdirConfig: "invalid-bool",
		}
		_, err := ResolveSafehouseTrust(testWorkdir, flags, nil, fakeStoredTrust())
		if err == nil {
			t.Fatalf("expected refusal for invalid CLI boolean, got nil")
		}
		refusal, ok := err.(*RefusalError)
		if !ok || !strings.Contains(refusal.Message, "invalid boolean value") {
			t.Errorf("expected RefusalError, got %v", err)
		}
	})

	t.Run("effective invalid SAFEHOUSE_TRUST_WORKDIR_CONFIG refuses", func(t *testing.T) {
		env := fakeEnv(map[string]string{"SAFEHOUSE_TRUST_WORKDIR_CONFIG": "not-a-bool"})
		_, err := ResolveSafehouseTrust(testWorkdir, SafehouseTrustFlags{}, env, fakeStoredTrust(testWorkdir))
		if err == nil {
			t.Fatalf("expected refusal for invalid SAFEHOUSE_TRUST_WORKDIR_CONFIG, got nil")
		}
		refusal, ok := err.(*RefusalError)
		if !ok || !strings.Contains(refusal.Message, "invalid SAFEHOUSE_TRUST_WORKDIR_CONFIG value") {
			t.Errorf("expected RefusalError, got %v", err)
		}
	})

	t.Run("CLI bypasses invalid SAFEHOUSE_TRUST_WORKDIR_CONFIG", func(t *testing.T) {
		env := fakeEnv(map[string]string{"SAFEHOUSE_TRUST_WORKDIR_CONFIG": "not-a-bool"})
		flags := SafehouseTrustFlags{
			HasTrustWorkdirConfig: true,
			RawTrustWorkdirConfig: "true",
		}
		res, err := ResolveSafehouseTrust(testWorkdir, flags, env, fakeStoredTrust())
		if err != nil {
			t.Fatalf("unexpected error: CLI should bypass env: %v", err)
		}
		if !res.Trusted || res.Source != "cli-trust" {
			t.Errorf("got %+v, want trusted from cli-trust", res)
		}
	})

	t.Run("always=true bypasses invalid SAFEHOUSE_TRUST_WORKDIR_CONFIG", func(t *testing.T) {
		env := fakeEnv(map[string]string{"SAFEHOUSE_TRUST_WORKDIR_CONFIG": "not-a-bool"})
		flags := SafehouseTrustFlags{
			HasAlwaysTrustWorkdirConfig: true,
			RawAlwaysTrustWorkdirConfig: "true",
		}
		res, err := ResolveSafehouseTrust(testWorkdir, flags, env, fakeStoredTrust())
		if err != nil {
			t.Fatalf("unexpected error: CLI should bypass env: %v", err)
		}
		if !res.Trusted || res.Source != "cli-always" {
			t.Errorf("got %+v, want trusted from cli-always", res)
		}
	})

	t.Run("valid SAFEHOUSE_TRUST_WORKDIR_CONFIG false beats stored trust", func(t *testing.T) {
		env := fakeEnv(map[string]string{"SAFEHOUSE_TRUST_WORKDIR_CONFIG": "0"})
		res, err := ResolveSafehouseTrust(testWorkdir, SafehouseTrustFlags{}, env, fakeStoredTrust(testWorkdir))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Trusted || res.Source != "env" {
			t.Errorf("got %+v, want untrusted from env", res)
		}
	})

	t.Run("valid SAFEHOUSE_TRUST_WORKDIR_CONFIG true trusts", func(t *testing.T) {
		env := fakeEnv(map[string]string{"SAFEHOUSE_TRUST_WORKDIR_CONFIG": "yes"})
		res, err := ResolveSafehouseTrust(testWorkdir, SafehouseTrustFlags{}, env, fakeStoredTrust())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !res.Trusted || res.Source != "env" {
			t.Errorf("got %+v, want trusted from env", res)
		}
	})
}
