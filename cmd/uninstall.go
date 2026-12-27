/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package cmd

import (
	"fmt"

	helpers "github.com/macaroni-os/anise/cmd/helpers"
	"github.com/macaroni-os/anise/cmd/util"
	cfg "github.com/macaroni-os/anise/pkg/config"
	. "github.com/macaroni-os/anise/pkg/logger"
	pkg "github.com/macaroni-os/anise/pkg/package"
	"github.com/macaroni-os/anise/pkg/subsets"
	installer "github.com/macaroni-os/anise/pkg/v2/installer"

	. "github.com/logrusorgru/aurora"
	"github.com/spf13/cobra"
)

func newUninstallCommand(config *cfg.AniseConfig) *cobra.Command {
	var ans = &cobra.Command{
		Use:   "uninstall <pkg> <pkg2> ...",
		Short: "Uninstall a package or a list of packages",
		Long: `
Remove one or more package and his dependencies recursively

	$ anise uninstall cat/foo1 ... cat/foo2

Remove one or more packages without dependencies

	$ anise uninstall cat/foo1 ... --nodeps

Remove one or more packages and skip errors

	$ anise uninstall cat/foo1 ... --force

Remove one or more packages without ask confirm

	$ anise uninstall cat/foo1 ... --yes

Remove one or more packages without ask confirm and skip execution
of the finalizers.

	$ anise uninstall cat/foo1 ... --yes --skip-finalizers
`,
		Aliases: []string{"rm", "un"},
		Run: func(cmd *cobra.Command, args []string) {

			report := util.NewReportWriter(cmd, config)

			InfoC(fmt.Sprintf(":rocket:%s %s",
				Bold(Blue("Anise")), Bold(Blue(util.Version()))))

			toRemove := []*pkg.DefaultPackage{}
			for _, a := range args {

				pack, err := helpers.ParsePackageStr(config, a)
				if err != nil {
					Fatal("Invalid package string ", a, ": ", err.Error())
				}
				toRemove = append(toRemove, pack)
			}

			force := config.Viper.GetBool("force")
			nodeps, _ := cmd.Flags().GetBool("nodeps")
			yes := config.Viper.GetBool("yes")
			keepProtected, _ := cmd.Flags().GetBool("keep-protected-files")
			preserveSystem, _ := cmd.Flags().GetBool("preserve-system-essentials")
			skipFinalizers, _ := cmd.Flags().GetBool("skip-finalizers")
			finalizerEnvs, _ := cmd.Flags().GetStringArray("finalizer-env")

			config.ConfigProtectSkip = !keepProtected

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

			opts := &installer.UninstallOpts{
				Force:                       force,
				NoDeps:                      nodeps,
				PreserveSystemEssentialData: preserveSystem,
				Ask:                         !yes,
				SkipFinalizers:              skipFinalizers,
				Report:                      report.Enabled(),
			}

			err = aManager.Uninstall(opts, config.GetSystem().Rootfs,
				toRemove...,
			)
			report.Write(aManager.GetReport())
			if err != nil {
				Fatal("Error: " + err.Error())
			}
		},
	}

	util.AddReportFlags(ans)
	flags := ans.Flags()

	flags.Bool("nodeps", false, "Don't consider package dependencies (harmful! overrides checkconflicts and full!)")
	flags.Bool("force", false, "Force uninstall")
	flags.BoolP("yes", "y", false, "Don't ask questions")
	flags.BoolP("keep-protected-files", "k", false, "Keep package protected files around")
	flags.Bool("preserve-system-essentials", true, "Preserve system anise files")
	ans.Flags().StringArray("finalizer-env", []string{},
		"Set finalizer environment in the format key=value.")
	ans.Flags().Bool("skip-finalizers", false,
		"Skip the execution of the finalizers.")

	config.Viper.BindPFlag("nodeps", flags.Lookup("nodeps"))
	config.Viper.BindPFlag("force", flags.Lookup("force"))
	config.Viper.BindPFlag("yes", flags.Lookup("yes"))

	return ans
}
