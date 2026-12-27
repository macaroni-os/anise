/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package solver

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/macaroni-os/anise/pkg/config"
	"github.com/macaroni-os/anise/pkg/helpers"
	. "github.com/macaroni-os/anise/pkg/logger"
	pkg "github.com/macaroni-os/anise/pkg/package"
	artifact "github.com/macaroni-os/anise/pkg/v2/compiler/types/artifact"
	wagon "github.com/macaroni-os/anise/pkg/v2/repository"
)

type Solver struct {
	Config *config.AniseConfig `yaml:",inline" json:",inline"`
	Opts   *SolverOpts         `yaml:"opts" json:"opts"`

	Database pkg.PackageDatabase               `yaml:"-" json:"-"`
	Searcher wagon.Searcher                    `yaml:"-" json:"-"`
	MapRepos map[string]*wagon.WagonRepository `yaml:"-" json:"-"`

	conflictsMap     *pkg.PkgsMapList       `yaml:"-" json:"-"`
	systemMap        *pkg.PkgsMapList       `yaml:"-" json:"-"`
	providesMap      *pkg.PkgsMapList       `yaml:"provides,omitempty" json:"provides,omitempty"`
	requiresMap      *pkg.PkgsMapList       `yaml:"-" json:"-"`
	availableArtsMap *artifact.ArtifactsMap `yaml:"-" json:"-"`
	candidatesMap    *artifact.ArtifactsMap `yaml:"-" json:"-"`

	// Names added on candidatesMap and on availableArtsMap in order of
	// insertion. Used to drop the last without copying the maps.
	candidatesQueue []queuedCandidate
	availableQueue  []string
	// Versions excluded on the current attempt for every package
	// and versions to exclude on the next attempts.
	banned   map[string][]string
	blockers []*pkg.PackageThin
	// Versions discarded by the solver with the reason.
	reasons []*SolverReason

	mutex *sync.Mutex `yaml:"-" json:"-"`
}

// queuedCandidate is a candidate with the package that requires it.
type queuedCandidate struct {
	name, parent string
}

func NewSolver(cfg *config.AniseConfig, opts *SolverOpts) *Solver {
	return &Solver{
		Config:        cfg,
		Opts:          opts,
		Database:      nil,
		MapRepos:      nil,
		candidatesMap: artifact.NewArtifactsMap(),
		reasons:       []*SolverReason{},
		mutex:         &sync.Mutex{},
	}
}

func (s *Solver) SetDatabase(d pkg.PackageDatabase) { s.Database = d }

func (s *Solver) createThinPkgsPlist(p2i *artifact.ArtifactsPack, p2imap *artifact.ArtifactsMap) []*pkg.PackageThin {

	// Instead to check if a dependency is already installed
	// I check if it's present in the map of the packages
	// to install. If isn't present means that is already
	// installed.
	// I follow this choice because excluding the initial
	// installation normally there are less packages to install
	// and more packages already installed.

	// Build the package thin array
	pthinarr := []*pkg.PackageThin{}

	// Map of the packages of the list that provide a package.
	providers := make(map[string][]*pkg.PackageThin, 0)
	for _, a := range p2i.Artifacts {
		p := packageOf(a)
		for _, prov := range p.Provides {
			providers[prov.PackageName()] = append(providers[prov.PackageName()],
				&pkg.PackageThin{Category: p.Category, Name: p.Name, Version: p.Version})
		}
	}

	for _, a := range p2i.Artifacts {
		pt := packageOf(a).ToPackageThin()

		requires := []*pkg.PackageThin{}
		// Check if requires are installed and drop them from the list
		for _, r := range pt.Requires {

			_, present := p2imap.Artifacts[r.PackageName()]
			if present {
				requires = append(requires, r)
				continue
			}
			for _, prov := range providers[r.PackageName()] {
				if !prov.AtomMatches(pt) {
					requires = append(requires, prov)
				}
			}
		}

		pt.Requires = requires

		pthinarr = append(pthinarr, pt)
	}

	return pthinarr
}

func (s *Solver) recursiveCheckDeps(p *pkg.PackageThin,
	stackRef *[]*pkg.PackageThin, queueRef *map[string]*pkg.PackageThin,
	pinjectRef, checkedRef *map[string]bool) error {

	if (*checkedRef)[p.PackageName()] {
		// POST: The requires of this package are been already
		//       analyzed. Nothing to do.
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

func (s *Solver) depCycleDetector(queueRef *map[string]*pkg.PackageThin, pinjectRef *map[string]bool) error {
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

func (s *Solver) sortPkgsThinArr(refarr *[]*pkg.PackageThin) error {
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

func (s *Solver) OrderOperations(p2i, p2u, p2r *artifact.ArtifactsPack) (*[]*Operation, error) {
	ans := []*Operation{}
	tmpOps := []*Operation{}

	// PRE: A package could not be available on both p2i and p2u arrays.

	if p2i == nil || p2u == nil || p2r == nil {
		return &ans, errors.New("Invalid parameters to OrderOperations")
	}

	Debug(fmt.Sprintf(
		"Sorting %d install, %d updates, %d removes.",
		len(p2i.Artifacts), len(p2u.Artifacts), len(p2r.Artifacts)))

	// Merge packages to install with packages to updates.
	mergedPack := artifact.NewArtifactsPack()
	mergedPack.Artifacts = p2i.Artifacts
	mergedPack.Artifacts = append(mergedPack.Artifacts, p2u.Artifacts...)
	// Merge map contains all packages to add and/or update
	mergedMap := mergedPack.ToMap()

	if len(mergedPack.Artifacts) == 1 {
		if len(p2i.Artifacts) > 0 {
			tmpOps = append(tmpOps, NewOperation(AddPackage, mergedPack.Artifacts[0]))
		} else {
			tmpOps = append(tmpOps, NewOperation(UpdatePackage, mergedPack.Artifacts[0]))
		}
	} else if len(mergedPack.Artifacts) > 1 {

		start := time.Now()
		pthinarr := s.createThinPkgsPlist(mergedPack, mergedMap)

		Debug(fmt.Sprintf("Creation of %d thin pkgs list in %d µs.", len(pthinarr),
			time.Now().Sub(start).Nanoseconds()/1e3))

		err := s.sortPkgsThinArr(&pthinarr)
		if err != nil {
			return nil, err
		}
		mergedPack = nil

		p2imap := p2i.ToMap()
		p2umap := p2u.ToMap()

		for _, p := range pthinarr {
			var op *Operation = nil
			if _, present := p2imap.Artifacts[p.PackageName()]; present {
				a, _ := p2imap.Artifacts[p.PackageName()]
				op = NewOperation(AddPackage, a[0])
			} else {
				a, _ := p2umap.Artifacts[p.PackageName()]
				op = NewOperation(UpdatePackage, a[0])
			}

			tmpOps = append(tmpOps, op)
		}
		pthinarr = nil

	}

	if len(p2r.Artifacts) > 0 {

		// Sort packages to remove
		p2rmap := p2r.ToMap()
		pthinarr := s.createThinPkgsPlist(p2r, p2rmap)
		err := s.sortPkgsThinArr(&pthinarr)
		if err != nil {
			return nil, err
		}
		// A package must be removed before its requires.
		slices.Reverse(pthinarr)

		if len(tmpOps) == 0 {
			// POST: If there are packages to update/add it means
			//       that there are only remove operations.
			for _, a := range pthinarr {
				val, _ := p2rmap.Artifacts[a.PackageName()]
				ans = append(ans, NewOperation(RemovePackage, val[0]))
			}
		} else {
			// POST: There are both packages to remove and to install/upgrade.

			newRemoves := []*Operation{}

			// Check and Add all packages not available
			// between new install/updates in the right order.
			// The packages to remove are added at the head of the list.
			for _, p := range pthinarr {
				if _, present := mergedMap.Artifacts[p.PackageName()]; !present {
					newRemoves = append(newRemoves,
						NewOperation(RemovePackage, p2rmap.Artifacts[p.PackageName()][0]),
					)
				}
			}

			if len(newRemoves) > 0 {
				ans = newRemoves
			}

			// Add all packages available on mergedPack in the
			// order of the previous sort.

			rmOps := len(ans)
			tmpNOps := len(tmpOps)
			for tidx := 0; tidx < tmpNOps; tidx++ {
				p := tmpOps[tidx].Artifact.GetPackage()

				// Check if the operation has a remove operation
				if pr, present := p2rmap.Artifacts[p.PackageName()]; present {

					// The package must be removed before the first package
					// that is in conflict with the installed version.
					idxConflict := len(ans)
					for idx := rmOps; idx < len(ans); idx++ {
						if ans[idx].Action == RemovePackage {
							continue
						}
						pp := packageOf(ans[idx].Artifact)
						admit, err := pp.Admit(packageOf(pr[0]))
						if err != nil {
							Warning(fmt.Sprintf("[%s] Error on check conflict with %s: %s",
								p.PackageName(), pp.PackageName(), err.Error()))
						} else if !admit {
							Debug(fmt.Sprintf(
								"[%s] Conflicts with %s (at pos %d).",
								p.PackageName(), pp.HumanReadableString(), idx))
							idxConflict = idx
							break
						}
					}

					ans = slices.Insert(ans, idxConflict, NewOperation(RemovePackage, pr[0]))
				}
				ans = append(ans, tmpOps[tidx])
			}

		}

		pthinarr = nil
		p2rmap = nil
	} else {
		ans = tmpOps
	}

	mergedMap = nil

	return &ans, nil
}

func (s *Solver) Install(pkgsref *[]*pkg.DefaultPackage) (*artifact.ArtifactsPack, *artifact.ArtifactsPack, error) {
	ans2Install := artifact.NewArtifactsPack()
	ans2Remove := artifact.NewArtifactsPack()

	if s.Database == nil {
		return nil, nil, errors.New("Solver Install requires Database")
	}

	pkgs := *pkgsref
	// PRE: the input packages are with valid category/name strings.

	searchOpts := &wagon.StonesSearchOpts{
		Packages:         pkgs,
		Categories:       []string{},
		Labels:           []string{},
		LabelsMatches:    []string{},
		Matches:          []string{},
		FilesOwner:       []string{},
		Annotations:      []string{},
		Hidden:           false,
		AndCondition:     false,
		WithFiles:        true,
		WithRootfsPrefix: false,
		Full:             true,
		OnlyPackages:     true,
		IgnoreMasks:      s.Opts.IgnoreMasks,
	}

	err := s.prepareSearcher()
	if err != nil {
		return nil, nil, err
	}

	// For every package in list retrieve all available candidates
	// and store the result on ArtifactsMap
	reposArtifacts, err := s.Searcher.SearchArtifacts(searchOpts)
	if err != nil {
		return nil, nil, err
	}

	// Convert the results in a map with all available versions of the
	// selected packages.
	artsPack := &artifact.ArtifactsPack{
		Artifacts: *reposArtifacts,
	}
	s.availableArtsMap = artsPack.ToMap()
	artsPack = nil
	reposArtifacts = nil

	// TODO: Use a different solution with less memory usage
	systemPkgs := s.Database.World()

	s.prepareConflictsAndSystemMap(&systemPkgs, false)

	// Create the repositories map
	s.MapRepos = make(map[string]*wagon.WagonRepository, 0)
	for idx, repo := range s.Config.SystemRepositories {
		if !repo.Enable {
			continue
		}

		repobasedir := s.Config.GetSystem().GetRepoDatabaseDirPath(repo.Name)
		wr := wagon.NewWagonRepository(&s.Config.SystemRepositories[idx])
		err := wr.ReadWagonIdentify(repobasedir)
		if err != nil {
			return nil, nil, fmt.Errorf(
				"error on read repository identity file: %s", err.Error(),
			)
		}

		s.MapRepos[repo.Name] = wr
	}

	// NOTE: Using a common search for all packages doesn't
	//       permit to rerieve the map between package used on
	//       search and the packages returned when it's used
	//       the provides.
	//       To resolve this I need to iterate over all packages
	//       and to create a provides map to join common packages.
	provMaps := make(map[string]map[string][]*artifact.PackageArtifact, 0)
	for _, arts := range s.availableArtsMap.Artifacts {
		// NOTE: I need to iterate over all value packages because provides
		//       could be different.
		ppmap := make(map[string]bool, 0)
		for _, art := range arts {
			p := art.GetPackage()
			if p.HasProvides() {
				for _, prov := range p.GetProvides() {
					ppmap[prov.PackageName()] = true
				}
			}
		} // end for arts

		if len(ppmap) > 0 {
			p := arts[0].GetPackage()
			for k, _ := range ppmap {
				if val, ok := provMaps[k]; ok {
					if pval, ok2 := val[p.PackageName()]; ok2 {
						val[p.PackageName()] = append(pval, arts...)
					} else {
						val[p.PackageName()] = arts
					}
					provMaps[k] = val
				} else {
					val := make(map[string][]*artifact.PackageArtifact, 0)
					val[p.PackageName()] = arts
					provMaps[k] = val
				}
			}
		}

		ppmap = nil
	}
	// Check generated prov map
	if len(provMaps) > 0 {
		for k, m := range provMaps {
			if len(m) > 1 {
				arts := []*artifact.PackageArtifact{}
				installedPkg := ""
				for k, pp := range m {
					if _, present := s.systemMap.Packages[k]; present {
						installedPkg = k
						break
					}
					arts = append(arts, pp...)
				}

				if installedPkg != "" {

					Debug(fmt.Sprintf(
						"For the provides %s found multiple packages. But is already installed %s.",
						k, installedPkg))

					// Delete all packages because is already installed.
					for k, _ := range m {
						delete(s.availableArtsMap.Artifacts, k)
					}
				} else {
					// Sort packages for requires and repos
					wagon.SortArtifactList4ReposAndRequires(
						&arts, &s.MapRepos)

					Debug(fmt.Sprintf(
						"For provide %s found multiple packages. Using %s",
						k, arts[0].GetPackage().PackageName()))

					// Delete the packages related with the same provides
					// loser.
					for k, _ := range m {
						if k != arts[0].GetPackage().PackageName() {
							delete(s.availableArtsMap.Artifacts, k)
						}
					}

				}

			}
		}
	}

	// Process all selected packages to install.
	// Created the key list to permit changes on the map
	// meantime that packages are elaborated.
	pList := []string{}
	for pname, _ := range s.availableArtsMap.Artifacts {
		pList = append(pList, pname)
	}
	// The iteration order of the map is random.
	sort.Strings(pList)

	err = s.resolvePackages(&pList)
	if err != nil {
		return nil, nil, err
	}

	// Check the requested packages provided by other packages
	// selected in the same transaction.
	err = s.checkProvidedCandidates(pkgs)
	if err != nil {
		return nil, nil, err
	}

	// Cleanup resources
	s.systemMap = nil
	s.conflictsMap = nil
	s.providesMap = nil
	// Cleanup memory
	s.MapRepos = nil

	// Create the list of package to install
	if s.Opts.NoDeps {
		for _, pkg := range pkgs {
			plist, _ := s.candidatesMap.Artifacts[pkg.PackageName()]
			if len(plist) == 0 {
				// POST: Check if the package is provided
				plist = s.candidatesMap.GetProvides(pkg.PackageName())
				if len(plist) == 0 {
					Warning(fmt.Sprintf("No candidates found for %s", pkg.PackageName()))
				} else if !ans2Install.IsPresent(plist[0]) {
					ans2Install.Artifacts = append(ans2Install.Artifacts, plist[0])
				}
			} else if !ans2Install.IsPresent(plist[0]) {
				ans2Install.Artifacts = append(ans2Install.Artifacts, plist[0])
			}
		}
	} else {
		for pkg, _ := range s.candidatesMap.Artifacts {
			plist, _ := s.candidatesMap.Artifacts[pkg]
			ans2Install.Artifacts = append(ans2Install.Artifacts, plist[0])
		}
	}

	return ans2Install, ans2Remove, nil
}

// checkProvidedCandidates checks the requested packages that are
// provided by another package selected in the same transaction
// (for example a dependency of another package) and it keeps the
// package with the greater version. The provider is dropped only
// if it isn't requested or required by other candidates.
func (s *Solver) checkProvidedCandidates(pkgs []*pkg.DefaultPackage) error {
	requested := make(map[string]bool, 0)
	for _, p := range pkgs {
		requested[p.PackageName()] = true
	}

	for _, p := range pkgs {
		pname := p.PackageName()

		for _, provider := range s.providesMap.Packages[pname] {
			arts, present := s.candidatesMap.Artifacts[pname]
			if !present {
				// POST: package already dropped or not selected.
				break
			}

			provName := provider.PackageName()
			if provName == pname {
				continue
			}

			provArts, present := s.candidatesMap.Artifacts[provName]
			if !present {
				// POST: the provider is not between the candidates.
				continue
			}

			provided := provArts[0].GetPackage().GetProvidePackage(pname)
			if provided == nil {
				continue
			}

			gpP, err := provided.ToGentooPackage()
			if err != nil {
				return err
			}
			gpC, err := arts[0].GetPackage().ToGentooPackage()
			if err != nil {
				return err
			}
			greater, err := gpP.GreaterThan(gpC)
			if err != nil {
				return err
			}

			if greater {
				Warning(fmt.Sprintf("%s already provided by %s.",
					pname, provName))
				delete(s.candidatesMap.Artifacts, pname)
			} else if !requested[provName] && !s.isRequiredByCandidates(provName) {
				Debug(fmt.Sprintf("[%s] provides %s with a lower version. Dropped.",
					provName, pname))
				delete(s.candidatesMap.Artifacts, provName)
			}
		}
	}

	return nil
}

// isRequiredByCandidates returns true if the package is
// required by one of the candidates.
func (s *Solver) isRequiredByCandidates(pname string) bool {
	for k := range s.candidatesMap.Artifacts {
		for _, r := range s.candidatesMap.Artifacts[k][0].GetPackage().PackageRequires {
			if r.PackageName() == pname {
				return true
			}
		}
	}
	return false
}

// resolvePackages resolves the packages in input. If the versions selected
// aren't compatible it retries without the versions that block the resolution.
func (s *Solver) resolvePackages(pList *[]string) error {
	var ans error

	maxAttempts := s.Config.GetSolverOptions().GetMaxAttempts()
	queue := []map[string][]string{{}}
	for attempt := 0; attempt < len(queue) && attempt < maxAttempts; attempt++ {
		s.banned = queue[attempt]
		s.blockers = []*pkg.PackageThin{}
		s.dropCandidates(0, 0)

		var err error
		for _, pname := range *pList {
			err = s.resolvePackage(pname, []string{})
			if err != nil && !s.Opts.Force {
				break
			}
			err = nil
		}
		if err == nil {
			s.dropSelectedReasons()
			return nil
		}
		if ans == nil {
			ans = err
		}

		for _, b := range s.blockers {
			next := maps.Clone(s.banned)
			next[b.PackageName()] = append(slices.Clone(next[b.PackageName()]), b.Version)
			sort.Strings(next[b.PackageName()])
			if !slices.ContainsFunc(queue, func(e map[string][]string) bool {
				return maps.EqualFunc(e, next, slices.Equal[[]string])
			}) {
				queue = append(queue, next)
			}
		}
	}

	if len(queue) > maxAttempts {
		Warning(fmt.Sprintf(
			"Stopped after %d attempts with other versions to try. Increase the option solver.max_attempts to continue the search.",
			maxAttempts))
	}

	return ans
}

func (s *Solver) addCandidate(name, parent string, arts *[]*artifact.PackageArtifact) {
	p := packageOf((*arts)[0])
	for _, prov := range p.Provides {
		s.providesMap.Add(prov.PackageName(), p)
	}
	s.candidatesMap.Artifacts[name] = *arts
	s.candidatesQueue = append(s.candidatesQueue, queuedCandidate{name, parent})
}

// dropCandidates drops the last candidates and the last available packages
// added, with the exclusion of the first ncandidates and navailables.
func (s *Solver) dropCandidates(ncandidates, navailables int) {
	for i := len(s.candidatesQueue) - 1; i >= ncandidates; i-- {
		name := s.candidatesQueue[i].name
		for _, prov := range packageOf(s.candidatesMap.Artifacts[name][0]).Provides {
			// The providers are dropped in reverse order.
			k := prov.PackageName()
			s.providesMap.Packages[k] = s.providesMap.Packages[k][:len(s.providesMap.Packages[k])-1]
		}
		delete(s.candidatesMap.Artifacts, name)
	}
	s.candidatesQueue = s.candidatesQueue[:ncandidates]

	for _, name := range s.availableQueue[navailables:] {
		delete(s.availableArtsMap.Artifacts, name)
	}
	s.availableQueue = s.availableQueue[:navailables]
}

// addAvailable adds the dependency found on the repositories.
func (s *Solver) addAvailable(art *artifact.PackageArtifact) {
	name := packageOf(art).PackageName()
	if !s.availableArtsMap.HasKey(name) {
		s.availableQueue = append(s.availableQueue, name)
	}
	s.availableArtsMap.Add(art)
}

// packageOf returns the package of the artefact without cloning it.
// It must be used only for reading.
func packageOf(a *artifact.PackageArtifact) *pkg.DefaultPackage {
	if a.Runtime != nil {
		return a.Runtime
	}
	return a.GetPackage()
}

func (s *Solver) resolvePackage(pkgstr string, stack []string) error {
	if helpers.ContainsElem(&stack, pkgstr) {
		// POST: this dependency/package is already been elaborated.
		return nil
	}

	_, ok := s.candidatesMap.Artifacts[pkgstr]
	if ok {
		// POST: the package is already been elaborated
		return nil
	}

	parent := ""
	if len(stack) > 0 {
		parent = stack[len(stack)-1]
	}

	if !s.availableArtsMap.HasKey(pkgstr) {
		// POST: Another version of the parent could be usable.
		s.addReason(ReasonNotFound, pkgstr, parent)
		return fmt.Errorf("No valid version available for %s required by %s", pkgstr, parent)
	}

	// Sort all available versions of the selected package.
	// The first is the major version
	selectedArts, err := s.availableArtsMap.GetSortedArtifactsByKey(pkgstr)
	if err != nil {
		return err
	}

	foundMatched := false

	// NOTE: if the package is not installed in the system
	//  means that there aren't packages that requires it.

	// Map to avoid processing of the same version multiple time.
	bannedVersion := make(map[string]bool, 0)

	for idx, _ := range selectedArts {
		art := selectedArts[idx]

		// If version is already been processed and banned I will
		// skip the artefact
		if _, ok := bannedVersion[art.GetPackage().GetVersion()]; ok {
			continue
		}

		if s.isBanned(pkgstr, art) {
			continue
		}

		// Check if the selected package is in conflicts with
		// existing tree.
		if !s.Opts.IgnoreConflicts && s.artefactIsInConflict(art) {
			bannedVersion[art.GetPackage().GetVersion()] = true
			Debug(fmt.Sprintf(
				"For %s banning version %s for conflicts with existing tree.",
				art.GetPackage().HumanReadableString(),
				art.GetPackage().GetVersion(),
			))
			continue
		}

		// Validate the selected package with new packages
		// in queue.
		admit, err := s.artefactAdmitByQueue(art, 0)
		if err != nil {
			return err
		}

		if !admit {
			continue
		}

		var admittedDeps bool
		ncandidates, navailables := len(s.candidatesQueue), len(s.availableQueue)
		if s.Opts.NoDeps {
			admittedDeps = true
		} else {
			ss := append(stack, art.GetPackage().PackageName())
			// Check and in queue all package dependencies
			admittedDeps, err = s.processArtefactDeps(art, ss)
			if err == nil && admittedDeps && !s.Opts.Force {
				// Validate the versions selected for the dependencies.
				admittedDeps, err = s.artefactAdmitByQueue(art, ncandidates)
			}
			if err != nil {
				return err
			}
		}

		if !admittedDeps {
			// POST: Not all packages dependencies are admit by
			//       the current system.
			s.dropCandidates(ncandidates, navailables)
			Debug(fmt.Sprintf(
				"For %s not found admitted dependencies.",
				art.GetPackage().HumanReadableString()))
			continue
		}

		foundMatched = true
		// The first version of the list is the version used.
		selectedArts = selectedArts[idx:]
		break
	}

	if !foundMatched {
		var str string
		if len(stack) > 0 {
			str = fmt.Sprintf(
				"No valid or admitted version found for dependency %s", pkgstr)
		} else {
			str = fmt.Sprintf(
				"No valid candidate or valid dependencies found for %s", pkgstr)
		}
		Debug(str)
		return errors.New(str)
	}

	// Rebuild the list of available versions to exclude already banned version
	validArts := []*artifact.PackageArtifact{}
	for idx, _ := range selectedArts {
		art := selectedArts[idx]
		if _, ok := bannedVersion[art.GetPackage().GetVersion()]; ok {
			continue
		}
		validArts = append(validArts, art)
	}

	s.addCandidate(pkgstr, parent, &validArts)

	return nil
}

func (s *Solver) processArtefactDeps(art *artifact.PackageArtifact, stack []string) (bool, error) {
	candidate := art.GetPackage()

	if len(candidate.PackageRequires) == 0 {
		return true, nil
	}

	for _, p := range candidate.PackageRequires {

		val, ok := s.systemMap.Packages[p.PackageName()]
		if ok {
			// Check if the dependency installed is admitted by the
			// package to install
			admit, err := candidate.Admit(val[0])
			if err != nil {
				return false, err
			} else if !admit {
				// Check if the package is in the queue of the packages to upgrade.
				if _, present := s.availableArtsMap.Artifacts[p.PackageName()]; !present {
					s.addReason(ReasonInstalled, candidate.HumanReadableString(),
						val[0].HumanReadableString())
					return false, nil
				}
			} else {
				// Nothing to do. The dependency is already on system and is valid.
				continue
			}
		}

		// Check if the dependency is provided.
		provides, ok := s.providesMap.Packages[p.PackageName()]
		if ok {
			provMatched := false
			// Check if the provieded version is admitted by the package
			for _, prov := range provides {
				for idx, _ := range prov.Provides {
					admit, _ := candidate.Admit(prov.Provides[idx])
					if admit {
						provMatched = true
						break
					}
				}
				if provMatched {
					break
				}
			}

			if provMatched {
				// Nothing to do. The dependency is already on system as
				// provides.
				continue
			}
		}

		// POST: the dependency is not installed. Check if already been elaborated
		_, ok = s.candidatesMap.Artifacts[p.PackageName()]
		if ok {
			// POST: dependency already added on queue and elaborated.
			//       The version is validated at the end by resolvePackage.
			continue
		}

		// POST: check if the dependency is already on stack
		if helpers.ContainsElem(&stack, p.PackageName()) {
			// POST: this dependency/package is under analysis.
			continue
		}

		// POST: Check if the dependency is in the list of the packages
		//       to elaborate and to install
		var reposArtifacts *[]*artifact.PackageArtifact
		var err error
		provStr := ""

		if _, onQueue := s.availableArtsMap.Artifacts[p.PackageName()]; onQueue {
			// Sort all available versions of the selected package.
			// The first is the major version
			if s.MapRepos != nil {
				selectedArts, err := s.availableArtsMap.GetArtifactsByKey(p.PackageName())
				if err != nil {
					return false, err
				}

				wagon.SortArtifactList4VersionAndRepos(&selectedArts,
					&s.MapRepos, true)

				reposArtifacts = &selectedArts
			} else {
				selectedArts, err := s.availableArtsMap.GetSortedArtifactsByKey(p.PackageName())
				if err != nil {
					return false, err
				}
				reposArtifacts = &selectedArts
			}

		} else {

			// Search all availables artefacts from enabled repositories.
			searchOpts := &wagon.StonesSearchOpts{
				Packages: []*pkg.DefaultPackage{
					pkg.NewPackageWithCatThin(p.Category, p.Name, p.Version),
				},
				Categories:       []string{},
				Labels:           []string{},
				LabelsMatches:    []string{},
				Matches:          []string{},
				FilesOwner:       []string{},
				Annotations:      []string{},
				Hidden:           false,
				AndCondition:     false,
				WithFiles:        true,
				WithRootfsPrefix: false,
				Full:             true,
				OnlyPackages:     true,
				IgnoreMasks:      s.Opts.IgnoreMasks,
			}
			Debug(fmt.Sprintf("[%30s] Searching for dependency %s...",
				candidate.PackageName(), searchOpts.Packages[0].PackageName()))
			reposArtifacts, err = s.Searcher.SearchArtifacts(searchOpts)
			if err != nil {
				return false, err
			}

			// Sort packages for version and repos (on reverse).
			// For the packages that provide the dependency is used
			// the provided version.
			wagon.SortArtifactList4UpgradeVersionAndRepos(
				reposArtifacts, s.MapRepos, p.PackageName())

			// If the package with the greater version provides the
			// dependency we need to use the name of the package that
			// provides the requirements.
			if len(*reposArtifacts) > 0 &&
				(*reposArtifacts)[0].GetPackage().PackageName() != p.PackageName() {
				provStr = (*reposArtifacts)[0].GetPackage().PackageName()
			}

			// Convert the results in a map with all available versions of the
			// selected packages.
			for _, depArt := range *reposArtifacts {
				s.addAvailable(depArt)
			}

		}

		if provStr != "" {
			err = s.resolvePackage(provStr, stack)
		} else {
			err = s.resolvePackage(p.PackageName(), stack)
		}
		if err != nil {
			if strings.HasPrefix(err.Error(), "No valid") {
				return false, nil
			}
			return false, err
		}

	} // end for

	return true, nil
}

// artefactAdmitByQueue checks the artefact with the candidates in queue
// starting from the position first.
func (s *Solver) artefactAdmitByQueue(art *artifact.PackageArtifact, first int) (bool, error) {
	p := packageOf(art)
	ans := true

	// Check if existing conflicts field are in
	// conflicts with the selected artefact
	for _, c := range s.candidatesQueue[first:] {
		queued := packageOf(s.candidatesMap.Artifacts[c.name][0])

		admit, err := s.compatible(queued, p)
		if err != nil {
			return false, err
		} else if !admit {
			s.addReason(ReasonNotCompatible, p.HumanReadableString(),
				queued.HumanReadableString())
			s.addBlockers(c, p)
			ans = false
		}
	}

	return ans, nil
}

// compatible checks the requires and the conflicts between a package
// in queue and the package p in both directions.
func (s *Solver) compatible(queued, p *pkg.DefaultPackage) (bool, error) {
	admit, err := s.admits(queued, p, s.Opts.IgnoreConflicts)
	if err != nil || !admit || s.Opts.Force || queued.AtomMatches(p) {
		return admit, err
	}
	// The conflict is ignored if the package replaces the package in queue.
	return s.admits(p, queued, s.Opts.IgnoreConflicts ||
		p.GetProvidePackage(queued.PackageName()) != nil)
}

func (s *Solver) admits(p, to *pkg.DefaultPackage, ignoreConflicts bool) (bool, error) {
	if s.Opts.NoDeps || ignoreConflicts {
		filtered := &pkg.DefaultPackage{}
		if !s.Opts.NoDeps {
			filtered.PackageRequires = p.PackageRequires
		}
		if !ignoreConflicts {
			filtered.PackageConflicts = p.PackageConflicts
		}
		p = filtered
	}
	return p.Admit(to)
}

// addBlockers registers the version of the candidate not compatible with the
// package p and the versions of the packages that require the candidate, if
// there are other versions that could change the selection.
func (s *Solver) addBlockers(c queuedCandidate, p *pkg.DefaultPackage) {
	var dep *pkg.DefaultPackage

	// NOTE: The parent is always in queue after its dependencies.
	for _, q := range s.candidatesQueue {
		if q.name != c.name {
			continue
		}
		selected := packageOf(s.candidatesMap.Artifacts[q.name][0])
		for _, art := range s.availableArtsMap.Artifacts[q.name] {
			other := packageOf(art)
			if other.GetVersion() == selected.GetVersion() || s.isBanned(q.name, art) {
				continue
			}

			useful := false
			if dep == nil {
				useful, _ = s.compatible(other, p)
			} else {
				// With the same selector the dependency doesn't change.
				useful = requireOf(selected, dep) != requireOf(other, dep)
			}
			if useful {
				s.blockers = append(s.blockers, selected.ToPackageThin())
				break
			}
		}
		dep = selected
		c.name = q.parent
	}
}

// requireOf returns the selectors used by the package p for the package dep.
func requireOf(p, dep *pkg.DefaultPackage) string {
	ans := ""
	for _, r := range p.PackageRequires {
		if r.AtomMatches(dep) || dep.GetProvidePackage(r.PackageName()) != nil {
			ans += r.HumanReadableString() + " "
		}
	}
	return ans
}

func (s *Solver) isBanned(name string, art *artifact.PackageArtifact) bool {
	return slices.Contains(s.banned[name], packageOf(art).GetVersion())
}

// addReason registers why a version isn't usable.
func (s *Solver) addReason(reason, name, by string) {
	r := SolverReason{Package: name, Reason: reason, By: by}
	if !slices.ContainsFunc(s.reasons, func(e *SolverReason) bool { return *e == r }) {
		s.reasons = append(s.reasons, &r)
	}
}

// dropSelectedReasons drops the reasons of the versions discarded by
// an attempt but selected at the end.
func (s *Solver) dropSelectedReasons() {
	for _, c := range s.candidatesQueue {
		name := packageOf(s.candidatesMap.Artifacts[c.name][0]).HumanReadableString()
		s.reasons = slices.DeleteFunc(s.reasons, func(r *SolverReason) bool {
			return r.Package == name
		})
	}
}

// GetReasons returns the versions discarded by the last elaboration.
func (s *Solver) GetReasons() *[]*SolverReason {
	return &s.reasons
}

func (s *Solver) artefactIsInConflict(art *artifact.PackageArtifact) bool {
	p := art.GetPackage()
	cc, ok := s.conflictsMap.Packages[p.PackageName()]
	if ok {
		for _, c := range cc {
			// Check if propagate error
			valid, _ := c.Admit(p)
			if !valid {
				s.addReason(ReasonInstalled, p.HumanReadableString(), c.HumanReadableString())
				return true
			}
		}
	}

	// Check if the artefact has conflicts with existing tree.
	for _, c := range p.PackageConflicts {
		val, present := s.systemMap.Packages[c.PackageName()]
		if present {
			if valid, _ := p.Admit(val[0]); !valid {
				// Check if the package will replace this.
				prov := p.GetProvidePackage(val[0].PackageName())
				if prov != nil {
					Debug(fmt.Sprintf(
						"[%s] conflict with %s but is provided. Ignoring it.",
						p.HumanReadableString(), val[0].HumanReadableString()))
				} else {

					ps := c.Clone().(*pkg.DefaultPackage)
					ps.Version = ">=0"

					// Check if the conflicts is related to a package
					// candidates for the upgrade and/or with a valid dependency
					// in the tree that will be updated
					// Search all availables artefacts from enabled repositories.
					searchOpts := &wagon.StonesSearchOpts{
						Packages:         []*pkg.DefaultPackage{ps},
						Categories:       []string{},
						Labels:           []string{},
						LabelsMatches:    []string{},
						Matches:          []string{},
						FilesOwner:       []string{},
						Annotations:      []string{},
						Hidden:           false,
						AndCondition:     false,
						WithFiles:        true,
						WithRootfsPrefix: false,
						Full:             true,
						OnlyPackages:     true,
						IgnoreMasks:      s.Opts.IgnoreMasks,
					}
					reposArtifacts, err := s.Searcher.SearchArtifacts(searchOpts)
					if err != nil {
						// TODO: propagate error
						return true
					}

					block := true
					for _, depArt := range *reposArtifacts {
						dpkg := depArt.GetPackage()
						if valid, _ := p.Admit(dpkg); valid {
							Debug(fmt.Sprintf(
								"[%s] conflict with %s but there is version %s as candidate for upgrade. Ignoring it.",
								p.HumanReadableString(), val[0].HumanReadableString(),
								dpkg.HumanReadableString(),
							))
							block = false
							break
						} else {
							Debug(fmt.Sprintf(
								"[%s] conflict with %s. Skip version %s.",
								p.HumanReadableString(), val[0].HumanReadableString(),
								dpkg.HumanReadableString(),
							))
						}
					}

					if block {
						s.addReason(ReasonInstalled, p.HumanReadableString(),
							val[0].HumanReadableString())
						return true
					}
				}
			}
		}
	}

	return false
}

func (s *Solver) prepareConflictsAndSystemMap(systemPkgs *pkg.Packages, withReverseRequires bool) {
	// Prepare the conflicts map to speedup checks
	s.conflictsMap = pkg.NewPkgsMapList()
	// Prepare the system packages map to speedup check
	s.systemMap = pkg.NewPkgsMapList()
	// Prepare the provides map of the installed packages.
	s.providesMap = pkg.NewPkgsMapList()
	// Reset the selection of a previous call.
	s.candidatesMap = artifact.NewArtifactsMap()
	s.candidatesQueue = nil
	s.availableQueue = nil
	s.banned = make(map[string][]string, 0)
	s.reasons = []*SolverReason{}

	if withReverseRequires {
		s.requiresMap = pkg.NewPkgsMapList()
	}

	for _, p := range *systemPkgs {
		if !s.Opts.IgnoreConflicts {
			pconflicts := p.GetConflicts()
			if len(pconflicts) > 0 {
				for _, c := range pconflicts {
					s.conflictsMap.Add(c.PackageName(), p.(*pkg.DefaultPackage))
				}
			}
		}

		if len(p.(*pkg.DefaultPackage).Provides) > 0 {
			for _, prov := range p.(*pkg.DefaultPackage).Provides {
				s.providesMap.Add(prov.PackageName(), p.(*pkg.DefaultPackage))
			}
		}

		if withReverseRequires {
			// POST: Register the map of the reverse requires for all
			//       required packages of the selected package.
			if len(p.(*pkg.DefaultPackage).PackageRequires) > 0 {
				for _, req := range p.(*pkg.DefaultPackage).PackageRequires {
					s.requiresMap.Add(req.PackageName(), p.(*pkg.DefaultPackage))
				}
			}
		}

		s.systemMap.Add(p.PackageName(), p.(*pkg.DefaultPackage))
	}

}
