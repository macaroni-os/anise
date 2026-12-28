/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package box

import (
	"path/filepath"

	"github.com/macaroni-os/anise/pkg/config"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Buildah box", func() {

	It("Checks the rootfs", func() {
		run := func(rootfs string) error {
			return NewBuildahBox("sh", []string{}, []string{}, []string{},
				rootfs, false, true, true, config.NewAniseConfig(nil)).Run()
		}
		Expect(run("/")).To(MatchError(ContainSubstring("isn't supported")))
		Expect(run(filepath.Join(GinkgoT().TempDir(), "missing"))).To(
			MatchError(ContainSubstring("does not exist")))
	})

	It("Fails without buildah", func() {
		GinkgoT().Setenv("PATH", GinkgoT().TempDir())
		Expect(NewBuildahBox("sh", []string{}, []string{}, []string{},
			GinkgoT().TempDir(), false, true, true,
			config.NewAniseConfig(nil)).Exec()).To(HaveOccurred())
	})

	It("Generates the flags of the options", func() {
		Expect((&config.BuildahOpts{}).GetFlags(nil, nil)).To(
			Equal([]string{"--network=host"}))
		Expect((&config.BuildahOpts{
			Isolation: "chroot",
			Args:      []string{"--cap-add=all"},
		}).GetFlags([]string{"/a:/b"}, []string{"FOO=a b"})).To(Equal([]string{
			"--network=host", "--isolation=chroot", "--volume=/a:/b",
			"--env=FOO=a b", "--cap-add=all",
		}))
	})
})
