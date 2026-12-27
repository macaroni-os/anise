/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package cmd

import (
	"fmt"
	"os"

	"github.com/macaroni-os/anise/cmd/util"
	cfg "github.com/macaroni-os/anise/pkg/config"
	. "github.com/macaroni-os/anise/pkg/logger"
	"github.com/macaroni-os/anise/pkg/subsets"
	installer "github.com/macaroni-os/anise/pkg/v2/installer"
	wagon "github.com/macaroni-os/anise/pkg/v2/repository"

	. "github.com/logrusorgru/aurora"
	"github.com/spf13/cobra"
)

func newUpdateCommand(config *cfg.AniseConfig) *cobra.Command {

	var updateCmd = &cobra.Command{
		Use:   "update",
		Short: "Updates anise to the latest release",
		Long: `Checks if there is a new release of the installed package
that provides /usr/bin/anise and upgrades only that package.

	$ anise update --sync-repos -y
`,
		Args: cobra.NoArgs,
		PreRun: func(cmd *cobra.Command, args []string) {
			config.Viper.BindPFlag("force", cmd.Flags().Lookup("force"))
			config.Viper.BindPFlag("yes", cmd.Flags().Lookup("yes"))
		},
		Run: func(cmd *cobra.Command, args []string) {

			report := util.NewReportWriter(cmd, config)

			InfoC(fmt.Sprintf(":rocket:%s %s",
				Bold(Blue("Anise")), Bold(Blue(util.Version()))))

			force := config.Viper.GetBool("force")
			yes := config.Viper.GetBool("yes")
			skipCheckSystem, _ := cmd.Flags().GetBool("skip-check-system")
			downloadOnly, _ := cmd.Flags().GetBool("download-only")
			pretend, _ := cmd.Flags().GetBool("pretend")
			preserveSystem, _ := cmd.Flags().GetBool("preserve-system-essentials")
			finalizerEnvs, _ := cmd.Flags().GetStringArray("finalizer-env")
			skipFinalizers, _ := cmd.Flags().GetBool("skip-finalizers")
			syncRepos, _ := cmd.Flags().GetBool("sync-repos")
			ignoreMasks, _ := cmd.Flags().GetBool("ignore-masks")

			if syncRepos {
				optsRails := &wagon.SyncOpts{
					Force:        force,
					IgnoreErrors: false,
				}
				rails := wagon.NewWagonsRails(config)
				err := rails.SyncRepos([]string{}, optsRails)
				if err != nil {
					Error(err.Error())
					os.Exit(1)
				}
				rails = nil
				optsRails = nil
			}

			// Load config protect configs
			installer.LoadConfigProtectConfs(config)
			// Load subsets defintions
			subsets.LoadSubsetsDefintions(config)
			// Load subsets config
			subsets.LoadSubsetsConfig(config)

			// Load finalizer runtime environments
			err := util.SetCliFinalizerEnvs(finalizerEnvs)
			if err != nil {
				Fatal(err.Error())
			}

			aManager := installer.NewArtifactsManager(config)
			defer aManager.Close()

			p, err := aManager.FindAnisePackage()
			if err != nil {
				Fatal("Error: " + err.Error())
			}
			packageName := p.PackageName()

			InfoC(fmt.Sprintf(":mag:Checking for a new release of %s...",
				Bold(packageName)))

			opts := &installer.InstallOpts{
				Force:                       force,
				NoDeps:                      true,
				PreserveSystemEssentialData: preserveSystem,
				Ask:                         !yes,
				SkipFinalizers:              skipFinalizers,
				Pretend:                     pretend,
				DownloadOnly:                downloadOnly,
				CheckSystemFiles:            !skipCheckSystem,
				IgnoreMasks:                 ignoreMasks,
				Packages:                    []string{packageName},
				Report:                      report.Enabled(),
			}
			err = aManager.Upgrade(opts, config.GetSystem().Rootfs)
			report.Write(aManager.GetReport())
			if err != nil {
				Fatal("Error: " + err.Error())
			}
		},
	}

	util.AddReportFlags(updateCmd)
	flags := updateCmd.Flags()

	flags.BoolP("pretend", "p", false,
		"simply display what *would* have been updated if --pretend weren't used")
	flags.Bool("skip-check-system", false, "Skip conflicts check with existing rootfs.")
	flags.Bool("force", false, "Force update by ignoring errors")
	flags.StringArray("finalizer-env", []string{},
		"Set finalizer environment in the format key=value.")
	flags.Bool("preserve-system-essentials", true, "Preserve system anise files")
	flags.BoolP("yes", "y", false, "Don't ask questions")
	flags.Bool("download-only", false, "Download only")
	flags.Bool("skip-finalizers", false,
		"Skip the execution of the finalizers.")
	flags.Bool("sync-repos", false,
		"Sync repositories before update. Note: If there are in memory repositories then the sync is done always.")
	flags.Bool("ignore-masks", false, "Ignore packages masked.")

	return updateCmd
}
