/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package solver

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/macaroni-os/anise/pkg/config"
	. "github.com/macaroni-os/anise/pkg/logger"
	pkg "github.com/macaroni-os/anise/pkg/package"
	"github.com/macaroni-os/anise/pkg/v2/compiler/types/artifact"
	"github.com/macaroni-os/anise/pkg/v2/tree"
)

type BaseSolver struct {
	Config *config.AniseConfig `yaml:",inline" json:",inline"`

	ForestGuard *tree.ForestGuard `yaml:"-" json:"-"`

	CacheMap *artifact.ArtifactsMap `yaml:"-" json:"-"`

	mutex *sync.Mutex `yaml:"-" json:"-"`
}

func NewBaseSolver(cfg *config.AniseConfig) *BaseSolver {
	return &BaseSolver{
		Config:   cfg,
		CacheMap: artifact.NewArtifactsMap(),
		mutex:    &sync.Mutex{},
	}
}

func (s *BaseSolver) ClearCache() {
	s.CacheMap = artifact.NewArtifactsMap()
}

func (s *BaseSolver) GetForestGuard() *tree.ForestGuard { return s.ForestGuard }
func (s *BaseSolver) SetForestGuard(g *tree.ForestGuard) {
	s.ForestGuard = g
}

// artefactAdmitByCandidates checks the package with the selected candidates in
// both directions. It returns the names of the candidates not compatible.
func (s *BaseSolver) artefactAdmitByCandidates(p *pkg.DefaultPackage,
	candidatesRef *[]*buildCandidate) ([]string, error) {
	ans := []string{}

	for _, c := range *candidatesRef {
		admit, err := c.pkg.Admit(p)
		if err == nil && admit {
			admit, err = p.Admit(c.pkg)
		}
		if err != nil {
			return nil, err
		}
		if !admit {
			Debug(fmt.Sprintf("%s and %s are NOT compatible...",
				c.pkg.HumanReadableString(), p.HumanReadableString()))
			ans = append(ans, c.pkg.PackageName())
		}
	}

	return ans, nil
}

func (s *BaseSolver) sortPkgsThinArr(refarr *[]*pkg.PackageThin) error {
	ans := []*pkg.PackageThin{}
	pinject := make(map[string]bool, 0)
	queue := make(map[string]*pkg.PackageThin, 0)

	pkg.SortPackageThinList4Requires(refarr)

	start := time.Now()
	for _, p := range *refarr {

		injected := false

		if !p.HasRequires() {
			ans = append(ans, p)
			pinject[p.PackageName()] = true
			injected = true

		} else {
			allReqok := true

			for _, r := range p.Requires {
				if _, ok := pinject[r.PackageName()]; !ok {
					allReqok = false
					break
				}
			}

			if allReqok {
				ans = append(ans, p)
				pinject[p.PackageName()] = true
				injected = true

			} else {
				queue[p.PackageName()] = p
			}

		}

		if injected {
			// POST: check if the elements in queue
			//       could be injected.

			pkgs2remove := []string{}
			for k, pr := range queue {

				allReqok := true
				for _, r := range pr.Requires {
					if _, ok := pinject[r.PackageName()]; !ok {
						allReqok = false
						break
					}
				}

				if allReqok {
					pkgs2remove = append(pkgs2remove, k)
				}

			}

			// The iteration order of the map is random.
			sort.Strings(pkgs2remove)
			for _, rm := range pkgs2remove {
				ans = append(ans, queue[rm])
				pinject[rm] = true
				delete(queue, rm)
			}
		}

	} // end for
	Debug(fmt.Sprintf("First sort iteration done in %d µs. Queue size is %d",
		time.Now().Sub(start).Nanoseconds()/1e3, len(queue)))

	if len(queue) > 0 {
		// TODO: review with a more optimized logic

		loopCyclesDetectorCounter := 0
		lastQueueSize := 0
		detectorExecuted := false

		for len(queue) > 0 {
			if len(queue) == lastQueueSize {
				if loopCyclesDetectorCounter > 3 {
					if detectorExecuted {
						return fmt.Errorf(
							"Unexpected error on sort queue of size %d",
							len(queue))
					}
					detectorExecuted = true

					err := s.depCycleDetector(&queue, &pinject)
					if err != nil {
						return err
					}

				} else {
					loopCyclesDetectorCounter++
				}
			} else {
				lastQueueSize = len(queue)
				loopCyclesDetectorCounter = 0
			}

			pkgs2remove := []string{}
			for k, p := range queue {

				allReqok := true
				for _, r := range p.Requires {
					if _, ok := pinject[r.PackageName()]; !ok {
						// Check if there are dependency cycles.
						// I prefer leave this check only here to reduce
						// the impact of a wrong order.
						rr, _ := queue[r.PackageName()]
						if rr != nil && rr.RequirePackage(p) {
							Warning(fmt.Sprintf(
								"Found dependency cycle between %s and %s. I break cycle. Check the repo.",
								p.HumanReadableString(), r.HumanReadableString()))
							// The other requires must be always respected.
							continue
						}
						allReqok = false
						break
					}
				}

				if allReqok {
					pkgs2remove = append(pkgs2remove, k)
				}

			}

			// The iteration order of the map is random.
			sort.Strings(pkgs2remove)
			for _, rm := range pkgs2remove {
				ans = append(ans, queue[rm])
				pinject[rm] = true
				delete(queue, rm)
			}

		}
	}

	*refarr = ans

	return nil
}

// buildCandidate is a version selected for a dependency.
type buildCandidate struct {
	art *artifact.PackageArtifact
	pkg *pkg.DefaultPackage
}

func (s *BaseSolver) prepareCandidates(ptask *PackageTask) error {
	candidates := []*buildCandidate{
		{art: ptask.Artifact, pkg: ptask.Artifact.GetPackage()},
	}

	var reason error
	blockers, err := s.selectCandidates(ptask, &candidates, 0, 0, &reason)
	if err != nil {
		return err
	}
	if blockers != nil {
		return reason
	}

	for _, c := range candidates[1:] {
		ptask.candidatesDepsMap.Add(c.art)
	}

	return nil
}

// selectCandidates selects the newest version admitted by all candidates for the
// requires of the candidates, beginning from the require ridx of the candidate
// cidx. If there aren't valid versions it returns the names of the packages that
// block the selection and the caller tries the older versions of them.
func (s *BaseSolver) selectCandidates(ptask *PackageTask,
	candidatesRef *[]*buildCandidate, cidx, ridx int, reason *error) ([]string, error) {

	// Search the first require without a candidate. The requires with a
	// candidate are already been validated by artefactAdmitByCandidates.
	var parent, dep *pkg.DefaultPackage
	for ; dep == nil; ridx++ {
		if cidx == len(*candidatesRef) {
			return nil, nil
		}
		parent = (*candidatesRef)[cidx].pkg
		if ridx == len(parent.PackageRequires) {
			cidx, ridx = cidx+1, -1
			continue
		}
		dep = parent.PackageRequires[ridx]
		if slices.ContainsFunc(*candidatesRef, func(c *buildCandidate) bool {
			return c.pkg.AtomMatches(dep)
		}) {
			dep = nil
		}
	}

	pn := dep.PackageName()
	blockers := []string{parent.PackageName()}

	if !ptask.availablesDepsMap.HasKey(pn) {
		if provs, _ := s.ForestGuard.SearchProvides(dep); len(provs) > 0 {
			Warning(fmt.Sprintf(
				"[%s] The dependency %s is only provided by other packages. Ignoring it.",
				parent.HumanReadableString(), dep.HumanReadableString()))
			return s.selectCandidates(ptask, candidatesRef, cidx, ridx, reason)
		}
		if *reason == nil {
			*reason = fmt.Errorf("dependency %s required by %s not found",
				dep.HumanReadableString(), parent.HumanReadableString())
		}
		return blockers, nil
	}

	versions, err := ptask.availablesDepsMap.GetSortedArtifactsByKey(pn)
	if err != nil {
		return nil, err
	}

	ncandidates := len(*candidatesRef)
	for idx := range versions {
		if idx > 0 && versions[idx].GetVersion() == versions[idx-1].GetVersion() {
			continue
		}
		p := versions[idx].GetPackage()

		notAdmitted, err := s.artefactAdmitByCandidates(p, candidatesRef)
		if err != nil {
			return nil, err
		}
		if len(notAdmitted) > 0 {
			blockers = append(blockers, notAdmitted...)
			continue
		}

		*candidatesRef = append(*candidatesRef, &buildCandidate{versions[idx], p})
		others, err := s.selectCandidates(ptask, candidatesRef, cidx, ridx, reason)
		if err != nil || others == nil {
			return nil, err
		}
		*candidatesRef = (*candidatesRef)[:ncandidates]

		if !slices.Contains(others, pn) {
			// POST: The other versions of this package don't help.
			return others, nil
		}
		blockers = append(blockers, others...)
	}

	if *reason == nil {
		*reason = fmt.Errorf(
			"No valid candidates found for dependency %s required by %s (blocked by %s)",
			dep.HumanReadableString(), parent.HumanReadableString(),
			strings.Join(blockers, ", "))
	}

	// Drop the duplicates and this package.
	sort.Strings(blockers)
	blockers = slices.DeleteFunc(slices.Compact(blockers),
		func(n string) bool { return n == pn })
	return blockers, nil
}

func (s *BaseSolver) depCycleDetector(queueRef *map[string]*pkg.PackageThin, pinjectRef *map[string]bool) error {
	elems := []*pkg.PackageThin{}
	queue := *queueRef
	pinject := *pinjectRef

	// Convert map to list
	for _, p := range queue {
		elems = append(elems, p)
	}

	// Sort elements list
	pkg.SortPackageThinList4Requires(&elems)

	checked := make(map[string]bool, 0)
	nelems := len(elems)
	for idx, p := range elems {
		stack := []*pkg.PackageThin{}
		Debug(fmt.Sprintf(
			"[%d of %d] Checking %s with %d requires...", idx+1, nelems, p.HumanReadableString(),
			len(p.Requires)))

		err := s.recursiveCheckDeps(p, &stack, queueRef, pinjectRef, &checked)
		if err != nil {
			return err
		}

		// Check that all dependencies are availables.
		for _, r := range p.Requires {
			_, injected := pinject[r.PackageName()]
			_, inQueue := queue[r.PackageName()]

			if !injected && !inQueue {
				return fmt.Errorf("[%s] Found dependency not resolvable %s",
					p.PackageName(), r.HumanReadableString())
			}
		}
	}

	return nil
}

func (s *BaseSolver) recursiveCheckDeps(p *pkg.PackageThin,
	stackRef *[]*pkg.PackageThin, queueRef *map[string]*pkg.PackageThin,
	pinjectRef, checkedRef *map[string]bool) error {

	if (*checkedRef)[p.PackageName()] {
		return nil
	}

	Debug(fmt.Sprintf("[%s] with stack %s and requires %d", p, *stackRef, len(p.Requires)))
	*stackRef = append(*stackRef, p)
	nrequires := len(p.Requires)
	// Drop only the requires of the packages under analysis.
	p.BreakCyclesOnRequires(stackRef)
	if len(p.Requires) != nrequires {
		Warning(fmt.Sprintf(
			":ambulance: Found deps cycle for package %s: %s. Trying to break it. Please, fix specs or open an issue!!!",
			p.PackageName(), *stackRef))
	}
	queue := *queueRef
	pinject := *pinjectRef

	for _, r := range p.Requires {
		// The requires of the package doesn't contain the dependencies.
		// I need to use the queue element.

		rq, ok := queue[r.PackageName()]
		if !ok {
			// Check if the dependencies is already injected
			_, injected := pinject[r.PackageName()]

			if !injected {
				return fmt.Errorf("[%s] Error on retrieve requires %s on queue",
					p.HumanReadableString(), r.PackageName())
			}
			// POST: Ignoring this dependency
			Debug(fmt.Sprintf("[%s] Dependency %s already injected. Ignoring.",
				p.HumanReadableString(), r.HumanReadableString()))
			continue
		}

		err := s.recursiveCheckDeps(rq, stackRef, queueRef, pinjectRef, checkedRef)
		if err != nil {
			return err
		}
	}

	*stackRef = (*stackRef)[:len(*stackRef)-1]
	(*checkedRef)[p.PackageName()] = true

	return nil

}
