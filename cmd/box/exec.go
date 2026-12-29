/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package cmd_box

import (
	"fmt"
	"os"
	"strings"

	b64 "encoding/base64"

	"github.com/macaroni-os/anise/pkg/box"
	"github.com/macaroni-os/anise/pkg/config"
	"github.com/macaroni-os/anise/pkg/helpers"
	. "github.com/macaroni-os/anise/pkg/logger"

	"github.com/spf13/cobra"
)

func NewBoxExecCommand(cfg *config.AniseConfig) *cobra.Command {
	var ans = &cobra.Command{
		Use:   "exec [OPTIONS]",
		Short: "Execute a binary in a box",
		Args:  cobra.OnlyValidArgs,
		PreRun: func(cmd *cobra.Command, args []string) {
			backend, _ := cmd.Flags().GetString("backend")
			if backend != "" && !helpers.ContainsElem(&box.Backends, backend) {
				Fatal(fmt.Sprintf("Invalid backend %s. Supported values: %s.",
					backend, strings.Join(box.Backends, ", ")))
			}
		},
		Run: func(cmd *cobra.Command, args []string) {
			stdin, _ := cmd.Flags().GetBool("stdin")
			stdout, _ := cmd.Flags().GetBool("stdout")
			stderr, _ := cmd.Flags().GetBool("stderr")
			rootfs, _ := cmd.Flags().GetString("rootfs")
			base, _ := cmd.Flags().GetBool("decode")
			entrypoint, _ := cmd.Flags().GetString("entrypoint")
			envs, _ := cmd.Flags().GetStringArray("env")
			mounts, _ := cmd.Flags().GetStringArray("mount")

			// Without the option use the rootfs of the system if it's
			// different from / or the current directory.
			if !cmd.Flags().Changed("rootfs") {
				systemRootfs, err := cfg.GetSystem().GetRootFsAbs()
				if err != nil {
					Fatal(err)
				}
				if systemRootfs != string(os.PathSeparator) {
					rootfs = systemRootfs
				}
			}

			// Override the backend defined in the configuration.
			if backend, _ := cmd.Flags().GetString("backend"); backend != "" {
				cfg.GetBox().Backend = backend
			}

			// Override the architecture defined in the configuration.
			if arch, _ := cmd.Flags().GetString("arch"); arch != "" {
				if backend := box.SelectedBackend(cfg); backend != box.NativeBackend {
					Fatal(fmt.Sprintf(
						"The option --arch is supported only by the native backend and not by %s.", backend))
				}
				opts := &config.NativeOpts{}
				if cfg.GetBox().NativeOpts != nil {
					opts = cfg.GetBox().NativeOpts
				}
				opts.Arch = arch
				cfg.GetBox().NativeOpts = opts
			}

			if base {
				var ss []string
				for _, a := range args {
					sDec, _ := b64.StdEncoding.DecodeString(a)
					ss = append(ss, string(sDec))
				}
				//If the command to run is complex,using base64 to avoid bad input

				args = ss
			}
			Info("Executing", args, "in", rootfs)

			b := box.NewBox(entrypoint, args, mounts, envs, rootfs,
				stdin, stdout, stderr, cfg)
			err := b.Run()
			if err != nil {
				Error(err)
				os.Exit(box.ExitCode(err))
			}
		},
	}
	path, err := os.Getwd()
	if err != nil {
		Fatal(err)
	}
	ans.Flags().String("rootfs", path,
		"Rootfs path. By default it uses system.rootfs (--system-target) if it's different\n"+
			"from /, otherwise the current directory.")
	ans.Flags().Bool("stdin", false, "Attach to stdin")
	ans.Flags().Bool("stdout", true, "Attach to stdout")
	ans.Flags().Bool("stderr", true, "Attach to stderr")
	ans.Flags().Bool("decode", false, "Base64 decode")
	ans.Flags().StringArrayP("env", "e", []string{}, "Environment settings")
	ans.Flags().StringArrayP("mount", "m", []string{}, "List of paths to bind-mount from the host")

	ans.Flags().String("entrypoint", "/bin/sh", "Entrypoint command (/bin/sh)")
	ans.Flags().String("backend", "",
		"Box backend: "+strings.Join(box.Backends, "|")+". Override the value of the configuration.")

	ans.Flags().String("arch", "",
		"Architecture of the rootfs, i.e. arm64 (native backend). By default it's detected from the\n"+
			"binaries of the rootfs. Override the value of the configuration.")

	return ans
}
