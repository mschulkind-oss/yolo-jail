package tapprograms

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"debug/elf"
	"debug/macho"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// makeELF builds a minimal valid 64-bit little-endian ELF executable, optionally with a PT_INTERP.
func makeELF(machine elf.Machine, interp string) []byte {
	ehdrSize := 64
	phdrSize := 56
	numPhdr := 0
	var interpData []byte
	if interp != "" {
		numPhdr = 1
		interpData = append([]byte(interp), 0)
	}
	total := ehdrSize + numPhdr*phdrSize + len(interpData)
	buf := make([]byte, total)

	// ELF magic + 64-bit + little-endian + version 1
	copy(buf[0:4], []byte{0x7f, 'E', 'L', 'F'})
	buf[4] = byte(elf.ELFCLASS64)
	buf[5] = byte(elf.ELFDATA2LSB)
	buf[6] = byte(elf.EV_CURRENT)
	binary.LittleEndian.PutUint16(buf[16:18], uint16(elf.ET_EXEC))
	binary.LittleEndian.PutUint16(buf[18:20], uint16(machine))
	binary.LittleEndian.PutUint32(buf[20:24], uint32(elf.EV_CURRENT))
	binary.LittleEndian.PutUint16(buf[52:54], uint16(ehdrSize))
	if numPhdr > 0 {
		binary.LittleEndian.PutUint64(buf[32:40], uint64(ehdrSize))
		binary.LittleEndian.PutUint16(buf[54:56], uint16(phdrSize))
		binary.LittleEndian.PutUint16(buf[56:58], uint16(numPhdr))

		ph := buf[ehdrSize : ehdrSize+phdrSize]
		interpOff := uint64(ehdrSize + phdrSize)
		binary.LittleEndian.PutUint32(ph[0:4], uint32(elf.PT_INTERP))
		binary.LittleEndian.PutUint32(ph[4:8], uint32(elf.PF_R))
		binary.LittleEndian.PutUint64(ph[8:16], interpOff)
		binary.LittleEndian.PutUint64(ph[32:40], uint64(len(interpData)))
		binary.LittleEndian.PutUint64(ph[40:48], uint64(len(interpData)))
		copy(buf[interpOff:], interpData)
	}
	return buf
}

// makeMachO builds a minimal valid 64-bit little-endian Mach-O executable header.
func makeMachO(cpu macho.Cpu) []byte {
	buf := make([]byte, 32)
	binary.LittleEndian.PutUint32(buf[0:4], macho.Magic64)
	binary.LittleEndian.PutUint32(buf[4:8], uint32(cpu))
	binary.LittleEndian.PutUint32(buf[12:16], uint32(macho.TypeExec))
	return buf
}

func writeTarGz(t *testing.T, dst string, files map[string][]byte) {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for name, data := range files {
		if err := tw.WriteHeader(&tar.Header{
			Name: name,
			Mode: 0o755,
			Size: int64(len(data)),
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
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

func writeZip(t *testing.T, dst string, files map[string][]byte) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyExecutable(t *testing.T) {
	linuxAmd64 := makeELF(elf.EM_X86_64, "/lib64/ld-linux-x86-64.so.2")
	linuxArm64 := makeELF(elf.EM_AARCH64, "")
	linuxBrewInterp := makeELF(elf.EM_X86_64, "/home/linuxbrew/.linuxbrew/lib/ld.so")
	darwinArm64 := makeMachO(macho.CpuArm64)
	darwinAmd64 := makeMachO(macho.CpuAmd64)

	if err := VerifyExecutable(linuxAmd64, "linux/amd64"); err != nil {
		t.Errorf("valid linux/amd64 ELF rejected: %v", err)
	}
	if err := VerifyExecutable(linuxArm64, "linux/arm64"); err != nil {
		t.Errorf("valid linux/arm64 ELF rejected: %v", err)
	}
	if err := VerifyExecutable(darwinArm64, "darwin/arm64"); err != nil {
		t.Errorf("valid darwin/arm64 Mach-O rejected: %v", err)
	}
	if err := VerifyExecutable(darwinAmd64, "darwin/amd64"); err != nil {
		t.Errorf("valid darwin/amd64 Mach-O rejected: %v", err)
	}

	// Substitutions must be refused (PT-D4).
	if err := VerifyExecutable(darwinArm64, "linux/arm64"); err == nil || !strings.Contains(err.Error(), "Mach-O") {
		t.Errorf("darwin binary for linux/arm64: got %v, want Mach-O refusal", err)
	}
	if err := VerifyExecutable(linuxAmd64, "linux/arm64"); err == nil || !strings.Contains(err.Error(), "EM_X86_64") {
		t.Errorf("amd64 binary for linux/arm64: got %v, want arch mismatch refusal", err)
	}
	if err := VerifyExecutable(linuxArm64, "darwin/arm64"); err == nil || !strings.Contains(err.Error(), "ELF") {
		t.Errorf("linux binary for darwin/arm64: got %v, want ELF refusal", err)
	}
	if err := VerifyExecutable(linuxBrewInterp, "linux/amd64"); err == nil || !strings.Contains(err.Error(), "Homebrew prefix") {
		t.Errorf("Homebrew PT_INTERP: got %v, want Homebrew prefix refusal", err)
	}
}

func TestExtractBinaryArchivesAndRefusals(t *testing.T) {
	dir := t.TempDir()
	bin := makeELF(elf.EM_AARCH64, "")

	tgz := filepath.Join(dir, "tool.tar.gz")
	writeTarGz(t, tgz, map[string][]byte{
		"tool-1.0/README.md": []byte("hi"),
		"tool-1.0/tool":      bin,
	})
	got, err := ExtractBinary(tgz, "tool", "")
	if err != nil || !bytes.Equal(got, bin) {
		t.Fatalf("tar.gz extract = (%d bytes, %v), want %d bytes", len(got), err, len(bin))
	}

	zf := filepath.Join(dir, "tool.zip")
	writeZip(t, zf, map[string][]byte{"bin/tool": bin})
	got, err = ExtractBinary(zf, "tool", "bin/tool")
	if err != nil || !bytes.Equal(got, bin) {
		t.Fatalf("zip extract = (%d bytes, %v)", len(got), err)
	}

	// Duplicate candidates refusal names `path`.
	dup := filepath.Join(dir, "dup.tar.gz")
	writeTarGz(t, dup, map[string][]byte{"a/tool": bin, "b/tool": bin})
	if _, err := ExtractBinary(dup, "tool", ""); err == nil || !strings.Contains(err.Error(), `"path"`) {
		t.Errorf("duplicate candidates: got %v, want refusal naming path", err)
	}

	// Source tarball refusal (no executable named bin).
	src := filepath.Join(dir, "yolo-jail-source.tar.gz")
	writeTarGz(t, src, map[string][]byte{"yolo-jail-1.0/main.go": []byte("package main")})
	if _, err := ExtractBinary(src, "yolo", ""); err == nil || !strings.Contains(err.Error(), "no executable") {
		t.Errorf("source tarball: got %v, want no-executable refusal", err)
	}
}

func TestFetchAdmitsVerifiesAndKeepsTokenHostOnly(t *testing.T) {
	tmp := t.TempDir()
	storeDir := filepath.Join(tmp, "tap-programs")
	archivePath := filepath.Join(tmp, "swarf-linux-arm64.tar.gz")
	elfBin := makeELF(elf.EM_AARCH64, "")
	writeTarGz(t, archivePath, map[string][]byte{"swarf": elfBin})

	const sentinelToken = "ghp_SUPER_SECRET_SENTINEL_TOKEN_987654"
	var seenCalls [][]string
	var seenEnvs [][]string
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

	fetcher := &Fetcher{
		Dir:      storeDir,
		LookPath: func(string) (string, error) { return "/opt/homebrew/bin/brew", nil },
		Environ: func() []string {
			return []string{"PATH=/opt/homebrew/bin", "HOMEBREW_GITHUB_API_TOKEN=" + sentinelToken}
		},
		Now:   func() time.Time { return now },
		Sleep: func(time.Duration) {},
		RunCmd: func(_ context.Context, _ string, args []string, env []string) CmdResult {
			seenCalls = append(seenCalls, append([]string(nil), args...))
			seenEnvs = append(seenEnvs, append([]string(nil), env...))
			switch args[0] {
			case "tap":
				return CmdResult{Stdout: []byte("homebrew/core\nmschulkind-oss/tap\n")}
			case "update":
				return CmdResult{}
			case "info":
				return CmdResult{Stdout: []byte(`{"formulae":[{"versions":{"stable":"1.2.3"},"urls":{"stable":{"checksum":"abc123"}}}]}`)}
			case "fetch":
				// Require the token in brew's env.
				hasToken := false
				for _, kv := range env {
					if kv == "HOMEBREW_GITHUB_API_TOKEN="+sentinelToken {
						hasToken = true
					}
				}
				if !hasToken {
					return CmdResult{
						ExitCode: 1,
						Err:      errors.New("exit status 1"),
						Stderr: []byte("plain: " + sentinelToken + "\n" +
							"https://x-access-token:" + sentinelToken + "@github.com/org/repo\n" +
							"Authorization: Bearer " + sentinelToken + "\n"),
					}
				}
				return CmdResult{}
			case "--cache":
				return CmdResult{Stdout: []byte(archivePath + "\n")}
			default:
				return CmdResult{ExitCode: 1, Err: errors.New("unexpected")}
			}
		},
	}

	res, err := fetcher.Fetch(context.Background(), FetchRequest{
		Formula:  "mschulkind-oss/tap/swarf",
		Bin:      "swarf",
		Platform: "linux/arm64",
	})
	if err != nil {
		t.Fatalf("Fetch failed: %v", err)
	}
	if res.UsedLastGood || res.Version != "1.2.3" || res.Digest == "" {
		t.Errorf("unexpected FetchResult: %+v", res)
	}
	st, err := os.Stat(res.Path)
	if err != nil || st.Mode().Perm() != 0o555 {
		t.Errorf("admitted file mode = %v (err=%v), want 0555", st.Mode().Perm(), err)
	}
	// Verify brew fetch got --os=linux --arch=arm64 and env flags.
	var sawFetch, sawUpdate bool
	for i, args := range seenCalls {
		envJoined := strings.Join(seenEnvs[i], "\n")
		if !strings.Contains(envJoined, "HOMEBREW_NO_INSTALL_CLEANUP=1") {
			t.Errorf("call %v missing HOMEBREW_NO_INSTALL_CLEANUP=1", args)
		}
		if args[0] == "update" {
			sawUpdate = true
		} else if !strings.Contains(envJoined, "HOMEBREW_NO_AUTO_UPDATE=1") {
			t.Errorf("non-update call %v missing HOMEBREW_NO_AUTO_UPDATE=1", args)
		}
		if args[0] == "fetch" {
			sawFetch = true
			if strings.Join(args, " ") != "fetch --formula --os=linux --arch=arm64 mschulkind-oss/tap/swarf" {
				t.Errorf("fetch args = %v", args)
			}
		}
	}
	if !sawFetch || !sawUpdate {
		t.Errorf("expected both fetch (%v) and update (%v)", sawFetch, sawUpdate)
	}

	// Now test cold failure WITHOUT token: sentinel secret written to stderr must stay ONLY in
	// the sensitive host log (0700 dir, 0600 file), NEVER in the returned error (PT-D2, PT-D17).
	coldDir := filepath.Join(tmp, "cold-store")
	coldFetcher := &Fetcher{
		Dir:      coldDir,
		LookPath: func(string) (string, error) { return "/opt/homebrew/bin/brew", nil },
		Environ:  func() []string { return []string{"PATH=/opt/homebrew/bin"} },
		Now:      func() time.Time { return now },
		Sleep:    func(time.Duration) {},
		RunCmd: func(_ context.Context, _ string, args []string, _ []string) CmdResult {
			switch args[0] {
			case "tap":
				return CmdResult{Stdout: []byte("mschulkind-oss/tap\n")}
			case "update":
				return CmdResult{}
			case "info":
				return CmdResult{ExitCode: 1, Err: errors.New("exit 1")}
			case "fetch":
				return CmdResult{
					ExitCode: 1,
					Err:      errors.New("exit status 1"),
					Stderr: []byte("plain: " + sentinelToken + "\n" +
						"https://x-access-token:" + sentinelToken + "@github.com/org/repo\n" +
						"Authorization: Bearer " + sentinelToken + "\n"),
				}
			default:
				return CmdResult{}
			}
		},
	}
	_, err = coldFetcher.Fetch(context.Background(), FetchRequest{
		Formula:  "mschulkind-oss/tap/swarf",
		Bin:      "swarf",
		Platform: "linux/arm64",
	})
	if err == nil {
		t.Fatal("expected cold fetch failure")
	}
	if strings.Contains(err.Error(), sentinelToken) {
		t.Fatalf("error leaked secret from brew stderr: %s", err.Error())
	}
	var fe *FetchError
	if !errors.As(err, &fe) || fe.HostLogPath == "" {
		t.Fatalf("expected FetchError with HostLogPath, got %T: %v", err, err)
	}
	logDirInfo, err := os.Stat(filepath.Dir(fe.HostLogPath))
	if err != nil || logDirInfo.Mode().Perm() != 0o700 {
		t.Errorf("sensitive log dir mode = %v (err=%v), want 0700", logDirInfo.Mode().Perm(), err)
	}
	logFileInfo, err := os.Stat(fe.HostLogPath)
	if err != nil || logFileInfo.Mode().Perm() != 0o600 {
		t.Errorf("sensitive log file mode = %v (err=%v), want 0600", logFileInfo.Mode().Perm(), err)
	}
	logBody, err := os.ReadFile(fe.HostLogPath)
	if err != nil || !strings.Contains(string(logBody), sentinelToken) {
		t.Errorf("sensitive host log missing raw brew output")
	}

	// Offline fallback with last-good build (PT-D7): fetch fails on storeDir, returns UsedLastGood.
	offlineFetcher := &Fetcher{
		Dir:      storeDir,
		LookPath: func(string) (string, error) { return "/opt/homebrew/bin/brew", nil },
		Environ:  func() []string { return []string{"PATH=/opt/homebrew/bin"} },
		Now:      func() time.Time { return now.Add(2 * time.Hour) },
		Sleep:    func(time.Duration) {},
		RunCmd: func(_ context.Context, _ string, args []string, _ []string) CmdResult {
			if args[0] == "tap" {
				return CmdResult{Stdout: []byte("mschulkind-oss/tap\n")}
			}
			return CmdResult{ExitCode: 1, Err: errors.New("offline")}
		},
	}
	offRes, err := offlineFetcher.Fetch(context.Background(), FetchRequest{
		Formula:  "mschulkind-oss/tap/swarf",
		Bin:      "swarf",
		Platform: "linux/arm64",
	})
	if err != nil {
		t.Fatalf("offline fallback failed: %v", err)
	}
	if !offRes.UsedLastGood || offRes.Path != res.Path || offRes.Version != "1.2.3" {
		t.Errorf("offline fallback result = %+v", offRes)
	}
}

func TestFetchRefusesUntappedTapWithoutTapping(t *testing.T) {
	var calls [][]string
	fetcher := &Fetcher{
		Dir:      t.TempDir(),
		LookPath: func(string) (string, error) { return "/opt/homebrew/bin/brew", nil },
		Environ:  func() []string { return nil },
		Sleep:    func(time.Duration) {},
		RunCmd: func(_ context.Context, _ string, args []string, _ []string) CmdResult {
			calls = append(calls, args)
			if args[0] == "tap" && len(args) == 1 {
				return CmdResult{Stdout: []byte("homebrew/core\n")}
			}
			t.Errorf("unexpected brew call after missing tap: %v", args)
			return CmdResult{ExitCode: 1, Err: errors.New("unexpected")}
		},
	}
	_, err := fetcher.Fetch(context.Background(), FetchRequest{
		Formula:  "org/private/tool",
		Bin:      "tool",
		Platform: "linux/arm64",
	})
	if err == nil || !strings.Contains(err.Error(), "brew tap org/private") {
		t.Fatalf("got %v, want refusal naming `brew tap org/private` (PT-D16)", err)
	}
	if len(calls) != 1 {
		t.Errorf("expected only `brew tap` check, got %v", calls)
	}
}

func TestFetchRetriesBusyBrewThreeTimesEventDriven(t *testing.T) {
	tmp := t.TempDir()
	archivePath := filepath.Join(tmp, "tool.tar.gz")
	writeTarGz(t, archivePath, map[string][]byte{"tool": makeELF(elf.EM_X86_64, "")})

	fetchAttempts := 0
	var sleeps []time.Duration
	fetcher := &Fetcher{
		Dir:      filepath.Join(tmp, "store"),
		LookPath: func(string) (string, error) { return "/opt/homebrew/bin/brew", nil },
		Environ:  func() []string { return nil },
		Sleep:    func(d time.Duration) { sleeps = append(sleeps, d) },
		RunCmd: func(_ context.Context, _ string, args []string, _ []string) CmdResult {
			switch args[0] {
			case "tap":
				return CmdResult{Stdout: []byte("org/tap\n")}
			case "update":
				return CmdResult{}
			case "info":
				return CmdResult{ExitCode: 1, Err: errors.New("skip")}
			case "fetch":
				fetchAttempts++
				if fetchAttempts <= 3 {
					return CmdResult{
						ExitCode: 1,
						Err:      errors.New("exit 1"),
						Stderr:   []byte("Error: Another active Homebrew process is already using tool.\n"),
					}
				}
				return CmdResult{}
			case "--cache":
				return CmdResult{Stdout: []byte(archivePath + "\n")}
			default:
				return CmdResult{}
			}
		},
	}
	if _, err := fetcher.Fetch(context.Background(), FetchRequest{
		Formula:  "org/tap/tool",
		Bin:      "tool",
		Platform: "linux/amd64",
	}); err != nil {
		t.Fatalf("expected busy retry to succeed on 4th attempt, got %v", err)
	}
	if fetchAttempts != 4 || len(sleeps) != 3 {
		t.Errorf("attempts=%d sleeps=%v, want 4 attempts and 3 sleeps", fetchAttempts, sleeps)
	}
}

func TestReapTriStateAndRetention(t *testing.T) {
	storeDir := t.TempDir()
	dCurrent, _, err := Admit(storeDir, "tool", []byte("v3"))
	if err != nil {
		t.Fatal(err)
	}
	dPrev, _, err := Admit(storeDir, "tool", []byte("v2"))
	if err != nil {
		t.Fatal(err)
	}
	dLive, _, err := Admit(storeDir, "tool", []byte("v1-live"))
	if err != nil {
		t.Fatal(err)
	}
	dOrphan, _, err := Admit(storeDir, "tool", []byte("v0-orphan"))
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteRecord(storeDir, Record{
		Formula:        "org/tap/tool",
		Platform:       "linux/amd64",
		Bin:            "tool",
		Digest:         dCurrent,
		PreviousDigest: dPrev,
		FetchedAt:      time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}

	// Tri-state: runtimeKnown == false declines and deletes nothing.
	dec, err := Reap(storeDir, nil, false)
	if err != nil || !dec.Declined || len(dec.Removed) != 0 {
		t.Fatalf("runtimeKnown=false: got %+v, %v; want Declined=true", dec, err)
	}
	if _, err := os.Stat(BlobPath(storeDir, dOrphan, "tool")); err != nil {
		t.Fatalf("declined reap deleted orphan blob: %v", err)
	}

	// runtimeKnown == true keeps current, previous, and live; removes orphan.
	res, err := Reap(storeDir, map[string]bool{dLive: true}, true)
	if err != nil || res.Declined {
		t.Fatalf("Reap failed: %+v, %v", res, err)
	}
	if len(res.Removed) != 1 || res.Removed[0] != dOrphan {
		t.Errorf("Removed = %v, want [%s]", res.Removed, dOrphan)
	}
	for _, keep := range []string{dCurrent, dPrev, dLive} {
		if _, err := os.Stat(BlobPath(storeDir, keep, "tool")); err != nil {
			t.Errorf("kept digest %s missing: %v", keep, err)
		}
	}
}
