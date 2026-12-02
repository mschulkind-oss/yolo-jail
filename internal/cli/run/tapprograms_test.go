package run

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"debug/elf"
	"debug/macho"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/tapprograms"
)

func testTapPack(bin, formula string) []*packload.Pack {
	return []*packload.Pack{{
		Name: "private-tools",
		Decl: &packdecl.Manifest{
			Contributes: []packdecl.Contribution{
				{Kind: packdecl.KindProgram, Bin: bin, Via: packdecl.ViaBrew, Formula: formula},
			},
		},
	}}
}

func testMakeELF(arch string) []byte {
	m := elf.EM_X86_64
	if arch == "arm64" {
		m = elf.EM_AARCH64
	}
	buf := make([]byte, 64)
	copy(buf[0:4], []byte{0x7f, 'E', 'L', 'F'})
	buf[4] = byte(elf.ELFCLASS64)
	buf[5] = byte(elf.ELFDATA2LSB)
	buf[6] = byte(elf.EV_CURRENT)
	binary.LittleEndian.PutUint16(buf[16:18], uint16(elf.ET_EXEC))
	binary.LittleEndian.PutUint16(buf[18:20], uint16(m))
	binary.LittleEndian.PutUint32(buf[20:24], uint32(elf.EV_CURRENT))
	binary.LittleEndian.PutUint16(buf[52:54], 64)
	return buf
}

func testMakeMachO(arch string) []byte {
	cpu := macho.CpuAmd64
	if arch == "arm64" {
		cpu = macho.CpuArm64
	}
	buf := make([]byte, 32)
	binary.LittleEndian.PutUint32(buf[0:4], macho.Magic64)
	binary.LittleEndian.PutUint32(buf[4:8], uint32(cpu))
	binary.LittleEndian.PutUint32(buf[12:16], uint32(macho.TypeExec))
	return buf
}

func testWriteTarGz(t *testing.T, dst, name string, data []byte) {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(data))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPrepareTapProgramsPairPerNotchAndSingleFileReadOnlyBind(t *testing.T) {
	pinLauncherInJail(t, false)
	tmp := t.TempDir()
	linuxArchive := filepath.Join(tmp, "swarf-linux.tar.gz")
	darwinArchive := filepath.Join(tmp, "swarf-darwin.tar.gz")
	testWriteTarGz(t, linuxArchive, "swarf", testMakeELF(goruntime.GOARCH))
	testWriteTarGz(t, darwinArchive, "swarf", testMakeMachO(goruntime.GOARCH))

	var fetchedArgs [][]string
	fetcher := &tapprograms.Fetcher{
		Dir:      filepath.Join(tmp, "store"),
		LookPath: func(string) (string, error) { return "/opt/homebrew/bin/brew", nil },
		Environ:  func() []string { return nil },
		Now:      func() time.Time { return time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC) },
		Sleep:    func(time.Duration) {},
		RunCmd: func(_ context.Context, _ string, args []string, _ []string) tapprograms.CmdResult {
			switch args[0] {
			case "tap":
				return tapprograms.CmdResult{Stdout: []byte("mschulkind-oss/tap\n")}
			case "update":
				return tapprograms.CmdResult{}
			case "info":
				return tapprograms.CmdResult{ExitCode: 1, Err: errors.New("skip")}
			case "fetch":
				fetchedArgs = append(fetchedArgs, append([]string(nil), args...))
				return tapprograms.CmdResult{}
			case "--cache":
				if strings.Contains(strings.Join(args, " "), "--os=darwin") {
					return tapprograms.CmdResult{Stdout: []byte(darwinArchive + "\n")}
				}
				return tapprograms.CmdResult{Stdout: []byte(linuxArchive + "\n")}
			default:
				return tapprograms.CmdResult{}
			}
		},
	}

	var stderr bytes.Buffer
	o := &Options{Stderr: &stderr, TapFetcher: fetcher}
	packs := testTapPack("swarf", "mschulkind-oss/tap/swarf")

	// Container launch asks for containerJailPlatform (linux/<arch>).
	deliveries, ok := o.prepareTapPrograms(context.Background(), packs, containerJailPlatform(), "podman", goruntime.GOARCH)
	if !ok || len(deliveries) != 1 {
		t.Fatalf("container prepareTapPrograms = (%v, %v), stderr:\n%s", deliveries, ok, stderr.String())
	}
	if !strings.Contains(stderr.String(), "Tap program swarf (pack private-tools): mschulkind-oss/tap/swarf for "+containerJailPlatform()) {
		t.Errorf("missing disclosure line:\n%s", stderr.String())
	}
	mounts := tapProgramMountArgs(deliveries)
	if len(mounts) != 2 || mounts[0] != "-v" || !strings.HasSuffix(mounts[1], ":"+paths.TapProgramContainerDir+"/swarf:ro") {
		t.Errorf("mounts = %v, want single-file :ro bind at %s/swarf", mounts, paths.TapProgramContainerDir)
	}

	// macos-user launch asks for macosUserJailPlatform (darwin/<arch>).
	stderr.Reset()
	macDeliveries, ok := o.prepareTapPrograms(context.Background(), packs, macosUserJailPlatform(), "macos-user", "")
	if !ok || len(macDeliveries) != 1 {
		t.Fatalf("macos-user prepareTapPrograms = (%v, %v), stderr:\n%s", macDeliveries, ok, stderr.String())
	}
	if len(fetchedArgs) != 2 ||
		!strings.Contains(strings.Join(fetchedArgs[0], " "), "--os=linux --arch="+goruntime.GOARCH) ||
		!strings.Contains(strings.Join(fetchedArgs[1], " "), "--os=darwin --arch="+goruntime.GOARCH) {
		t.Errorf("fetchedArgs = %v", fetchedArgs)
	}
}

func TestPrepareTapProgramsRefusesPodmanVMArchMismatchBeforeBrew(t *testing.T) {
	pinLauncherInJail(t, false)
	brewCalled := false
	o := &Options{
		Stderr: &bytes.Buffer{},
		TapFetcher: &tapprograms.Fetcher{
			Dir:      t.TempDir(),
			LookPath: func(string) (string, error) { brewCalled = true; return "/opt/homebrew/bin/brew", nil },
		},
	}
	otherArch := "arm64"
	if goruntime.GOARCH == "arm64" {
		otherArch = "amd64"
	}
	_, ok := o.prepareTapPrograms(context.Background(), testTapPack("swarf", "mschulkind-oss/tap/swarf"), containerJailPlatform(), "podman", otherArch)
	if ok {
		t.Fatal("expected refusal on podman VM arch mismatch (PT-D12)")
	}
	if brewCalled {
		t.Fatal("brew must not run when podman VM arch disagrees with launcher arch")
	}
	out := o.Stderr.(*bytes.Buffer).String()
	if !strings.Contains(out, otherArch) || !strings.Contains(out, goruntime.GOARCH) {
		t.Errorf("refusal must name both arches (%s and %s):\n%s", otherArch, goruntime.GOARCH, out)
	}
}

func TestPrepareTapProgramsNestedJailNeverFetches(t *testing.T) {
	pinLauncherInJail(t, true)
	brewCalled := false
	var stderr bytes.Buffer
	o := &Options{
		Stderr: &stderr,
		TapFetcher: &tapprograms.Fetcher{
			Dir:      t.TempDir(),
			LookPath: func(string) (string, error) { brewCalled = true; return "/opt/homebrew/bin/brew", nil },
		},
	}
	_, ok := o.prepareTapPrograms(context.Background(), testTapPack("swarf", "mschulkind-oss/tap/swarf"), containerJailPlatform(), "podman", goruntime.GOARCH)
	if ok {
		t.Fatal("nested jail must refuse missing tap program (PT-P4)")
	}
	if brewCalled {
		t.Fatal("nested jail must never invoke brew (PT-P4)")
	}
	if !strings.Contains(stderr.String(), paths.AllowMissingProgramsEnv) {
		t.Errorf("nested refusal should name %s:\n%s", paths.AllowMissingProgramsEnv, stderr.String())
	}

	// With YOLO_ALLOW_MISSING_PROGRAMS=1, nested jail starts without it.
	t.Setenv(paths.AllowMissingProgramsEnv, "1")
	stderr.Reset()
	deliveries, ok := o.prepareTapPrograms(context.Background(), testTapPack("swarf", "mschulkind-oss/tap/swarf"), containerJailPlatform(), "podman", goruntime.GOARCH)
	if !ok || len(deliveries) != 0 || brewCalled {
		t.Fatalf("nested bypass = (%v, %v, brewCalled=%v)", deliveries, ok, brewCalled)
	}
}

func TestPrepareTapProgramsZeroTapProgramsInvokesNoBrew(t *testing.T) {
	pinLauncherInJail(t, false)
	brewCalled := false
	o := &Options{
		Stderr: &bytes.Buffer{},
		TapFetcher: &tapprograms.Fetcher{
			Dir:      t.TempDir(),
			LookPath: func(string) (string, error) { brewCalled = true; return "/opt/homebrew/bin/brew", nil },
		},
	}
	deliveries, ok := o.prepareTapPrograms(context.Background(), nil, containerJailPlatform(), "podman", goruntime.GOARCH)
	if !ok || len(deliveries) != 0 || brewCalled {
		t.Fatalf("zero tap programs = (%v, %v, brewCalled=%v)", deliveries, ok, brewCalled)
	}
}
