/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/

package box

import (
	b64 "encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"github.com/macaroni-os/anise/pkg/config"
	fileHelper "github.com/macaroni-os/anise/pkg/helpers/file"
	"github.com/macaroni-os/anise/pkg/helpers/userns"

	"github.com/pkg/errors"
)

const (
	PivotBackend   = "pivot"
	FchrootBackend = "fchroot"
	NativeBackend  = "native"
	BuildahBackend = "buildah"
)

// Backends is the list of the supported backends.
var Backends = []string{PivotBackend, FchrootBackend, NativeBackend, BuildahBackend}

type Box interface {
	Run() error
	Exec() error
}

type DefaultBox struct {
	Name                  string
	Root                  string
	Env                   []string
	Cmd                   string
	Args                  []string
	HostMounts            []string
	Stdin, Stdout, Stderr bool
	Config                *config.AniseConfig
}

// SelectedBackend returns the backend used with the configuration.
func SelectedBackend(cfg *config.AniseConfig) string {
	backend := cfg.GetBox().Backend
	if backend == "" {
		backend = PivotBackend
		if userns.IsRootless() {
			// The pivot backend creates a namespace with only one uid.
			backend = NativeBackend
		}
	}
	return backend
}

func NewBox(cmd string, args, hostmounts, env []string,
	rootfs string, stdin, stdout, stderr bool,
	cfg *config.AniseConfig) Box {
	backend := SelectedBackend(cfg)

	if backend == FchrootBackend {
		return NewFchrootBox(cmd, args, hostmounts, env,
			rootfs, stdin, stdout, stderr, cfg)
	} else if backend == NativeBackend {
		return NewNativeBox(cmd, args, hostmounts, env,
			rootfs, stdin, stdout, stderr, cfg)
	} else if backend == BuildahBackend {
		return NewBuildahBox(cmd, args, hostmounts, env,
			rootfs, stdin, stdout, stderr, cfg)
	} else {
		return &DefaultBox{
			Stdin:      stdin,
			Stdout:     stdout,
			Stderr:     stderr,
			Cmd:        cmd,
			Args:       args,
			Root:       rootfs,
			HostMounts: hostmounts,
			Env:        env,
			Config:     cfg,
		}
	}
}

func (b *DefaultBox) Exec() error {

	if err := mountProc(b.Root); err != nil {
		return errors.Wrap(err, "Failed mounting proc on rootfs")
	}
	if err := mountDev(b.Root); err != nil {
		return errors.Wrap(err, "Failed mounting dev on rootfs")
	}

	for _, hostMount := range b.HostMounts {
		target := hostMount
		if strings.Contains(hostMount, ":") {
			dest := strings.Split(hostMount, ":")
			if len(dest) != 2 {
				return errors.New("Invalid arguments for mount, it can be: fullpath, or source:target")
			}
			hostMount = dest[0]
			target = dest[1]
		}
		if err := mountBind(hostMount, b.Root, target); err != nil {
			return errors.Wrap(err, fmt.Sprintf("Failed mounting %s on rootfs", hostMount))
		}
	}

	if err := PivotRoot(b.Root); err != nil {
		return errors.Wrap(err, "Failed switching pivot on rootfs")
	}
	cmd := exec.Command(b.Cmd, b.Args...)

	if b.Stdin {
		cmd.Stdin = os.Stdin
	}

	if b.Stderr {
		cmd.Stderr = os.Stderr
	}

	if b.Stdout {
		cmd.Stdout = os.Stdout
	}

	cmd.Env = b.Env

	if err := cmd.Run(); err != nil {
		return errors.Wrap(err, fmt.Sprintf("Error running the %s command in box.Exec", b.Cmd))
	}
	return nil
}

// execArgs returns the arguments of the hidden command `anise exec`.
func (b *DefaultBox) execArgs(backend string) []string {
	// This matches with exec CLI command in anise
	// TODO: Pass by env var as well
	execCmd := []string{"exec", "--rootfs", b.Root, "--entrypoint", b.Cmd,
		"--backend", backend}

	// The new process must use the same configuration file.
	if b.Config != nil && b.Config.Viper != nil {
		if f := b.Config.Viper.ConfigFileUsed(); fileHelper.Exists(f) {
			execCmd = append(execCmd, "--config", f)
		}
	}

	if b.Stdin {
		execCmd = append(execCmd, "--stdin")
	}

	if b.Stderr {
		execCmd = append(execCmd, "--stderr")
	}

	if b.Stdout {
		execCmd = append(execCmd, "--stdout")
	}
	// Encode the command in base64 to avoid bad input from the args given
	execCmd = append(execCmd, "--decode")

	for _, m := range b.HostMounts {
		execCmd = append(execCmd, "--mount")
		execCmd = append(execCmd, m)
	}

	for _, e := range b.Env {
		execCmd = append(execCmd, "--env")
		execCmd = append(execCmd, e)
	}

	return execCmd
}

func (b *DefaultBox) encodedArgs() []string {
	ans := []string{}
	for _, a := range b.Args {
		ans = append(ans, b64.StdEncoding.EncodeToString([]byte(a)))
	}
	return ans
}

func (b *DefaultBox) Run() error {

	if !fileHelper.Exists(b.Root) {
		return errors.New(b.Root + " does not exist")
	}

	execCmd := append(b.execArgs(PivotBackend), b.encodedArgs()...)

	cmd := exec.Command("/proc/self/exe", execCmd...)
	if b.Stdin {
		cmd.Stdin = os.Stdin
	}

	if b.Stderr {
		cmd.Stderr = os.Stderr
	}

	if b.Stdout {
		cmd.Stdout = os.Stdout
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags: syscall.CLONE_NEWNS |
			syscall.CLONE_NEWUTS |
			syscall.CLONE_NEWIPC |
			syscall.CLONE_NEWPID |
			syscall.CLONE_NEWNET |
			syscall.CLONE_NEWUSER,
		UidMappings: []syscall.SysProcIDMap{
			{
				ContainerID: 0,
				HostID:      os.Getuid(),
				Size:        1,
			},
		},
		GidMappings: []syscall.SysProcIDMap{
			{
				ContainerID: 0,
				HostID:      os.Getgid(),
				Size:        1,
			},
		},
	}

	if err := cmd.Run(); err != nil {
		return errors.Wrap(err, "Failed running Box command in box.Run")
	}
	return nil
}
