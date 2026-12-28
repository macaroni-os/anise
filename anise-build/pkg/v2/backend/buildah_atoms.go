/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package backend

import (
	"archive/tar"
	"fmt"
	"io"
	"os"
	"path/filepath"

	. "github.com/macaroni-os/anise/pkg/logger"
	"github.com/macaroni-os/anise/pkg/v2/compiler/types/artifact"
	"github.com/macaroni-os/anise/pkg/v2/compiler/types/options"

	tarf "github.com/geaaru/tar-formers/pkg/executor"
	tarf_specs "github.com/geaaru/tar-formers/pkg/specs"
)

// createAtomsImage creates the image used as base of the builder image
// with the files of the atoms and of the base image in a single layer.
func (b *Buildah) createAtomsImage(art *artifact.PackageArtifact,
	workdir string, solution *artifact.ArtifactsPack,
	opts *options.Compiler, repos []*atomsRepository) error {

	atomsImage := fmt.Sprintf("%s:atoms-%s", opts.PushImageRepository,
		art.BuildImageHash)

	isAvailable, err := b.HasLocalTaggedImage(atomsImage)
	if err != nil {
		return err
	} else if isAvailable {
		return nil
	}

	InfoC(fmt.Sprintf(
		":factory: Prepare atoms image %s for %s",
		atomsImage,
		art.GetPackage().HumanReadableString()))

	err = b.downloadAtoms(repos)
	if err != nil {
		return err
	}

	sourceImage := ""
	if art.CompileSpec.Image != "scratch" {
		sourceImage = art.CompileSpec.Image
	}

	if (art.CompileSpec.Package != nil && art.CompileSpec.Package.HasRequires()) ||
		len(art.CompileSpec.Copy) > 0 {

		// POST: Build the image with the requires and the copy
		//       steps to use as source of the atoms image.
		sourceImage = fmt.Sprintf("%s:pre-atoms-%s", opts.PushImageRepository,
			art.BuildImageHash)

		dockerFile := filepath.Join(filepath.Dir(workdir),
			fmt.Sprintf("%s-pre-atoms.dockerfile", art.BuildImageHash))

		dockerSteps, err := b.createBuildDockerSteps(art, solution, opts)
		if err != nil {
			return err
		}

		err = os.WriteFile(dockerFile, []byte(dockerSteps), 0644)
		if err != nil {
			return err
		}

		err = b.BuildImage(art, opts, workdir, dockerFile, sourceImage)
		if err != nil {
			return err
		}
	}

	err = b.importAtomsImage(sourceImage, atomsImage, repos, opts)
	if err != nil {
		return err
	}

	InfoC(fmt.Sprintf(":spouting_whale: Atoms image %s generated for %s.",
		atomsImage, art.GetPackage().HumanReadableString()))

	return nil
}

// importAtomsImage merges the atoms tarballs and the rootfs of the source
// image (if defined). The first input that writes a path wins, so the
// atoms override the files of the source image.
func (b *Buildah) importAtomsImage(sourceImage, imageName string,
	repos []*atomsRepository, opts *options.Compiler) error {

	tarformers := b.createTarFormers()
	tarformers.SetFileWriterHandler(atomsFileWriterHandler)

	inputs := []tarf.BridgeInput{}
	for _, r := range repos {
		spec := tarf_specs.NewSpecFile()
		if r.Field.Spec != nil {
			*spec = *r.Field.Spec
		}
		spec.Summary = false

		for _, a := range r.Artifacts.Artifacts {
			inputs = append(inputs, tarf.BridgeInput{
				Spec: spec,
				Open: func() (io.ReadCloser, error) {
					return openAtomArchive(a)
				},
			})
		}
	}

	if sourceImage != "" {
		inputs = append(inputs, tarf.BridgeInput{
			Spec: tarf_specs.NewSpecFile(),
			Open: func() (io.ReadCloser, error) {
				reader, writer := io.Pipe()
				go func() {
					tw := tar.NewWriter(writer)
					err := b.writeImage(tw, sourceImage, nil, opts)
					if err == nil {
						err = tw.Close()
					}
					writer.CloseWithError(err)
				}()
				return reader, nil
			},
		})
	}

	specImporter := tarf_specs.NewSpecFile()
	specImporter.MapEntities = false
	specImporter.SameChtimes = false
	specImporter.BrokenLinksFatal = true
	specImporter.Writer = tarf_specs.NewWriter()

	return b.importImage("scratch", imageName, opts, func(w io.Writer) error {
		tarformers.SetWriter(w)
		return tarformers.RunTaskBridgeMulti(inputs, specImporter)
	})
}
