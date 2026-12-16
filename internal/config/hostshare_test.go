package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExplainHostShareMode(t *testing.T) {
	boolPtr := func(b bool) *bool { return &b }

	cases := []struct {
		name       string
		userTOML   string
		pack, bin  string
		packFlag   *bool
		wantMode   HostShareMode
		wantSource HostShareSource
	}{
		{
			name:       "default under host_management none is shared without shim",
			userTOML:   "",
			pack:       "claude",
			bin:        "claude",
			wantMode:   HostShareWithoutShim,
			wantSource: HostShareSourceDefault,
		},
		{
			name:       "default under host_management own is shared with shim",
			userTOML:   "host_management = \"own\"\n",
			pack:       "claude",
			bin:        "claude",
			wantMode:   HostShareWithShim,
			wantSource: HostShareSourceDefault,
		},
		{
			name:       "manifest host_wrapper=false under own yields shared without shim",
			userTOML:   "host_management = \"own\"\n",
			pack:       "flapboard",
			bin:        "flapboard",
			packFlag:   boolPtr(false),
			wantMode:   HostShareWithoutShim,
			wantSource: HostShareSourceManifest,
		},
		{
			name:       "user map host_wrappers.claude=false under own yields shared without shim",
			userTOML:   "host_management = \"own\"\n[host_wrappers]\nclaude = false\n",
			pack:       "claude",
			bin:        "claude",
			wantMode:   HostShareWithoutShim,
			wantSource: HostShareSourceUserMap,
		},
		{
			name:       "user map overrides manifest host_wrapper=false to shared with shim",
			userTOML:   "host_management = \"own\"\n[host_wrappers]\nflapboard = true\n",
			pack:       "flapboard",
			bin:        "flapboard",
			packFlag:   boolPtr(false),
			wantMode:   HostShareWithShim,
			wantSource: HostShareSourceUserMap,
		},
		{
			name:       "user map host_floor=false and host_wrappers=false yields not shared",
			userTOML:   "host_floor = false\nhost_wrappers = false\n",
			pack:       "claude",
			bin:        "claude",
			wantMode:   HostShareNone,
			wantSource: HostShareSourceUserMap,
		},
		{
			name:       "user map host_floor.claude=false and host_wrapper=false yields not shared",
			userTOML:   "host_management = \"own\"\n[host_floor]\nclaude = false\n",
			pack:       "claude",
			bin:        "claude",
			packFlag:   boolPtr(false),
			wantMode:   HostShareNone,
			wantSource: HostShareSourceUserMap,
		},
		{
			name:       "user map host_wrappers bin override",
			userTOML:   "host_management = \"own\"\n[host_wrappers]\n\"*\" = true\nhelper = false\n",
			pack:       "tools",
			bin:        "helper",
			wantMode:   HostShareWithoutShim,
			wantSource: HostShareSourceUserMap,
		},
		{
			name:       "explicit manifest host_wrapper=true under own",
			userTOML:   "host_management = \"own\"\n",
			pack:       "tools",
			bin:        "helper",
			packFlag:   boolPtr(true),
			wantMode:   HostShareWithShim,
			wantSource: HostShareSourceManifest,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			cfgDir := filepath.Join(home, ".config", "yolo-jail")
			if err := os.MkdirAll(cfgDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if tc.userTOML != "" {
				if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte(tc.userTOML), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			got := ExplainHostShareMode(tc.pack, tc.bin, tc.packFlag)
			if got.Mode != tc.wantMode || got.Source != tc.wantSource {
				t.Fatalf("ExplainHostShareMode(%q, %q) = %+v, want Mode=%q Source=%q",
					tc.pack, tc.bin, got, tc.wantMode, tc.wantSource)
			}
			if got.Detail == "" {
				t.Errorf("ExplainHostShareMode(%q, %q) returned empty Detail", tc.pack, tc.bin)
			}
		})
	}
}
