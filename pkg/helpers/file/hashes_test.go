/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/

package file_test

import (
	"crypto/md5"
	"crypto/sha256"
	"crypto/sha512"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	fileHelper "github.com/macaroni-os/anise/pkg/helpers/file"

	"github.com/geaaru/tar-formers/pkg/tools"
	. "github.com/onsi/gomega"
	"golang.org/x/crypto/blake2b"
)

func TestFileHashesReader(t *testing.T) {
	g := NewWithT(t)
	// Bigger than the internal buffers to read the file in more steps.
	data := make([]byte, 100*1024)
	for i := range data {
		data[i] = byte(i % 251)
	}
	file := filepath.Join(t.TempDir(), "file")
	g.Expect(os.WriteFile(file, data, 0644)).To(Succeed())

	// Default algorithms
	reader, err := fileHelper.GetFileHashes(file)
	g.Expect(err).ToNot(HaveOccurred())
	g.Expect(reader.Size()).To(Equal(int64(len(data))))
	g.Expect(reader.MD5()).To(Equal(fmt.Sprintf("%x", md5.Sum(data))))
	g.Expect(reader.Sha512()).To(Equal(fmt.Sprintf("%x", sha512.Sum512(data))))
	g.Expect(reader.Blake2b()).To(Equal(fmt.Sprintf("%x", blake2b.Sum512(data))))
	g.Expect(reader.Sha256()).To(Equal(""))

	// Selected algorithms
	reader, err = fileHelper.GetFileHashesWithAlgos(file,
		[]string{tools.HashSha256, tools.HashBlake2b})
	g.Expect(err).ToNot(HaveOccurred())
	g.Expect(reader.Checksums()).To(Equal(map[string]string{
		tools.HashSha256:  fmt.Sprintf("%x", sha256.Sum256(data)),
		tools.HashBlake2b: fmt.Sprintf("%x", blake2b.Sum512(data)),
	}))

	// Unsupported algorithm
	_, err = fileHelper.GetFileHashesWithAlgos(file, []string{"sha1"})
	g.Expect(err).To(HaveOccurred())
}
