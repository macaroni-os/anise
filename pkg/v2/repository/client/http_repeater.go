/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package client

import (
	"errors"
	"fmt"

	. "github.com/macaroni-os/anise/pkg/logger"
	"github.com/macaroni-os/anise/pkg/repeater"
	"github.com/macaroni-os/anise/pkg/v2/compiler/types/artifact"

	"github.com/geaaru/rest-guard/pkg/specs"
)

// downloadFromRepeaters tries to retrieve the file from the repeaters
// defined for the repository. It returns nil if the file must be
// retrieved from the urls of the repository.
//
// Without checksums to verify only the repeaters with the relaxed
// validation are used: the content couldn't be checked.
func (c *HttpClient) downloadFromRepeaters(name, file string,
	checksums artifact.Checksums,
	newOpts func() *specs.DownloadOpts) *specs.RestArtefact {

	hasChecksums := len(checksums.VerificationHashes()) > 0

	for idx := range c.Config.Repeaters {
		r := &c.Config.Repeaters[idx]
		if !r.Enable || (!hasChecksums && !r.IsRelaxed()) {
			continue
		}
		if r.OnlyPackages && (!hasChecksums || !repeater.IsPackageFile(name)) {
			continue
		}

		rc, first, err := repeater.GetClient(r,
			c.Config.GetGeneral().GetClientMultiFetch(),
			c.Config.GetGeneral().ClientTimeout)
		if err != nil {
			if first {
				Warning(fmt.Sprintf("Repeater %s ignored: %s", r.Name, err.Error()))
			}
			continue
		}

		upstreams := rc.Upstreams(c.Repository.Name, c.Repository.Urls)
		if len(upstreams) == 0 {
			continue
		}

		artefact, err := rc.Download(&repeater.Request{
			Repository: c.Repository.Name,
			Upstreams:  upstreams,
			File:       name,
			Checksums:  checksums,
		}, file, newOpts())
		if err == nil {
			err = artifact.Checksums(artefact.Checksums).Compare(checksums)
			if err != nil {
				// The file is replaced by the next download.
				Warning(fmt.Sprintf(
					"Invalid file %s received from the repeater %s: %s",
					name, r.Name, err.Error()))
				continue
			}
			Debug("Downloaded", name, "of", c.Repository.Name,
				"from the repeater", r.Name)
			return artefact
		}

		if err == repeater.ErrDown {
			// POST: warning already printed.
			continue
		}
		if err == repeater.ErrNotCached {
			Debug(fmt.Sprintf("File %s not in the cache of the repeater %s.",
				name, r.Name))
		} else if errors.Is(err, repeater.ErrDown) {
			Warning(fmt.Sprintf("Repeater %s: %s", r.Name, err.Error()))
		} else {
			Debug(fmt.Sprintf("Repeater %s, file %s: %s", r.Name, name, err.Error()))
		}
	}

	return nil
}
