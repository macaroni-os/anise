/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package installer

import (
	"os"
	"path/filepath"
	"testing"

	cfg "github.com/macaroni-os/anise/pkg/config"
	repos "github.com/macaroni-os/anise/pkg/v2/repository"
)

func TestRemovePackageFilesDirectorySymlink(t *testing.T) {
	const linkPath = "usr/lib"
	const targetPath = "usr/a-lib64"

	for _, test := range []struct {
		name       string
		linkTarget string
		pruneOnly  bool
		keepFile   bool
	}{
		{
			name:       "listed link to non-empty directory",
			linkTarget: "a-lib64",
			keepFile:   true,
		},
		{
			name:       "link encountered when pruning parent directories",
			linkTarget: "a-lib64",
			pruneOnly:  true,
			keepFile:   true,
		},
		{
			name:       "absolute link resolved inside the rootfs",
			linkTarget: "/" + targetPath,
			keepFile:   true,
		},
		{
			name:       "target emptied through its real path",
			linkTarget: "a-lib64",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			target := filepath.Join(root, targetPath)
			owned := filepath.Join(target, "owned.so")
			keep := filepath.Join(target, "keep.so")
			link := filepath.Join(root, linkPath)
			if err := os.MkdirAll(target, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(test.linkTarget, link); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(owned, []byte("package file"), 0644); err != nil {
				t.Fatal(err)
			}
			if test.keepFile {
				if err := os.WriteFile(keep, []byte("other file"), 0644); err != nil {
					t.Fatal(err)
				}
			}

			config := cfg.NewAniseConfig(nil)
			config.GetSystem().Rootfs = root
			config.GetSystem().DatabasePath = "var/db/anise"
			manager := NewArtifactsManager(config)
			files := []string{linkPath, targetPath + "/owned.so"}
			if test.pruneOnly {
				files = []string{linkPath + "/owned.so"}
			}
			stone := &repos.Stone{Name: "example", Category: "app-test", Version: "1", Files: files}
			if err := manager.removePackageFiles(stone, root, false); err != nil {
				t.Fatal(err)
			}

			if test.keepFile {
				if got, err := os.Readlink(link); err != nil || got != test.linkTarget {
					t.Errorf("Readlink(%q) = %q, %v, want %q", link, got, err, test.linkTarget)
				}
			} else if _, err := os.Lstat(link); !os.IsNotExist(err) {
				t.Errorf("expected link to be removed, Lstat returned %v", err)
			}
			if _, err := os.Stat(owned); !os.IsNotExist(err) {
				t.Errorf("expected package file to be removed, Stat returned %v", err)
			}
			if test.keepFile {
				if got, err := os.ReadFile(keep); err != nil || string(got) != "other file" {
					t.Errorf("expected other file to survive, ReadFile returned %q, %v", got, err)
				}
			}
		})
	}
}

func TestRemovePackageFilesPreserveSystemEssentialData(t *testing.T) {
	files := []string{
		"var/db/anise/essential.db",
		"var/db/anise/link.db",
		"var/db/anise-other/file",
		"var/cache/anise/packages/pkg.tar.zst",
		"usr/bin/app",
		"usr/bin/link",
	}

	for _, test := range []struct {
		name      string
		preserve  bool
		preserved []string
	}{
		{
			name:     "preserve essential data",
			preserve: true,
			preserved: []string{
				"var/db/anise/essential.db",
				"var/db/anise/link.db",
				"var/cache/anise/packages/pkg.tar.zst",
			},
		},
		{
			name:      "remove essential data",
			preserve:  false,
			preserved: []string{},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			for _, f := range files {
				path := filepath.Join(root, f)
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if filepath.Base(f) == "link.db" || filepath.Base(f) == "link" {
					if err := os.Symlink("target", path); err != nil {
						t.Fatal(err)
					}
				} else if err := os.WriteFile(path, []byte("file"), 0644); err != nil {
					t.Fatal(err)
				}
			}

			config := cfg.NewAniseConfig(nil)
			config.GetSystem().Rootfs = root
			config.GetSystem().DatabasePath = "/var/db/anise"
			config.GetSystem().PkgsCachePath = filepath.Join(root, "var/cache/anise/packages")
			manager := NewArtifactsManager(config)
			stone := &repos.Stone{Name: "example", Category: "app-test", Version: "1", Files: files}
			if err := manager.removePackageFiles(stone, root, test.preserve); err != nil {
				t.Fatal(err)
			}

			preserved := map[string]bool{}
			for _, f := range test.preserved {
				preserved[f] = true
			}
			for _, f := range files {
				_, err := os.Lstat(filepath.Join(root, f))
				if preserved[f] && err != nil {
					t.Errorf("expected %s to be preserved, Lstat returned %v", f, err)
				} else if !preserved[f] && !os.IsNotExist(err) {
					t.Errorf("expected %s to be removed, Lstat returned %v", f, err)
				}
			}
		})
	}
}
