/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package backend

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	cfg "github.com/macaroni-os/anise/pkg/config"
	fhelpers "github.com/macaroni-os/anise/pkg/helpers/file"
	. "github.com/macaroni-os/anise/pkg/logger"
	pkg "github.com/macaroni-os/anise/pkg/package"
	"github.com/macaroni-os/anise/pkg/v2/compiler/types/artifact"
	"github.com/macaroni-os/anise/pkg/v2/compiler/types/options"

	tarf "github.com/geaaru/tar-formers/pkg/executor"
	"github.com/geaaru/tar-formers/pkg/specs"
	tarf_specs "github.com/geaaru/tar-formers/pkg/specs"
	tarf_tools "github.com/geaaru/tar-formers/pkg/tools"
)

type Dockerv3 struct {
	Config *cfg.AniseConfig
}

type DockerImageInfo struct {
	Containers   string `json:"Containers,omitempty"`
	CreatedAt    string `json:"CreatedAt,omitempty"`
	CreatedSince string `json:"CreatedSince,omitempty"`
	Digest       string `json:"Digest,omitempty`
	ID           string `json:"ID,omitempty"`
	Repository   string `json:"Repository,omitempty"`
	SharedSize   string `json:"SharedSize,omitempty"`
	Tag          string `json:"Tag,omitempty"`
	UniqueSize   string `json:UniqueSize,omitempty"`
	VirtualSize  string `json:VirtualSize,omitempty"`
}

// Mutex to avoid errors on parallel
// setup of the viper object.
var mutex sync.Mutex

func NewDockerv3Backend(c *cfg.AniseConfig) BackendCompiler {
	return &Dockerv3{
		Config: c,
	}
}

func (d *Dockerv3) GenerateBuildImageHash(art *artifact.PackageArtifact,
	pthin *pkg.PackageThin, solution *artifact.ArtifactsPack,
	opts *options.Compiler) error {

	var psha hash.Hash = sha256.New()

	b, err := json.Marshal(pthin)
	if err != nil {
		return fmt.Errorf(
			"Error on generate build image hash for package %s: %s",
			pthin.PackageName(), err.Error())
	}

	psha.Write(b)

	// The package thin is been generated using versions of the solution
	// but using only the package version doesn't permit to catch variation
	// of upper dependencies. For this reason we use the final image sha
	// of the images that are always based on the uppper dependency hash.
	if pthin.HasRequires() {
		solutionMap := solution.ToMap()
		for _, dep := range pthin.GetRequires() {

			key := dep.PackageName()
			if solutionMap.HasKey(key) {
				parts, _ := solutionMap.GetArtifactsByKey(key)

				if parts[0].GetFinalImageHash() != "" {
					psha.Write([]byte(parts[0].GetFinalImageHash()))
				}

			} else {
				parts := solutionMap.GetProvides(key)
				if len(parts) > 0 && parts[0].GetFinalImageHash() != "" {
					psha.Write([]byte(parts[0].GetFinalImageHash()))
				}
			}

		}
	}

	// For build images using envs, prelude, image, seed
	if len(art.CompileSpec.Env) > 0 {
		for i := range art.CompileSpec.Env {
			psha.Write([]byte(art.CompileSpec.Env[i]))
		}
	}
	if len(art.CompileSpec.Prelude) > 0 {
		for i := range art.CompileSpec.Prelude {
			psha.Write([]byte(art.CompileSpec.Prelude[i]))
		}
	}
	if len(art.CompileSpec.Image) > 0 {
		psha.Write([]byte(art.CompileSpec.Image))
	}
	if len(art.CompileSpec.Atoms) > 0 {
		err = d.writeAtomsHash(psha, art.CompileSpec)
		if err != nil {
			return err
		}
	}

	var h []byte = psha.Sum(nil)

	art.BuildImageHash = hex.EncodeToString(h)
	return nil
}

func (d *Dockerv3) GenerateFinalImageHash(art *artifact.PackageArtifact,
	pthin *pkg.PackageThin, solution *artifact.ArtifactsPack,
	opts *options.Compiler) error {

	// NOTE: I generate the hashing inside the docker backend
	//       because different technologies uses different logics.

	var psha hash.Hash = sha256.New()

	b, err := json.Marshal(pthin)
	if err != nil {
		return fmt.Errorf(
			"Error on generate build image hash for package %s: %s",
			pthin.PackageName(), err.Error())
	}

	psha.Write(b)

	// The package thin is been generated using versions of the solution
	// but using only the package version doesn't permit to catch variation
	// of upper dependencies. For this reason we use the final image sha
	// of the images that are always based on the uppper dependency hash.
	if pthin.HasRequires() {
		solutionMap := solution.ToMap()
		for _, dep := range pthin.GetRequires() {

			key := dep.PackageName()
			if solutionMap.HasKey(key) {
				parts, _ := solutionMap.GetArtifactsByKey(key)

				if parts[0].GetFinalImageHash() != "" {
					psha.Write([]byte(parts[0].GetFinalImageHash()))
				}

			} else {
				parts := solutionMap.GetProvides(key)
				if len(parts) > 0 && parts[0].GetFinalImageHash() != "" {
					psha.Write([]byte(parts[0].GetFinalImageHash()))
				}
			}

		}
	}

	// For build images using envs, prelude, image, seed
	if len(art.CompileSpec.Env) > 0 {
		for i := range art.CompileSpec.Env {
			psha.Write([]byte(art.CompileSpec.Env[i]))
		}
	}
	if len(art.CompileSpec.Prelude) > 0 {
		for i := range art.CompileSpec.Prelude {
			psha.Write([]byte(art.CompileSpec.Prelude[i]))
		}
	}
	if len(art.CompileSpec.Steps) > 0 {
		for i := range art.CompileSpec.Steps {
			psha.Write([]byte(art.CompileSpec.Steps[i]))
		}
	}
	if len(art.CompileSpec.Image) > 0 {
		psha.Write([]byte(art.CompileSpec.Image))
	}
	if len(art.CompileSpec.Includes) > 0 {
		for i := range art.CompileSpec.Includes {
			psha.Write([]byte(art.CompileSpec.Includes[i]))
		}
	}
	if len(art.CompileSpec.Excludes) > 0 {
		for i := range art.CompileSpec.Excludes {
			psha.Write([]byte(art.CompileSpec.Excludes[i]))
		}
	}
	if len(art.CompileSpec.Atoms) > 0 {
		// The atoms are resolved by CreateBuildImage with the
		// selected versions before the final image hash generation.
		err = d.writeAtomsHash(psha, art.CompileSpec)
		if err != nil {
			return err
		}
	}

	var h []byte = psha.Sum(nil)

	art.FinalImageHash = hex.EncodeToString(h)
	return nil
}

// createBuildDockerSteps returns the docker steps of the base image,
// the requires and the copy of the build image.
func (d *Dockerv3) createBuildDockerSteps(art *artifact.PackageArtifact,
	solution *artifact.ArtifactsPack,
	opts *options.Compiler) (string, error) {

	dockerSteps := ""

	if art.CompileSpec.Image != "" {
		// POST: We use defined image for build
		dockerSteps = fmt.Sprintf("FROM %s", art.CompileSpec.Image)
	}

	if art.CompileSpec.Package != nil && len(art.CompileSpec.Package.GetRequires()) > 0 {

		// NOTE: I consider that all dependencies are elaborated
		//       before this package. This means that all artefacts
		//       are already with the BuilderImageHash and
		//       FinalImageHash attributes valorized.

		solutionMap := solution.ToMap()

		for idx, art := range art.CompileSpec.Package.GetRequires() {

			// Retrieve artefact from solution to retrieves
			// all hashes.
			deps, err := solutionMap.GetArtifactsByKey(art.PackageName())
			if err != nil {
				return "", err
			}

			if idx == 0 && dockerSteps == "" {
				dockerSteps += fmt.Sprintf("FROM %s:%s",
					opts.PushImageRepository,
					deps[0].GetFinalImageHash())
			} else {
				dockerSteps += "\n" +
					fmt.Sprintf("COPY --from=%s:%s / /",
						opts.PushImageRepository,
						deps[0].GetFinalImageHash())
			}
		}

	}

	if dockerSteps == "" {

		dockerSteps = "FROM scratch"

	}

	if art.CompileSpec.Copy != nil && len(art.CompileSpec.Copy) > 0 {

		solutionMap := solution.ToMap()

		for _, cf := range art.CompileSpec.Copy {

			if cf.Package != nil {

				// Retrieve artefact from solution to retrieves
				// all hashes.
				deps, err := solutionMap.GetArtifactsByKey(cf.Package.PackageName())
				if err != nil {
					return "", err
				}

				dockerSteps += "\n" +
					fmt.Sprintf("COPY --from=%s:%s %s %s",
						opts.PushImageRepository,
						deps[0].GetFinalImageHash(),
						cf.Source, cf.Destination)

			} else {

				dockerSteps += "\n" +
					fmt.Sprintf("COPY --from=%s %s %s",
						cf.Image, cf.Source, cf.Destination)

			}

		}

	}

	return dockerSteps, nil
}

func (d *Dockerv3) createBuildDockerfile(art *artifact.PackageArtifact,
	solution *artifact.ArtifactsPack,
	opts *options.Compiler, dockerFile string) error {

	var dockerSteps string
	var err error

	if len(art.CompileSpec.Atoms) > 0 {
		// POST: The atoms image contains the rootfs of the base
		//       image, the requires, the copy and the atoms files.
		dockerSteps = fmt.Sprintf("FROM %s:atoms-%s",
			opts.PushImageRepository, art.BuildImageHash)
	} else {
		dockerSteps, err = d.createBuildDockerSteps(art, solution, opts)
		if err != nil {
			return err
		}
	}

	dockerSteps += "\n" +
		"COPY . /anisebuild\n" +
		"WORKDIR /anisebuild"

	// Set main ENV
	dockerSteps += "\n" +
		fmt.Sprintf("ENV PACKAGE_NAME=%s PACKAGE_CATEGORY=%s PACKAGE_VERSION=%s",
			art.GetPackage().GetName(),
			art.GetPackage().GetCategory(),
			art.GetPackage().GetVersion())

	if len(art.CompileSpec.Env) > 0 {
		dockerSteps += "\nENV"
		for _, e := range art.CompileSpec.Env {
			dockerSteps += fmt.Sprintf(" %s", e)
		}
	}

	if len(art.CompileSpec.Prelude) > 0 {
		for _, r := range art.CompileSpec.Prelude {
			dockerSteps += fmt.Sprintf("\nRUN %s", r)
		}
	}

	Debug(fmt.Sprintf("Build docker file for package %s:\n\n%s\n",
		art.GetPackage().PackageName(),
		dockerSteps))

	return os.WriteFile(dockerFile, []byte(dockerSteps), 0644)
}

func (d *Dockerv3) createFinalDockerfile(art *artifact.PackageArtifact,
	opts *options.Compiler, dockerFile string) error {

	buildTaggedImage := fmt.Sprintf("%s:builder-%s", opts.PushImageRepository,
		art.BuildImageHash)

	dockerSteps := fmt.Sprintf("FROM %s", buildTaggedImage)

	if len(art.CompileSpec.Steps) > 0 {
		for _, r := range art.CompileSpec.Steps {
			dockerSteps += fmt.Sprintf("\nRUN %s", r)
		}
	}

	Debug(fmt.Sprintf("Final docker file for package %s:\n%s\n",
		art.GetPackage().PackageName(),
		dockerSteps))

	return os.WriteFile(dockerFile, []byte(dockerSteps), 0644)
}

func (d *Dockerv3) CreateBuildImage(art *artifact.PackageArtifact,
	builddir string,
	solution *artifact.ArtifactsPack,
	opts *options.Compiler) error {

	// Build staging directory
	buildPkgdir := filepath.Join(builddir,
		art.GetPackage().HumanReadableString())
	workdir := filepath.Join(buildPkgdir, "workdir")

	// Create package build directory
	err := fhelpers.EnsureDir(buildPkgdir + "/")
	if err != nil {
		return err
	}

	// Fetch and resolve the atoms before the hash generation.
	// The selectors of the atoms are replaced with the selected
	// versions used to generate the hash of the build image.
	var atomsRepos []*atomsRepository
	if len(art.CompileSpec.Atoms) > 0 {
		atomsdir := filepath.Join(buildPkgdir, "atoms")
		err = fhelpers.EnsureDir(atomsdir + "/")
		if err != nil {
			return err
		}

		atomsRepos, err = d.resolveAtoms(art.CompileSpec, atomsdir)
		if err != nil {
			return err
		}
	}

	// Using artefacts package thin to build the package Thin with
	// the selected version from the solution and generate
	// the hashing of the build image.

	withDeps := true
	pThin, err := art.ToPackageThin(withDeps, solution.ToMap())
	if err != nil {
		return err
	}

	err = d.GenerateBuildImageHash(art, pThin, solution, opts)
	if err != nil {
		return err
	}

	remoteBuildertaggedImage := fmt.Sprintf("%s:builder-%s", opts.PushImageRepository,
		art.BuildImageHash)

	InfoC(fmt.Sprintf(
		":factory: Building image %s for %s",
		remoteBuildertaggedImage,
		art.GetPackage().HumanReadableString()))

	// Copy the working directory on staging dir
	err = fhelpers.CopyDirNoSync(art.Path, workdir)
	if err != nil {
		return fmt.Errorf("Error on copy file on workdir %s: %s",
			workdir, err.Error())
	}

	// Generate docker file
	dockerFile := filepath.Join(buildPkgdir,
		fmt.Sprintf("%s-builder.dockerfile", art.BuildImageHash))

	Debug(fmt.Sprintf("Creating file %s", dockerFile))

	// Prepare dockerfile for build image
	err = d.createBuildDockerfile(art, solution, opts, dockerFile)
	if err != nil {
		return err
	}

	buildImage := true
	pulledImage := false

	// Check if the image is already present locally
	isAvailable, err := d.HasLocalTaggedImage(remoteBuildertaggedImage)
	if err != nil {
		Warning("Failed searching locallly image " + remoteBuildertaggedImage)
		Warning(err.Error())
	} else if isAvailable {
		buildImage = false
	}

	// TODO: Fix support of different PullImageRepository/PushImageRepository
	if opts.PullFirst && buildImage {
		err := d.PullImage(art, opts, remoteBuildertaggedImage)
		if err == nil {
			buildImage = false
			pulledImage = true
		} else {
			Warning("Failed to download '" + remoteBuildertaggedImage +
				"'. Will keep going and build the image unless you use --fatal")
			Warning(err.Error())
		}
	}

	if buildImage {
		if len(art.CompileSpec.Atoms) > 0 {
			err = d.createAtomsImage(art, workdir, solution, opts, atomsRepos)
			if err != nil {
				return err
			}
		}

		err = d.BuildImage(art, opts,
			workdir, dockerFile, remoteBuildertaggedImage)
		if err != nil {
			return err
		}
	}

	if opts.Push && !pulledImage {
		// Push image only if it's not been pulled
		err = d.PushImage(art, remoteBuildertaggedImage)
		if err != nil {
			return err
		}
	}

	return nil
}

func (d *Dockerv3) BuildImage(art *artifact.PackageArtifact,
	opts *options.Compiler,
	workdir, dockerFile, imagename string) error {

	// NOTE: For squashing image add --squash option from backend-args.
	context := "."
	buildarg := append(opts.BackendArgs, "-f", dockerFile, "-t", imagename, context)
	buildarg = append([]string{"build"}, buildarg...)

	Info(":whale2: Building image " + imagename)
	cmd := exec.Command("docker", buildarg...)
	Debug(fmt.Sprintf(
		"Running command: %s %s", "docker", strings.Join(buildarg, " ")))
	cmd.Dir = workdir
	err := runCommand(cmd)
	if err != nil {
		return err
	}

	Info(":whale: Building image " + imagename + " :check_mark:")

	return nil
}

func (d *Dockerv3) PushImage(art *artifact.PackageArtifact,
	imagename string) error {

	pushargs := []string{"push", imagename}

	Info(":whale2: Pushing image", imagename, "...")

	cmd := exec.Command("docker", pushargs...)
	Debug(fmt.Sprintf(
		"Running command: %s %s", "docker", strings.Join(pushargs, " ")))
	err := runCommand(cmd)
	if err != nil {
		return err
	}

	Info(":whale: Pushed image:", imagename)

	return nil
}

func (d *Dockerv3) PullImage(art *artifact.PackageArtifact,
	opts *options.Compiler,
	imagename string) error {

	pullargs := []string{"pull", imagename}

	Info(":whale2: Trying pulling image", imagename, "...")

	cmd := exec.Command("docker", pullargs...)
	Debug(fmt.Sprintf(
		"Running command: %s %s", "docker", strings.Join(pullargs, " ")))
	err := runCommand(cmd)
	if err != nil {
		return err
	}

	Info(":whale: Pulled image:", imagename)

	return nil
}

func (d *Dockerv3) deleteContainer(name string) {
	deleteargs := []string{"rm", name}

	Debug(":whale: deleting container with name " + name)
	out, err := exec.Command("docker", deleteargs...).CombinedOutput()
	if err != nil {
		Warning("Failed delete container " + name + " for image: " + string(out))
	} else {
		Debug("Container " + name + " removed.")
	}
}

func (d *Dockerv3) createTarFormers() *tarf.TarFormers {
	mutex.Lock()
	defer mutex.Unlock()

	// Create config
	c := tarf_specs.NewConfig(d.Config.Viper)
	c.GetGeneral().Debug = d.Config.GetGeneral().Debug
	c.GetLogging().Level = d.Config.GetLogging().Level

	ans := tarf.NewTarFormers(c)

	return ans
}

func (d *Dockerv3) CreateFinalImage(art *artifact.PackageArtifact,
	builddir string,
	solution *artifact.ArtifactsPack,
	opts *options.Compiler) error {

	withDeps := true
	pThin, err := art.ToPackageThin(withDeps, solution.ToMap())
	if err != nil {
		return err
	}

	err = d.GenerateFinalImageHash(art, pThin, solution, opts)
	if err != nil {
		return err
	}

	remotetaggedImage := fmt.Sprintf("%s:%s", opts.PushImageRepository,
		art.FinalImageHash)

	InfoC(fmt.Sprintf(
		":factory: Prepare generation of final image %s for %s",
		remotetaggedImage,
		art.GetPackage().HumanReadableString()))

	// Build staging directory
	buildPkgdir := filepath.Join(builddir,
		art.GetPackage().HumanReadableString())
	workdir := filepath.Join(buildPkgdir, "workdir")

	// Generate docker file
	dockerFile := filepath.Join(buildPkgdir,
		fmt.Sprintf("%s.dockerfile", art.FinalImageHash))

	Debug(fmt.Sprintf("Creating file %s", dockerFile))

	// Prepare dockerfile for tag package image
	err = d.createFinalDockerfile(art, opts, dockerFile)
	if err != nil {
		return err
	}

	buildImage := true
	pulledImage := false

	// Check if the image is already present locally
	isAvailable, err := d.HasLocalTaggedImage(remotetaggedImage)
	if err != nil {
		Warning("Failed searching locallly image " + remotetaggedImage)
		Warning(err.Error())
	} else if isAvailable {
		buildImage = false
	}

	// TODO: Fix support of different PullImageRepository/PushImageRepository
	if opts.PullFirst && buildImage {
		err := d.PullImage(art, opts, remotetaggedImage)
		if err == nil {
			buildImage = false
			pulledImage = true
		} else {
			Warning("Failed to download '" + remotetaggedImage +
				"'. Will keep going and build the image unless you use --fatal")
			Warning(err.Error())
		}
	}

	if buildImage {

		finalImangeName := art.FinalImageHash

		if art.CompileSpec.GetFlatImage() {
			// If i need flat the image i set a building image name temporary
			remotetaggedImage = fmt.Sprintf("%s:flatten-%s", opts.PushImageRepository,
				art.FinalImageHash)
		}

		err = d.BuildImage(art, opts,
			workdir, dockerFile, remotetaggedImage)
		if err != nil {
			return err
		}

		if art.CompileSpec.GetFlatImage() {

			preflagImage := remotetaggedImage
			remotetaggedImage = fmt.Sprintf("%s:%s", opts.PushImageRepository,
				finalImangeName)

			err = d.FlatImage(art, opts, preflagImage, remotetaggedImage)
			if err != nil {
				return err
			}

		}
	}

	if opts.Push && !pulledImage {
		err = d.PushImage(art, remotetaggedImage)
		if err != nil {
			return err
		}
	}

	art.PackageCacheImage = remotetaggedImage

	return nil
}

func (d *Dockerv3) ExportImage(art *artifact.PackageArtifact,
	opts *options.Compiler) error {

	remotetaggedImage := fmt.Sprintf("%s:%s", opts.PushImageRepository,
		art.FinalImageHash)

	// Create the container from specified image
	createargs := []string{
		"create", remotetaggedImage,
		"-c", "sleep", "1",
	}
	Debug(":whale: Creating container from image " + remotetaggedImage)

	// Creating a fake container to use for the export.
	out, err := exec.Command("docker", createargs...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("failed creating container for image %s: %s",
			remotetaggedImage, err.Error())
	}
	idcontainer := strings.TrimRight(string(out), "\n")
	Debug(":whale: Container for image " + remotetaggedImage + " (id " + idcontainer + ") created.")
	defer d.deleteContainer(idcontainer)

	// Prepare tar-formers stuff to execute
	tarformers := d.createTarFormers()
	spec := tarf_specs.NewSpecFile()
	spec.IgnoreFiles = []string{
		"/.dockerenv",
	}
	spec.MapEntities = false
	spec.SameChtimes = false
	// In general this must be always set a true.
	spec.SameOwner = d.Config.GetGeneral().SameOwner
	spec.BrokenLinksFatal = true
	spec.Summary = true

	// spec writer
	specWriter := tarf_specs.NewSpecFile()
	specWriter.MapEntities = false
	specWriter.SameChtimes = false
	specWriter.SameOwner = d.Config.GetGeneral().SameOwner
	specWriter.BrokenLinksFatal = true
	specWriter.Summary = false
	specWriter.Writer = specs.NewWriter()

	if len(art.CompileSpec.Excludes) > 0 {
		for i := range art.CompileSpec.Excludes {
			spec.IgnoreRegexes = append(spec.IgnoreRegexes,
				art.CompileSpec.Excludes[i])
		}
	}

	if len(art.CompileSpec.Includes) > 0 {
		for i := range art.CompileSpec.Includes {
			spec.MatchPrefix = append(spec.MatchPrefix,
				art.CompileSpec.Includes[i])
		}
	}

	args := []string{}

	if art.CompileSpec.PackageDir == "" {
		args = []string{"export", idcontainer}

		Debug(fmt.Sprintf(":whale: Extracts all container files to %s...",
			filepath.Base(art.Path)))

	} else {

		// Prepare cp command where get stdout pipe.
		// The source path is in the format <container-id>:/path
		sourcePath := idcontainer + ":" + art.CompileSpec.PackageDir
		// The destpath must consider that dockers on cp get only
		// the final directory. So I need manually fix the Rename rule
		// for tarformers.
		paths := strings.Split(art.CompileSpec.PackageDir, "/")
		replacePrefix := art.CompileSpec.PackageDir
		if len(paths) > 2 {
			// Avoid to set final / because we replace with empty string.
			replacePrefix = "/" + paths[len(paths)-1]
		} else if replacePrefix[len(replacePrefix)-1:] == "/" {
			replacePrefix = replacePrefix[0 : len(replacePrefix)-1]
		}

		// Drop first /
		if replacePrefix[0:1] == "/" {
			replacePrefix = replacePrefix[1:]
		}

		Debug(fmt.Sprintf(
			":whale: Copy container file from %s (replace string %s) to %s...",
			sourcePath, replacePrefix, art.Path))

		args = []string{"cp", "-a", sourcePath, "-"}

		spec.RenamePath = []tarf_specs.RenameRule{
			tarf_specs.RenameRule{
				Source: replacePrefix,
				Dest:   "",
			},
		}
	}

	dockerCmd := exec.Command("docker", args...)

	buffered := !d.Config.GetGeneral().ShowBuildOutput
	writer := NewBackendWriter(buffered)

	outReader, err := dockerCmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("failed get stdout pipe for image %s: %s",
			remotetaggedImage, err.Error())
	}
	dockerCmd.Stderr = writer

	tarformers.SetReader(outReader)

	DebugC("Run docker " + strings.Join(args, " "))
	err = dockerCmd.Start()
	if err != nil {
		return fmt.Errorf("error on start docker cp command: %s", err.Error())
	}
	// Prepare the writer
	topts := tarf_tools.NewTarCompressionOpts(true)
	topts.Mode = art.CompressionType
	defer topts.Close()

	err = tarf_tools.PrepareTarWriter(art.Path, topts)
	if err != nil {
		return fmt.Errorf("Error on prepare writer: %s", err.Error())
	}

	if topts.CompressWriter != nil {
		tarformers.SetWriter(topts.CompressWriter)
	} else {
		tarformers.SetWriter(topts.FileWriter)
	}

	err = tarformers.RunTaskBridge(spec, specWriter)
	if err != nil {
		return fmt.Errorf("failed process container tarball: %s", err.Error())
	}

	err = dockerCmd.Wait()
	if err != nil {
		return fmt.Errorf("failed wait command for image %s: %s",
			remotetaggedImage, err.Error())
	}

	if dockerCmd.ProcessState.ExitCode() != 0 {
		return fmt.Errorf("Container export failed for image %s: %s",
			remotetaggedImage, err.Error())
	}

	Debug(":whale: Exported image:", remotetaggedImage)

	art.Metadata = artifact.NewExtraMetadata()
	art.Metadata.Files = tarformers.GetSummary().Files

	// Keep compatibility until the files field will be
	// removed. Like FileList() all the entries except the
	// directories are added: symlinks, hardlinks and special
	// files must be tracked to be removed on uninstall.
	art.Files = []string{}
	for _, f := range art.Metadata.Files {
		if f.Type != tar.TypeDir {
			art.Files = append(art.Files, f.Name)
		}
	}

	return nil
}

func (d *Dockerv3) GeneratePackage(art *artifact.PackageArtifact,
	builddir string, opts *options.Compiler) error {

	art.Path = filepath.Join(builddir, art.GetPackage().GetFingerPrint()+".package.tar")
	art.CompressionType = opts.CompressionType
	if art.CompressionType != tarf_tools.None {
		art.Path += art.CompressionType.Ext()
	}

	// Extract files from the tagged image.
	err := d.ExportImage(art, opts)
	if err != nil {
		return err
	}

	// Create metadata of the package: file list, checksums, sizes, etc.

	if art.CompileSpec.GetPackageDir() != "" {
		Info(":tophat: Packing from output dir", art.CompileSpec.GetPackageDir())
	}

	art.CompileSpec.GetPackage().SetBuildTimestamp(time.Now().String())

	// Generate extra-metadata.json file. The metadata.yaml contains
	// its checksums.
	err = art.WriteExtraMetadata(builddir)
	if err != nil {
		return err
	}

	// Generate metadata.yaml file.
	// Set CachePath equals to Path in order to use deprecated Checksum calculation.
	metadataFile := filepath.Join(builddir, art.GetPackage().GetFingerPrint()+
		"."+pkg.PackageMetaSuffix)
	err = art.WriteYaml(metadataFile)
	if err != nil {
		return err
	}

	return nil
}

func (d *Dockerv3) FlatImage(art *artifact.PackageArtifact,
	opts *options.Compiler, sourceImageName, imageName string) error {

	// Create the container from specified image
	createargs := []string{
		"create", sourceImageName,
		"-c", "sleep", "1",
	}
	Debug(":whale: Creating container from image " + sourceImageName)

	// Creating a fake container to use for the export.
	out, err := exec.Command("docker", createargs...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("failed creating container for image %s: %s",
			sourceImageName, err.Error())
	}
	idcontainer := strings.TrimRight(string(out), "\n")
	Debug(":whale: Container for image " + sourceImageName + " (id " + idcontainer + ") created.")
	defer d.deleteContainer(idcontainer)

	ctx := context.TODO()

	// Prepare tar-formers stuff to execute
	tarformers := d.createTarFormers()

	// Prepare specfile for exporter reader
	specExporter := tarf_specs.NewSpecFile()
	specExporter.IgnoreFiles = []string{
		"/.dockerenv",
	}
	specExporter.MapEntities = false
	specExporter.SameChtimes = false
	specExporter.SameOwner = d.Config.GetGeneral().SameOwner
	specExporter.BrokenLinksFatal = true

	// Prepare specfile for importer writer
	specImporter := tarf_specs.NewSpecFile()
	specImporter.MapEntities = false
	specImporter.SameChtimes = false
	specImporter.SameOwner = d.Config.GetGeneral().SameOwner
	specImporter.BrokenLinksFatal = true
	specImporter.Writer = tarf_specs.NewWriter()

	// Prepare docker export command
	exportCmd := exec.CommandContext(ctx,
		"docker", "export", idcontainer)

	// Prepare docker import command
	importCmd := exec.CommandContext(ctx,
		"docker", "import", "-", imageName)

	// TODO: Add --platform, --message, --change

	exportReader, err := exportCmd.StdoutPipe()
	if err != nil {
		return err
	}

	importWriter, err := importCmd.StdinPipe()
	if err != nil {
		return err
	}

	tarformers.SetReader(exportReader)
	tarformers.SetWriter(importWriter)

	if err = importCmd.Start(); err != nil {
		return fmt.Errorf("docker import: %w", err)
	}

	if err = exportCmd.Start(); err != nil {
		_ = importWriter.Close()
		_ = importCmd.Process.Kill()
		_ = importCmd.Wait()

		return fmt.Errorf("docker export: %w", err)
	}

	err = tarformers.RunTaskBridge(specExporter, specImporter)

	if err != nil {
		_ = importWriter.Close()

		_ = exportCmd.Process.Kill()
		_ = importCmd.Process.Kill()

		_ = exportCmd.Wait()
		_ = importCmd.Wait()

		return fmt.Errorf("tar bridge: %w", err)
	}

	if err = importWriter.Close(); err != nil {
		_ = exportCmd.Process.Kill()
		_ = importCmd.Process.Kill()

		_ = exportCmd.Wait()
		_ = importCmd.Wait()

		return fmt.Errorf("close docker import stdin: %w", err)
	}

	if err = exportCmd.Wait(); err != nil {
		_ = importCmd.Process.Kill()
		_ = importCmd.Wait()

		return fmt.Errorf("docker export: %w", err)
	}

	if err = importCmd.Wait(); err != nil {
		return fmt.Errorf("docker import: %w", err)
	}

	InfoC(fmt.Sprintf(":spouting_whale: Flatten image %s generated for %s.",
		imageName, art.GetPackage().HumanReadableString()))

	return nil
}

func (d *Dockerv3) HasLocalTaggedImage(remotetaggedImage string) (bool, error) {

	// Create the container from specified image
	dockerImageList := []string{
		"image", "list",
		"--filter",
		"reference=" + remotetaggedImage,
		"--format", "json",
	}
	Debug(fmt.Sprintf(":whale: Search image %s locally...", remotetaggedImage))

	out, err := exec.Command("docker", dockerImageList...).CombinedOutput()
	if err != nil {
		return false, fmt.Errorf("failed check if image %s is present locally: %s",
			remotetaggedImage, err.Error())
	}

	if string(out) == "" {
		return false, nil
	}

	dinfo := &DockerImageInfo{}
	err = json.Unmarshal(out, dinfo)
	if err != nil {
		return false, fmt.Errorf("failed unmarshal image data: %s", err.Error())
	}

	InfoC(fmt.Sprintf(
		":factory: Using local image %s (VirtualSize %s) created %s",
		remotetaggedImage, dinfo.VirtualSize, dinfo.CreatedAt))

	return true, nil
}
