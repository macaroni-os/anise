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

// testRepo is a disk repository already synced under a temporary
// rootfs. The artifacts are written directly in the treefs.
type testRepo struct {
	t        *testing.T
	Config   *config.AniseConfig
	treeDir  string
	provides *wagon.WagonProvides
}

func newTestRepo(t *testing.T) *testRepo {
	t.Helper()

	cfg := config.NewAniseConfig(nil)
	cfg.System.Rootfs = t.TempDir()
	cfg.System.DatabasePath = "db"
	cfg.General.Concurrency = 2
	cfg.SystemRepositories = []config.AniseRepository{{
		Name: "test", Type: "disk", Enable: true, Cached: true,
	}}

	// The searcher uses the global configuration for the concurrency.
	oldCfg := config.AniseCfg
	config.AniseCfg = cfg
	t.Cleanup(func() { config.AniseCfg = oldCfg })

	repoDir := cfg.System.GetRepoDatabaseDirPath("test")
	r := &testRepo{
		t:        t,
		Config:   cfg,
		treeDir:  filepath.Join(repoDir, "treefs"),
		provides: wagon.NewWagonProvides(),
	}
	r.write(filepath.Join(repoDir, "repository.yaml"), []byte("name: test\n"))
	// The treefs directory must exist also without artifacts.
	if err := os.MkdirAll(r.treeDir, 0755); err != nil {
		t.Fatal(err)
	}

	return r
}

func (r *testRepo) write(path string, data []byte) {
	r.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0644); err != nil {
		r.t.Fatal(err)
	}
}

// AddArtifact publishes the package in the treefs and updates
// the provides.yaml file with the provides of the package.
func (r *testRepo) AddArtifact(p *pkg.DefaultPackage) {
	r.t.Helper()

	dir := filepath.Join(r.treeDir, p.Category, p.Name, p.Version)
	data, err := json.Marshal(&artifact.PackageArtifact{Runtime: p})
	if err != nil {
		r.t.Fatal(err)
	}
	r.write(filepath.Join(dir, "metadata.json"), data)
	r.write(filepath.Join(dir, "definition.yaml"), []byte("{}\n"))

	if len(p.Provides) > 0 {
		for _, prov := range p.Provides {
			r.provides.Add(prov.PackageName(), p)
		}
		err = r.provides.WriteProvidesYAML(filepath.Join(r.treeDir, "provides.yaml"))
		if err != nil {
			r.t.Fatal(err)
		}
	}
}

// selectedNames returns the packages selected by the solver.
func selectedNames(pack *artifact.ArtifactsPack) map[string]bool {
	ans := make(map[string]bool, 0)
	for _, a := range pack.Artifacts {
		ans[a.GetPackage().HumanReadableString()] = true
	}
	return ans
}
