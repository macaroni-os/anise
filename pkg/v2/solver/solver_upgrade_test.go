/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package solver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/macaroni-os/anise/pkg/config"
	pkg "github.com/macaroni-os/anise/pkg/package"
	artifact "github.com/macaroni-os/anise/pkg/v2/compiler/types/artifact"
	wagon "github.com/macaroni-os/anise/pkg/v2/repository"
)

func TestUpgradeWithProvides(t *testing.T) {
	for _, test := range []struct {
		name                string
		legacyInRepo        bool
		replacementOnSystem bool
		noDeps              bool
	}{
		{name: "newer provided version", legacyInRepo: true},
		{name: "newer provided version with nodeps", legacyInRepo: true, noDeps: true},
		{name: "update installed provider with nodeps", replacementOnSystem: true, noDeps: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Use a temporary rootfs and a local repository for each case.
			cfg := config.NewAniseConfig(nil)
			cfg.System.Rootfs = t.TempDir()
			cfg.System.DatabasePath = "db"
			cfg.General.Concurrency = 2
			cfg.SystemRepositories = []config.AniseRepository{{
				Name: "test", Type: "disk", Enable: true, Cached: true,
			}}
			oldCfg := config.AniseCfg
			config.AniseCfg = cfg
			t.Cleanup(func() { config.AniseCfg = oldCfg })

			// The provider's own version is older than the installed version.
			// Its provides entry advertises a newer version of the legacy package.
			legacy := pkg.NewPackageWithCatThin("macaroni", "entities-catalog", "2")
			replacement := pkg.NewPackageWithCatThin("app-admin", "entities-catalog", "1")
			replacement.Provides = []*pkg.DefaultPackage{
				pkg.NewPackageWithCatThin("macaroni", "entities-catalog", "3"),
			}

			// Publish the artifacts and index the provider under the legacy name.
			repoDir := cfg.System.GetRepoDatabaseDirPath("test")
			treeDir := filepath.Join(repoDir, "treefs")
			write := func(path string, data []byte) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, data, 0644); err != nil {
					t.Fatal(err)
				}
			}
			write(filepath.Join(repoDir, "repository.yaml"), []byte("name: test\n"))
			writeArtifact := func(p *pkg.DefaultPackage) {
				t.Helper()
				dir := filepath.Join(treeDir, p.Category, p.Name, p.Version)
				data, err := json.Marshal(&artifact.PackageArtifact{Runtime: p})
				if err != nil {
					t.Fatal(err)
				}
				write(filepath.Join(dir, "metadata.json"), data)
				write(filepath.Join(dir, "definition.yaml"), []byte("{}\n"))
			}
			writeArtifact(replacement)
			if test.legacyInRepo {
				writeArtifact(legacy)
			}
			provides := wagon.NewWagonProvides()
			provides.Add(legacy.PackageName(), replacement)
			if err := provides.WriteProvidesYAML(filepath.Join(treeDir, "provides.yaml")); err != nil {
				t.Fatal(err)
			}

			// Seed the installed packages. Some cases start with both names installed.
			db := pkg.NewInMemoryDatabase(false)
			if _, err := db.CreatePackage(legacy); err != nil {
				t.Fatal(err)
			}
			if test.replacementOnSystem {
				previous := pkg.NewPackageWithCatThin("app-admin", "entities-catalog", "0")
				if _, err := db.CreatePackage(previous); err != nil {
					t.Fatal(err)
				}
			}
			// Compute the upgrade plan with the dependency mode for this case.
			s := NewSolver(cfg, &SolverOpts{NoDeps: test.noDeps, IgnoreMasks: true})
			s.SetDatabase(db)
			remove, update, install, err := s.Upgrade()
			if err != nil {
				t.Fatal(err)
			}
			// The plan must remove the legacy package and select the provider once.
			// An installed provider should be updated in place.
			if !remove.IsPresent(&artifact.PackageArtifact{Runtime: legacy}) {
				t.Errorf("missing removal of %s", legacy.HumanReadableString())
			}
			selected := install
			if test.replacementOnSystem {
				selected = update
			}
			if len(selected.Artifacts) != 1 || !selected.Artifacts[0].GetPackage().Matches(replacement) {
				t.Errorf("expected %s to be selected once, got %v",
					replacement.HumanReadableString(), selected.Artifacts)
			}
		})
	}
}

func TestUpgradeSelectedPackages(t *testing.T) {
	for _, test := range []struct {
		name     string
		provider bool
		remove   []string
		update   []string
		install  []string
	}{
		{
			name:   "update only the selected package",
			remove: []string{"app-admin/anise-1"},
			update: []string{"app-admin/anise-2"},
		},
		{
			name:     "selected package replaced by a provider",
			provider: true,
			remove:   []string{"app-admin/anise-1"},
			install:  []string{"system/anise-ng-2"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			repo := newTestRepo(t)
			if test.provider {
				provider := pkg.NewPackageWithCatThin("system", "anise-ng", "2")
				provider.Provides = []*pkg.DefaultPackage{
					pkg.NewPackageWithCatThin("app-admin", "anise", "2"),
				}
				repo.AddArtifact(provider)
			} else {
				repo.AddArtifact(pkg.NewPackageWithCatThin("app-admin", "anise", "2"))
			}
			repo.AddArtifact(pkg.NewPackageWithCatThin("app-misc", "jq", "2"))

			db := pkg.NewInMemoryDatabase(false)
			for _, p := range []*pkg.DefaultPackage{
				pkg.NewPackageWithCatThin("app-admin", "anise", "1"),
				pkg.NewPackageWithCatThin("app-misc", "jq", "1"),
			} {
				if _, err := db.CreatePackage(p); err != nil {
					t.Fatal(err)
				}
			}

			s := NewSolver(repo.Config, &SolverOpts{
				NoDeps:      true,
				IgnoreMasks: true,
				Packages:    []string{"app-admin/anise"},
			})
			s.SetDatabase(db)
			remove, update, install, err := s.Upgrade()
			if err != nil {
				t.Fatal(err)
			}

			for _, c := range []struct {
				what     string
				got      *artifact.ArtifactsPack
				expected []string
			}{
				{"remove", remove, test.remove},
				{"update", update, test.update},
				{"install", install, test.install},
			} {
				got := selectedNames(c.got)
				if len(got) != len(c.expected) {
					t.Errorf("%s: expected %v, got %v", c.what, c.expected, got)
				}
				for _, e := range c.expected {
					if !got[e] {
						t.Errorf("%s: expected %s, got %v", c.what, e, got)
					}
				}
			}
		})
	}
}
