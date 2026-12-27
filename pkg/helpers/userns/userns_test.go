/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package userns

import (
	"os"
	"os/user"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("User namespace", func() {

	u := &user.User{Username: "foo", Uid: "1000"}

	load := func(content string) ([]IdMap, error) {
		f := filepath.Join(GinkgoT().TempDir(), "subuid")
		Expect(os.WriteFile(f, []byte(content), 0644)).ToNot(HaveOccurred())
		return loadIdMaps(f, u, 1000)
	}

	It("Maps the user as root and all his ranges", func() {
		maps, err := load("bar:1:2\nfoo:20000:100\ninvalid\nfoo:50000:10\n")
		Expect(err).ToNot(HaveOccurred())
		Expect(maps).To(Equal([]IdMap{
			{ContainerID: 0, HostID: 1000, Size: 1},
			{ContainerID: 1, HostID: 20000, Size: 100},
			{ContainerID: 101, HostID: 50000, Size: 10},
		}))
	})

	It("Uses the uid if the name isn't present", func() {
		maps, err := load("1000:20000:100\n")
		Expect(err).ToNot(HaveOccurred())
		Expect(len(maps)).To(Equal(2))
		Expect(maps[1].HostID).To(Equal(20000))
	})

	It("Fails without ranges", func() {
		_, err := load("bar:1:2\nfoo:x:10\nfoo:1:0\n")
		Expect(err).To(HaveOccurred())
		_, err = loadIdMaps("/not/existing", u, 1000)
		Expect(err).To(HaveOccurred())
	})
})
