/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package box

import (
	"bytes"
	"debug/elf"
	"encoding/hex"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	fileHelper "github.com/macaroni-os/anise/pkg/helpers/file"
	. "github.com/macaroni-os/anise/pkg/logger"

	"golang.org/x/sys/unix"
)

const (
	binfmtDir = "/proc/sys/fs/binfmt_misc"
	// Bytes of the ELF header available on binfmt mask: from the magic
	// to the machine field.
	elfHeaderSize = 20
)

type elfArch struct {
	Machine elf.Machine
	Class   elf.Class
	Data    elf.Data
}

var (
	archAmd64 = elfArch{elf.EM_X86_64, elf.ELFCLASS64, elf.ELFDATA2LSB}
	arch386   = elfArch{elf.EM_386, elf.ELFCLASS32, elf.ELFDATA2LSB}

	hostArchs = map[string]elfArch{
		"amd64":   archAmd64,
		"386":     arch386,
		"arm64":   {elf.EM_AARCH64, elf.ELFCLASS64, elf.ELFDATA2LSB},
		"arm":     {elf.EM_ARM, elf.ELFCLASS32, elf.ELFDATA2LSB},
		"riscv64": {elf.EM_RISCV, elf.ELFCLASS64, elf.ELFDATA2LSB},
		"ppc":     {elf.EM_PPC, elf.ELFCLASS32, elf.ELFDATA2MSB},
		"ppc64":   {elf.EM_PPC64, elf.ELFCLASS64, elf.ELFDATA2MSB},
		"ppc64le": {elf.EM_PPC64, elf.ELFCLASS64, elf.ELFDATA2LSB},
	}

	qemuBinaries = map[elfArch]string{
		archAmd64:            "qemu-x86_64",
		arch386:              "qemu-i386",
		hostArchs["arm64"]:   "qemu-aarch64",
		hostArchs["arm"]:     "qemu-arm",
		hostArchs["riscv64"]: "qemu-riscv64",
		hostArchs["ppc64"]:   "qemu-ppc64",
		hostArchs["ppc64le"]: "qemu-ppc64le",
		hostArchs["ppc"]:     "qemu-ppc",
	}
)

// archAliases maps the names used by uname and by QEMU.
var archAliases = map[string]string{
	"x86_64":      "amd64",
	"i386":        "386",
	"i686":        "386",
	"aarch64":     "arm64",
	"powerpc":     "ppc",
	"powerpc64":   "ppc64",
	"powerpc64le": "ppc64le",
}

// parseArch returns the architecture from the name.
func parseArch(name string) (elfArch, error) {
	n := name
	if a, ok := archAliases[n]; ok {
		n = a
	}
	arch, ok := hostArchs[n]
	if !ok {
		return elfArch{}, fmt.Errorf("invalid architecture %s. Supported values: %s",
			name, strings.Join(slices.Sorted(maps.Keys(hostArchs)), ", "))
	}
	return arch, nil
}

// isNative returns true if the host is able to
// run the binaries of the architecture.
func (a elfArch) isNative() bool {
	host := hostArchs[runtime.GOARCH]
	return a == host || (host == archAmd64 && a == arch386)
}

// binfmtRule returns the magic and the mask used to
// match the executables of the architecture.
func (a elfArch) binfmtRule() ([]byte, []byte) {
	magic := make([]byte, elfHeaderSize)
	copy(magic, elf.ELFMAG)
	magic[elf.EI_CLASS] = byte(a.Class)
	magic[elf.EI_DATA] = byte(a.Data)
	magic[elf.EI_VERSION] = byte(elf.EV_CURRENT)

	mask := bytes.Repeat([]byte{0xff}, elfHeaderSize)
	mask[elf.EI_OSABI] = 0

	// NOTE: The mask of the type field accepts both ET_EXEC and ET_DYN.
	low, high := 0, 1
	if a.Data == elf.ELFDATA2MSB {
		low, high = 1, 0
	}
	magic[16+low] = byte(elf.ET_EXEC)
	mask[16+low] = 0xfe
	magic[18+low] = byte(a.Machine)
	magic[18+high] = byte(a.Machine >> 8)

	return magic, mask
}

func readElfArch(file string) (elfArch, error) {
	f, err := elf.Open(file)
	if err != nil {
		return elfArch{}, err
	}
	defer f.Close()

	return elfArch{Machine: f.Machine, Class: f.Class, Data: f.Data}, nil
}

// detectRootfsArch returns the architecture of the rootfs and the
// binary used to retrieve it. The binary is an empty string if the
// architecture is unknown.
func detectRootfsArch(rootfs, cmd string) (elfArch, string) {
	candidates := []string{}
	if strings.Contains(cmd, "/") {
		candidates = append(candidates, cmd)
	} else {
		for _, d := range filepath.SplitList(defaultPath) {
			candidates = append(candidates, filepath.Join(d, cmd))
		}
	}
	// The command could be a script.
	candidates = append(candidates, "/bin/sh", "/bin/bash", "/bin/su")

	for _, c := range candidates {
		file, err := fileHelper.ResolvePathInRoot(rootfs, c)
		if err != nil {
			continue
		}
		arch, err := readElfArch(file)
		if err == nil {
			return arch, file
		}
	}

	return elfArch{}, ""
}

// hasArchHandler is like hasBinfmtHandler for the executables of an
// architecture, without a binary available.
func hasArchHandler(dir string, arch elfArch) bool {
	magic, _ := arch.binfmtRule()
	return hasHandler(dir, append(magic, make([]byte, 256-len(magic))...))
}

// hasBinfmtHandler checks if there is already an handler available for
// the binary that is usable from a chroot (flag F).
func hasBinfmtHandler(dir, binary string) bool {
	header := make([]byte, 256)
	f, err := os.Open(binary)
	if err != nil {
		return false
	}
	defer f.Close()
	n, err := io.ReadFull(f, header)
	if err != nil && err != io.ErrUnexpectedEOF {
		return false
	}
	return hasHandler(dir, header[:n])
}

func hasHandler(dir string, header []byte) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.Name() == "register" || e.Name() == "status" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err == nil && matchBinfmtHandler(string(data), header) {
			return true
		}
	}

	return false
}

func matchBinfmtHandler(entry string, header []byte) bool {
	enabled := false
	fixed := false
	offset := 0
	var magic, mask []byte

	for _, line := range strings.Split(entry, "\n") {
		key, value, _ := strings.Cut(line, " ")
		switch key {
		case "enabled":
			enabled = true
		case "flags:":
			fixed = strings.Contains(value, "F")
		case "offset":
			fmt.Sscanf(value, "%d", &offset)
		case "magic":
			magic, _ = hex.DecodeString(value)
		case "mask":
			mask, _ = hex.DecodeString(value)
		}
	}

	if !enabled || !fixed || len(magic) == 0 || offset+len(magic) > len(header) {
		return false
	}
	for i := range magic {
		m := byte(0xff)
		if i < len(mask) {
			m = mask[i]
		}
		if header[offset+i]&m != magic[i]&m {
			return false
		}
	}

	return true
}

// findQemu returns the path of the static QEMU binary of the host.
func findQemu(arch elfArch) (string, error) {
	name, ok := qemuBinaries[arch]
	if !ok {
		return "", fmt.Errorf("architecture %s (%s, %s) not supported",
			arch.Machine, arch.Class, arch.Data)
	}

	for _, n := range []string{name, name + "-static"} {
		qemu, err := exec.LookPath(n)
		if err != nil {
			continue
		}
		if isStaticBinary(qemu) {
			return qemu, nil
		}
		Debug(fmt.Sprintf("Ignoring %s because it isn't static.", qemu))
	}

	return "", fmt.Errorf("no static binary found for %s", name)
}

func isStaticBinary(file string) bool {
	f, err := elf.Open(file)
	if err != nil {
		return false
	}
	defer f.Close()

	for _, p := range f.Progs {
		if p.Type == elf.PT_INTERP {
			return false
		}
	}
	return true
}

// registerBinfmt registers QEMU for the selected architecture. It must be
// called inside a user namespace different from the initial: in this way
// the handler isn't visible to the host. It requires the kernel >= 6.7.
func registerBinfmt(arch elfArch, qemu string) error {
	err := unix.Mount("binfmt_misc", binfmtDir, "binfmt_misc", 0, "")
	if err != nil {
		return fmt.Errorf(
			"error on mount binfmt_misc (kernel >= 6.7 is needed): %w", err)
	}

	err = os.WriteFile(filepath.Join(binfmtDir, "register"),
		[]byte(binfmtRegisterString(arch, qemu)), 0200)
	if err != nil {
		return fmt.Errorf("error on register %s: %w", qemu, err)
	}
	return nil
}

func binfmtRegisterString(arch elfArch, qemu string) string {
	escape := func(data []byte) string {
		ans := ""
		for _, b := range data {
			ans += fmt.Sprintf("\\x%02x", b)
		}
		return ans
	}

	magic, mask := arch.binfmtRule()
	// F: open the interpreter now, so it isn't needed in the rootfs.
	// C: use the credentials of the binary (suid).
	return fmt.Sprintf(":anise-%s:M::%s:%s:%s:FC",
		qemuBinaries[arch], escape(magic), escape(mask), qemu)
}
