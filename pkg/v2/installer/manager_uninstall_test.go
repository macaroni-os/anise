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
	pkg "github.com/macaroni-os/anise/pkg/package"
)

func TestUninstallWithProvides(t *testing.T) {
	for _, test := range []struct {
		name          string
		selector      *pkg.DefaultPackage
		noDeps        bool
		withProvider2 bool
		fail          bool
	}{
		{
			name:     "provides name without version",
			selector: pkg.NewPackageWithCatThin("app-admin", "anise", ">=0"),
			noDeps:   true,
		},
		{
			name:     "provides name with dependencies check",
			selector: pkg.NewPackageWithCatThin("app-admin", "anise", ">=0"),
		},
		{
			name:     "provides name with matched version",
			selector: pkg.NewPackageWithCatThin("app-admin", "anise", "0.42.3"),
			noDeps:   true,
		},
		{
			name:     "provides name with not matched version",
			selector: pkg.NewPackageWithCatThin("app-admin", "anise", ">=1.0"),
			noDeps:   true,
			fail:     true,
		},
		{
			name:     "package not installed and not provided",
			selector: pkg.NewPackageWithCatThin("app-admin", "other", ">=0"),
			noDeps:   true,
			fail:     true,
		},
		{
			name:          "provides name with multiple providers",
			selector:      pkg.NewPackageWithCatThin("app-admin", "anise", ">=0"),
			noDeps:        true,
			withProvider2: true,
			fail:          true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			rootfs := t.TempDir()
			dbPath := filepath.Join(t.TempDir(), "anise.db")

			// Install system/anise that provides app-admin/anise.
			db := pkg.NewBoltDatabase(dbPath)
			createPackage := func(name, file string) {
				t.Helper()
				p := pkg.NewPackageWithCatThin("system", name, "0.42.3")
				p.Provides = []*pkg.DefaultPackage{
					pkg.NewPackageWithCatThin("app-admin", "anise", "0.42.3"),
				}
				if _, err := db.CreatePackage(p); err != nil {
					t.Fatal(err)
				}
				err := db.SetPackageFiles(&pkg.PackageFile{
					PackageFingerprint: p.GetFingerPrint(),
					Files:              []string{file},
				})
				if err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Join(rootfs, "usr/bin"), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(rootfs, file), []byte(name), 0755); err != nil {
					t.Fatal(err)
				}
			}
			createPackage("anise", "usr/bin/anise")
			if test.withProvider2 {
				createPackage("anise-ng", "usr/bin/anise-ng")
			}

			// Reopen the database as a new process: the provides
			// map of the bolt database is not available.
			db.Close()
			db = pkg.NewBoltDatabase(dbPath)
			defer db.Close()

			config := cfg.NewAniseConfig(nil)
			config.GetSystem().Rootfs = rootfs
			config.GetSystem().DatabasePath = "var/db/anise"
			m := NewArtifactsManager(config)
			m.Database = db

			err := m.Uninstall(&UninstallOpts{
				NoDeps:         test.noDeps,
				SkipFinalizers: true,
			}, rootfs, test.selector)

			if test.fail {
				if err == nil {
					t.Fatal("expected error")
				}
				if len(db.World()) == 0 {
					t.Error("unexpected packages removed")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}

			if len(db.World()) != 0 {
				t.Errorf("expected system/anise removed, got %v", db.World())
			}
			if _, err := os.Lstat(filepath.Join(rootfs, "usr/bin/anise")); !os.IsNotExist(err) {
				t.Errorf("expected file usr/bin/anise removed")
			}
		})
	}
}
