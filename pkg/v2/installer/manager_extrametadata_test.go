/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package installer

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	cfg "github.com/macaroni-os/anise/pkg/config"
	pkg "github.com/macaroni-os/anise/pkg/package"
	artifact "github.com/macaroni-os/anise/pkg/v2/compiler/types/artifact"
	wagon "github.com/macaroni-os/anise/pkg/v2/repository"
)

func TestDownloadPackageExtraMetadata(t *testing.T) {
	const content = "extra"

	// The search of the packages uses the global config.
	previous := cfg.AniseCfg.GetGeneral().Concurrency
	cfg.AniseCfg.GetGeneral().Concurrency = 1
	defer func() { cfg.AniseCfg.GetGeneral().Concurrency = previous }()

	for name, test := range map[string]struct {
		// Content of the local file and of the file of the repository.
		local, remote string
		checksum      bool
		// Content of the local file at the end.
		expected string
		requests int
		fail     bool
	}{
		"download":                  {"", content, true, content, 1, false},
		"download altered":          {"", "evil", true, "", 1, true},
		"download without checksum": {"", content, false, content, 1, false},
		"local":                     {content, "evil", true, content, 0, false},
		"local altered":             {"old", content, true, content, 1, false},
		"both altered":              {"old", "evil", true, "old", 1, true},
		"local without checksum":    {"old", content, false, "old", 0, false},
	} {
		t.Run(name, func(t *testing.T) {
			requests := 0
			server := httptest.NewServer(http.HandlerFunc(
				func(w http.ResponseWriter, r *http.Request) {
					requests++
					w.Write([]byte(test.remote))
				}))
			defer server.Close()

			dir := t.TempDir()
			c := cfg.NewAniseConfig(nil)
			c.GetSystem().Rootfs = dir
			c.GetSystem().DatabasePath = "/db"
			c.GetSystem().TmpDirBase = filepath.Join(dir, "tmp")

			w := wagon.NewWagonRepository(cfg.NewAniseRepository(
				"main", "http", "", []string{server.URL}, 0, true, true))
			w.Config = c
			repodir := c.GetSystem().GetRepoDatabaseDirPath("main")

			write := func(file, content string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(content), 0644); err != nil {
					t.Fatal(err)
				}
			}

			// Package of the repository
			p := &pkg.DefaultPackage{Name: "foo", Category: "test", Version: "1.0"}
			a := artifact.NewPackageArtifact("foo.package.tar")
			a.Runtime = p
			if test.checksum {
				file := filepath.Join(dir, "file")
				write(file, content)
				a.ExtraMetadataChecksums = artifact.Checksums{}
				err := a.ExtraMetadataChecksums.GenerateFile(file, artifact.DefaultHashes)
				if err != nil {
					t.Fatal(err)
				}
			}
			pkgdir := filepath.Join(repodir, "treefs", "test", "foo", "1.0")
			write(filepath.Join(pkgdir, "definition.yaml"), "name: foo")
			if err := a.WriteMetadataJson(filepath.Join(pkgdir, "metadata.json")); err != nil {
				t.Fatal(err)
			}

			// Installed package
			installed := artifact.NewPackageArtifact("")
			installed.Runtime = p
			local := filepath.Join(repodir, "extras", installed.GetExtraMetadataFileName())
			if test.local != "" {
				write(local, test.local)
			}

			err := NewArtifactsManager(c).DownloadPackageExtraMetadata(installed, w, false)
			if (err != nil) != test.fail {
				t.Errorf("unexpected result %v", err)
			}
			data, _ := os.ReadFile(local)
			if string(data) != test.expected {
				t.Errorf("unexpected content %q", data)
			}
			if requests != test.requests {
				t.Errorf("unexpected requests %d", requests)
			}
		})
	}
}
