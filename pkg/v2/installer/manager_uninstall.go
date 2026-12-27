/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package installer

import (
	"fmt"
	"strings"

	. "github.com/macaroni-os/anise/pkg/logger"
	pkg "github.com/macaroni-os/anise/pkg/package"
	"github.com/macaroni-os/anise/pkg/v2/compiler/types/artifact"
	repos "github.com/macaroni-os/anise/pkg/v2/repository"
	"github.com/macaroni-os/anise/pkg/v2/solver"

	"github.com/logrusorgru/aurora"
	"github.com/pkg/errors"
)

type UninstallOpts struct {
	Force                       bool
	NoDeps                      bool
	PreserveSystemEssentialData bool
	Ask                         bool
	SkipFinalizers              bool
	// Report enables the list of the operations returned by GetReport.
	Report bool
}

// sortPkgs2Remove sorts the packages to remove a package before its requires.
func (m *ArtifactsManager) sortPkgs2Remove(list *[]*pkg.DefaultPackage) error {
	p2r := artifact.NewArtifactsPack()
	for _, p := range *list {
		p2r.Add(&artifact.PackageArtifact{Runtime: p})
	}

	ops, err := solver.NewSolver(m.Config, solver.NewSolverOpts()).OrderOperations(
		artifact.NewArtifactsPack(), artifact.NewArtifactsPack(), p2r)
	if err != nil {
		return err
	}
	for idx, op := range *ops {
		(*list)[idx] = op.Artifact.Runtime
	}
	return nil
}

func (m *ArtifactsManager) showPkgs2Remove(list *[]*pkg.DefaultPackage) {
	n := len(*list)

	for idx, p := range *list {
		repos := "::"
		if p.GetRepository() != "" {
			repos += p.GetRepository()
		} else {
			repos = ""
		}
		InfoC(fmt.Sprintf(":knife:[%s of %s] [%s] %-61s - %s",
			aurora.Bold(aurora.BrightMagenta(fmt.Sprintf("%3d", idx+1))),
			aurora.Bold(aurora.BrightMagenta(fmt.Sprintf("%3d", n))),
			aurora.Bold(aurora.BrightYellow("D")),
			aurora.Bold(aurora.BrightYellow(
				fmt.Sprintf("%s%s", p.PackageName(), repos))),
			aurora.Bold(aurora.BrightYellow(p.GetVersion())),
		))
	}
}

// findProviders returns the installed packages that provide
// the package p with a version admitted by the selector.
func (m *ArtifactsManager) findProviders(p *pkg.DefaultPackage) ([]*pkg.DefaultPackage, error) {
	ans := []*pkg.DefaultPackage{}

	selector, err := p.ToGentooPackage()
	if err != nil {
		return ans, err
	}

	for _, w := range m.Database.World() {
		installed, ok := w.(*pkg.DefaultPackage)
		if !ok {
			continue
		}

		for _, prov := range installed.GetProvides() {
			if !prov.AtomMatches(p) {
				continue
			}

			provided, err := prov.ToGentooPackage()
			if err != nil {
				return ans, err
			}

			admitted, err := selector.Admit(provided)
			if err != nil {
				return ans, err
			}

			if admitted {
				ans = append(ans, installed)
				break
			}
		}
	}

	return ans, nil
}

func (m *ArtifactsManager) Uninstall(opts *UninstallOpts, targetRootfs string, packs ...*pkg.DefaultPackage) (ans error) {
	m.Setup()
	m.resetReport()
	// Store the error for the report on every return.
	defer func() { m.lastError = ans }()

	var lastErr error = nil

	matchedPkgs := []*pkg.DefaultPackage{}

	// Check if all packages are availables
	for _, p := range packs {
		packs, _ := m.Database.FindPackages(p)
		if len(packs) == 0 {
			// POST: Check if the package is provided by
			//       an installed package.
			// TODO: Review the provides map of the bolt database.
			providers, err := m.findProviders(p)
			if err != nil {
				return err
			}

			if len(providers) > 1 {
				names := []string{}
				for _, prov := range providers {
					names = append(names, prov.HumanReadableString())
				}
				return fmt.Errorf(
					"Package %s is provided by multiple packages: %s",
					p.HumanReadableString(), strings.Join(names, ", "))
			} else if len(providers) == 1 {
				InfoC(fmt.Sprintf(":mag: Package %s is provided by %s.",
					p.HumanReadableString(), providers[0].HumanReadableString()))
				packs = pkg.Packages{providers[0]}
			}
		}

		if len(packs) == 0 {
			if opts.Force {
				Warning(fmt.Sprintf(
					"Package %s not found in the system", p.HumanReadableString(),
				))
			} else {
				return errors.New(fmt.Sprintf(
					"Package %s not found in the system", p.HumanReadableString(),
				))
			}
		} else {
			matchedPkgs = append(matchedPkgs, packs[0].(*pkg.DefaultPackage))
		}
	}

	var pkgs2remove []*pkg.DefaultPackage

	if len(matchedPkgs) > 0 {
		if opts.NoDeps {

			err := m.sortPkgs2Remove(&matchedPkgs)
			if err != nil {
				return err
			}
			m.showPkgs2Remove(&matchedPkgs)

			if opts.Ask {
				if !Ask() {
					return errors.New("Packages remove cancelled by user.")
				}
			}

			pkgs2remove = matchedPkgs

		} else {

			// TODO: temporary load in memory all installed packages.
			systemPkgs := m.Database.World()

			task := NewResolveRdependsTask()
			task.System = &systemPkgs

			for _, p := range matchedPkgs {
				task.Package = p
				err := m.ResolveRuntime(task)
				if err != nil {
					return err
				}
			}

			err := m.sortPkgs2Remove(&task.Matches)
			if err != nil {
				return err
			}
			m.showPkgs2Remove(&task.Matches)

			if opts.Ask {
				if !Ask() {
					return errors.New("Packages remove cancelled by user.")
				}
			}

			pkgs2remove = task.Matches
		}

	}

	// TODO: parallelize this steps. does we need this?
	nPkgs := len(pkgs2remove)
	results := make([]*OperationResult, nPkgs)
	if opts.Report {
		for idx, p := range pkgs2remove {
			results[idx] = newOperationResult(solver.RemovePackage, p)
		}
		m.Operations = results
	}

	for idx, p := range pkgs2remove {

		stone := &repos.Stone{
			Name:        p.GetName(),
			Category:    p.GetCategory(),
			Version:     p.GetVersion(),
			Annotations: p.GetAnnotations(),
			Repository:  p.GetRepository(),
		}

		repos := ""
		if stone.Repository != "" {
			repos = "::" + stone.Repository
		}

		msg := fmt.Sprintf(
			"[%3d of %3d] %-65s - %-15s",
			aurora.Bold(aurora.BrightMagenta(idx+1)),
			aurora.Bold(aurora.BrightMagenta(nPkgs)),
			fmt.Sprintf("%s%s", stone.GetName(),
				repos,
			),
			stone.GetVersion())

		err := m.RemovePackage(stone, targetRootfs,
			opts.PreserveSystemEssentialData,
			opts.SkipFinalizers,
			opts.Force,
		)

		if err != nil {
			Error(fmt.Sprintf("[%s] Removing failed: %s",
				stone.HumanReadableString(),
				err.Error(),
			))
			results[idx].setFailed(err)
			if !opts.Force {
				return err
			} else {
				lastErr = err
			}
		} else {
			results[idx].setDone(solver.RemovePackage)
			Info(fmt.Sprintf(":recycle: %s # uninstalled :check_mark:", msg))
		}
	}

	return lastErr
}

// Retrieve
