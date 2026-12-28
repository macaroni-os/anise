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
	"runtime"
	"strings"
	"syscall"
	"time"

	. "github.com/macaroni-os/anise/pkg/logger"
	"github.com/macaroni-os/anise/pkg/v2/compiler/types/artifact"
	"github.com/macaroni-os/anise/pkg/v2/compiler/types/options"

	securejoin "github.com/cyphar/filepath-securejoin"
	tarf "github.com/geaaru/tar-formers/pkg/executor"
	tarf_specs "github.com/geaaru/tar-formers/pkg/specs"
	tarf_tools "github.com/geaaru/tar-formers/pkg/tools"
	"golang.org/x/sys/unix"
)

// rootfsFilter returns true if the file must be skipped.
type rootfsFilter func(name string, header *tar.Header) (bool, error)

// rootfsHandler returns the tar-formers handler that writes the files of
// the directory with a path relative to it, like the docker export command.
// A hardlink to a skipped file is written as a regular file.
func rootfsHandler(dir string, filter rootfsFilter) tarf.TarFileWriterHandlerFunc {
	return func(file, _ string, header *tar.Header, _ *tar.Writer,
		opts *tarf.TarFileOperation, _ *tarf.TarFormers) error {

		name := strings.TrimPrefix(strings.TrimPrefix(file, dir), "/")
		if name == "" {
			opts.Skip = true
			return nil
		}
		if header.Typeflag == tar.TypeDir {
			name += "/"
		}

		// The names of the users are of the host and not of the rootfs.
		header.Uname = ""
		header.Gname = ""

		opts.Rename = true
		opts.NewName = name

		var err error
		if filter != nil {
			opts.Skip, err = filter(name, header)
		}
		return err
	}
}

func newRootfsSpec(dir string) *tarf_specs.SpecFile {
	ans := tarf_specs.NewSpecFile()
	ans.MapEntities = false
	ans.SameChtimes = false
	ans.BrokenLinksFatal = true
	ans.Writer = tarf_specs.NewWriter()
	ans.Writer.ArchiveDirs = []string{dir}
	return ans
}

// writeRootfs writes the files of the directory to the tar stream.
func (b *Buildah) writeRootfs(tw *tar.Writer, dir string, filter rootfsFilter) error {
	tarformers := b.createTarFormers()
	tarformers.SetFileWriterHandler(rootfsHandler(dir, filter))
	tarformers.TaskWriter = newRootfsSpec(dir)
	err := tarformers.TaskWriter.Prepare()
	if err != nil {
		return err
	}

	return tarformers.HandleTarFlowWriter(tw)
}

// ExportImage creates the package tarball directly from the
// filesystem of the container.
func (b *Buildah) ExportImage(art *artifact.PackageArtifact,
	opts *options.Compiler) error {

	image := fmt.Sprintf("%s:%s", opts.PushImageRepository,
		art.FinalImageHash)

	id, dir, err := b.mountImage(image, opts)
	if err != nil {
		return err
	}
	defer b.deleteContainer(id)

	if art.CompileSpec.PackageDir != "" {
		// Resolve the links inside the rootfs of the container.
		dir, err = securejoin.SecureJoin(dir, art.CompileSpec.PackageDir)
		if err != nil {
			return err
		}
	}

	spec := tarf_specs.NewSpecFile()
	spec.IgnoreRegexes = art.CompileSpec.Excludes
	spec.MatchPrefix = art.CompileSpec.Includes
	err = spec.Prepare()
	if err != nil {
		return err
	}

	// Prepare the writer
	topts := tarf_tools.NewTarCompressionOpts(true)
	topts.Mode = art.CompressionType
	defer topts.Close()

	err = tarf_tools.PrepareTarWriter(art.Path, topts)
	if err != nil {
		return fmt.Errorf("Error on prepare writer: %s", err.Error())
	}

	tarformers := b.createTarFormers()
	tarformers.SetFileWriterHandler(rootfsHandler(dir,
		func(name string, _ *tar.Header) (bool, error) {
			return spec.IsPath2Skip(name), nil
		}))
	if topts.CompressWriter != nil {
		tarformers.SetWriter(topts.CompressWriter)
	} else {
		tarformers.SetWriter(topts.FileWriter)
	}

	specWriter := newRootfsSpec(dir)
	specWriter.Summary = true

	err = tarformers.RunTaskWriter(specWriter)
	if err != nil {
		return fmt.Errorf("failed export of the image %s: %s", image, err.Error())
	}

	Debug(":whale: Exported image:", image)

	art.Metadata = artifact.NewExtraMetadata()
	art.Metadata.Files = tarformers.GetSummary().Files
	setArtifactFiles(art)

	return nil
}

// createRequiresImage merges the rootfs of the images over the base image.
// Like with the COPY steps the last image that supplies a file wins: the
// images are read from the last and every file is written only one time.
func (b *Buildah) createRequiresImage(base, imageName string,
	images []string, opts *options.Compiler) error {

	return b.importImage(base, imageName, opts, func(w io.Writer) error {
		tw := tar.NewWriter(w)
		filter := newMergeFilter()

		for idx := len(images) - 1; idx >= 0; idx-- {
			err := b.writeImage(tw, images[idx], filter, opts)
			if err != nil {
				return err
			}
		}

		return tw.Close()
	})
}

// newMergeFilter returns the filter that skips the files already written.
func newMergeFilter() rootfsFilter {
	seen := make(map[string]bool)

	return func(name string, header *tar.Header) (bool, error) {
		name = strings.TrimSuffix(name, "/")
		isDir := header.Typeflag == tar.TypeDir

		wasDir, ok := seen[name]
		if ok && isDir != wasDir {
			return false, fmt.Errorf(
				"/%s is a directory only in one of the images to merge", name)
		}
		seen[name] = isDir

		return ok, nil
	}
}

func (b *Buildah) writeImage(tw *tar.Writer, image string,
	filter rootfsFilter, opts *options.Compiler) error {

	id, dir, err := b.mountImage(image, opts)
	if err != nil {
		return err
	}
	defer b.deleteContainer(id)

	return b.writeRootfs(tw, dir, filter)
}

func (b *Buildah) FlatImage(art *artifact.PackageArtifact,
	opts *options.Compiler, sourceImageName, imageName string) error {

	err := b.importImage("scratch", imageName, opts, func(w io.Writer) error {
		tw := tar.NewWriter(w)
		err := b.writeImage(tw, sourceImageName, nil, opts)
		if err != nil {
			return err
		}
		return tw.Close()
	})
	if err != nil {
		return err
	}

	InfoC(fmt.Sprintf(":spouting_whale: Flatten image %s generated for %s.",
		imageName, art.GetPackage().HumanReadableString()))

	return nil
}

// importImage creates the image with the files of the tar stream generated
// by the write function over the base image. The stream is extracted directly
// in the filesystem of the container: buildah add doesn't support the pipes.
func (b *Buildah) importImage(base, imageName string,
	opts *options.Compiler, write func(w io.Writer) error) error {

	id, dir, err := b.mountImage(base, opts)
	if err != nil {
		return err
	}
	defer b.deleteContainer(id)

	reader, writer := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := write(writer)
		// Without error the reader receives EOF.
		writer.CloseWithError(err)
		done <- err
	}()

	err = b.extractRootfs(reader, dir)
	reader.CloseWithError(io.ErrClosedPipe)
	werr := <-done
	if err != nil {
		return fmt.Errorf("failed creating image %s: %w", imageName, err)
	}
	if werr != nil {
		return fmt.Errorf("failed creating image %s: %w", imageName, werr)
	}

	imageId, err := b.buildah("commit", "--quiet", "--format",
		buildahImageFormat, id)
	if err != nil {
		return err
	}

	// The files are extracted without fsync. The image gets the name only when
	// the data are on disk: a crash can't leave a broken image to reuse.
	storage, err := b.buildah("info", "--format", "{{.store.GraphRoot}}")
	if err != nil {
		return err
	}
	err = syncFilesystem(storage)
	if err != nil {
		return fmt.Errorf("failed sync of the image %s: %w", imageName, err)
	}

	_, err = b.buildah("tag", imageId, imageName)
	return err
}

// syncFilesystem flushes the filesystem that contains the path.
func syncFilesystem(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	return unix.Syncfs(int(f.Fd()))
}

// extractRootfs extracts the tar stream in the directory. The chroot avoids
// that the absolute links of the rootfs are resolved in the host.
func (b *Buildah) extractRootfs(reader io.Reader, dir string) error {
	times := make(map[string]time.Time)

	tarformers := b.createTarFormers()
	tarformers.SetReader(reader)
	tarformers.SetFileHandler(func(_, _ string, header *tar.Header,
		_ io.Reader, opts *tarf.TarFileOperation, t *tarf.TarFormers) error {
		return prepareExtract(header, times, opts, t)
	})

	spec := tarf_specs.NewSpecFile()
	spec.MapEntities = false
	spec.SameOwner = true
	// The times are restored at the end: tar-formers follows the links
	// and the new files change the time of the directories.
	spec.SameChtimes = false
	spec.OverwritePerms = true
	spec.BrokenLinksFatal = true
	// The filesystem is synced one time by importImage.
	spec.SkipSync = true

	return runInChroot(dir, func() error {
		err := tarformers.RunTask(spec, "/")
		if err != nil {
			return err
		}

		for file, mtime := range times {
			err = os.Chtimes(file, mtime, mtime)
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// prepareExtract prepares the path of the new file. The fifo is created here
// because it isn't handled by tar-formers.
func prepareExtract(header *tar.Header, times map[string]time.Time,
	opts *tarf.TarFileOperation, t *tarf.TarFormers) error {

	target := filepath.Join("/", header.Name)
	isDir := header.Typeflag == tar.TypeDir

	info, err := os.Lstat(target)
	if err == nil && info.IsDir() != isDir {
		// Like docker
		return fmt.Errorf("%s is a directory only in one of the images to merge", target)
	} else if err == nil && !isDir {
		err = os.Remove(target)
	} else if os.IsNotExist(err) {
		err = os.MkdirAll(filepath.Dir(target), 0755)
	}
	if err != nil {
		return err
	}

	switch header.Typeflag {
	case tar.TypeDir, tar.TypeReg:
		times[target] = header.ModTime
	case tar.TypeFifo:
		opts.Skip = true
		err = t.CreateBlockCharFifo(target, header.FileInfo().Mode(), header)
		if err != nil {
			return err
		}
		meta := tarf_specs.NewFileMeta(header)
		return t.SetFileProps(target, &meta, false)
	}

	return nil
}

// runInChroot runs the function in a thread with a different root
// directory. The thread is dropped at the end of the function.
func runInChroot(dir string, f func() error) error {
	ans := make(chan error, 1)

	var run func()
	run = func() {
		// Without the unlock the thread is terminated with the goroutine.
		runtime.LockOSThread()
		if unix.Gettid() == os.Getpid() {
			// The main thread can't be terminated: keep it busy
			// to use another one.
			defer runtime.UnlockOSThread()
			done := make(chan struct{})
			go func() {
				defer close(done)
				run()
			}()
			<-done
			return
		}

		err := syscall.Unshare(syscall.CLONE_FS)
		if err == nil {
			err = syscall.Chroot(dir)
		}
		if err == nil {
			err = syscall.Chdir("/")
		}
		if err != nil {
			ans <- fmt.Errorf("failed chroot on %s: %s", dir, err.Error())
			return
		}

		ans <- f()
	}
	go run()

	return <-ans
}
