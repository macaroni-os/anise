/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package solver

import (
	"fmt"
	"sort"
	"strings"

	"github.com/macaroni-os/anise/anise-build/pkg/v2/backend"
	cfg "github.com/macaroni-os/anise/pkg/config"
	fhelpers "github.com/macaroni-os/anise/pkg/helpers/file"
	. "github.com/macaroni-os/anise/pkg/logger"
	pkg "github.com/macaroni-os/anise/pkg/package"
	"github.com/macaroni-os/anise/pkg/v2/compiler/types/artifact"
	"github.com/macaroni-os/anise/pkg/v2/compiler/types/options"
	"github.com/macaroni-os/anise/pkg/v2/render"
	"github.com/macaroni-os/anise/pkg/v2/tree"

	. "github.com/logrusorgru/aurora"
)

type BuildManager struct {
	Config *cfg.AniseConfig

	Solver BuilderSolver
	Opts   *BuildSolverOpts
}

func NewBuildManager(c *cfg.AniseConfig) *BuildManager {
	return &BuildManager{
		Config: c,
		Solver: nil,
		Opts:   nil,
	}
}

func (bm *BuildManager) GetConfig() *cfg.AniseConfig { return bm.Config }
func (bm *BuildManager) GetSolver() BuilderSolver    { return bm.Solver }

func (bm *BuildManager) PrepareSolver(stype string,
	opts *BuildSolverOpts,
	tpaths []string,
	templatesDirs, renderValues, renderDefaults []string) error {

	s := NewBuildSolverImplementation(stype, bm.Config, opts)
	bm.Solver = *s
	bm.Opts = opts

	// Load the index file
	forestGuard := tree.NewForestGuard(bm.Config)
	err := forestGuard.LoadTrees(tpaths, false)
	if err != nil {
		return fmt.Errorf("error on read tree indexes: %s", err.Error())
	}

	// Setup the forest guard for the solver
	bm.Solver.SetForestGuard(forestGuard)

	// Creating render engine for build
	rEngine := render.NewRenderEngine(bm.Config)
	err = rEngine.LoadTemplates(templatesDirs)
	if err != nil {
		return fmt.Errorf("fail to load render templates dirs: %s", err.Error())
	}

	err = rEngine.LoadDefaultValues(renderDefaults)
	if err != nil {
		return fmt.Errorf("fail to load render default values: %s", err.Error())
	}

	err = rEngine.LoadValues(renderValues)
	if err != nil {
		return fmt.Errorf("fail to load render values: %s", err.Error())
	}

	bm.Solver.SetRenderEngine(rEngine)

	return nil
}

// resolveSelectors resolves the selectors strings in DefaultPackage objects.
func (bm *BuildManager) resolveSelectors(selectors []string) ([]*pkg.DefaultPackage, error) {
	ans := []*pkg.DefaultPackage{}

	for _, selector := range selectors {
		pkgSelector, err := bm.Solver.GetForestGuard().ResolveSelector(selector)
		if err != nil {
			return ans, err
		}
		ans = append(ans, pkgSelector)
	}

	return ans, nil
}

// getFirstTreePackages returns all the packages and versions available
// in the first tree. The packages of the other trees are ignored.
func (bm *BuildManager) getFirstTreePackages() ([]*pkg.DefaultPackage, error) {
	ans := []*pkg.DefaultPackage{}

	trees := bm.Solver.GetForestGuard().GetTrees()
	if len(trees) == 0 {
		return ans, fmt.Errorf("no trees available")
	}

	// Sort the packages to have always the same order.
	names := []string{}
	for name := range trees[0].Map {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		cat, pname, _ := strings.Cut(name, "/")
		for _, v := range trees[0].Map[name] {
			// Using the exact version of the first tree.
			ans = append(ans, &pkg.DefaultPackage{
				Name:     pname,
				Category: cat,
				Version:  v.Version,
				Uri:      make([]string, 0),
			})
		}
	}

	return ans, nil
}

func (bm *BuildManager) BuildPretend(selectors []string) (*artifact.ArtifactsPack, error) {
	pkgs, err := bm.resolveSelectors(selectors)
	if err != nil {
		return artifact.NewArtifactsPack(), err
	}

	return bm.BuildPretendPackages(pkgs)
}

// BuildPretendAll returns the packages to build for all
// the packages of the first tree.
func (bm *BuildManager) BuildPretendAll() (*artifact.ArtifactsPack, error) {
	pkgs, err := bm.getFirstTreePackages()
	if err != nil {
		return artifact.NewArtifactsPack(), err
	}

	return bm.BuildPretendPackages(pkgs)
}

func (bm *BuildManager) BuildPretendPackages(pkgs []*pkg.DefaultPackage) (*artifact.ArtifactsPack, error) {
	ans := artifact.NewArtifactsPack()
	apMap := artifact.NewArtifactsMap()

	for _, pkgSelector := range pkgs {

		// Retrieve the packages selected and their dependencies
		singlePack, err := bm.Solver.ResolvePackage(pkgSelector)
		if err != nil {
			return ans, err
		}

		// Add only packages not yet injected
		for _, part := range singlePack.Artifacts {
			if bm.isOnlyDeps() && part.GetPackage().AtomMatches(pkgSelector) {
				// POST: Skipping the target package.
				continue
			}

			_, missed := apMap.MatchVersion(part)
			if missed != nil {
				apMap.Add(part)
				ans.Add(part)
			} // else package is alreade present.
		}

	}

	return ans, nil
}

func (bm *BuildManager) Build(
	selectors []string,
	destination string,
	opts *options.Compiler) (*artifact.ArtifactsPack, error) {

	pkgs, err := bm.resolveSelectors(selectors)
	if err != nil {
		return artifact.NewArtifactsPack(), err
	}

	return bm.BuildPackages(pkgs, destination, opts)
}

// BuildAll builds all the packages of the first tree.
func (bm *BuildManager) BuildAll(
	destination string,
	opts *options.Compiler) (*artifact.ArtifactsPack, error) {

	pkgs, err := bm.getFirstTreePackages()
	if err != nil {
		return artifact.NewArtifactsPack(), err
	}

	return bm.BuildPackages(pkgs, destination, opts)
}

func (bm *BuildManager) BuildPackages(
	pkgs []*pkg.DefaultPackage,
	destination string,
	opts *options.Compiler) (*artifact.ArtifactsPack, error) {

	ans := artifact.NewArtifactsPack()
	tasksMap := make(map[string]*PackageTask, 0)
	tasksKeys := []string{}

	// We need / at the end to have EnsureDir works correctly.
	if destination[len(destination)-1:] != "/" {
		destination += "/"
	}

	// Retrieve the packages candidates for build (without deps) from
	// selectors
	for _, pkgSelector := range pkgs {

		InfoC(Bold(fmt.Sprintf(":eyes: Resolving selector...               %s",
			pkgSelector.HumanReadableString())))

		// Retrieve all the matched versions
		indexes, err := bm.Solver.GetForestGuard().SearchPackage(
			pkgSelector,
		)
		if err != nil {
			return ans, err
		}
		if len(indexes) == 0 {
			return ans, fmt.Errorf("No candidates for selector %s found.",
				pkgSelector.HumanReadableString())
		}

		vMap := make(map[string]bool, 0)

		for _, ti := range indexes {
			// POST: the indexes contains one or more TreeIdx and
			//       in every TreeIdx we have one or more versions

			versions, present := ti.GetPackageVersions(
				pkgSelector.PackageName())
			if !present {
				return ans, fmt.Errorf(
					"unexpected error on retrieve vesrions for package %s and tree with basedir %s",
					pkgSelector.PackageName(), ti.BaseDir)
			}

			for _, tv := range versions {

				if _, processed := vMap[tv.Version]; processed {
					// Avoid to elaborate the same version
					// multiple times. Using always the first.
					continue
				}
				vMap[tv.Version] = true

				DebugC(fmt.Sprintf(":construction: Creating package task for %s-%s",
					pkgSelector.PackageName(), tv.Version))
				ptask := NewPackageTask(ti, tv, pkgSelector)
				_, err := bm.Solver.ResolvePackageTask(ptask)
				if err != nil {
					return ans, err
				}

				key := fmt.Sprintf("%s-%s", pkgSelector.PackageName(),
					tv.Version,
				)

				tasksMap[key] = ptask
				tasksKeys = append(tasksKeys, key)

			}

		}

	}

	// Validate destination address
	err := fhelpers.EnsureDir(destination)
	if err != nil {
		return ans, err
	}

	elaboratedPkgsMap := artifact.NewArtifactsMap()

	for _, pkgstr := range tasksKeys {

		ptask, _ := tasksMap[pkgstr]

		// Load solution artefacts on ans if not already elaborated
		for _, p := range ptask.Solution.Artifacts {
			if bm.isOnlyDeps() && ptask.Artifact.GetPackage().AtomMatches(p.GetPackage()) {
				// POST: Skipping the target package.
				continue
			}

			elabp, _ := elaboratedPkgsMap.MatchVersion(p)
			if elabp == nil {
				ans.Artifacts = append(ans.Artifacts, p)
			}
		}

		err = bm.buildPackageTask(ptask, ptask.Solution,
			elaboratedPkgsMap, opts,
			destination,
		)

		if err != nil {
			return ans, err
		}

	}

	return ans, nil
}

func (bm *BuildManager) buildPackageTask(
	ptask *PackageTask,
	solution *artifact.ArtifactsPack,
	elaboratedPkgsMap *artifact.ArtifactsMap,
	opts *options.Compiler, dst string) error {

	// Create the backend bridge
	bridge := backend.NewBackendBridge(bm.Config, opts)

	for idx, p := range solution.Artifacts {
		elabp, _ := elaboratedPkgsMap.MatchVersion(p)
		if elabp != nil {
			// POST: package already elaborated. Skipping.

			// This artifact could be generated inside another
			// package task with a different artifact object.
			// We need to ensure that the hashes will be always
			// set.
			solution.Artifacts[idx].SetBuildImageHash(elabp.GetBuildImageHash())
			solution.Artifacts[idx].SetFinalImageHash(elabp.GetFinalImageHash())

			continue
		}

		if bm.isOnlyDeps() && ptask.Artifact.GetPackage().AtomMatches(p.GetPackage()) {
			// POST: With onlydeps the target package is not built.
			DebugC(fmt.Sprintf(":construction: Skipping target package %s.",
				p.GetPackage().HumanReadableString()))
			continue
		}

		generatePackage := !opts.PackageTargetOnly
		if !generatePackage {
			// Set a true for final target package
			if ptask.Artifact.GetPackage().AtomMatches(p.GetPackage()) {
				generatePackage = true
			}
		}

		err := bridge.BuildArtifact(dst, p, solution, generatePackage, idx+1)
		if err != nil {
			return err
		}

		elaboratedPkgsMap.Add(p)
	}

	return nil
}

func (bm *BuildManager) isOnlyDeps() bool {
	return bm.Opts != nil && bm.Opts.OnlyDeps
}
