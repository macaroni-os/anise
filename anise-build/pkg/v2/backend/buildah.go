/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package backend

import (
	"archive/tar"
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	cfg "github.com/macaroni-os/anise/pkg/config"
	fhelpers "github.com/macaroni-os/anise/pkg/helpers/file"
	. "github.com/macaroni-os/anise/pkg/logger"
	pkg "github.com/macaroni-os/anise/pkg/package"
	"github.com/macaroni-os/anise/pkg/v2/compiler/types/artifact"
	"github.com/macaroni-os/anise/pkg/v2/compiler/types/options"

	tarf_tools "github.com/geaaru/tar-formers/pkg/tools"
)

// The images are created in the docker format in order to be
// compatible with the images of the docker backend.
const buildahImageFormat = "docker"

// copyRootfsRegex matches the steps that copy the whole
// rootfs of an image.
var copyRootfsRegex = regexp.MustCompile(`^COPY --from=(\S+) / /$`)

// Buildah builds the packages with buildah. The hashes, the docker files
// and the atoms are managed with the same code of the Dockerv3 backend.
type Buildah struct {
	*Dockerv3
}

func NewBuildahBackend(c *cfg.AniseConfig) BackendCompiler {
	return &Buildah{
		Dockerv3: &Dockerv3{Config: c},
	}
}

// BuildahUnshare executes again the current command in the user namespace
// of buildah when the user is not root. The filesystem of the containers is
// available only inside this namespace.
func BuildahUnshare() error {
	if os.Geteuid() == 0 {
		return nil
	}

	buildah, err := exec.LookPath("buildah")
	if err != nil {
		return err
	}

	exe, err := os.Executable()
	if err != nil {
		return err
	}

	args := append([]string{"buildah", "unshare", exe}, os.Args[1:]...)
	return syscall.Exec(buildah, args, os.Environ())
}

// buildah runs the buildah command and returns the stdout.
func (b *Buildah) buildah(args ...string) (string, error) {
	var stdout, stderr bytes.Buffer

	Debug("Running command: buildah " + strings.Join(args, " "))
	cmd := exec.Command("buildah", args...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err != nil {
		return "", fmt.Errorf("failed buildah %s: %s\n%s",
			args[0], err.Error(), stderr.String())
	}

	return strings.TrimSpace(stdout.String()), nil
}

// mountImage creates a container from the image and returns the id
// and the directory with the rootfs. The container must be removed with
// deleteContainer.
func (b *Buildah) mountImage(image string, opts *options.Compiler) (string, string, error) {
	args := []string{"from", "--quiet"}
	for _, a := range opts.BackendArgs {
		// The other options are only for the build command.
		if strings.HasPrefix(a, "--platform=") {
			args = append(args, a)
		}
	}

	id, err := b.buildah(append(args, image)...)
	if err != nil {
		return "", "", err
	}

	dir, err := b.buildah("mount", id)
	if err != nil {
		b.deleteContainer(id)
		return "", "", err
	}

	return id, dir, nil
}

func (b *Buildah) deleteContainer(id string) {
	_, err := b.buildah("rm", id)
	if err != nil {
		Warning("Failed delete container " + id + ": " + err.Error())
	}
}

func (b *Buildah) CreateBuildImage(art *artifact.PackageArtifact,
	builddir string,
	solution *artifact.ArtifactsPack,
	opts *options.Compiler) error {

	// Build staging directory
	buildPkgdir := filepath.Join(builddir,
		art.GetPackage().HumanReadableString())
	workdir := filepath.Join(buildPkgdir, "workdir")

	err := fhelpers.EnsureDir(buildPkgdir + "/")
	if err != nil {
		return err
	}

	// The atoms must be resolved before the hash generation.
	var atomsRepos []*atomsRepository
	if len(art.CompileSpec.Atoms) > 0 {
		atomsdir := filepath.Join(buildPkgdir, "atoms")
		err = fhelpers.EnsureDir(atomsdir + "/")
		if err != nil {
			return err
		}

		atomsRepos, err = b.resolveAtoms(art.CompileSpec, atomsdir)
		if err != nil {
			return err
		}
	}

	withDeps := true
	pThin, err := art.ToPackageThin(withDeps, solution.ToMap())
	if err != nil {
		return err
	}

	err = b.GenerateBuildImageHash(art, pThin, solution, opts)
	if err != nil {
		return err
	}

	image := fmt.Sprintf("%s:builder-%s", opts.PushImageRepository,
		art.BuildImageHash)

	InfoC(fmt.Sprintf(
		":factory: Building image %s for %s",
		image, art.GetPackage().HumanReadableString()))

	// Copy the working directory on staging dir
	err = fhelpers.CopyDirNoSync(art.Path, workdir)
	if err != nil {
		return fmt.Errorf("Error on copy file on workdir %s: %s",
			workdir, err.Error())
	}

	dockerFile := filepath.Join(buildPkgdir,
		fmt.Sprintf("%s-builder.dockerfile", art.BuildImageHash))

	err = b.createBuildDockerfile(art, solution, opts, dockerFile)
	if err != nil {
		return err
	}

	return b.prepareImage(art, opts, image, func() error {
		if len(art.CompileSpec.Atoms) > 0 {
			err := b.createAtomsImage(art, workdir, solution, opts, atomsRepos)
			if err != nil {
				return err
			}
		}

		return b.BuildImage(art, opts, workdir, dockerFile, image)
	})
}

func (b *Buildah) CreateFinalImage(art *artifact.PackageArtifact,
	builddir string,
	solution *artifact.ArtifactsPack,
	opts *options.Compiler) error {

	withDeps := true
	pThin, err := art.ToPackageThin(withDeps, solution.ToMap())
	if err != nil {
		return err
	}

	err = b.GenerateFinalImageHash(art, pThin, solution, opts)
	if err != nil {
		return err
	}

	image := fmt.Sprintf("%s:%s", opts.PushImageRepository,
		art.FinalImageHash)

	InfoC(fmt.Sprintf(
		":factory: Prepare generation of final image %s for %s",
		image, art.GetPackage().HumanReadableString()))

	// Build staging directory
	buildPkgdir := filepath.Join(builddir,
		art.GetPackage().HumanReadableString())
	workdir := filepath.Join(buildPkgdir, "workdir")

	dockerFile := filepath.Join(buildPkgdir,
		fmt.Sprintf("%s.dockerfile", art.FinalImageHash))

	err = b.createFinalDockerfile(art, opts, dockerFile)
	if err != nil {
		return err
	}

	err = b.prepareImage(art, opts, image, func() error {
		if !art.CompileSpec.GetFlatImage() {
			return b.BuildImage(art, opts, workdir, dockerFile, image)
		}

		flattenImage := fmt.Sprintf("%s:flatten-%s", opts.PushImageRepository,
			art.FinalImageHash)
		err := b.BuildImage(art, opts, workdir, dockerFile, flattenImage)
		if err != nil {
			return err
		}

		return b.FlatImage(art, opts, flattenImage, image)
	})
	if err != nil {
		return err
	}

	art.PackageCacheImage = image

	return nil
}

// prepareImage uses the local image or the remote image (if enabled) and
// calls the build function only when they are not available.
func (b *Buildah) prepareImage(art *artifact.PackageArtifact,
	opts *options.Compiler, image string, build func() error) error {

	isAvailable, err := b.HasLocalTaggedImage(image)
	if err != nil {
		Warning("Failed searching locally image " + image)
		Warning(err.Error())
	}

	pulledImage := false
	if opts.PullFirst && !isAvailable {
		err := b.PullImage(art, opts, image)
		if err == nil {
			pulledImage = true
		} else {
			Warning("Failed to download '" + image +
				"'. Will keep going and build the image unless you use --fatal")
			Warning(err.Error())
		}
	}

	if !isAvailable && !pulledImage {
		err = build()
		if err != nil {
			return err
		}
	}

	if opts.Push && !pulledImage {
		// Push image only if it's not been pulled
		return b.PushImage(art, image)
	}

	return nil
}

// mergeCopySteps replaces the first consecutive steps that copy the
// rootfs of the images (the requires) with an image where the files are
// merged with a single tar stream.
func (b *Buildah) mergeCopySteps(art *artifact.PackageArtifact,
	opts *options.Compiler, dockerFile string) error {

	data, err := os.ReadFile(dockerFile)
	if err != nil {
		return err
	}

	base, images, steps := splitCopySteps(string(data))
	if len(images) == 0 {
		return nil
	}

	image := fmt.Sprintf("%s:requires-%s", opts.PushImageRepository,
		art.BuildImageHash)

	isAvailable, err := b.HasLocalTaggedImage(image)
	if err != nil {
		return err
	}

	if !isAvailable {
		InfoC(fmt.Sprintf(":factory: Prepare requires image %s for %s",
			image, art.GetPackage().HumanReadableString()))

		err = b.createRequiresImage(base, image, images, opts)
		if err != nil {
			return err
		}
	}

	steps = "FROM " + image + "\n" + steps
	Debug(fmt.Sprintf("Merged docker file for package %s:\n\n%s\n",
		art.GetPackage().PackageName(), steps))

	return os.WriteFile(dockerFile, []byte(steps), 0644)
}

// splitCopySteps returns the base image, the images copied over the base
// image and the remaining steps.
func splitCopySteps(steps string) (string, []string, string) {
	images := []string{}
	lines := strings.Split(steps, "\n")

	base := strings.TrimPrefix(lines[0], "FROM ")
	idx := 1
	for ; idx < len(lines); idx++ {
		match := copyRootfsRegex.FindStringSubmatch(lines[idx])
		if match == nil {
			break
		}
		images = append(images, match[1])
	}

	return base, images, strings.Join(lines[idx:], "\n")
}

func (b *Buildah) BuildImage(art *artifact.PackageArtifact,
	opts *options.Compiler,
	workdir, dockerFile, imagename string) error {

	err := b.mergeCopySteps(art, opts, dockerFile)
	if err != nil {
		return err
	}

	buildarg := []string{"build", "--format", buildahImageFormat}
	buildarg = append(buildarg, opts.BackendArgs...)
	buildarg = append(buildarg, "-f", dockerFile, "-t", imagename, ".")

	Info(":whale2: Building image " + imagename)
	cmd := exec.Command("buildah", buildarg...)
	Debug("Running command: buildah " + strings.Join(buildarg, " "))
	cmd.Dir = workdir
	err = runCommand(cmd)
	if err != nil {
		return err
	}

	Info(":whale: Building image " + imagename + " :check_mark:")

	return nil
}

func (b *Buildah) PushImage(art *artifact.PackageArtifact,
	imagename string) error {

	Info(":whale2: Pushing image", imagename, "...")

	err := runCommand(exec.Command("buildah", "push", imagename))
	if err != nil {
		return err
	}

	Info(":whale: Pushed image:", imagename)

	return nil
}

func (b *Buildah) PullImage(art *artifact.PackageArtifact,
	opts *options.Compiler,
	imagename string) error {

	Info(":whale2: Trying pulling image", imagename, "...")

	err := runCommand(exec.Command("buildah", "pull", imagename))
	if err != nil {
		return err
	}

	Info(":whale: Pulled image:", imagename)

	return nil
}

func (b *Buildah) HasLocalTaggedImage(image string) (bool, error) {
	out, err := b.buildah("images", "--noheading",
		"--filter", "reference="+image,
		"--format", "(Size {{.Size}}) created {{.CreatedAt}}")
	if err != nil || out == "" {
		return false, err
	}

	InfoC(fmt.Sprintf(":factory: Using local image %s %s", image, out))

	return true, nil
}

func (b *Buildah) GeneratePackage(art *artifact.PackageArtifact,
	builddir string, opts *options.Compiler) error {

	art.Path = filepath.Join(builddir, art.GetPackage().GetFingerPrint()+".package.tar")
	art.CompressionType = opts.CompressionType
	if art.CompressionType != tarf_tools.None {
		art.Path += art.CompressionType.Ext()
	}

	// Extract files from the tagged image.
	err := b.ExportImage(art, opts)
	if err != nil {
		return err
	}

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
	metadataFile := filepath.Join(builddir, art.GetPackage().GetFingerPrint()+
		"."+pkg.PackageMetaSuffix)
	return art.WriteYaml(metadataFile)
}

// setArtifactFiles sets the files of the package.
func setArtifactFiles(art *artifact.PackageArtifact) {
	// Keep compatibility until the files field will be removed.
	art.Files = []string{}
	for _, f := range art.Metadata.Files {
		if f.Type != tar.TypeDir {
			art.Files = append(art.Files, f.Name)
		}
	}
}
