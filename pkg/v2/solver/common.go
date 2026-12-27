/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package solver

import (
	"fmt"
	"sort"

	"github.com/macaroni-os/anise/pkg/config"
	pkg "github.com/macaroni-os/anise/pkg/package"
	artifact "github.com/macaroni-os/anise/pkg/v2/compiler/types/artifact"
)

type SolverType int

const (
	UpdatePackage    = "U"
	AddPackage       = "N"
	RemovePackage    = "D"
	DowngradePackage = "u"
)

const (
	// The dependency isn't available on the repositories.
	ReasonNotFound = "not-found"
	// The version isn't compatible with a package selected.
	ReasonNotCompatible = "not-compatible"
	// The version isn't compatible with a package installed.
	ReasonInstalled = "installed"
)

// SolverReason describes a version discarded by the solver.
type SolverReason struct {
	Package string `yaml:"package" json:"package"`
	Reason  string `yaml:"reason" json:"reason"`
	By      string `yaml:"by,omitempty" json:"by,omitempty"`
}

func (r *SolverReason) String() string {
	switch r.Reason {
	case ReasonNotFound:
		return fmt.Sprintf("%s required by %s not found", r.Package, r.By)
	case ReasonInstalled:
		return fmt.Sprintf("%s is not compatible with %s installed", r.Package, r.By)
	default:
		return fmt.Sprintf("%s is not compatible with %s", r.Package, r.By)
	}
}

type SolverOpts struct {
	IgnoreConflicts bool
	Force           bool
	NoDeps          bool
	IgnoreMasks     bool
	Deep            bool
	// Packages limits the upgrade analysis to the
	// installed packages in input.
	Packages []string
}

type Operation struct {
	Action   string                    `yaml:"action" json:"action"`
	Artifact *artifact.PackageArtifact `yaml:"artefact" json:"artefact"`
}

func NewSolverOpts() *SolverOpts {
	return &SolverOpts{
		IgnoreConflicts: false,
		NoDeps:          false,
		IgnoreMasks:     false,
		Force:           false,
		Deep:            false,
	}
}

// PackageSolver is an interface to a generic package solving algorithm
type PackageSolver interface {
	Install(p *[]*pkg.DefaultPackage) (*artifact.ArtifactsPack, *artifact.ArtifactsPack, error)
	Upgrade() (*artifact.ArtifactsPack, *artifact.ArtifactsPack, *artifact.ArtifactsPack, error)
	SetDatabase(pkg.PackageDatabase)
	OrderOperations(p2i, p2u, p2r *artifact.ArtifactsPack) (*[]*Operation, error)
	Orphans() (*[]*pkg.DefaultPackage, error)
	GetReasons() *[]*SolverReason
}

func NewOperation(action string, art *artifact.PackageArtifact) *Operation {
	return &Operation{
		Action:   action,
		Artifact: art,
	}
}

func NewSolverImplementation(stype string, cfg *config.AniseConfig, opts *SolverOpts) *PackageSolver {
	var s PackageSolver

	switch stype {
	case "solverv2":
		// TODO: For now remap all implementation to the new solver implementation.
		s = NewSolver(cfg, opts)
	default:
		s = NewSolver(cfg, opts)
	}

	return &s
}

func SortOperationsByName(ops *[]*Operation, reverse bool) {
	o := *ops

	sort.Slice(o[:], func(i, j int) bool {
		pi := o[i].Artifact.GetPackage()
		pj := o[j].Artifact.GetPackage()

		if pi.PackageName() == pj.PackageName() {
			if reverse {
				return o[i].Action > o[j].Action
			} else {
				return o[i].Action < o[j].Action
			}
		}

		if reverse {
			return pi.PackageName() > pj.PackageName()
		}

		return pi.PackageName() < pj.PackageName()
	})
}
