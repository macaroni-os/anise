/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package cmd

import (
	"errors"
	"fmt"

	"github.com/macaroni-os/anise/pkg/config"
	fileHelper "github.com/macaroni-os/anise/pkg/helpers/file"
	. "github.com/macaroni-os/anise/pkg/logger"
	"github.com/macaroni-os/anise/pkg/repeater"

	"github.com/spf13/cobra"
)

// newCleanCommand creates the command flush-version or purge.
func newCleanCommand(cfg *config.AniseConfig, opts *options, purge bool) *cobra.Command {
	name := "flush-version"
	short := "Remove the repository.yaml and the trees from the cache of the repeaters."
	if purge {
		name = "purge"
		short = "Remove all the files from the cache of the repeaters."
	}

	var ans = &cobra.Command{
		Use:   name + " [<repository1> ... <repositoryN>]",
		Short: short,
		Long: short + `

The token must be one of the auth.admin_tokens of the repeater:

	$ anise-repeaters-loader ` + name + ` --to https://myserver1.local:8443 --token mytoken myrepo

	$ anise-repeaters-loader ` + name + ` --to myserver1 --token mytoken --all
`,
		RunE: func(cmd *cobra.Command, args []string) error {
			all, _ := cmd.Flags().GetBool("all")
			if (len(args) == 0) != all {
				return errors.New("define the repositories or --all")
			}

			// The config isn't needed if the repeater is defined by its url.
			if cmd.Flags().Changed("config") || fileHelper.Exists(opts.config) {
				err := loadConfig(cfg, opts.config)
				if err != nil {
					return err
				}
			} else {
				initLogging(cfg)
			}
			clients, err := newClients(cfg, opts, 1)
			if err != nil {
				return err
			}
			return clean(clients, args, all, purge)
		},
	}
	ans.Flags().Bool("all", false, "Execute the operation for all the repositories.")
	return ans
}

func initLogging(cfg *config.AniseConfig) {
	cfg.GetLogging().Level = "info"
	InitAurora()
}

func clean(clients []*repeater.Client, repos []string, all, purge bool) error {
	if all {
		repos = []string{"all"}
	}
	failed := 0
	for _, c := range clients {
		for _, name := range repos {
			var n int
			var err error
			switch {
			case all && purge:
				n, err = c.PurgeAll()
			case all:
				n, err = c.FlushAllRepoVersions()
			case purge:
				n, err = c.PurgeRepository(name)
			default:
				n, err = c.FlushRepoVersion(name)
			}
			if err != nil {
				failed++
				Error(fmt.Sprintf("[%s] %s: %s", c.Repeater.Name, name, err.Error()))
				continue
			}
			InfoC(fmt.Sprintf("[%s] %s: %d files removed", c.Repeater.Name, name, n))
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d requests failed", failed)
	}
	return nil
}
