/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package solver

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"github.com/macaroni-os/anise/pkg/config"
	pkg "github.com/macaroni-os/anise/pkg/package"
	"github.com/macaroni-os/anise/pkg/v2/render"
	"github.com/macaroni-os/anise/pkg/v2/tree"
)

// Compare the solver with a complete search on small random trees.
func TestResolveCandidatesRandom(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	names := []string{"a", "b", "c", "d", "e"}
	ok, fail := 0, 0

	admit := func(p, to *pkg.DefaultPackage) bool {
		ans, err := p.Admit(to)
		if err != nil {
			t.Fatal(err)
		}
		return ans
	}
	// All requires are available and all packages are compatible.
	valid := func(selected map[string]*pkg.DefaultPackage) bool {
		for _, p := range selected {
			for _, r := range p.PackageRequires {
				if selected[r.Name] == nil {
					return false
				}
			}
			for _, o := range selected {
				if p != o && !admit(p, o) {
					return false
				}
			}
		}
		return true
	}

	for i := 0; i < 60; i++ {
		root := t.TempDir()
		versions := map[string][]*pkg.DefaultPackage{}
		for idx, name := range names {
			maxVersion := 1
			if idx > 0 {
				maxVersion += rnd.Intn(3)
			}
			for v := 1; v <= maxVersion; v++ {
				p := pkg.NewPackageWithCatThin("test", name, fmt.Sprint(v))
				requires, conflicts := []string{}, []string{}
				for idx2, other := range names {
					version := []string{">=1", ">=2", "<2"}[rnd.Intn(3)]
					dep := pkg.NewPackageWithCatThin("test", other, version)
					switch rnd.Intn(5) {
					case 0, 1:
						// The build requires don't have cycles.
						if idx2 > idx {
							requires = append(requires, other+"@"+version)
							p.PackageRequires = append(p.PackageRequires, dep)
						}
					case 2:
						if idx2 != idx {
							conflicts = append(conflicts, other+"@"+version)
							p.PackageConflicts = append(p.PackageConflicts, dep)
						}
					}
				}
				versions[name] = append(versions[name], p)

				dir := filepath.Join(root, name, p.Version)
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
				build := "image: alpine\n"
				if len(requires) > 0 {
					build += selectors("requires", requires...)
				}
				if len(conflicts) > 0 {
					build += selectors("conflicts", conflicts...)
				}
				for file, data := range map[string]string{
					"definition.yaml": fmt.Sprintf(
						"name: %s\ncategory: test\nversion: %q\n", name, p.Version),
					"build.yaml": build,
				} {
					if err := os.WriteFile(filepath.Join(dir, file), []byte(data), 0644); err != nil {
						t.Fatal(err)
					}
				}
			}
		}

		var search func(idx int, selected map[string]*pkg.DefaultPackage) bool
		search = func(idx int, selected map[string]*pkg.DefaultPackage) bool {
			if idx == len(names) {
				return selected["a"] != nil && valid(selected)
			}
			delete(selected, names[idx])
			if search(idx+1, selected) {
				return true
			}
			for _, p := range versions[names[idx]] {
				selected[names[idx]] = p
				if search(idx+1, selected) {
					return true
				}
			}
			delete(selected, names[idx])
			return false
		}
		solvable := search(0, map[string]*pkg.DefaultPackage{})

		cfg := config.NewAniseConfig(nil)
		forestGuard := tree.NewForestGuard(cfg)
		if err := forestGuard.LoadTrees([]string{root}, true); err != nil {
			t.Fatal(err)
		}
		s := NewBuildSolver(cfg, NewBuildSolverOpts())
		s.SetForestGuard(forestGuard)
		s.SetRenderEngine(render.NewRenderEngine(cfg))
		pack, err := s.ResolvePackage(pkg.NewPackageWithCatThin("test", "a", ">=0"))
		if (err == nil) != solvable {
			t.Errorf("tree %d: solvable %v but got error %v", i, solvable, err)
			continue
		}
		if err != nil {
			fail++
			continue
		}
		ok++

		selected := map[string]*pkg.DefaultPackage{}
		for _, art := range pack.Artifacts {
			p := art.GetPackage()
			// Every package must be after its requires.
			for _, r := range p.PackageRequires {
				if selected[r.Name] == nil {
					t.Errorf("tree %d: %s before its require %s", i, p.Name, r.Name)
				}
			}
			selected[p.Name] = p
		}
		if selected["a"] == nil || !valid(selected) {
			t.Errorf("tree %d: selected packages not valid %v", i, selected)
		}
	}

	if ok == 0 || fail == 0 {
		t.Errorf("expected both results, got %d builds and %d errors", ok, fail)
	}
	t.Logf("%d builds and %d errors", ok, fail)
}
