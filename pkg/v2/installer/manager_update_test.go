/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package installer

import (
	"path/filepath"
	"testing"

	cfg "github.com/macaroni-os/anise/pkg/config"
	pkg "github.com/macaroni-os/anise/pkg/package"
)

func TestFindAnisePackage(t *testing.T) {
	type installed struct {
		p     *pkg.DefaultPackage
		files []string
	}

	for _, test := range []struct {
		name     string
		packages []installed
		expected string
		fail     bool
	}{
		{
			name: "package with the anise binary",
			packages: []installed{
				{pkg.NewPackageWithCatThin("seed", "mark-base", "0.20261031"), []string{"etc/os-release"}},
				{pkg.NewPackageWithCatThin("app-admin", "anise", "0.45.4"), []string{"usr/bin/anise", "etc/anise/anise.yaml"}},
				{pkg.NewPackageWithCatThin("app-admin", "anise-build", "0.46.0"), []string{"usr/bin/anise-build"}},
			},
			expected: "app-admin/anise",
		},
		{
			name: "package with a different name",
			packages: []installed{
				{pkg.NewPackageWithCatThin("system", "anise-ng", "1.0"), []string{"usr/bin/anise"}},
			},
			expected: "system/anise-ng",
		},
		{
			name: "no package with the anise binary",
			packages: []installed{
				{pkg.NewPackageWithCatThin("app-admin", "anise-build", "0.46.0"), []string{"usr/bin/anise-build"}},
			},
			fail: true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			db := pkg.NewBoltDatabase(filepath.Join(t.TempDir(), "anise.db"))
			defer db.Close()

			for _, i := range test.packages {
				if _, err := db.CreatePackage(i.p); err != nil {
					t.Fatal(err)
				}
				err := db.SetPackageFiles(&pkg.PackageFile{
					PackageFingerprint: i.p.GetFingerPrint(),
					Files:              i.files,
				})
				if err != nil {
					t.Fatal(err)
				}
			}

			config := cfg.NewAniseConfig(nil)
			config.GetSystem().Rootfs = t.TempDir()
			m := NewArtifactsManager(config)
			m.Database = db

			p, err := m.FindAnisePackage()
			if test.fail {
				if err == nil {
					t.Fatalf("expected error, got %s", p.HumanReadableString())
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if p.PackageName() != test.expected {
				t.Errorf("expected %s, got %s", test.expected, p.PackageName())
			}
		})
	}
}
