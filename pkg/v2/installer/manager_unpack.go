/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package installer

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	. "github.com/macaroni-os/anise/pkg/logger"
	pkg "github.com/macaroni-os/anise/pkg/package"
	artifact "github.com/macaroni-os/anise/pkg/v2/compiler/types/artifact"
	wagon "github.com/macaroni-os/anise/pkg/v2/repository"
)

// UnpackPackage extracts all the files of the package in the target
// directory. The package isn't registered in the database and the
// finalizer is not executed. If the selector matches multiple versions
// the last one is used.
func (m *ArtifactsManager) UnpackPackage(p *pkg.DefaultPackage,
	targetDir string) (*artifact.PackageArtifact, error) {

	dir, err := filepath.Abs(targetDir)
	if err != nil {
		return nil, err
	}
	if dir == string(os.PathSeparator) {
		return nil, errors.New("the directory / isn't permitted, use install instead")
	}

	searcher := wagon.NewSearcherSimple(m.Config)
	defer searcher.Close()

	res, err := searcher.SearchArtifacts(&wagon.StonesSearchOpts{
		Packages:    pkg.DefaultPackages{p},
		Hidden:      true,
		IgnoreMasks: true,
	})
	if err != nil {
		return nil, err
	}

	arts := artifact.NewArtifactsMap()
	for _, a := range *res {
		// Ignore the packages that only provide the selected package.
		if a.GetPackage().PackageName() == p.PackageName() {
			arts.Add(a)
		}
	}
	sorted, err := arts.GetSortedArtifactsByKey(p.PackageName())
	if err != nil {
		return nil, fmt.Errorf("package %s (version %s) not found",
			p.PackageName(), p.GetVersion())
	}
	art := sorted[0]

	err = m.downloadArtifacts([]*artifact.PackageArtifact{art},
		make(map[string]*wagon.WagonRepository, 0))
	if err != nil {
		return nil, err
	}

	if err = os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}

	Debug(fmt.Sprintf("Unpack package %s in %s",
		art.GetPackage().HumanReadableString(), dir))

	// All the files are extracted: the subsets are ignored.
	if err = art.Unpack(dir, false); err != nil {
		return nil, fmt.Errorf("unpack package %s failed: %w",
			art.GetPackage().HumanReadableString(), err)
	}

	return art, nil
}
