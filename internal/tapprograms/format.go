package tapprograms

import (
	"bytes"
	"debug/elf"
	"debug/macho"
	"fmt"
	"strings"
)

// homebrewInterpPrefixes are dynamic-linker paths under Homebrew prefixes that do not exist
// inside a container jail (PT-D4). Standard FHS interpreters (/lib64/ld-linux-..., /lib/ld-...)
// are accepted because nix-ld provides them.
var homebrewInterpPrefixes = []string{
	"/home/linuxbrew/",
	"/opt/homebrew/",
	"/usr/local/Homebrew/",
}

// VerifyExecutable verifies that data is an executable binary matching platform (`<goos>/<goarch>`),
// and on Linux that its ELF program interpreter (PT_INTERP), if any, does not point into a
// Homebrew prefix (docs/reference/private-tap-programs.md PT-D4).
func VerifyExecutable(data []byte, platform string) error {
	goos, goarch, ok := strings.Cut(platform, "/")
	if !ok || goos == "" || goarch == "" {
		return fmt.Errorf("unsupported jail platform %q", platform)
	}
	switch goos {
	case "linux":
		return verifyELF(data, goarch)
	case "darwin":
		return verifyMachO(data, goarch)
	default:
		return fmt.Errorf("unsupported jail OS %q in platform %q", goos, platform)
	}
}

func verifyELF(data []byte, wantArch string) error {
	var wantMachine elf.Machine
	switch wantArch {
	case "amd64":
		wantMachine = elf.EM_X86_64
	case "arm64":
		wantMachine = elf.EM_AARCH64
	default:
		return fmt.Errorf("unsupported linux arch %q", wantArch)
	}

	ef, err := elf.NewFile(bytes.NewReader(data))
	if err != nil {
		if isMachO(data) {
			return fmt.Errorf("expected linux/%s ELF executable, found Mach-O (darwin) binary", wantArch)
		}
		return fmt.Errorf("expected linux/%s ELF executable, got non-ELF file (%v)", wantArch, err)
	}
	defer func() { _ = ef.Close() }()

	if ef.Type != elf.ET_EXEC && ef.Type != elf.ET_DYN {
		return fmt.Errorf("expected linux/%s executable ELF (ET_EXEC or ET_DYN), found %s", wantArch, ef.Type)
	}
	if ef.Machine != wantMachine {
		return fmt.Errorf("expected linux/%s ELF (%s), found %s", wantArch, wantMachine, ef.Machine)
	}
	for _, prog := range ef.Progs {
		if prog.Type != elf.PT_INTERP {
			continue
		}
		interpBytes := make([]byte, prog.Filesz)
		if _, err := prog.ReadAt(interpBytes, 0); err != nil {
			return fmt.Errorf("reading ELF PT_INTERP: %w", err)
		}
		interp := strings.TrimRight(string(interpBytes), "\x00")
		for _, prefix := range homebrewInterpPrefixes {
			if strings.HasPrefix(interp, prefix) {
				return fmt.Errorf("ELF program interpreter %q points into a Homebrew prefix (absent in container jails)", interp)
			}
		}
	}
	return nil
}

func verifyMachO(data []byte, wantArch string) error {
	var wantCPU macho.Cpu
	switch wantArch {
	case "amd64":
		wantCPU = macho.CpuAmd64
	case "arm64":
		wantCPU = macho.CpuArm64
	default:
		return fmt.Errorf("unsupported darwin arch %q", wantArch)
	}

	if ff, err := macho.NewFatFile(bytes.NewReader(data)); err == nil {
		defer func() { _ = ff.Close() }()
		var found []string
		for _, arch := range ff.Arches {
			found = append(found, arch.Cpu.String())
			if arch.Cpu == wantCPU && arch.Type == macho.TypeExec {
				return nil
			}
		}
		return fmt.Errorf("expected darwin/%s Mach-O executable (%s), universal binary has [%s]",
			wantArch, wantCPU, strings.Join(found, ", "))
	}

	mf, err := macho.NewFile(bytes.NewReader(data))
	if err != nil {
		if _, elfErr := elf.NewFile(bytes.NewReader(data)); elfErr == nil {
			return fmt.Errorf("expected darwin/%s Mach-O executable, found ELF (linux) binary", wantArch)
		}
		return fmt.Errorf("expected darwin/%s Mach-O executable, got non-Mach-O file (%v)", wantArch, err)
	}
	defer func() { _ = mf.Close() }()

	if mf.Type != macho.TypeExec {
		return fmt.Errorf("expected darwin/%s Mach-O executable (TypeExec), found %s", wantArch, mf.Type)
	}
	if mf.Cpu != wantCPU {
		return fmt.Errorf("expected darwin/%s Mach-O (%s), found %s", wantArch, wantCPU, mf.Cpu)
	}
	return nil
}

func isMachO(data []byte) bool {
	if _, err := macho.NewFile(bytes.NewReader(data)); err == nil {
		return true
	}
	if _, err := macho.NewFatFile(bytes.NewReader(data)); err == nil {
		return true
	}
	return false
}
