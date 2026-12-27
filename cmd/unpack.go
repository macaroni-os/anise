/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package cmd

import (
	"fmt"
	"os"

	helpers "github.com/macaroni-os/anise/cmd/helpers"
	cfg "github.com/macaroni-os/anise/pkg/config"
	. "github.com/macaroni-os/anise/pkg/logger"
	installer "github.com/macaroni-os/anise/pkg/v2/installer"
	wagon "github.com/macaroni-os/anise/pkg/v2/repository"

	"github.com/spf13/cobra"
)

func newUnpackCommand(config *cfg.AniseConfig) *cobra.Command {
	var ans = &cobra.Command{
		Use:   "unpack <pkg> <directory>",
		Short: "Extract the files of a package in a directory.",
		Long: `Download a package from the enabled repositories and extract all its files in
the directory in input, that is created if it doesn't exist:

	$ anise unpack utils/busybox /tmp/busybox

To extract a specific version:

	$ anise unpack utils/busybox@1.36 /tmp/busybox

The package is not installed: dependencies, finalizers, subsets and config
protect are ignored. The existing files are overwritten.
`,
		Args: cobra.ExactArgs(2),
		Run: func(cmd *cobra.Command, args []string) {
			syncRepos, _ := cmd.Flags().GetBool("sync-repos")

			if syncRepos {
				err := wagon.NewWagonsRails(config).SyncRepos(
					[]string{}, &wagon.SyncOpts{})
				if err != nil {
					Error(err.Error())
					os.Exit(1)
				}
			}

			pack, err := helpers.ParsePackageStr(config, args[0])
			if err != nil {
				Fatal("Invalid package string ", args[0], ": ", err.Error())
			}

			// The directory isn't a system to protect.
			config.ConfigProtectSkip = true

			aManager := installer.NewArtifactsManager(config)
			defer aManager.Close()

			art, err := aManager.UnpackPackage(pack, args[1])
			if err != nil {
				Fatal("Error: " + err.Error())
			}

			InfoC(fmt.Sprintf(":package:%s extracted in %s",
				art.GetPackage().HumanReadableString(), args[1]))
		},
	}

	ans.Flags().Bool("sync-repos", false, "Sync repositories before unpack.")

	return ans
}
