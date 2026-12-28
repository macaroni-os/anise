/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/

package artifact

import (
	"crypto/sha256"
	"crypto/sha512"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	pkg "github.com/macaroni-os/anise/pkg/package"
	"github.com/macaroni-os/anise/pkg/v2/compiler/types/specs"

	"golang.org/x/crypto/blake2b"
)

func writeChecksumTestFile(t *testing.T, content string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "package.tar")
	if err := os.WriteFile(file, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestChecksumsGenerate(t *testing.T) {
	content := "package content"
	file := writeChecksumTestFile(t, content)

	a := NewPackageArtifact(file)
	a.CachePath = file
	if err := a.Hash(); err != nil {
		t.Fatal(err)
	}

	expected := Checksums{
		string(SHA256):  fmt.Sprintf("%x", sha256.Sum256([]byte(content))),
		string(SHA512):  fmt.Sprintf("%x", sha512.Sum512([]byte(content))),
		string(BLAKE2B): fmt.Sprintf("%x", blake2b.Sum512([]byte(content))),
	}
	if len(a.Checksums) != len(expected) {
		t.Fatalf("expected %v, got %v", expected, a.Checksums)
	}
	for k, v := range expected {
		if a.Checksums[k] != v {
			t.Errorf("for %s expected %s, got %s", k, v, a.Checksums[k])
		}
	}
}

func TestChecksumsCompare(t *testing.T) {
	for _, test := range []struct {
		name     string
		sums     Checksums
		expected Checksums
		fail     bool
	}{
		{
			name:     "nothing to verify",
			sums:     Checksums{"sha256": "a"},
			expected: Checksums{},
		},
		{
			name:     "only md5 to verify",
			sums:     Checksums{"sha256": "a"},
			expected: Checksums{"md5": "b"},
		},
		{
			name:     "sha256 matched",
			sums:     Checksums{"sha256": "a", "sha512": "b"},
			expected: Checksums{"sha256": "a"},
		},
		{
			name:     "all algorithms matched",
			sums:     Checksums{"sha256": "a", "sha512": "b", "blake2b": "c"},
			expected: Checksums{"sha256": "a", "sha512": "b", "blake2b": "c"},
		},
		{
			name:     "one algorithm not matched",
			sums:     Checksums{"sha256": "a", "sha512": "x"},
			expected: Checksums{"sha256": "a", "sha512": "b"},
			fail:     true,
		},
		{
			name:     "no common algorithm",
			sums:     Checksums{"md5": "a", "sha512": "b"},
			expected: Checksums{"sha256": "c"},
			fail:     true,
		},
		{
			name:     "md5 mismatch is ignored",
			sums:     Checksums{"sha256": "a", "md5": "x"},
			expected: Checksums{"sha256": "a", "md5": "y"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := test.sums.Compare(test.expected)
			if test.fail && err == nil {
				t.Error("expected error")
			} else if !test.fail && err != nil {
				t.Errorf("unexpected error: %s", err.Error())
			}
		})
	}
}

func TestVerify(t *testing.T) {
	content := "package content"
	sha := fmt.Sprintf("%x", sha256.Sum256([]byte(content)))

	for _, test := range []struct {
		name              string
		checksums         Checksums
		downloadChecksums Checksums
		missingFile       bool
		fail              bool
	}{
		{
			name:      "legacy repository with only sha256",
			checksums: Checksums{"sha256": sha},
		},
		{
			name:      "wrong sha256",
			checksums: Checksums{"sha256": "wrong"},
			fail:      true,
		},
		{
			name:        "no checksums to verify",
			checksums:   Checksums{},
			missingFile: true,
		},
		{
			name:              "checksums calculated on download",
			checksums:         Checksums{"sha256": "abc"},
			downloadChecksums: Checksums{"sha256": "abc"},
			missingFile:       true,
		},
		{
			name:              "wrong checksums calculated on download",
			checksums:         Checksums{"sha256": "abc"},
			downloadChecksums: Checksums{"sha256": "def"},
			missingFile:       true,
			fail:              true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "missing.tar")
			if !test.missingFile {
				file = writeChecksumTestFile(t, content)
			}

			a := NewPackageArtifact(file)
			a.CachePath = file
			a.Checksums = test.checksums
			if test.downloadChecksums != nil {
				a.SetDownloadChecksums(test.downloadChecksums)
			}

			err := a.Verify()
			if test.fail && err == nil {
				t.Error("expected error")
			} else if !test.fail && err != nil {
				t.Errorf("unexpected error: %s", err.Error())
			}
		})
	}
}

func TestExtraMetadataChecksums(t *testing.T) {
	dir := t.TempDir()
	a := NewPackageArtifact(filepath.Join(dir, "foo-test-1.0.package.tar"))
	if err := os.WriteFile(a.Path, []byte("package"), 0644); err != nil {
		t.Fatal(err)
	}
	a.CompileSpec = &specs.CompilationSpec{Package: &pkg.DefaultPackage{
		Name: "foo", Category: "test", Version: "1.0"}}
	a.TreePath = ""
	a.Metadata = NewExtraMetadata()

	if err := a.WriteExtraMetadata(dir); err != nil {
		t.Fatal(err)
	}
	metadata := filepath.Join(dir, "metadata.yaml")
	if err := a.WriteYaml(metadata); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(metadata)
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewPackageArtifactFromYaml(data)
	if err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(filepath.Join(dir, a.GetExtraMetadataFileName()))
	if err != nil {
		t.Fatal(err)
	}
	expected := Checksums{
		string(SHA256):  fmt.Sprintf("%x", sha256.Sum256(data)),
		string(SHA512):  fmt.Sprintf("%x", sha512.Sum512(data)),
		string(BLAKE2B): fmt.Sprintf("%x", blake2b.Sum512(data)),
	}
	if !reflect.DeepEqual(b.ExtraMetadataChecksums, expected) {
		t.Errorf("expected %v, got %v", expected, b.ExtraMetadataChecksums)
	}
}
