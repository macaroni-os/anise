/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package cmd

import (
	"fmt"
	"os"

	helpers "github.com/macaroni-os/anise/cmd/helpers"
	"github.com/macaroni-os/anise/cmd/util"
	cfg "github.com/macaroni-os/anise/pkg/config"
	. "github.com/macaroni-os/anise/pkg/logger"
	pkg "github.com/macaroni-os/anise/pkg/package"
	"github.com/macaroni-os/anise/pkg/subsets"
	installer "github.com/macaroni-os/anise/pkg/v2/installer"
	wagon "github.com/macaroni-os/anise/pkg/v2/repository"

	. "github.com/logrusorgru/aurora"
	"github.com/spf13/cobra"
)

func newInstallCommand(config *cfg.AniseConfig) *cobra.Command {

	var ans = &cobra.Command{
		Use:   "install <pkg1> <pkg2> ...",
		Short: "Install a package",
		Long: `Installs one or more packages without asking questions:

	$ anise install -y utils/busybox utils/yq ...
	
To install only deps of a package:
	
	$ anise install --onlydeps utils/busybox ...
	
To not install deps of a package:
	
	$ anise install --nodeps utils/busybox ...

To force install a package:
	
	$ anise install --force utils/busybox ...
`,
		Aliases: []string{"i"},
		PreRun: func(cmd *cobra.Command, args []string) {
			config.Viper.BindPFlag("onlydeps", cmd.Flags().Lookup("onlydeps"))
			config.Viper.BindPFlag("nodeps", cmd.Flags().Lookup("nodeps"))
			config.Viper.BindPFlag("force", cmd.Flags().Lookup("force"))
			config.Viper.BindPFlag("yes", cmd.Flags().Lookup("yes"))
			config.Viper.BindPFlag("general.overwrite_dir_perms",
				cmd.Flags().Lookup("overwrite-existing-dir-perms"))
		},
		Run: func(cmd *cobra.Command, args []string) {
			var toInstall pkg.DefaultPackages

			report := util.NewReportWriter(cmd, config)

			InfoC(fmt.Sprintf(":rocket:%s %s",
				Bold(Blue("Anise")), Bold(Blue(util.Version()))))

			force := config.Viper.GetBool("force")
			nodeps := config.Viper.GetBool("nodeps")
			//onlydeps := config.Viper.GetBool("onlydeps")
			yes := config.Viper.GetBool("yes")
			pretend, _ := cmd.Flags().GetBool("pretend")
			skipCheckSystem, _ := cmd.Flags().GetBool("skip-check-system")
			ignoreConflicts, _ := cmd.Flags().GetBool("ignore-conflicts")
			preserveSystem, _ := cmd.Flags().GetBool("preserve-system-essentials")
			downloadOnly, _ := cmd.Flags().GetBool("download-only")
			finalizerEnvs, _ := cmd.Flags().GetStringArray("finalizer-env")
			skipFinalizers, _ := cmd.Flags().GetBool("skip-finalizers")
			syncRepos, _ := cmd.Flags().GetBool("sync-repos")
			ignoreMasks, _ := cmd.Flags().GetBool("ignore-masks")
			showInstallOrder, _ := cmd.Flags().GetBool("show-install-order")
			purge, _ := cmd.Flags().GetBool("purge-repos")
			cleanup, _ := cmd.Flags().GetBool("cleanup")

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

			for _, a := range args {
				pack, err := helpers.ParsePackageStr(config, a)
				if err != nil {
					Fatal("Invalid package string ", a, ": ", err.Error())
				}
				toInstall = append(toInstall, pack)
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

			opts := &installer.InstallOpts{
				Force:                       force,
				IgnoreConflicts:             ignoreConflicts,
				NoDeps:                      nodeps,
				PreserveSystemEssentialData: preserveSystem,
				Ask:                         !yes,
				SkipFinalizers:              skipFinalizers,
				Pretend:                     pretend,
				DownloadOnly:                downloadOnly,
				CheckSystemFiles:            !skipCheckSystem,
				IgnoreMasks:                 ignoreMasks,
				ShowInstallOrder:            showInstallOrder,
				Report:                      report.Enabled(),
			}

			err = aManager.Install(opts, config.GetSystem().Rootfs,
				toInstall...,
			)
			report.Write(aManager.GetReport())
			if err != nil {
				Fatal("Error: " + err.Error())
			}

			InfoC(fmt.Sprintf(":confetti_ball:%s",
				Bold(Blue("All done."))))

			if cleanup {
				err = aManager.CleanLocalPackagesCache()
				if err != nil {
					Fatal(err.Error())
				}

				if purge {
					err = aManager.PurgeLocalReposCache()
					if err != nil {
						Fatal(err.Error())
					}
				}
			}

		},
	}

	util.AddReportFlags(ans)
	flags := ans.Flags()

	flags.Bool("nodeps", false, "Don't consider package dependencies (harmful!)")
	flags.Bool("ignore-conflicts", false, "Don't consider package conflicts (harmful!)")
	flags.Bool("skip-check-system", false, "Skip conflicts check with existing rootfs.")
	flags.BoolP("pretend", "p", false,
		"simply display what *would* have been installed if --pretend weren't used")

	//flags.Bool("onlydeps", false, "Consider **only** package dependencies")
	flags.Bool("force", false, "Skip errors and keep going (potentially harmful)")
	flags.Bool("preserve-system-essentials", true, "Preserve system anise files")
	flags.BoolP("yes", "y", false, "Don't ask questions")
	flags.Bool("download-only", false, "Download only")
	flags.StringArray("finalizer-env", []string{},
		"Set finalizer environment in the format key=value.")
	flags.Bool("overwrite-existing-dir-perms", false,
		"Overwrite exiting directories permissions.")
	flags.Bool("skip-finalizers", false,
		"Skip the execution of the finalizers.")
	flags.Bool("sync-repos", false,
		"Sync repositories before install. Note: If there are in memory repositories then the sync is done always.")
	flags.Bool("ignore-masks", false, "Ignore packages masked.")
	flags.Bool("show-install-order", false,
		"In additional of the package to install, show the installation order and exit.")
	ans.Flags().Bool("cleanup", false, "Cleanup local packages cache.")
	ans.Flags().Bool("purge-repos", false,
		"Remove all repos files. This impacts on searching packages too. Needs --cleanup.")

	return ans
}
