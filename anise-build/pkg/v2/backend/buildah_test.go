/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package backend

import (
	"archive/tar"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/macaroni-os/anise/pkg/config"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Buildah backend", func() {
	mtime := time.Unix(1262304000, 0)

	write := func(dir, name, content string) {
		path := filepath.Join(dir, name)
		Expect(os.MkdirAll(filepath.Dir(path), 0755)).To(Succeed())
		Expect(os.WriteFile(path, []byte(content), 0644)).To(Succeed())
		Expect(os.Chtimes(path, mtime, mtime)).To(Succeed())
	}

	read := func(dir, name string) string {
		data, err := os.ReadFile(filepath.Join(dir, name))
		Expect(err).ToNot(HaveOccurred())
		return string(data)
	}

	// merge extracts the directories over the target like the
	// creation of the requires image.
	merge := func(target string, dirs ...string) error {
		b := &Buildah{Dockerv3: &Dockerv3{Config: config.NewAniseConfig(nil)}}
		reader, writer := io.Pipe()
		go func() {
			tw := tar.NewWriter(writer)
			filter := newMergeFilter()
			for idx := len(dirs) - 1; idx >= 0; idx-- {
				err := b.writeRootfs(tw, dirs[idx], filter)
				if err != nil {
					writer.CloseWithError(err)
					return
				}
			}
			writer.CloseWithError(tw.Close())
		}()
		defer reader.Close()
		return b.extractRootfs(reader, target)
	}

	It("Is selectable without changes on the docker backend", func() {
		b, err := NewBackend(BuildahBackend, config.NewAniseConfig(nil))
		Expect(err).ToNot(HaveOccurred())
		Expect(b).To(BeAssignableToTypeOf(&Buildah{}))

		b, err = NewBackend(DockerBackend, config.NewAniseConfig(nil))
		Expect(err).ToNot(HaveOccurred())
		Expect(b).To(BeAssignableToTypeOf(&Dockerv3{}))
	})

	It("Splits the copy of the requires", func() {
		base, images, steps := splitCopySteps(
			"FROM r:1\nCOPY --from=r:2 / /\nCOPY --from=r:3 / /\n" +
				"COPY --from=r:4 /foo /\nCOPY --from=r:5 / /\nRUN foo")
		Expect(base).To(Equal("r:1"))
		Expect(images).To(Equal([]string{"r:2", "r:3"}))
		Expect(steps).To(Equal(
			"COPY --from=r:4 /foo /\nCOPY --from=r:5 / /\nRUN foo"))

		_, images, _ = splitCopySteps("FROM scratch\nCOPY . /anisebuild")
		Expect(images).To(BeEmpty())
	})

	It("Merges the directories", func() {
		if os.Geteuid() != 0 {
			Skip("root is required")
		}
		target, a, b := GinkgoT().TempDir(), GinkgoT().TempDir(), GinkgoT().TempDir()

		write(target, "etc/base", "base")
		write(target, "etc/shared", "base")
		write(a, "etc/shared", "a")
		Expect(os.Link(filepath.Join(a, "etc/shared"),
			filepath.Join(a, "etc/zlink"))).To(Succeed())
		write(a, "bin/su", "su")
		Expect(os.Chown(filepath.Join(a, "bin/su"), 0, 250)).To(Succeed())
		Expect(os.Chmod(filepath.Join(a, "bin/su"), 0755|os.ModeSetuid)).To(Succeed())
		Expect(syscall.Mkfifo(filepath.Join(a, "fifo"), 0600)).To(Succeed())
		write(b, "etc/shared", "b")
		Expect(os.Symlink("/etc/shared", filepath.Join(b, "abs"))).To(Succeed())
		Expect(os.Chmod(filepath.Join(b, "etc"), 0700)).To(Succeed())
		Expect(os.Chtimes(filepath.Join(b, "etc"), mtime, mtime)).To(Succeed())

		Expect(merge(target, a, b)).To(Succeed())

		// The last directory wins.
		Expect(read(target, "etc/shared")).To(Equal("b"))
		Expect(read(target, "etc/base")).To(Equal("base"))
		// The hardlink to a replaced file keeps the original content.
		Expect(read(target, "etc/zlink")).To(Equal("a"))
		link, err := os.Readlink(filepath.Join(target, "abs"))
		Expect(err).ToNot(HaveOccurred())
		Expect(link).To(Equal("/etc/shared"))

		info, err := os.Lstat(filepath.Join(target, "bin/su"))
		Expect(err).ToNot(HaveOccurred())
		Expect(info.Mode()).To(Equal(0755 | os.ModeSetuid))
		Expect(info.Sys().(*syscall.Stat_t).Gid).To(Equal(uint32(250)))
		Expect(info.ModTime().Unix()).To(Equal(mtime.Unix()))

		info, err = os.Lstat(filepath.Join(target, "etc"))
		Expect(err).ToNot(HaveOccurred())
		Expect(info.Mode().Perm()).To(Equal(os.FileMode(0700)))
		Expect(info.ModTime().Unix()).To(Equal(mtime.Unix()))

		info, err = os.Lstat(filepath.Join(target, "fifo"))
		Expect(err).ToNot(HaveOccurred())
		Expect(info.Mode() & os.ModeNamedPipe).ToNot(BeZero())
	})

	It("Rejects directories and links with the same path", func() {
		if os.Geteuid() != 0 {
			Skip("root is required")
		}
		outside := GinkgoT().TempDir()
		link, dir := GinkgoT().TempDir(), GinkgoT().TempDir()
		Expect(os.Symlink(outside, filepath.Join(link, "x"))).To(Succeed())
		write(dir, "x/f", "f")

		for _, dirs := range [][]string{{link, dir}, {dir, link}} {
			Expect(merge(GinkgoT().TempDir(), dirs...)).ToNot(Succeed())
			// The first directory is the base image.
			Expect(merge(dirs[0], dirs[1])).ToNot(Succeed())
		}

		// Nothing is written outside of the target.
		files, err := os.ReadDir(outside)
		Expect(err).ToNot(HaveOccurred())
		Expect(files).To(BeEmpty())
	})
})
