/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package backend

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"

	cfg "github.com/macaroni-os/anise/pkg/config"
	fhelpers "github.com/macaroni-os/anise/pkg/helpers/file"
	. "github.com/macaroni-os/anise/pkg/logger"
	pkg "github.com/macaroni-os/anise/pkg/package"
	"github.com/macaroni-os/anise/pkg/v2/compiler/types/artifact"
	"github.com/macaroni-os/anise/pkg/v2/compiler/types/options"
	"github.com/macaroni-os/anise/pkg/v2/compiler/types/specs"
	"github.com/macaroni-os/anise/pkg/v2/installer"
	wagon "github.com/macaroni-os/anise/pkg/v2/repository"
	"github.com/macaroni-os/anise/pkg/v2/repository/mask"
	"github.com/macaroni-os/anise/pkg/v2/solver"

	tarf "github.com/geaaru/tar-formers/pkg/executor"
	tarf_specs "github.com/geaaru/tar-formers/pkg/specs"
	tarf_tools "github.com/geaaru/tar-formers/pkg/tools"
)

// atomsRepository contains the isolated configuration used to sync
// the metadata and to download the packages of an atoms repository
// under the build directory without touching the anise system paths.
type atomsRepository struct {
	Config    *cfg.AniseConfig
	Repo      *wagon.WagonRepository
	Field     *specs.AtomsField
	Artifacts *artifact.ArtifactsPack
}

// resolveAtoms syncs the atoms repositories under the atomsdir directory
// and replaces the artefacts of every atoms field with the packages
// selected by the solver.
func (d *Dockerv3) resolveAtoms(spec *specs.CompilationSpec,
	atomsdir string) ([]*atomsRepository, error) {

	ans := []*atomsRepository{}

	for idx := range spec.Atoms {
		field := &spec.Atoms[idx]

		r, err := d.syncAtomsRepository(field, atomsdir)
		if err != nil {
			return nil, fmt.Errorf("failed sync of the atoms repository %s: %s",
				field.Repository, err.Error())
		}

		err = r.resolve()
		if err != nil {
			return nil, fmt.Errorf("failed resolve atoms of the repository %s: %s",
				field.Repository, err.Error())
		}

		ans = append(ans, r)
	}

	return ans, nil
}

// ResolveAtoms fetches the atoms repositories under the build directory
// of the package and replaces the selectors of the atoms with the
// selected versions. It's used when the build image is not created
// (for example by the tree images command).
func (d *Dockerv3) ResolveAtoms(art *artifact.PackageArtifact, builddir string) error {
	if len(art.CompileSpec.Atoms) == 0 {
		return nil
	}

	atomsdir := filepath.Join(builddir,
		art.GetPackage().HumanReadableString(), "atoms")
	err := fhelpers.EnsureDir(atomsdir + "/")
	if err != nil {
		return err
	}

	_, err = d.resolveAtoms(art.CompileSpec, atomsdir)
	return err
}

// syncAtomsRepository downloads the metadata of the atoms repository
// under a directory of atomsdir using an isolated configuration.
func (d *Dockerv3) syncAtomsRepository(field *specs.AtomsField,
	atomsdir string) (*atomsRepository, error) {

	if field.Repository == "" || field.Repository == "." ||
		field.Repository == ".." ||
		filepath.Base(field.Repository) != field.Repository {
		return nil, fmt.Errorf("invalid repository name '%s'", field.Repository)
	}

	if len(field.Artefacts) == 0 {
		return nil, errors.New("no artefacts defined")
	}

	var repo *cfg.AniseRepository
	if len(field.Urls) > 0 {
		repo = cfg.NewAniseRepository(field.Repository,
			wagon.HttpRepositoryType, "", field.Urls, 0, true, true)
	} else {
		// POST: Using the repository defined in the anise-build configuration.
		r, err := d.Config.GetSystemRepository(field.Repository)
		if err != nil {
			return nil, err
		}
		repo = r.Clone()
		if len(repo.Urls) == 0 {
			return nil, errors.New("no repository urls configured")
		}

		// Set the urls of the configuration to the atoms field
		// in order to use them on the hash generation.
		field.Urls = append([]string{}, repo.Urls...)
	}

	if field.Type != "" {
		repo.Type = field.Type
	}
	repo.Enable = true
	repo.Cached = true

	rootfs, err := os.MkdirTemp(atomsdir, "repo-")
	if err != nil {
		return nil, err
	}

	// Create an isolated configuration to store the repository
	// metadata and the packages cache under the build directory.
	isolated := *d.Config
	isolated.System.Rootfs = rootfs
	isolated.System.DatabasePath = ""
	isolated.System.PkgsCachePath = "packages"
	isolated.System.TmpDirBase = filepath.Join(rootfs, "tmp")
	isolated.ConfigFromHost = true

	if repo.Type == wagon.DiskRepositoryType && !d.Config.ConfigFromHost {
		// The isolated configuration uses the build directory as rootfs.
		// The disk urls are resolved with the original rootfs.
		origRootfs, err := d.Config.GetSystem().GetRootFsAbs()
		if err != nil {
			return nil, err
		}

		urls := []string{}
		for _, u := range repo.Urls {
			urls = append(urls, filepath.Join(origRootfs, u))
		}
		repo.Urls = urls
	}
	isolated.SystemRepositories = []cfg.AniseRepository{*repo}

	// Sync the repository metadata under the build directory.
	repobasedir := isolated.GetSystem().GetRepoDatabaseDirPath(repo.Name)
	wr := wagon.NewWagonRepository(repo.Clone())
	wr.Config = &isolated
	err = wr.SyncTo(repobasedir, true)
	wr.ClearCatalog()
	if err != nil {
		return nil, err
	}

	// Reload the identity to use the urls of the configuration
	// and not the urls defined in the remote repository.yaml.
	wr = wagon.NewWagonRepository(repo)
	wr.Config = &isolated
	err = wr.ReadWagonIdentify(repobasedir)
	if err != nil {
		return nil, fmt.Errorf("failed read identity of the repository: %s",
			err.Error())
	}

	return &atomsRepository{
		Config: &isolated,
		Repo:   wr,
		Field:  field,
	}, nil
}

// resolve selects the packages of the atoms field without
// dependencies and replaces the requested artefacts with
// the selected versions.
func (r *atomsRepository) resolve() error {
	rules := mask.NewPackageMaskFile(r.Field.Repository)
	rules.Rules = r.Field.MaskRules
	err := rules.BuildMap()
	if err != nil {
		return fmt.Errorf("invalid mask rule: %s", err.Error())
	}
	maskManager := mask.NewPackagesMaskManager(r.Config)
	maskManager.Files = append(maskManager.Files, rules)

	pkgs := []*pkg.DefaultPackage{}
	for _, p := range r.Field.Artefacts {
		if p == nil || p.Category == "" || p.Name == "" {
			return errors.New("each artefact must define category and name")
		}
		if p.Version == "" {
			p = pkg.NewPackageWithCatThin(p.Category, p.Name, ">=0")
		}
		pkgs = append(pkgs, p)
	}

	searcher := wagon.NewSearcherSimple(r.Config)
	searcher.SetMaskManager(maskManager)

	// The atoms are installed without dependencies.
	s := solver.NewSolver(r.Config, &solver.SolverOpts{NoDeps: true})
	s.Searcher = searcher
	s.SetDatabase(pkg.NewInMemoryDatabase(false))

	selected, _, err := s.Install(&pkgs)
	if err != nil {
		return err
	}

	if len(selected.Artifacts) != len(pkgs) {
		return fmt.Errorf("resolved %d of %d requested artefacts",
			len(selected.Artifacts), len(pkgs))
	}

	// Replace the requested artefacts with the selected versions.
	artefacts := []*pkg.DefaultPackage{}
	for _, a := range selected.Artifacts {
		p := *a.GetPackage()
		p.Path = ""
		artefacts = append(artefacts, &p)
	}
	r.Field.Artefacts = artefacts
	r.Artifacts = selected

	return nil
}

// writeAtomsHash writes the package thin of the atoms with the
// selected versions to the hash. A package rebuilt with the same
// version doesn't change the hash.
func (d *Dockerv3) writeAtomsHash(psha hash.Hash, spec *specs.CompilationSpec) error {

	for _, field := range spec.Atoms {
		psha.Write([]byte(field.Repository))
		for i := range field.Urls {
			psha.Write([]byte(field.Urls[i]))
		}

		for _, p := range field.Artefacts {
			b, err := json.Marshal(p.ToPackageThin())
			if err != nil {
				return fmt.Errorf(
					"Error on generate atoms hash for package %s: %s",
					p.PackageName(), err.Error())
			}
			psha.Write(b)
		}
	}

	return nil
}

// downloadAtoms downloads and verifies the atoms packages
// in the cache of the isolated configuration.
func (d *Dockerv3) downloadAtoms(repos []*atomsRepository) error {

	for _, r := range repos {
		aManager := installer.NewArtifactsManager(r.Config)
		n := len(r.Artifacts.Artifacts)

		for idx, a := range r.Artifacts.Artifacts {
			msg := fmt.Sprintf("[%3d of %3d] %s", idx+1, n,
				a.GetPackage().HumanReadableString())

			err := aManager.DownloadPackage(a, r.Repo, msg)
			if err != nil {
				return fmt.Errorf("failed download atom %s: %s",
					a.GetPackage().HumanReadableString(), err.Error())
			}
		}
	}

	return nil
}

// createAtomsImage creates the image used as base of the builder image.
// The tarballs of the atoms are merged in memory with the rootfs of the
// base image (if defined) and imported as a single layer image.
func (d *Dockerv3) createAtomsImage(art *artifact.PackageArtifact,
	workdir string, solution *artifact.ArtifactsPack,
	opts *options.Compiler, repos []*atomsRepository) error {

	atomsImage := fmt.Sprintf("%s:atoms-%s", opts.PushImageRepository,
		art.BuildImageHash)

	// Check if the image is already present locally
	isAvailable, err := d.HasLocalTaggedImage(atomsImage)
	if err != nil {
		Warning("Failed searching locallly image " + atomsImage)
		Warning(err.Error())
	} else if isAvailable {
		return nil
	}

	InfoC(fmt.Sprintf(
		":factory: Prepare atoms image %s for %s",
		atomsImage,
		art.GetPackage().HumanReadableString()))

	err = d.downloadAtoms(repos)
	if err != nil {
		return err
	}

	sourceImage := ""
	if art.CompileSpec.Image != "" && art.CompileSpec.Image != "scratch" {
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

		dockerSteps, err := d.createBuildDockerSteps(art, solution, opts)
		if err != nil {
			return err
		}

		Debug(fmt.Sprintf("Pre-atoms docker file for package %s:\n\n%s\n",
			art.GetPackage().PackageName(),
			dockerSteps))

		err = os.WriteFile(dockerFile, []byte(dockerSteps), 0644)
		if err != nil {
			return err
		}

		err = d.BuildImage(art, opts, workdir, dockerFile, sourceImage)
		if err != nil {
			return err
		}
	}

	err = d.importAtomsImage(sourceImage, atomsImage, repos)
	if err != nil {
		return err
	}

	InfoC(fmt.Sprintf(":spouting_whale: Atoms image %s generated for %s.",
		atomsImage, art.GetPackage().HumanReadableString()))

	return nil
}

// importAtomsImage streams the atoms tarballs and the export of the
// source image (if defined) to the docker import command.
// The first input that writes a path wins, so the atoms override
// the files of the source image.
func (d *Dockerv3) importAtomsImage(sourceImage, imageName string,
	repos []*atomsRepository) error {

	ctx := context.TODO()

	// Prepare tar-formers stuff to execute
	tarformers := d.createTarFormers()
	tarformers.SetFileWriterHandler(atomsFileWriterHandler)

	inputs := []tarf.BridgeInput{}
	for _, r := range repos {
		spec := tarf_specs.NewSpecFile()
		if r.Field.Spec != nil {
			*spec = *r.Field.Spec
		}
		spec.Summary = false

		for idx := range r.Artifacts.Artifacts {
			a := r.Artifacts.Artifacts[idx]
			inputs = append(inputs, tarf.BridgeInput{
				Spec: spec,
				Open: func() (io.ReadCloser, error) {
					return openAtomArchive(a)
				},
			})
		}
	}

	var exportCmd *exec.Cmd = nil
	if sourceImage != "" {
		// Create the container from source image
		createargs := []string{
			"create", sourceImage,
			"-c", "sleep", "1",
		}
		Debug(":whale: Creating container from image " + sourceImage)

		out, err := exec.Command("docker", createargs...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("failed creating container for image %s: %s\n%s",
				sourceImage, err.Error(), string(out))
		}
		idcontainer := strings.TrimRight(string(out), "\n")
		Debug(":whale: Container for image " + sourceImage + " (id " + idcontainer + ") created.")
		defer d.deleteContainer(idcontainer)

		// Prepare specfile for exporter reader
		specExporter := tarf_specs.NewSpecFile()
		specExporter.IgnoreFiles = []string{
			"/.dockerenv",
		}
		specExporter.MapEntities = false
		specExporter.SameChtimes = false
		specExporter.SameOwner = d.Config.GetGeneral().SameOwner
		specExporter.BrokenLinksFatal = true

		// Prepare docker export command. The export is started
		// only when all atoms are been processed.
		exportCmd = exec.CommandContext(ctx, "docker", "export", idcontainer)
		exportReader, err := exportCmd.StdoutPipe()
		if err != nil {
			return err
		}

		inputs = append(inputs, tarf.BridgeInput{
			Spec: specExporter,
			Open: func() (io.ReadCloser, error) {
				err := exportCmd.Start()
				if err != nil {
					return nil, fmt.Errorf("docker export: %w", err)
				}
				return exportReader, nil
			},
		})
	}

	// Prepare specfile for importer writer
	specImporter := tarf_specs.NewSpecFile()
	specImporter.MapEntities = false
	specImporter.SameChtimes = false
	specImporter.SameOwner = d.Config.GetGeneral().SameOwner
	specImporter.BrokenLinksFatal = true
	specImporter.Writer = tarf_specs.NewWriter()

	// Prepare docker import command
	importCmd := exec.CommandContext(ctx,
		"docker", "import", "-", imageName)
	writer := NewBackendWriter(true)
	importCmd.Stderr = writer

	importWriter, err := importCmd.StdinPipe()
	if err != nil {
		return err
	}

	tarformers.SetWriter(importWriter)

	if err = importCmd.Start(); err != nil {
		return fmt.Errorf("docker import: %w", err)
	}

	// Stop the export command if it's been started.
	stopExport := func() {
		if exportCmd != nil && exportCmd.Process != nil {
			_ = exportCmd.Process.Kill()
			_ = exportCmd.Wait()
		}
	}

	err = tarformers.RunTaskBridgeMulti(inputs, specImporter)
	if err != nil {
		_ = importWriter.Close()
		_ = importCmd.Process.Kill()
		_ = importCmd.Wait()
		stopExport()

		return fmt.Errorf("tar bridge: %w", err)
	}

	if err = importWriter.Close(); err != nil {
		_ = importCmd.Process.Kill()
		_ = importCmd.Wait()
		stopExport()

		return fmt.Errorf("close docker import stdin: %w", err)
	}

	if exportCmd != nil {
		if err = exportCmd.Wait(); err != nil {
			_ = importCmd.Process.Kill()
			_ = importCmd.Wait()

			return fmt.Errorf("docker export: %w", err)
		}
	}

	if err = importCmd.Wait(); err != nil {
		return fmt.Errorf("docker import: %s\n%s", err.Error(),
			writer.GetCombinedOutput())
	}

	return nil
}

// atomsFileWriterHandler skips the root directory and rejects the
// paths that are outside of the rootfs.
func atomsFileWriterHandler(_, name string, _ *tar.Header, _ *tar.Writer,
	opts *tarf.TarFileOperation, _ *tarf.TarFormers) error {

	// The reader spec has already applied its filters and renames.
	name = path.Clean(name)
	if name == "." {
		opts.Skip = true
		return nil
	}

	if path.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") {
		return fmt.Errorf("invalid archive path %s", name)
	}

	return nil
}

// atomArchiveReader permits to close the file and the
// compression reader of the package tarball.
type atomArchiveReader struct {
	io.Reader
	opts *tarf_tools.TarReaderCompressionOpts
}

func openAtomArchive(a *artifact.PackageArtifact) (io.ReadCloser, error) {
	opts := tarf_tools.NewTarReaderCompressionOpts(false)
	opts.Mode = tarf_tools.ParseCompressionMode(string(a.CompressionType))

	err := tarf_tools.PrepareTarReader(a.CachePath, opts)
	if err != nil {
		opts.Close()
		return nil, fmt.Errorf("failed open tarball of the atom %s: %s",
			a.GetPackage().HumanReadableString(), err.Error())
	}

	var reader io.Reader = opts.FileReader
	if opts.CompressReader != nil {
		reader = opts.CompressReader
	}

	return &atomArchiveReader{Reader: reader, opts: opts}, nil
}

func (r *atomArchiveReader) Close() error {
	r.opts.Close()
	return nil
}
