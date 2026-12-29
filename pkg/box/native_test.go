/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package box

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"syscall"

	"github.com/macaroni-os/anise/pkg/config"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Native box", func() {

	Context("Backend", func() {
		It("Is selected by the configuration", func() {
			cfg := config.NewAniseConfig(nil)
			newBox := func() Box {
				return NewBox("sh", []string{}, []string{}, []string{},
					"/rootfs", false, true, true, cfg)
			}

			_, ok := newBox().(*DefaultBox)
			Expect(ok).To(BeTrue())

			cfg.GetBox().Backend = "native"
			_, ok = newBox().(*NativeBox)
			Expect(ok).To(BeTrue())

			cfg.GetBox().Backend = "buildah"
			_, ok = newBox().(*BuildahBox)
			Expect(ok).To(BeTrue())

			cfg.GetBox().Backend = "fchroot"
			_, ok = newBox().(*FchrootBox)
			Expect(ok).To(BeTrue())
		})

		It("Refuses the rootfs /", func() {
			b := NewNativeBox("sh", []string{}, []string{}, []string{},
				"/", false, true, true, config.NewAniseConfig(nil))
			Expect(b.Run()).To(HaveOccurred())
		})
	})

	Context("Arguments", func() {
		It("Refuses the mounts of the configuration with nobind", func() {
			if os.Geteuid() != 0 {
				Skip("root is required")
			}
			cfg := config.NewAniseConfig(nil)
			cfg.GetBox().NativeOpts = &config.NativeOpts{
				NoBind: true, Mounts: []string{"/a:/b"},
			}
			b := NewNativeBox("sh", []string{}, []string{}, []string{},
				GinkgoT().TempDir(), false, true, true, cfg)
			Expect(b.Run()).To(MatchError(ContainSubstring("nobind")))
		})

		It("Generates the arguments of the exec command", func() {
			b := NewNativeBox("sh", []string{"-c", "a b"}, []string{"/a:/b"},
				[]string{"FOO=1"}, "/rootfs", true, false, true,
				config.NewAniseConfig(nil)).(*NativeBox)
			Expect(b.execArgs(NativeBackend)).To(Equal([]string{
				"exec", "--rootfs", "/rootfs", "--entrypoint", "sh",
				"--backend", "native", "--stdin", "--stderr", "--decode",
				"--mount", "/a:/b", "--env", "FOO=1",
			}))
			Expect(b.encodedArgs()).To(Equal([]string{"LWM=", "YSBi"}))
		})

		It("Generates the flags of the options", func() {
			Expect((&config.NativeOpts{}).GetFlags()).To(BeEmpty())
			Expect((&config.NativeOpts{Arch: "arm64", Cpu: "max", NoBind: true}).GetFlags()).To(
				Equal([]string{"--arch=arm64", "--cpu=max", "--nobind"}))
		})
	})

	Context("User namespace", func() {
		It("Maintains the same ids", func() {
			f := filepath.Join(GinkgoT().TempDir(), "uid_map")
			Expect(os.WriteFile(f, []byte(
				"         0       1000          1\n         1     100000      65536\n"),
				0644)).ToNot(HaveOccurred())
			maps, err := identityMappings(f)
			Expect(err).ToNot(HaveOccurred())
			Expect(maps).To(Equal([]syscall.SysProcIDMap{
				{ContainerID: 0, HostID: 0, Size: 1},
				{ContainerID: 1, HostID: 1, Size: 65536},
			}))

			Expect(os.WriteFile(f, []byte("foo\n"), 0644)).ToNot(HaveOccurred())
			_, err = identityMappings(f)
			Expect(err).To(HaveOccurred())
		})
	})

	Context("Mounts", func() {
		It("Parses the host mounts", func() {
			source, target, err := parseHostMount("/a")
			Expect(err).ToNot(HaveOccurred())
			Expect([]string{source, target}).To(Equal([]string{"/a", "/a"}))

			source, target, err = parseHostMount("/a:/b")
			Expect(err).ToNot(HaveOccurred())
			Expect([]string{source, target}).To(Equal([]string{"/a", "/b"}))

			for _, m := range []string{"", ":/b", "/a:", "/a:/b:/c"} {
				_, _, err = parseHostMount(m)
				Expect(err).To(HaveOccurred())
			}
		})
	})

	Context("Architectures", func() {
		// Header of an aarch64 executable (ET_DYN).
		header, _ := hex.DecodeString("7f454c460201010000000000000000000300b700")

		// The same rules used by fchroot and QEMU.
		It("Generates the binfmt rules", func() {
			magic, mask := hostArchs["arm64"].binfmtRule()
			Expect(hex.EncodeToString(magic)).To(Equal("7f454c460201010000000000000000000200b700"))
			Expect(hex.EncodeToString(mask)).To(Equal("ffffffffffffff00fffffffffffffffffeffffff"))

			magic, mask = hostArchs["ppc64"].binfmtRule()
			Expect(hex.EncodeToString(magic)).To(Equal("7f454c4602020100000000000000000000020015"))
			Expect(hex.EncodeToString(mask)).To(Equal("ffffffffffffff00fffffffffffffffffffeffff"))
		})

		It("Detects the handlers usable from a chroot", func() {
			rule := "offset 0\nmagic 7f454c460201010000000000000000000200b700\n" +
				"mask ffffffffffffff00fffffffffffffffffeffffff\n"

			Expect(matchBinfmtHandler("enabled\nflags: OCF\n"+rule, header)).To(BeTrue())
			Expect(matchBinfmtHandler("enabled\nflags: OC\n"+rule, header)).To(BeFalse())
			Expect(matchBinfmtHandler("disabled\nflags: F\n"+rule, header)).To(BeFalse())

			other := append([]byte{}, header...)
			other[18] = 0x3e
			Expect(matchBinfmtHandler("enabled\nflags: F\n"+rule, other)).To(BeFalse())
			Expect(matchBinfmtHandler("enabled\nflags: F\n"+rule, header[:4])).To(BeFalse())
		})

		It("Parses the names", func() {
			for name, arch := range map[string]string{
				"arm64": "arm64", "aarch64": "arm64", "x86_64": "amd64", "i686": "386", "powerpc": "ppc",
			} {
				a, err := parseArch(name)
				Expect(err).ToNot(HaveOccurred())
				Expect(a).To(Equal(hostArchs[arch]))
			}
			_, err := parseArch("foo")
			Expect(err).To(MatchError(ContainSubstring("Supported values: 386, amd64")))
		})

		It("Uses the architecture of the options", func() {
			rootfs := GinkgoT().TempDir()
			cfg := config.NewAniseConfig(nil)
			target := func(arch string) (*boxTarget, error) {
				cfg.GetBox().NativeOpts = &config.NativeOpts{Arch: arch}
				return NewNativeBox("sh", []string{}, []string{}, []string{},
					rootfs, false, true, true, cfg).(*NativeBox).target()
			}
			foreign := "arm64"
			if runtime.GOARCH == foreign {
				foreign = "riscv64"
			}

			// Without binaries.
			t, err := target("")
			Expect(err).ToNot(HaveOccurred())
			Expect(t.needQemu()).To(BeFalse())
			t, err = target(foreign)
			Expect(err).ToNot(HaveOccurred())
			Expect(t.needQemu()).To(BeTrue())
			Expect(t.mismatch).To(BeEmpty())
			_, err = target("foo")
			Expect(err).To(HaveOccurred())

			// With a binary of the host.
			exe, err := os.ReadFile("/proc/self/exe")
			Expect(err).ToNot(HaveOccurred())
			Expect(os.MkdirAll(filepath.Join(rootfs, "bin"), 0755)).ToNot(HaveOccurred())
			Expect(os.WriteFile(filepath.Join(rootfs, "bin/sh"), exe, 0755)).ToNot(HaveOccurred())
			t, err = target(runtime.GOARCH)
			Expect(err).ToNot(HaveOccurred())
			Expect(t.needQemu()).To(BeFalse())
			Expect(t.binary).ToNot(BeEmpty())
			Expect(t.mismatch).To(BeEmpty())
			t, err = target(foreign)
			Expect(err).ToNot(HaveOccurred())
			Expect(t.needQemu()).To(BeTrue())
			Expect(t.binary).To(BeEmpty())
			Expect(t.mismatch).To(ContainSubstring("bin/sh"))
		})

		It("Generates the string to register QEMU", func() {
			Expect(binfmtRegisterString(hostArchs["arm64"], "/usr/bin/qemu")).To(Equal(
				`:anise-qemu-aarch64:M::` +
					`\x7f\x45\x4c\x46\x02\x01\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00\x02\x00\xb7\x00:` +
					`\xff\xff\xff\xff\xff\xff\xff\x00\xff\xff\xff\xff\xff\xff\xff\xff\xfe\xff\xff\xff:` +
					`/usr/bin/qemu:FC`))
		})

		It("Searches the handlers of the host", func() {
			dir := GinkgoT().TempDir()
			binary := filepath.Join(GinkgoT().TempDir(), "bin")
			Expect(os.WriteFile(binary, header, 0755)).ToNot(HaveOccurred())
			Expect(os.WriteFile(filepath.Join(dir, "status"), []byte("enabled\n"), 0644)).
				ToNot(HaveOccurred())
			Expect(hasBinfmtHandler(dir, binary)).To(BeFalse())
			Expect(hasBinfmtHandler(filepath.Join(dir, "missing"), binary)).To(BeFalse())

			Expect(os.WriteFile(filepath.Join(dir, "qemu-aarch64"), []byte(
				"enabled\nflags: F\noffset 0\nmagic 7f454c460201010000000000000000000200b700\n"+
					"mask ffffffffffffff00fffffffffffffffffeffffff\n"), 0644)).
				ToNot(HaveOccurred())
			Expect(hasBinfmtHandler(dir, binary)).To(BeTrue())
			Expect(hasArchHandler(dir, hostArchs["arm64"])).To(BeTrue())
			Expect(hasArchHandler(dir, hostArchs["riscv64"])).To(BeFalse())
		})

		It("Fails without QEMU", func() {
			GinkgoT().Setenv("PATH", GinkgoT().TempDir())
			_, err := findQemu(hostArchs["arm64"])
			Expect(err).To(MatchError(ContainSubstring("qemu-aarch64")))
			_, err = findQemu(elfArch{})
			Expect(err).To(MatchError(ContainSubstring("not supported")))
		})

		It("Detects the architecture following the links of the rootfs", func() {
			rootfs := GinkgoT().TempDir()
			exe, err := os.ReadFile("/proc/self/exe")
			Expect(err).ToNot(HaveOccurred())
			Expect(os.MkdirAll(filepath.Join(rootfs, "usr/bin"), 0755)).ToNot(HaveOccurred())
			Expect(os.WriteFile(filepath.Join(rootfs, "usr/bin/foo"), exe, 0755)).ToNot(HaveOccurred())
			Expect(os.Symlink("/usr/bin", filepath.Join(rootfs, "bin"))).ToNot(HaveOccurred())
			Expect(os.Symlink("foo", filepath.Join(rootfs, "usr/bin/sh"))).ToNot(HaveOccurred())

			arch, binary := detectRootfsArch(rootfs, "missing")
			Expect(binary).To(Equal(filepath.Join(rootfs, "usr/bin/foo")))
			Expect(arch.isNative()).To(BeTrue())

			_, binary = detectRootfsArch(GinkgoT().TempDir(), "sh")
			Expect(binary).To(Equal(""))
		})
	})
})
