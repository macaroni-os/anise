/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package userns

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"strconv"
	"strings"
	"syscall"
)

const (
	// Enable the rootless mode as alternative to the --rootless option.
	RootlessEnv = "ANISE_ROOTLESS"

	// Internal variables. The first contains the uid of the user that has
	// created the namespace, the second is defined only when the process
	// is waiting for the uid/gid mappings.
	hostUidEnv = "_ANISE_USERNS_UID"
	waitEnv    = "_ANISE_USERNS_WAIT"

	// The first file descriptor available on exec.Cmd.ExtraFiles.
	syncFd = 3
)

// IdMap describes a range of ids of the namespace.
type IdMap struct {
	ContainerID int
	HostID      int
	Size        int
}

// IsRootless returns true if the process is running inside
// the user namespace created by anise.
func IsRootless() bool {
	return os.Getenv(hostUidEnv) != "" && os.Geteuid() == 0
}

// HostUid returns the uid of the user outside the namespace.
func HostUid() int {
	if uid, err := strconv.Atoi(os.Getenv(hostUidEnv)); err == nil {
		return uid
	}
	return os.Getuid()
}

// Init completes the setup of the namespace. It must be called at the
// begin of the main and it does nothing on a normal execution.
func Init() {
	if os.Getenv(waitEnv) == "" {
		return
	}

	// Wait for the mappings. If the parent dies or fails the
	// pipe is closed without data.
	buf := make([]byte, 1)
	pipe := os.NewFile(syncFd, "userns-sync")
	n, _ := pipe.Read(buf)
	pipe.Close()
	if n != 1 {
		os.Exit(1)
	}

	// Without a mapping the capabilities are lost on the first exec.
	// A new exec with the uid 0 is needed to obtain them.
	os.Unsetenv(waitEnv)
	err := syscall.Exec("/proc/self/exe", os.Args, os.Environ())
	fmt.Fprintln(os.Stderr, "Error on exec anise in the user namespace:", err)
	os.Exit(1)
}

// Reexec runs again the current command inside a new user namespace
// and returns the exit code of the process.
func Reexec() (int, error) {
	if os.Geteuid() == 0 {
		return 1, errors.New("the rootless mode is available only for normal users")
	}

	u, err := user.Current()
	if err != nil {
		return 1, fmt.Errorf("error on retrieve the current user: %w", err)
	}

	uidMaps, err := loadIdMaps("/etc/subuid", u, os.Getuid())
	if err != nil {
		return 1, err
	}
	gidMaps, err := loadIdMaps("/etc/subgid", u, os.Getgid())
	if err != nil {
		return 1, err
	}

	r, w, err := os.Pipe()
	if err != nil {
		return 1, err
	}
	defer w.Close()

	cmd := exec.Command("/proc/self/exe", os.Args[1:]...)
	cmd.Args[0] = os.Args[0]
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.ExtraFiles = []*os.File{r}
	cmd.Env = append(os.Environ(),
		fmt.Sprintf("%s=%d", hostUidEnv, os.Getuid()),
		waitEnv+"=1",
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags: syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS,
	}

	// The child must complete his work also when the signals are
	// received only by the parent.
	signals := make(chan os.Signal, 8)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM,
		syscall.SIGHUP, syscall.SIGQUIT)
	defer signal.Stop(signals)

	err = cmd.Start()
	r.Close()
	if err != nil {
		return 1, fmt.Errorf("error on create the user namespace: %w", err)
	}

	go func() {
		for s := range signals {
			cmd.Process.Signal(s)
		}
	}()

	err = setIdMaps("newuidmap", cmd.Process.Pid, uidMaps)
	if err == nil {
		err = setIdMaps("newgidmap", cmd.Process.Pid, gidMaps)
	}
	if err == nil {
		_, err = w.Write([]byte{1})
	}
	if err != nil {
		w.Close()
		cmd.Wait()
		return 1, err
	}

	err = cmd.Wait()
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			return 1, err
		}
		if status, ok := exitErr.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return 128 + int(status.Signal()), nil
		}
	}

	return cmd.ProcessState.ExitCode(), nil
}

func setIdMaps(bin string, pid int, maps []IdMap) error {
	args := []string{strconv.Itoa(pid)}
	for _, m := range maps {
		args = append(args, strconv.Itoa(m.ContainerID),
			strconv.Itoa(m.HostID), strconv.Itoa(m.Size))
	}

	out, err := exec.Command(bin, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("error on run %s: %w: %s", bin, err,
			strings.TrimSpace(string(out)))
	}
	return nil
}

func loadIdMaps(file string, u *user.User, id int) ([]IdMap, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, fmt.Errorf(
			"the rootless mode requires the subordinate ids of the user %s (uid %s): %w",
			u.Username, u.Uid, err)
	}
	defer f.Close()

	owners := map[string][]IdMap{}
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		// Format: <user or uid>:<first id>:<number of ids>
		fields := strings.Split(strings.TrimSpace(scanner.Text()), ":")
		if len(fields) != 3 {
			continue
		}
		start, err := strconv.Atoi(fields[1])
		if err != nil {
			continue
		}
		size, err := strconv.Atoi(fields[2])
		if err != nil || size <= 0 {
			continue
		}
		owners[fields[0]] = append(owners[fields[0]],
			IdMap{HostID: start, Size: size})
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("error on read %s: %w", file, err)
	}

	ranges := owners[u.Username]
	if len(ranges) == 0 {
		ranges = owners[u.Uid]
	}
	if len(ranges) == 0 {
		return nil, fmt.Errorf("no subordinate ids for the user %s (uid %s) in %s",
			u.Username, u.Uid, file)
	}

	// The user is the root of the namespace and the
	// subordinate ids are mapped starting from 1.
	ans := []IdMap{{ContainerID: 0, HostID: id, Size: 1}}
	next := 1
	for _, r := range ranges {
		r.ContainerID = next
		next += r.Size
		ans = append(ans, r)
	}

	return ans, nil
}
