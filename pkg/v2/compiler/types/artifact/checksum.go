/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/

package artifact

import (
	fileHelper "github.com/macaroni-os/anise/pkg/helpers/file"

	"github.com/geaaru/tar-formers/pkg/tools"
	"github.com/pkg/errors"
)

type HashImplementation string

const (
	MD5     HashImplementation = tools.HashMd5
	SHA256  HashImplementation = tools.HashSha256
	SHA512  HashImplementation = tools.HashSha512
	BLAKE2B HashImplementation = tools.HashBlake2b
)

// DefaultHashes are the algorithms generated for the packages.
// The sha256 is maintained to permit the verification of the
// existing repositories until it will be dismissed.
var DefaultHashes = []HashImplementation{SHA256, SHA512, BLAKE2B}

type Checksums map[string]string

func hashNames(algos []HashImplementation) []string {
	ans := []string{}
	for _, t := range algos {
		ans = append(ans, string(t))
	}
	return ans
}

// IsVerificationHash returns true if the algorithm could be used
// to verify an artifact. The md5 is ignored because it's weak.
func IsVerificationHash(t HashImplementation) bool {
	switch t {
	case SHA256, SHA512, BLAKE2B:
		return true
	default:
		return false
	}
}

// Generate generates all Checksums supported for the artifact
func (c *Checksums) Generate(a *PackageArtifact) error {
	return c.GenerateFile(a.CachePath, DefaultHashes)
}

// GenerateFile generates the checksums of the selected
// algorithms reading the file only one time.
func (c *Checksums) GenerateFile(file string, algos []HashImplementation) error {
	reader, err := fileHelper.GetFileHashesWithAlgos(file, hashNames(algos))
	if err != nil {
		return err
	}

	for t, sum := range reader.Checksums() {
		(*c)[t] = sum
	}

	return nil
}

// VerificationHashes returns the algorithms available in the
// checksums that could be used to verify an artifact.
func (c Checksums) VerificationHashes() []HashImplementation {
	ans := []HashImplementation{}
	// Using the order of the default hashes.
	for _, t := range DefaultHashes {
		if _, ok := c[string(t)]; ok && IsVerificationHash(t) {
			ans = append(ans, t)
		}
	}
	return ans
}

// Compare checks the checksums with the expected checksums d.
// All the verification algorithms available in both are compared.
// If d contains verification algorithms but none is available
// in c the comparison fails.
func (c Checksums) Compare(d Checksums) error {
	expected := d.VerificationHashes()
	if len(expected) == 0 {
		// POST: nothing to verify.
		return nil
	}

	matched := 0
	for _, t := range expected {
		v, ok := c[string(t)]
		if !ok {
			continue
		}
		if v != d[string(t)] {
			return errors.New("Checksum mismsatch")
		}
		matched++
	}

	if matched == 0 {
		return errors.New("No common checksum algorithm to verify")
	}

	return nil
}
