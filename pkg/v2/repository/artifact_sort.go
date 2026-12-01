/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package repository

import (
	"sort"

	artifact "github.com/macaroni-os/anise/pkg/v2/compiler/types/artifact"
)

func SortArtifactList4VersionAndRepos(artsref *[]*artifact.PackageArtifact,
	rmap *map[string]*WagonRepository, reverse bool) {
	sortArtifactList4VersionAndRepos(artsref, *rmap, reverse, "")
}

func SortArtifactList4UpgradeVersionAndRepos(artsref *[]*artifact.PackageArtifact,
	rmap map[string]*WagonRepository, packageName string) {
	sortArtifactList4VersionAndRepos(artsref, rmap, true, packageName)
}

func sortArtifactList4VersionAndRepos(artsref *[]*artifact.PackageArtifact,
	mapRepos map[string]*WagonRepository, reverse bool, packageName string) {
	arts := *artsref

	// Sort packages ordered for version and for repository priority.
	sort.Slice(arts[:], func(i, j int) bool {

		pi := arts[i].GetPackage()
		pj := arts[j].GetPackage()

		// NOTE: If i don't find the repository in the
		//       map i consider a priority with value 100
		irprio := 100
		jrprio := 100

		if r, ok := mapRepos[pi.Repository]; ok {
			irprio = r.Identity.Priority
		}
		if r, ok := mapRepos[pj.Repository]; ok {
			jrprio = r.Identity.Priority
		}

		// In an upgrade, compare the versions of the installed atom.
		// Keep the repository priority of the actual artifacts.
		if packageName != "" {
			if prov := pi.GetProvidePackage(packageName); prov != nil &&
				pi.PackageName() != packageName {
				pi = prov
			}
			if prov := pj.GetProvidePackage(packageName); prov != nil &&
				pj.PackageName() != packageName {
				pj = prov
			}
		}

		gi, _ := pi.ToGentooPackage()
		gj, _ := pj.ToGentooPackage()
		sameVersion, _ := gi.Equal(gj)
		if sameVersion {
			if reverse {
				return irprio > jrprio
			} else {
				return irprio < jrprio
			}
		} else {
			ans, _ := gi.LessThan(gj)
			if reverse {
				return !ans
			} else {
				return ans
			}
		}

	})
}

func SortArtifactList4RequiresAndRepos(artsref *[]*artifact.PackageArtifact,
	rmap *map[string]*WagonRepository) {

	arts := *artsref
	mapRepos := *rmap

	// Sort packages ordered for number of requires
	// and for repository priority
	sort.Slice(arts[:], func(i, j int) bool {

		arti := arts[i]
		artj := arts[j]

		pi := arti.GetPackage()
		pj := artj.GetPackage()

		ireq := pi.HasRequires()
		jreq := pj.HasRequires()

		// NOTE: If i don't find the repository in the
		//       map i consider a priority with value 100
		irprio := 100
		jrprio := 100

		if r, ok := mapRepos[pi.Repository]; ok {
			irprio = r.Identity.Priority
		}
		if r, ok := mapRepos[pj.Repository]; ok {
			jrprio = r.Identity.Priority
		}

		if ireq && jreq {
			if len(pi.PackageRequires) == len(pj.PackageRequires) {
				return irprio < jrprio
			}
			return len(pi.PackageRequires) < len(pj.PackageRequires)
		} else if !ireq && !jreq {
			return irprio < jrprio
		} else if !ireq {
			return true
		}
		return false
	})
}

// Sort packages ordered for repository priority,
// for number of requires and for PackageName()
func SortArtifactList4ReposAndRequires(artsref *[]*artifact.PackageArtifact,
	rmap *map[string]*WagonRepository) {

	arts := *artsref
	mapRepos := *rmap

	// Sort packages ordered for number of requires
	// and for repository priority
	sort.Slice(arts[:], func(i, j int) bool {

		arti := arts[i]
		artj := arts[j]

		pi := arti.GetPackage()
		pj := artj.GetPackage()

		ireq := pi.HasRequires()
		jreq := pj.HasRequires()

		// NOTE: If i don't find the repository in the
		//       map i consider a priority with value 100
		irprio := 100
		jrprio := 100

		if r, ok := mapRepos[pi.Repository]; ok {
			irprio = r.Identity.Priority
		}
		if r, ok := mapRepos[pj.Repository]; ok {
			jrprio = r.Identity.Priority
		}

		if irprio == jrprio {
			if ireq && jreq {
				if len(pi.PackageRequires) == len(pj.PackageRequires) {
					return pi.PackageName() < pj.PackageName()
				}
				return len(pi.PackageRequires) < len(pj.PackageRequires)
			} else if !ireq && !jreq {
				return pi.PackageName() < pj.PackageName()
			} else if !ireq {
				return true
			}
		} else {
			return irprio < jrprio
		}

		return false
	})
}
