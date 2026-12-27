/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/

// Static command executed inside the rootfs by the integration tests of
// the native box. The first argument is the name of the report written
// in the file /report-<name>.
package main

import (
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
)

func main() {
	if len(os.Args) < 2 {
		os.Exit(1)
	}
	if os.Args[1] == "fail" {
		os.Exit(7)
	}

	exists := func(f string) bool {
		_, err := os.Stat(f)
		return err == nil
	}

	report := "/report-" + os.Args[1]
	os.WriteFile(report, []byte{}, 0644)
	stdin, _ := io.ReadAll(os.Stdin)
	mount, _ := os.ReadFile("/mnt/box/file")
	cwd, _ := os.Getwd()

	out := fmt.Sprintf(`args=%s
env=%s
cwd=%s
arch=%s
uid=%d
stdin=%s
mount=%s
proc=%v
sys=%v
dev=%v
chown=%v
`,
		strings.Join(os.Args[1:], "|"), strings.Join(os.Environ(), "|"),
		cwd, runtime.GOARCH, os.Getuid(),
		strings.TrimSpace(string(stdin)), strings.TrimSpace(string(mount)),
		exists("/proc/self"), exists("/sys/kernel"), exists("/dev/null"),
		os.Chown(report, 250, 250) == nil)

	if err := os.WriteFile(report, []byte(out), 0644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
