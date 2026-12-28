/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	bhelpers "github.com/macaroni-os/anise/anise-build/cmd/helpers"
	"github.com/macaroni-os/anise/anise-build/pkg/v2/backend"
	solver "github.com/macaroni-os/anise/anise-build/pkg/v2/solver"
	"github.com/macaroni-os/anise/cmd/util"
	cfg "github.com/macaroni-os/anise/pkg/config"
	. "github.com/macaroni-os/anise/pkg/logger"
	"github.com/macaroni-os/anise/pkg/v2/compiler/types/artifact"
	"github.com/macaroni-os/anise/pkg/v2/compiler/types/options"

	"github.com/logrusorgru/aurora"
	. "github.com/logrusorgru/aurora"
	"github.com/spf13/cobra"
)

func newBuildCommand(config *cfg.AniseConfig) *cobra.Command {

	var buildCmd = &cobra.Command{
		Use:   "build <package name> <package name> <package name> ...",
		Short: "build a package or a tree",
		Long: `Builds one or more packages from a tree (current directory is implied):

		$ anise-build build utils/busybox utils/yq ...

	Builds all packages of the first tree (the other trees are used only for the dependencies)

		$ anise-build build --all -t tree1 -t tree2

	Build package without dependencies (needs the images already in the host, or either need to be available online):

		$ anise-build build --nodeps utils/yq ...

	Build only the dependencies of the packages (the packages are not built):

		$ anise-build build --onlydeps utils/yq ...

	Build packages specifying multiple definition trees:

		$ anise-build build --tree overlay/path --tree overlay/path2 utils/yq ...
	`, PreRun: func(cmd *cobra.Command, args []string) {
			config.Viper.BindPFlag("tree", cmd.Flags().Lookup("tree"))
			config.Viper.BindPFlag("destination", cmd.Flags().Lookup("destination"))
			config.Viper.BindPFlag("backend", cmd.Flags().Lookup("backend"))
			config.Viper.BindPFlag("privileged", cmd.Flags().Lookup("privileged"))
			config.Viper.BindPFlag("all", cmd.Flags().Lookup("all"))
			config.Viper.BindPFlag("compression", cmd.Flags().Lookup("compression"))
			config.Viper.BindPFlag("nodeps", cmd.Flags().Lookup("nodeps"))
			config.Viper.BindPFlag("onlydeps", cmd.Flags().Lookup("onlydeps"))
			bhelpers.BindValuesFlags(cmd)
			config.Viper.BindPFlag("backend-args", cmd.Flags().Lookup("backend-args"))

			config.Viper.BindPFlag("image-repository", cmd.Flags().Lookup("image-repository"))
			config.Viper.BindPFlag("push", cmd.Flags().Lookup("push"))
			config.Viper.BindPFlag("pull", cmd.Flags().Lookup("pull"))
			config.Viper.BindPFlag("wait", cmd.Flags().Lookup("wait"))
			config.Viper.BindPFlag("keep-images", cmd.Flags().Lookup("keep-images"))

			bhelpers.BindSolverFlags(cmd)

			config.Viper.BindPFlag("general.show_build_output", cmd.Flags().Lookup("live-output"))
			config.Viper.BindPFlag("backend-args", cmd.Flags().Lookup("backend-args"))

			config.Viper.Unmarshal(&config)

			onlydeps := config.Viper.GetBool("onlydeps")
			onlyTarget, _ := cmd.Flags().GetBool("only-target-package")
			if onlydeps && onlyTarget {
				Fatal("The options --onlydeps and --only-target-package are mutually exclusive.")
			}

			all := config.Viper.GetBool("all")
			if all && len(args) > 0 {
				Fatal("The option --all can't be used with packages selectors.")
			}

			pretend, _ := cmd.Flags().GetBool("pretend")
			if config.Viper.GetString("backend") == backend.BuildahBackend && !pretend {
				err := backend.BuildahUnshare()
				if err != nil {
					Fatal("Error on enter in the buildah namespace: " + err.Error())
				}
			}
		},
		Run: func(cmd *cobra.Command, args []string) {
			var err error

			treePaths := config.Viper.GetStringSlice("tree")
			templatesDirs := config.Viper.GetStringSlice("templates-dir")
			defaultValues, _ := cmd.Flags().GetStringSlice("default-values")
			values := bhelpers.ValuesFlags()

			stype, _ := cmd.Flags().GetString("solver-type")

			dst := config.Viper.GetString("destination")
			concurrency := config.GetGeneral().Concurrency
			backendType := config.Viper.GetString("backend")
			privileged := config.Viper.GetBool("privileged")
			all := config.Viper.GetBool("all")
			compressionType := config.Viper.GetString("compression")
			imageRepository := config.Viper.GetString("image-repository")
			//wait := config.Viper.GetBool("wait")
			push := config.Viper.GetBool("push")
			pull := config.Viper.GetBool("pull")
			keepImages := config.Viper.GetBool("keep-images")
			//nodeps := config.Viper.GetBool("nodeps")
			onlydeps := config.Viper.GetBool("onlydeps")
			onlyTarget, _ := cmd.Flags().GetBool("only-target-package")
			backendArgs := config.Viper.GetStringSlice("backend-args")

			out, _ := cmd.Flags().GetString("output")
			if out != "terminal" {
				config.GetLogging().SetLogLevel("error")
			}

			InfoC(fmt.Sprintf(":rocket:%s %s",
				Bold(Blue("Anise Build")), Bold(Blue(util.Version()))))

			pretend, _ := cmd.Flags().GetBool("pretend")

			buildManager := solver.NewBuildManager(config)

			// Create builder opts
			opts := solver.NewBuildSolverOpts()
			opts.OnlyDeps = onlydeps

			err = buildManager.PrepareSolver(
				stype, opts, treePaths,
				templatesDirs, values,
				defaultValues,
			)
			if err != nil {
				Fatal(err)
			}

			var candidates *artifact.ArtifactsPack

			if pretend {
				if all {
					candidates, err = buildManager.BuildPretendAll()
				} else {
					candidates, err = buildManager.BuildPretend(args)
				}
				if err != nil {
					Fatal(err)
				}
			} else {

				// Prepare build options
				buildOpts := options.NewDefaultCompiler()
				buildOpts.Apply(
					options.PushImages(push),
					options.WithPushRepository(imageRepository),
					options.PullFirst(pull),
					options.KeepImg(keepImages),
					options.Privileged(privileged),
					options.Concurrency(concurrency),
					options.WithCompressionType(compressionType),
					options.OnlyTarget(onlyTarget),
					options.BackendArgs(backendArgs),
					options.WithBackendType(backendType),
				)

				if all {
					candidates, err = buildManager.BuildAll(dst, buildOpts)
				} else {
					candidates, err = buildManager.Build(args, dst, buildOpts)
				}
				if err != nil {
					Fatal(err)
				}

			}

			switch out {
			case "yaml":
				data, err := candidates.YAML()
				if err != nil {
					Fatal(err)
				}
				fmt.Println(string(data))
			case "json":
				data, err := candidates.JSON()
				if err != nil {
					Fatal(err)
				}
				fmt.Println(string(data))
			default:
				tot := len(candidates.Artifacts)
				if tot == 0 {
					Warning(":head_bandage: No packages selected for build!")
				} else {
					if pretend {
						InfoC(fmt.Sprintf(":construction: %s", Bold("Candidates for the build:")))
					} else {
						InfoC(fmt.Sprintf(":construction: %s", Bold("Packages built:")))
					}
					var msg string
					for i := range candidates.Artifacts {

						if candidates.Artifacts[i].IsToGenerate() || !onlyTarget {
							msg = fmt.Sprintf(
								"[%3d of %3d] %-65s - %-15s",
								aurora.Bold(aurora.BrightMagenta(i+1)),
								aurora.Bold(aurora.BrightMagenta(tot)),
								Bold(candidates.Artifacts[i].GetPackage().PackageName()),
								Bold(candidates.Artifacts[i].GetPackage().GetVersion()))
						} else {
							msg = fmt.Sprintf(
								"[%3d of %3d] %-65s - %-15s",
								aurora.BrightMagenta(i+1),
								aurora.BrightMagenta(tot),
								candidates.Artifacts[i].GetPackage().PackageName(),
								candidates.Artifacts[i].GetPackage().GetVersion())
						}
						if pretend {
							Info(fmt.Sprintf(":package:%s", msg))
						} else {
							Info(fmt.Sprintf(":package:%s:check_mark:", msg))
						}
					}
				}
			}

		},
	}

	path, err := os.Getwd()
	if err != nil {
		Fatal(err)
	}

	flags := buildCmd.Flags()

	flags.StringSliceP("tree", "t", []string{path},
		"Path of the tree to use.")
	flags.StringSlice("templates-dir", []string{filepath.Join(path, "templates")},
		"Path of the render templates to use.")

	flags.String("solver-type", "", "Solver strategy")
	flags.Bool("pretend", false, "Just print what packages will be compiled")
	flags.StringP("output", "o", "terminal", "Output format ( Defaults: terminal, available: json,yaml )")

	flags.String("backend", "docker", "backend used (docker,buildah)")
	flags.Bool("privileged", true, "Privileged (Keep permissions)")
	flags.Bool("all", false, "Build all packages of the first tree")
	flags.StringSlice("values", []string{}, "Build values file to interpolate with each package")
	flags.StringSlice("default-values", []string{},
		"Build default values file to interpolate with each package")
	flags.StringSliceP("backend-args", "a", []string{}, "Backend args")

	flags.String("destination", filepath.Join(path, "build"), "Destination folder")
	flags.String("compression", "none", "Compression alg: none, gzip, zstd")
	flags.String("image-repository", "anise-build/cache", "Default base image string for generated image")
	flags.Bool("push", false, "Push images to a hub")
	flags.Bool("pull", false, "Pull images from a hub")
	flags.Bool("keep-images", true, "Keep built docker images in the host")
	flags.Bool("nodeps", false, "Build only the target packages, skipping deps (it works only if you already built the deps locally, or by using --pull) ")
	flags.Bool("onlydeps", false, "Build only package dependencies")
	flags.Bool("only-target-package", false, "Build packages of only the required target. Otherwise builds all the necessary ones not present in the destination")
	flags.Bool("live-output", config.GetGeneral().ShowBuildOutput, "Enable live output of the build phase.")
	flags.StringArrayP("pull-repository", "p", []string{}, "A list of repositories to pull the cache from")

	return buildCmd
}
