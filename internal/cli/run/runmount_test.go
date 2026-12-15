package run

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/prune"
)

func TestScratchMountArgs(t *testing.T) {
	const cname, id = "yolo-ws-abcd1234", "0123456789abcdef"
	vol := ScratchMountArgs("volume", cname, id)
	wantVol := []string{
		"-v", "yolo-ws-abcd1234.scratch.0123456789abcdef.tmp:/tmp",
		"-v", "yolo-ws-abcd1234.scratch.0123456789abcdef.var-tmp:/var/tmp",
		"-v", "yolo-ws-abcd1234.scratch.0123456789abcdef.var-lib-containers:/var/lib/containers",
		"-v", "yolo-ws-abcd1234.scratch.0123456789abcdef.var-cache-containers:/var/cache/containers",
		"--tmpfs", "/run", "--tmpfs", "/dev/shm:size=2g",
	}
	if !reflect.DeepEqual(vol, wantVol) {
		t.Errorf("volume args = %v", vol)
	}
	tmp := ScratchMountArgs("tmpfs", cname, id)
	wantTmp := []string{
		"--tmpfs", "/tmp:exec,mode=1777", "--tmpfs", "/var/tmp:exec,mode=1777",
		"--tmpfs", "/var/lib/containers", "--tmpfs", "/var/cache/containers",
		"--tmpfs", "/run", "--tmpfs", "/dev/shm:size=2g",
	}
	if !reflect.DeepEqual(tmp, wantTmp) {
		t.Errorf("tmpfs args = %v", tmp)
	}
	// Unknown mode falls back to volume.
	if !reflect.DeepEqual(ScratchMountArgs("garbage", cname, id), wantVol) {
		t.Error("unknown mode should fall back to volume")
	}
	if !reflect.DeepEqual(ScratchMountArgs("", cname, id), wantVol) {
		t.Error("empty mode should fall back to volume")
	}
}

// NO SCRATCH MOUNT IS ANONYMOUS. An anonymous `-v /tmp` under `podman run --rm` is
// deleted by the attached client before it exits, one unlinkat per file, with the
// terminal held: the 32 s quit this whole change exists for. A podman `-v` with a single
// path is the anonymous form, so every -v value must carry a source.
func TestScratchMountsAreNeverAnonymous(t *testing.T) {
	for _, mode := range []string{"volume", "", "garbage"} {
		args := ScratchMountArgs(mode, "yolo-ws-abcd1234", "0123456789abcdef")
		for i := 0; i < len(args); i++ {
			if args[i] != "-v" {
				continue
			}
			if !strings.Contains(args[i+1], ":") {
				t.Errorf("mode %q mounts an ANONYMOUS volume %q; --rm would delete it in the client", mode, args[i+1])
			}
		}
	}
}

// The remover is handed ScratchVolumeNames, the argv mounts ScratchMountArgs: the two
// must name the same four volumes, each one the reaper recognises, or a launch leaves
// a volume nothing ever deletes.
func TestScratchVolumeNamesAreWhatTheArgvMounts(t *testing.T) {
	const cname, id = "yolo-ws-abcd1234", "0123456789abcdef"
	names := ScratchVolumeNames("volume", cname, id)
	args := ScratchMountArgs("volume", cname, id)
	var mounted []string
	for i := 0; i < len(args); i++ {
		if args[i] == "-v" {
			mounted = append(mounted, strings.SplitN(args[i+1], ":", 2)[0])
		}
	}
	if !reflect.DeepEqual(names, mounted) {
		t.Fatalf("remover would get %v, argv mounts %v", names, mounted)
	}
	for _, n := range names {
		if c, gotID, _, ok := prune.ParseScratchVolumeName(n); !ok || c != cname || gotID != id {
			t.Errorf("%q is not a scratch volume the reaper recognises as %s's", n, cname)
		}
	}
	if got := ScratchVolumeNames("tmpfs", cname, id); len(got) != 0 {
		t.Errorf("tmpfs mode mounts no volumes, yet would remove %v", got)
	}
	if got := ScratchVolumeNames("garbage", cname, id); !reflect.DeepEqual(got, names) {
		t.Errorf("an unknown mode falls back to volumes in the argv, so the removal must too; got %v", got)
	}
}

// A fresh id per launch, and one the reaper's parse accepts.
func TestScratchLaunchIDIsFreshAndParseable(t *testing.T) {
	a, b := newScratchLaunchID(), newScratchLaunchID()
	if a == b {
		t.Fatalf("two launches got the same scratch id %q; the second would be handed the first's volumes", a)
	}
	if _, _, _, ok := prune.ParseScratchVolumeName(prune.ScratchVolumeName("yolo-x-12345678", a, "tmp")); !ok {
		t.Errorf("id %q does not parse as a scratch volume id", a)
	}
}

func TestBindMountTargets(t *testing.T) {
	dir := t.TempDir()
	mi := filepath.Join(dir, "mountinfo")
	// A couple of realistic mountinfo lines; field 5 (index 4) is the mount point.
	content := "36 35 98:0 /mnt1 /a/mount/point rw,noatime shared:1 - ext4 /dev/x rw\n" +
		"37 35 98:0 /mnt2 /b/other rw - ext4 /dev/y rw\n" +
		// The kernel's escapes: a mount point with a space in it is the path with the space.
		"38 35 98:0 /mnt3 /home/agent/My\\040Stuff/x.json ro - ext4 /dev/z rw\n" +
		"short line\n"
	must(t, os.WriteFile(mi, []byte(content), 0o644))
	targets := bindMountTargetsFrom(mi)
	if _, ok := targets["/a/mount/point"]; !ok {
		t.Error("/a/mount/point should be a target")
	}
	if _, ok := targets["/b/other"]; !ok {
		t.Error("/b/other should be a target")
	}
	if _, ok := targets["/home/agent/My Stuff/x.json"]; !ok {
		t.Errorf("/home/agent/My Stuff/x.json, spelled My\\040Stuff in the table, should be a target: %v", targets)
	}
	if len(targets) != 3 {
		t.Errorf("targets = %v, want 3", targets)
	}
	// Missing file -> empty.
	if len(bindMountTargetsFrom(filepath.Join(dir, "nope"))) != 0 {
		t.Error("missing mountinfo should yield empty set")
	}
}

func TestIsBindMountpoint(t *testing.T) {
	targets := map[string]struct{}{"/a/file": {}}
	if !IsBindMountpoint("/a/file", targets) {
		t.Error("/a/file should be detected")
	}
	if IsBindMountpoint("/other", targets) {
		t.Error("/other should not be detected")
	}
}

func TestROFileMountArgDirect(t *testing.T) {
	// Not a bind mountpoint -> direct mount, no copy.
	args := ROFileMountArg("/host/cfg.json", "/home/agent/cfg.json", "/ws", "cfg.json", map[string]struct{}{}, nil)
	want := []string{"-v", "/host/cfg.json:/home/agent/cfg.json:ro"}
	if !reflect.DeepEqual(args, want) {
		t.Errorf("direct = %v", args)
	}
}

func TestROFileMountArgDeref(t *testing.T) {
	ws := t.TempDir()
	host := filepath.Join(t.TempDir(), "cfg.json")
	must(t, os.WriteFile(host, []byte("data"), 0o644))
	// host is a "bind mountpoint" -> copy to ws/rel, mount that.
	targets := map[string]struct{}{host: {}}
	args := ROFileMountArg(host, "/home/agent/cfg.json", ws, "sub/cfg.json", targets, nil)
	deref := filepath.Join(ws, "sub", "cfg.json")
	want := []string{"-v", deref + ":/home/agent/cfg.json:ro"}
	if !reflect.DeepEqual(args, want) {
		t.Errorf("deref = %v, want %v", args, want)
	}
	if data, _ := os.ReadFile(deref); string(data) != "data" {
		t.Errorf("deref content = %q", data)
	}
	// Copy failure -> fall back to direct mount.
	failCopy := func(_, _, _ string) error { return os.ErrPermission }
	args = ROFileMountArg(host, "/c", ws, "sub2/cfg.json", targets, failCopy)
	if !reflect.DeepEqual(args, []string{"-v", host + ":/c:ro"}) {
		t.Errorf("copy-fail fallback = %v", args)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestResolveEphemeralStorage(t *testing.T) {
	const (
		lowRAM  uint64 = 16 << 30
		edgeRAM uint64 = 64 << 30
		highRAM uint64 = 128 << 30
	)
	cases := []struct {
		name    string
		mode    string
		isMacOS bool
		ram     uint64
		want    string
	}{
		{"unset high-RAM Linux", "", false, highRAM, "tmpfs"},
		{"unset exact-threshold Linux", "", false, edgeRAM, "tmpfs"},
		{"auto high-RAM Linux", "auto", false, highRAM, "tmpfs"},
		{"unset low-RAM Linux falls back to volume", "", false, lowRAM, "volume"},
		{"auto low-RAM Linux falls back to volume", "auto", false, lowRAM, "volume"},
		{"unset unknown RAM falls back to volume", "", false, 0, "volume"},
		{"auto non-Linux falls back to volume", "auto", true, highRAM, "volume"},
		{"unset non-Linux falls back to volume", "", true, highRAM, "volume"},
		{"explicit volume overrides high-RAM Linux", "volume", false, highRAM, "volume"},
		{"explicit tmpfs overrides low-RAM Linux", "tmpfs", false, lowRAM, "tmpfs"},
		{"explicit tmpfs overrides non-Linux", "tmpfs", true, 0, "tmpfs"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ResolveEphemeralStorage(tc.mode, tc.isMacOS, tc.ram); got != tc.want {
				t.Errorf("ResolveEphemeralStorage(%q, %v, %d) = %q, want %q", tc.mode, tc.isMacOS, tc.ram, got, tc.want)
			}
		})
	}
}

func TestParseMeminfoTotalBytes(t *testing.T) {
	sample := []byte("MemTotal:       131152964 kB\nMemFree:         3391084 kB\n")
	if got, want := parseMeminfoTotalBytes(sample), uint64(131152964)*1024; got != want {
		t.Errorf("parseMeminfoTotalBytes = %d, want %d", got, want)
	}
	for _, bad := range [][]byte{
		nil,
		[]byte("MemFree: 1000 kB\n"),
		[]byte("MemTotal:\n"),
		[]byte("MemTotal: bogus kB\n"),
	} {
		if got := parseMeminfoTotalBytes(bad); got != 0 {
			t.Errorf("parseMeminfoTotalBytes(%q) = %d, want 0", bad, got)
		}
	}
}

func TestDefaultTmpfsScratchSizeBytes(t *testing.T) {
	const gib = int64(1) << 30
	const mib = int64(1) << 20
	cases := []struct {
		name         string
		hostRAM      uint64
		containerMem int64
		want         int64
	}{
		{"unknown RAM", 0, 0, 0},
		{"64 GiB host -> 4 GiB", 64 << 30, 0, 4 * gib},
		{"128 GiB host -> 8 GiB", 128 << 30, 0, 8 * gib},
		{"512 GiB host -> clamped 16 GiB", 512 << 30, 0, 16 * gib},
		{"128 GiB host with 4g container limit -> capped 2 GiB", 128 << 30, 4 * gib, 2 * gib},
		{"128 GiB host with 512m container limit -> floored 512 MiB", 128 << 30, 512 * mib, 512 * mib},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := DefaultTmpfsScratchSizeBytes(tc.hostRAM, tc.containerMem); got != tc.want {
				t.Errorf("DefaultTmpfsScratchSizeBytes(%d, %d) = %d, want %d", tc.hostRAM, tc.containerMem, got, tc.want)
			}
		})
	}
}

func TestScratchMountArgsSized(t *testing.T) {
	const cname, id = "yolo-ws-abcd1234", "0123456789abcdef"
	sized := ScratchMountArgsSized("tmpfs", cname, id, 8<<30)
	want := []string{
		"--tmpfs", "/tmp:exec,mode=1777,size=8g",
		"--tmpfs", "/var/tmp:exec,mode=1777,size=8g",
		"--tmpfs", "/var/lib/containers:size=8g",
		"--tmpfs", "/var/cache/containers:size=8g",
		"--tmpfs", "/run",
		"--tmpfs", "/dev/shm:size=2g",
	}
	if !reflect.DeepEqual(sized, want) {
		t.Errorf("ScratchMountArgsSized(tmpfs, 8g) = %v, want %v", sized, want)
	}
	if got := ScratchMountArgsSized("tmpfs", cname, id, 0); !reflect.DeepEqual(got, ScratchMountArgs("tmpfs", cname, id)) {
		t.Errorf("ScratchMountArgsSized(tmpfs, 0) = %v, want unsized tmpfs", got)
	}
	if got := ScratchMountArgsSized("volume", cname, id, 8<<30); !reflect.DeepEqual(got, ScratchMountArgs("volume", cname, id)) {
		t.Errorf("ScratchMountArgsSized(volume, 8g) = %v, want volume", got)
	}
}

func TestAssembleEphemeralStorageAutoAndSize(t *testing.T) {
	home := evalTempDir(t)
	t.Setenv("HOME", home)
	emptyLoopholeDirs(t)

	// High-RAM Linux with unset ephemeral_storage auto-selects sized tmpfs.
	oHigh := goldenOptions("/ws", home)
	oHigh.HostRAMBytes = func() uint64 { return 128 << 30 }
	inHigh := relocationInput(t, "podman", "/ws/.yolo/home", nil)
	inHigh.scratchID = "0123456789abcdef"
	argvHigh := oHigh.assembleRunCmd(inHigh)
	for _, want := range []string{"/tmp:exec,mode=1777,size=8g", "/var/tmp:exec,mode=1777,size=8g", "/var/lib/containers:size=8g", "/var/cache/containers:size=8g"} {
		if !slices.Contains(argvHigh, want) {
			t.Errorf("high-RAM auto argv missing %q:\n%v", want, argvHigh)
		}
	}

	// Low-RAM Linux with unset ephemeral_storage falls back to named scratch volumes.
	oLow := goldenOptions("/ws", home)
	oLow.HostRAMBytes = func() uint64 { return 16 << 30 }
	inLow := relocationInput(t, "podman", "/ws/.yolo/home", nil)
	inLow.scratchID = "0123456789abcdef"
	argvLow := oLow.assembleRunCmd(inLow)
	if !slices.Contains(argvLow, "yolo-ws-abcd1234.scratch.0123456789abcdef.tmp:/tmp") {
		t.Errorf("low-RAM fallback argv missing named scratch volume:\n%v", argvLow)
	}

	// Non-Linux (IsMacOS=true) with high HostRAMBytes falls back to named scratch volumes.
	oMac := goldenOptions("/ws", home)
	oMac.IsMacOS = true
	oMac.IsLinux = false
	oMac.HostRAMBytes = func() uint64 { return 128 << 30 }
	inMac := relocationInput(t, "podman", "/ws/.yolo/home", nil)
	inMac.scratchID = "0123456789abcdef"
	argvMac := oMac.assembleRunCmd(inMac)
	if !slices.Contains(argvMac, "yolo-ws-abcd1234.scratch.0123456789abcdef.tmp:/tmp") {
		t.Errorf("macOS fallback argv missing named scratch volume:\n%v", argvMac)
	}

	// Explicit ephemeral_storage_size overrides automatic sizing.
	oExplicit := goldenOptions("/ws", home)
	oExplicit.HostRAMBytes = func() uint64 { return 128 << 30 }
	inExplicit := relocationInput(t, "podman", "/ws/.yolo/home", nil)
	inExplicit.cfg.Set("ephemeral_storage", "tmpfs")
	inExplicit.cfg.Set("ephemeral_storage_size", "4g")
	argvExplicit := oExplicit.assembleRunCmd(inExplicit)
	if !slices.Contains(argvExplicit, "/tmp:exec,mode=1777,size=4g") {
		t.Errorf("explicit ephemeral_storage_size argv missing /tmp:exec,mode=1777,size=4g:\n%v", argvExplicit)
	}
}
