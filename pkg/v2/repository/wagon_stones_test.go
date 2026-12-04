/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package repository

import (
	"reflect"
	"testing"

	pkg "github.com/macaroni-os/anise/pkg/package"
	artifact "github.com/macaroni-os/anise/pkg/v2/compiler/types/artifact"
)

func TestStoneDescriptionAndUri(t *testing.T) {
	uri := []string{"https://github.com/macaroni-os/anise"}

	p := pkg.NewPackageWithCatThin("system", "anise", "0.42.3")
	p.Description = "Container based package manager"
	p.Uri = uri
	art := &artifact.PackageArtifact{Runtime: p}

	for _, test := range []struct {
		name        string
		full        bool
		description string
		uri         []string
	}{
		{name: "without full", full: false},
		{name: "with full", full: true,
			description: "Container based package manager", uri: uri},
	} {
		t.Run(test.name, func(t *testing.T) {
			stone := NewStone(art, "system", false, test.full)

			if stone.Description != test.description {
				t.Errorf("expected description %q, got %q",
					test.description, stone.Description)
			}
			if !reflect.DeepEqual(stone.Uri, test.uri) {
				t.Errorf("expected uri %v, got %v", test.uri, stone.Uri)
			}

			// The conversion to package keeps the values.
			sp := stone.ToPackage()
			if sp.Description != test.description {
				t.Errorf("expected package description %q, got %q",
					test.description, sp.Description)
			}
			if len(test.uri) > 0 && !reflect.DeepEqual(sp.Uri, test.uri) {
				t.Errorf("expected package uri %v, got %v", test.uri, sp.Uri)
			}
		})
	}
}
