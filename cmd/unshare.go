/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package cmd

import (
	"os"

	"github.com/macaroni-os/anise/pkg/helpers"
	. "github.com/macaroni-os/anise/pkg/logger"

	"github.com/spf13/cobra"
)

func newUnshareCommand() *cobra.Command {
	var ans = &cobra.Command{
		Use:   "unshare [command] [args]",
		Short: "Run a command in the user namespace of the rootless mode",
		Long: `Runs a command (default $SHELL) in the same user namespace used by the rootless mode.

To create a tarball of a rootfs installed with --rootless and with the right owners:

	$ anise unshare tar -C /path/rootfs --xattrs --xattrs-include='*' -cf rootfs.tar .
`,
		// NOTE: The namespace is created by the root command.
		Run: func(cmd *cobra.Command, args []string) {
			if len(args) == 0 {
				shell := os.Getenv("SHELL")
				if shell == "" {
					shell = "/bin/sh"
				}
				args = []string{shell}
			}

			err := helpers.Exec(args[0], args, os.Environ())
			if err != nil {
				Fatal(err.Error())
			}
		},
	}

	// The options after the command are for the command.
	ans.Flags().SetInterspersed(false)

	return ans
}
