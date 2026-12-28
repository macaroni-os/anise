/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package box

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/macaroni-os/anise/pkg/config"
	fileHelper "github.com/macaroni-os/anise/pkg/helpers/file"
	"github.com/macaroni-os/anise/pkg/helpers/userns"
	. "github.com/macaroni-os/anise/pkg/logger"
)

// Buildah isn't able to run a command over an existing rootfs. The rootfs
// is mounted over the (empty) rootfs of the container before the run.
// $1: rootfs, $2: rootfs of the container, $3..: arguments of buildah
const buildahRunScript = `mount --rbind "$1" "$2" && shift 2 && exec buildah "$@"`

type BuildahBox struct {
	*DefaultBox
}

func NewBuildahBox(cmd string, args, hostmounts, env []string,
	rootfs string, stdin, stdout, stderr bool,
	cfg *config.AniseConfig) Box {
	return &BuildahBox{
		DefaultBox: &DefaultBox{
			Stdin:      stdin,
			Stdout:     stdout,
			Stderr:     stderr,
			Cmd:        cmd,
			Args:       args,
			Root:       rootfs,
			HostMounts: hostmounts,
			Env:        env,
			Config:     cfg,
		},
	}
}

func (b *BuildahBox) Run() error {
	root, err := filepath.Abs(b.Root)
	if err != nil {
		return err
	}
	if !fileHelper.Exists(root) {
		return fmt.Errorf("%s does not exist", root)
	}
	if root == string(os.PathSeparator) {
		return errors.New("the rootfs / isn't supported by the buildah box")
	}
	if os.Geteuid() != 0 {
		return errors.New("the buildah box requires root or the option --rootless")
	}
	b.Root = root

	return b.Exec()
}

func (b *BuildahBox) Exec() error {
	binds := []string{}
	for _, m := range b.HostMounts {
		source, target, err := parseHostMount(m)
		if err != nil {
			return err
		}
		binds = append(binds, fmt.Sprintf("%s:%s", source, target))
	}

	container, err := b.buildah("from", "--quiet", "--network=host", "scratch")
	if err != nil {
		return err
	}
	// NOTE: The rootfs is mounted only in the namespace of the run command.
	//       This command must be always executed outside, otherwise
	//       it removes the files of the rootfs.
	defer func() {
		if _, err := b.buildah("rm", container); err != nil {
			Warning("Failed delete container " + container + ": " + err.Error())
		}
	}()

	mountpoint, err := b.buildah("mount", container)
	if err != nil {
		return err
	}

	opts := b.Config.GetBox().BuildahOpts
	if opts == nil {
		opts = &config.BuildahOpts{}
	}

	args := []string{"-c", buildahRunScript, "sh", b.Root, mountpoint, "run"}
	args = append(args, opts.GetFlags(binds,
		append(append([]string{}, b.Env...), "ANISE_CHROOT=1"))...)
	args = append(args, container, "--", b.Cmd)
	args = append(args, b.Args...)

	cmd := exec.Command("sh", args...)
	if b.Stdin {
		cmd.Stdin = os.Stdin
	}
	if b.Stdout {
		cmd.Stdout = os.Stdout
	}
	if b.Stderr {
		cmd.Stderr = os.Stderr
	}
	cmd.Env = buildahEnv()
	// With Unshareflags the mounts are set as private.
	cmd.SysProcAttr = &syscall.SysProcAttr{Unshareflags: syscall.CLONE_NEWNS}

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed running the buildah box: %w", err)
	}
	return nil
}

// buildah executes a command and returns the output without the newline.
func (b *BuildahBox) buildah(args ...string) (string, error) {
	var stderr strings.Builder

	cmd := exec.Command("buildah", args...)
	cmd.Env = buildahEnv()
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("error on buildah %s: %w %s",
			args[0], err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}

// buildahEnv returns the environment of the buildah commands.
func buildahEnv() []string {
	ans := os.Environ()
	if userns.IsRootless() {
		// Buildah must use the namespace already created by anise and
		// the storage of the user.
		ans = append(ans,
			"_CONTAINERS_USERNS_CONFIGURED=done",
			fmt.Sprintf("_CONTAINERS_ROOTLESS_UID=%d", userns.HostUid()),
		)
	}
	return ans
}
