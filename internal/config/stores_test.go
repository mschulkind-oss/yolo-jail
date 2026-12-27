package config

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func TestParseByteSizeAcceptsIECSIAndIntegerBytes(t *testing.T) {
	cases := map[string]int64{
		"10 GiB":     10 << 30,
		"10GiB":      10 << 30,
		"5 MiB":      5 << 20,
		"2 TiB":      2 << 40,
		"500 MB":     500_000_000,
		"3 GB":       3_000_000_000,
		"1073741824": 1 << 30,
		"42 B":       42,
	}
	for raw, want := range cases {
		got, err := ParseByteSize(raw)
		if err != nil {
			t.Errorf("ParseByteSize(%q) error = %v, want %d", raw, err, want)
			continue
		}
		if got != want {
			t.Errorf("ParseByteSize(%q) = %d, want %d", raw, got, want)
		}
	}
}

func TestParseByteSizeRefusesZeroNegativeAndUnparseable(t *testing.T) {
	for _, raw := range []string{"0", "0 GiB", "-1 GiB", "-5", "bogus", "", "10 furlongs", "1.5 GiB", "99999999 TiB"} {
		_, err := ParseByteSize(raw)
		if err == nil {
			t.Errorf("ParseByteSize(%q) accepted an invalid size", raw)
			continue
		}
		if !strings.Contains(err.Error(), "yolo config set") || !strings.Contains(err.Error(), "--user") {
			t.Errorf("ParseByteSize(%q) error %q does not name yolo config set --user", raw, err)
		}
	}
}

func TestLoadStoresConfigReadsUserScopeOnly(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_VERSION", "")
	write(t, filepath.Join(home, ".config", "yolo-jail", paths.UserConfigTOMLName), `
[stores]
headroom_floor = "10 GiB"

[stores.budgets]
"alias.pants-lmdb-store" = "10 GiB"
"cache.uv" = "5 GiB"
`)
	// A workspace value must never reach the loader: it is refused at validation, and it is not read here.
	ws := t.TempDir()
	write(t, filepath.Join(ws, WorkspaceConfigName), `{"stores":{"headroom_floor":"1 GiB"}}`)

	got, err := LoadStoresConfig()
	if err != nil {
		t.Fatalf("LoadStoresConfig() error = %v", err)
	}
	if !got.HeadroomFloorSet || got.HeadroomFloor != 10<<30 {
		t.Fatalf("HeadroomFloor = %d (set=%v), want 10 GiB set", got.HeadroomFloor, got.HeadroomFloorSet)
	}
	if got.Budgets["alias.pants-lmdb-store"] != 10<<30 || got.Budgets["cache.uv"] != 5<<30 {
		t.Fatalf("Budgets = %v, want the two user-scope budgets", got.Budgets)
	}
}

func TestLoadStoresConfigAbsentIsZeroValue(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_VERSION", "")
	got, err := LoadStoresConfig()
	if err != nil {
		t.Fatalf("LoadStoresConfig() error = %v", err)
	}
	if got.HeadroomFloorSet || len(got.Budgets) != 0 {
		t.Fatalf("absent [stores] = %+v, want the zero value (floor unset, no budgets)", got)
	}
}

func TestLoadStoresConfigIsInertInsideAJail(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	write(t, filepath.Join(home, ".config", "yolo-jail", paths.UserConfigTOMLName), `
[stores]
headroom_floor = "10 GiB"
`)
	t.Setenv("YOLO_VERSION", "1.2.3")
	got, err := LoadStoresConfig()
	if err != nil {
		t.Fatalf("LoadStoresConfig() inside a jail error = %v", err)
	}
	if got.HeadroomFloorSet || len(got.Budgets) != 0 {
		t.Fatalf("LoadStoresConfig() inside a jail = %+v, want inert zero value", got)
	}
}

func TestLoadStoresConfigRefusesABadUserValue(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_VERSION", "")
	write(t, filepath.Join(home, ".config", "yolo-jail", paths.UserConfigTOMLName), `
[stores]
headroom_floor = "0"
`)
	if _, err := LoadStoresConfig(); err == nil {
		t.Fatal("LoadStoresConfig() accepted headroom_floor = 0")
	}
}

// TOML integers reach storesValue unchanged: the schema admits them (SchemaTypeMixed), and
// a bare byte count is the same size as its quoted form.
func TestLoadStoresConfigAcceptsIntegerByteCountsInTOML(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_VERSION", "")
	write(t, filepath.Join(home, ".config", "yolo-jail", paths.UserConfigTOMLName), `
[stores]
headroom_floor = 1073741824

[stores.budgets]
"cache.uv" = 5368709120
`)
	got, err := LoadStoresConfig()
	if err != nil {
		t.Fatalf("LoadStoresConfig() error = %v, want integer byte counts accepted", err)
	}
	if !got.HeadroomFloorSet || got.HeadroomFloor != 1<<30 {
		t.Fatalf("HeadroomFloor = %d (set=%v), want 1 GiB set", got.HeadroomFloor, got.HeadroomFloorSet)
	}
	if got.Budgets["cache.uv"] != 5<<30 {
		t.Fatalf("Budgets = %v, want cache.uv = 5 GiB", got.Budgets)
	}
}

// A TOML integer 0 is refused with the positive-size message that names the setting verb,
// not a type error.
func TestLoadStoresConfigRefusesIntegerZeroInTOMLWithSizeMessage(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_VERSION", "")
	write(t, filepath.Join(home, ".config", "yolo-jail", paths.UserConfigTOMLName), `
[stores]
headroom_floor = 0
`)
	_, err := LoadStoresConfig()
	if err == nil {
		t.Fatal("LoadStoresConfig() accepted headroom_floor = 0")
	}
	if !strings.Contains(err.Error(), "greater than zero") || !strings.Contains(err.Error(), "yolo config set") || !strings.Contains(err.Error(), "--user") {
		t.Fatalf("error = %v, want the positive-size message naming yolo config set --user", err)
	}
}

// The TOML schema check (validateReadableTOML) runs on the user file before storesValue,
// so an integer size must pass it through the real config loader, not only the resolver.
func TestLoadConfigAcceptsIntegerStoresSizesInUserTOML(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_VERSION", "")
	write(t, filepath.Join(home, ".config", "yolo-jail", paths.UserConfigTOMLName), "[stores]\nheadroom_floor = 1073741824\n\n[stores.budgets]\n\"cache.uv\" = 5368709120\n")
	if _, err := LoadConfig(t.TempDir(), true, func(string) {}); err != nil {
		t.Fatalf("LoadConfig() error = %v, want integer byte counts accepted in user TOML", err)
	}
}

func TestLoadConfigRefusesIntegerZeroStoresSizeInUserTOML(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_VERSION", "")
	write(t, filepath.Join(home, ".config", "yolo-jail", paths.UserConfigTOMLName), "[stores]\nheadroom_floor = 0\n")
	ws := t.TempDir()
	cfg, err := LoadConfig(ws, true, func(string) {})
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}
	errs, _ := ValidateConfig(cfg, ws, nil)
	joined := strings.Join(errs, "\n")
	if !strings.Contains(joined, "greater than zero") || !strings.Contains(joined, "--user") {
		t.Fatalf("ValidateConfig() errors = %q, want the positive-size refusal naming --user (and not a type error)", joined)
	}
	if strings.Contains(joined, "expected a string") {
		t.Fatalf("ValidateConfig() reported a type error for an integer size: %q", joined)
	}
}
