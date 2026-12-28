/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/macaroni-os/anise/anise-repeaters/pkg/server"
	"github.com/macaroni-os/anise/cmd/util"
	"github.com/macaroni-os/anise/pkg/config"
	. "github.com/macaroni-os/anise/pkg/logger"
	"github.com/macaroni-os/anise/pkg/repeater"

	"github.com/spf13/cobra"
)

const defaultConfig = "/etc/anise/repeater.yaml"

func initLogging(debug bool) {
	config.AniseCfg.GetLogging().Level = "info"
	config.AniseCfg.GetGeneral().Debug = debug
	InitAurora()
}

func Execute() {
	initLogging(false)

	var rootCmd = &cobra.Command{
		Use:           "anise-repeater",
		Short:         "Cache server for the packages of the anise repositories.",
		Version:       util.Version(),
		SilenceErrors: true,
	}
	rootCmd.AddCommand(
		newServeCommand(),
		newGencertCommand(),
		newFingerprintCommand(),
	)

	if err := rootCmd.Execute(); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
}

func newServeCommand() *cobra.Command {
	var ans = &cobra.Command{
		Use:   "serve",
		Short: "Start the server.",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, args []string) {
			file, _ := cmd.Flags().GetString("config")

			cfg, err := server.LoadConfig(file)
			if err != nil {
				Fatal(err.Error())
			}
			initLogging(cfg.Debug)

			srv, err := server.NewServer(cfg)
			if err != nil {
				Fatal("Error on init the server: " + err.Error())
			}

			ctx, stop := signal.NotifyContext(context.Background(),
				os.Interrupt, syscall.SIGTERM)
			defer stop()
			err = srv.Run(ctx)
			if err != nil {
				Fatal("Error on execute the server: " + err.Error())
			}
		},
	}
	ans.Flags().String("config", defaultConfig, "Config file of the repeater.")
	return ans
}

func newGencertCommand() *cobra.Command {
	var ans = &cobra.Command{
		Use:   "gencert",
		Short: "Create a self-signed certificate and print its fingerprint.",
		Long: `Create a self-signed certificate and print its fingerprint.

The fingerprint must be copied in the option tls.fingerprint of the repeater
in the anise.yaml of the clients.
`,
		Args: cobra.NoArgs,
		Run: func(cmd *cobra.Command, args []string) {
			hosts, _ := cmd.Flags().GetStringSlice("host")
			cert, _ := cmd.Flags().GetString("cert")
			key, _ := cmd.Flags().GetString("key")
			days, _ := cmd.Flags().GetInt("days")

			fingerprint, err := repeater.GenerateCert(cert, key, hosts, days)
			if err != nil {
				Fatal("Error on create the certificate: " + err.Error())
			}
			fmt.Println(fingerprint)
		},
	}
	flags := ans.Flags()
	flags.StringSlice("host", []string{}, "Hostnames or IPs of the repeater.")
	flags.String("cert", "repeater.crt", "Path of the certificate.")
	flags.String("key", "repeater.key", "Path of the private key.")
	flags.Int("days", 3650, "Validity of the certificate in days.")
	ans.MarkFlagRequired("host")
	return ans
}

func newFingerprintCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "fingerprint <certificate>",
		Short: "Print the fingerprint of a certificate.",
		Args:  cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			fingerprint, err := repeater.FileFingerprint(args[0])
			if err != nil {
				Fatal(err.Error())
			}
			fmt.Println(fingerprint)
		},
	}
}
