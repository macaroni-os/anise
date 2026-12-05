/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package installer

import (
	"fmt"
	"strings"

	pkg "github.com/macaroni-os/anise/pkg/package"
)

const (
	// AniseBinary is the file used to find the package of anise.
	AniseBinary = "/usr/bin/anise"
)

// FindAnisePackage returns the installed package that provides
// the anise binary.
func (m *ArtifactsManager) FindAnisePackage() (*pkg.DefaultPackage, error) {
	m.Setup()

	// Files inside the database are stored without initial /
	exists, p, err := m.ExistsPackageFile(strings.TrimPrefix(AniseBinary, "/"))
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, fmt.Errorf("no installed package provides %s", AniseBinary)
	}

	return p, nil
}
