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
	"runtime"
	"strings"
	"syscall"

	"github.com/macaroni-os/anise/pkg/config"
	fileHelper "github.com/macaroni-os/anise/pkg/helpers/file"
	"github.com/macaroni-os/anise/pkg/helpers/userns"
	. "github.com/macaroni-os/anise/pkg/logger"

	"golang.org/x/sys/unix"
)

const (
	defaultPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	perLinux32  = 0x0008
)

// NativeBox runs a command in a chroot without external tools.
// The mounts are done in a private mount namespace and are
// automatically removed at the end of the command.
type NativeBox struct {
	*DefaultBox
}

func NewNativeBox(cmd string, args, hostmounts, env []string,
	rootfs string, stdin, stdout, stderr bool,
	cfg *config.AniseConfig) Box {
	return &NativeBox{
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

func (n *NativeBox) opts() *config.NativeOpts {
	if n.Config != nil && n.Config.GetBox().NativeOpts != nil {
		return n.Config.GetBox().NativeOpts
	}
	return &config.NativeOpts{}
}

// boxTarget is the architecture of the commands of a box.
type boxTarget struct {
	arch     elfArch
	known    bool   // False if it isn't defined and not detected.
	binary   string // Binary with the architecture, if it's available.
	mismatch string // Warning for the user.
}

func (t *boxTarget) needQemu() bool { return t.known && !t.arch.isNative() }

func (t *boxTarget) hasHandler() bool {
	if t.binary != "" {
		return hasBinfmtHandler(binfmtDir, t.binary)
	}
	return hasArchHandler(binfmtDir, t.arch)
}

// target returns the architecture defined by the options or, without it, the
// architecture detected from the rootfs.
func (n *NativeBox) target() (*boxTarget, error) {
	detected, binary := detectRootfsArch(n.Root, n.Cmd)
	name := n.opts().Arch
	if name == "" {
		return &boxTarget{arch: detected, known: binary != "", binary: binary}, nil
	}

	arch, err := parseArch(name)
	if err != nil {
		return nil, err
	}
	ans := &boxTarget{arch: arch, known: true}
	if binary != "" && detected == arch {
		ans.binary = binary
	} else if binary != "" {
		ans.mismatch = fmt.Sprintf("Using the architecture %s but %s is for %s (%s).",
			name, binary, detected.Machine, detected.Class)
	}
	return ans, nil
}

// Run executes the hidden command `anise exec` in a new mount namespace.
func (n *NativeBox) Run() error {
	root, err := filepath.Abs(n.Root)
	if err != nil {
		return err
	}
	if !fileHelper.Exists(root) {
		return fmt.Errorf("%s does not exist", root)
	}
	if root == string(os.PathSeparator) {
		return errors.New("the rootfs / isn't supported by the native box")
	}
	if os.Geteuid() != 0 {
		return errors.New("the native box requires root or the option --rootless")
	}
	// The mounts of the configuration are done before the mounts of the caller.
	n.HostMounts = append(append([]string{}, n.opts().Mounts...), n.HostMounts...)
	if n.opts().NoBind && len(n.HostMounts) > 0 {
		return errors.New("the nobind option can't be used with additional mounts")
	}
	n.Root = root

	attr := &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNS}

	target, err := n.target()
	if err != nil {
		return err
	}
	if target.mismatch != "" {
		Warning(target.mismatch)
	}
	if target.needQemu() && !userns.IsRootless() && !target.hasHandler() {
		// Use an user namespace with the same ids of the host
		// to register QEMU without changes to the host.
		attr.Cloneflags |= syscall.CLONE_NEWUSER
		attr.GidMappingsEnableSetgroups = true
		attr.UidMappings, err = identityMappings("/proc/self/uid_map")
		if err != nil {
			return err
		}
		attr.GidMappings, err = identityMappings("/proc/self/gid_map")
		if err != nil {
			return err
		}
	}

	args := append(n.execArgs(NativeBackend), n.opts().GetFlags()...)
	args = append(args, n.encodedArgs()...)

	cmd := exec.Command("/proc/self/exe", args...)
	if n.Stdin {
		cmd.Stdin = os.Stdin
	}
	if n.Stdout {
		cmd.Stdout = os.Stdout
	}
	if n.Stderr {
		cmd.Stderr = os.Stderr
	}
	cmd.SysProcAttr = attr

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed running the native box: %w", err)
	}
	return nil
}

// Exec prepares the rootfs and replaces the current process with the
// command. It must be called in the mount namespace created by Run.
func (n *NativeBox) Exec() error {
	// The personality is related to the thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// Avoid that the mounts are propagated to the host.
	err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, "")
	if err != nil {
		return fmt.Errorf("error on set private mounts: %w", err)
	}

	// NOTE: The environment is defined by the caller as done with fchroot.
	env := append([]string{}, n.Env...)
	env = append(env, "ANISE_CHROOT=1")

	target, err := n.target()
	if err != nil {
		return err
	}
	arch := target.arch
	if target.needQemu() {
		if !target.hasHandler() {
			qemu, err := findQemu(arch)
			if err != nil {
				return err
			}
			Debug(fmt.Sprintf("Using %s for the rootfs %s", qemu, n.Root))
			if err = registerBinfmt(arch, qemu); err != nil {
				return err
			}
		}
		if n.opts().Cpu != "" {
			env = append(env, "QEMU_CPU="+n.opts().Cpu)
		}
	}

	if !n.opts().NoBind {
		for _, p := range []string{"/proc", "/sys", "/dev"} {
			if err := bindInRoot(p, n.Root, p); err != nil {
				return err
			}
		}
	}
	for _, m := range n.HostMounts {
		source, target, err := parseHostMount(m)
		if err != nil {
			return err
		}
		if err := bindInRoot(source, n.Root, target); err != nil {
			return err
		}
	}

	resolvConf, resolvErr := os.ReadFile("/etc/resolv.conf")

	if err := unix.Chroot(n.Root); err != nil {
		return fmt.Errorf("error on chroot to %s: %w", n.Root, err)
	}
	if err := os.Chdir("/"); err != nil {
		return err
	}

	// Written after the chroot to resolve the links inside the rootfs.
	if resolvErr == nil {
		if err := os.WriteFile("/etc/resolv.conf", resolvConf, 0644); err != nil {
			Debug("Skip setup of /etc/resolv.conf:", err.Error())
		}
	}

	if target.known && arch == arch386 && runtime.GOARCH == "amd64" {
		_, _, errno := unix.RawSyscall(unix.SYS_PERSONALITY, perLinux32, 0, 0)
		if errno != 0 {
			return fmt.Errorf("error on set personality: %w", errno)
		}
	}

	path, err := lookPath(n.Cmd, env)
	if err != nil {
		return err
	}

	err = unix.Exec(path, append([]string{n.Cmd}, n.Args...), env)
	return fmt.Errorf("error on exec %s: %w", n.Cmd, err)
}

// lookPath searches the command with the PATH of the box.
func lookPath(cmd string, env []string) (string, error) {
	path := defaultPath
	for _, e := range env {
		if v, ok := strings.CutPrefix(e, "PATH="); ok {
			path = v
		}
	}
	os.Setenv("PATH", path)
	return exec.LookPath(cmd)
}

func parseHostMount(mount string) (string, string, error) {
	source, target, ok := strings.Cut(mount, ":")
	if !ok {
		target = source
	}
	if source == "" || target == "" || strings.Contains(target, ":") {
		return "", "", errors.New(
			"Invalid arguments for mount, it can be: fullpath, or source:target")
	}
	return source, target, nil
}

func bindInRoot(source, rootfs, dst string) error {
	// Avoid that a link of the rootfs is followed on the host.
	target, err := fileHelper.ResolvePathInRoot(rootfs, dst)
	if err != nil {
		return fmt.Errorf("error on resolve %s: %w", dst, err)
	}

	isDir, err := fileHelper.IsDirectory(source)
	if err != nil {
		return err
	}
	if isDir {
		err = os.MkdirAll(target, 0755)
	} else if !fileHelper.Exists(target) {
		err = os.MkdirAll(filepath.Dir(target), 0755)
		if err == nil {
			err = os.WriteFile(target, []byte{}, 0644)
		}
	}
	if err != nil {
		return err
	}

	// NOTE: In an user namespace the bind must be always recursive.
	err = unix.Mount(source, target, "", unix.MS_BIND|unix.MS_REC, "")
	if err != nil {
		return fmt.Errorf("error on bind %s to %s: %w", source, target, err)
	}
	return nil
}

// identityMappings returns the mappings to maintain the
// same ids in a new user namespace.
func identityMappings(file string) ([]syscall.SysProcIDMap, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}

	ans := []syscall.SysProcIDMap{}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var id, host, size int
		if _, err := fmt.Sscan(line, &id, &host, &size); err != nil {
			return nil, fmt.Errorf("invalid mapping in %s: %w", file, err)
		}
		ans = append(ans, syscall.SysProcIDMap{
			ContainerID: id, HostID: id, Size: size,
		})
	}
	return ans, nil
}
