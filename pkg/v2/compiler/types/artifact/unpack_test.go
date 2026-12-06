/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/

package artifact

import (
	"archive/tar"
	"os"
	"path/filepath"
	"testing"

	. "github.com/macaroni-os/anise/pkg/config"

	tarf "github.com/geaaru/tar-formers/pkg/executor"
	tarf_specs "github.com/geaaru/tar-formers/pkg/specs"
	tarf_tools "github.com/geaaru/tar-formers/pkg/tools"
)

func writeUnpackTestTarball(t *testing.T, files map[string]string) string {
	t.Helper()

	tarball := filepath.Join(t.TempDir(), "pkg.tar")
	fd, err := os.Create(tarball)
	if err != nil {
		t.Fatal(err)
	}
	defer fd.Close()

	tw := tar.NewWriter(fd)
	for name, content := range files {
		err := tw.WriteHeader(&tar.Header{
			Name:     name,
			Mode:     0644,
			Size:     int64(len(content)),
			Typeflag: tar.TypeReg,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}

	return tarball
}

// An upgrade unpacks the new version on files already present on the
// target: only the protected files must create the ._cfg files.
func TestUnpackProtectedFiles(t *testing.T) {
	if tarf.GetOptimusPrime() == nil {
		tarf.SetDefaultTarFormers(tarf.NewTarFormers(tarf_specs.NewConfig(nil)))
	}

	origConfs := AniseCfg.ConfigProtectConfFiles
	origSkip := AniseCfg.ConfigProtectSkip
	defer func() {
		AniseCfg.ConfigProtectConfFiles = origConfs
		AniseCfg.ConfigProtectSkip = origSkip
	}()
	AniseCfg.ConfigProtectSkip = false
	AniseCfg.ConfigProtectConfFiles = nil
	AniseCfg.AddConfigProtectConfFile(&ConfigProtectConfFile{
		Name:        "etc",
		Directories: []string{"/etc/"},
	})

	for _, test := range []struct {
		name  string
		files map[string]string
	}{
		{
			name: "protected and not protected files",
			files: map[string]string{
				"etc/a.conf":                    "new conf",
				"var/db/pkg/cat/foo-1/CONTENTS": "new contents",
			},
		},
		{
			// Without protected files in the package no file
			// must be handled as protected.
			name: "only not protected files",
			files: map[string]string{
				"var/db/pkg/cat/foo-1/CONTENTS": "new contents",
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			rootfs := t.TempDir()

			// Files of the previous version still present on target.
			for _, f := range []string{"etc/a.conf", "var/db/pkg/cat/foo-1/CONTENTS"} {
				target := filepath.Join(rootfs, f)
				if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(target, []byte("old"), 0644); err != nil {
					t.Fatal(err)
				}
			}

			a := NewPackageArtifact("pkg.tar")
			a.CachePath = writeUnpackTestTarball(t, test.files)
			a.CompressionType = tarf_tools.None
			for f := range test.files {
				a.Files = append(a.Files, f)
			}

			if err := a.Unpack(rootfs, false); err != nil {
				t.Fatal(err)
			}

			// The not protected file is overwritten.
			data, err := os.ReadFile(filepath.Join(rootfs, "var/db/pkg/cat/foo-1/CONTENTS"))
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != "new contents" {
				t.Errorf("expected not protected file overwritten, got %q", string(data))
			}
			if _, err := os.Stat(filepath.Join(rootfs,
				"var/db/pkg/cat/foo-1/._cfg0001_CONTENTS")); err == nil {
				t.Error("unexpected ._cfg file for a not protected file")
			}

			if _, ok := test.files["etc/a.conf"]; !ok {
				return
			}

			// The protected file is preserved and the new version
			// is written as ._cfg file.
			data, err = os.ReadFile(filepath.Join(rootfs, "etc/a.conf"))
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != "old" {
				t.Errorf("expected protected file preserved, got %q", string(data))
			}
			data, err = os.ReadFile(filepath.Join(rootfs, "etc/._cfg0001_a.conf"))
			if err != nil {
				t.Fatalf("expected ._cfg file for the protected file: %s", err)
			}
			if string(data) != "new conf" {
				t.Errorf("unexpected ._cfg content %q", string(data))
			}
		})
	}
}
