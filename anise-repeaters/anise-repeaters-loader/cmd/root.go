/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package cmd

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path"
	"strings"
	"sync/atomic"

	"github.com/macaroni-os/anise/cmd"
	helpers "github.com/macaroni-os/anise/cmd/helpers"
	"github.com/macaroni-os/anise/cmd/util"
	"github.com/macaroni-os/anise/pkg/config"
	. "github.com/macaroni-os/anise/pkg/logger"
	"github.com/macaroni-os/anise/pkg/repeater"
	wagon "github.com/macaroni-os/anise/pkg/v2/repository"

	"github.com/spf13/cobra"
	"golang.org/x/sync/errgroup"
)

// TokenEnv is the env with the token of the repeaters. It's an alternative to
// the flag --token, that is visible in the list of the processes.
const TokenEnv = "ANISE_REPEATER_TOKEN"

const defaultConfig = "/etc/anise/anise.yaml"

// options contains the flags shared by all the commands.
type options struct {
	config string
	to     []string
	token  string
	tls    config.AniseRepeaterTls
}

func Execute() {
	cfg := config.AniseCfg
	opts := &options{}

	var rootCmd = &cobra.Command{
		Use:   "anise-repeaters-loader [<pkg1> ... <pkgN>]",
		Short: "Load the packages in the cache of one or more repeaters.",
		Long: `Load the packages in the cache of one or more repeaters.

The packages are read from the arguments or from the stdin:

	$ anise search --installed . | anise-repeaters-loader --to myserver1.local --to myserver2.local

The value of --to is the name of a repeater defined in the anise.yaml or its url.
The packages are downloaded by the repeaters from the urls of the repositories.
`,
		Version:       util.Version(),
		Args:          cobra.ArbitraryArgs,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, args []string) error {
			repos, _ := cmd.Flags().GetStringSlice("repository")
			metadata, _ := cmd.Flags().GetBool("metadata")
			concurrency, _ := cmd.Flags().GetInt("concurrency")
			if concurrency < 1 {
				concurrency = 1
			}

			err := loadConfig(cfg, opts.config)
			if err != nil {
				return err
			}
			// Check the repeaters before reading the packages.
			clients, err := newClients(cfg, opts, concurrency)
			if err != nil {
				return err
			}

			// Don't wait for the packages if the stdin is a terminal.
			if len(args) == 0 && !isTerminal(os.Stdin) {
				args, err = readPackages(os.Stdin)
				if err != nil {
					return err
				}
			}

			reqs, missing, err := newRequests(cfg, args, repos, metadata)
			if err != nil {
				return err
			}
			failed := load(clients, reqs, concurrency)
			if missing > 0 || failed > 0 {
				return fmt.Errorf("%d packages not found, %d requests failed",
					missing, failed)
			}
			return nil
		},
	}

	flags := rootCmd.Flags()
	flags.StringSlice("repository", []string{}, "Load only the packages of the repository.")
	flags.Bool("metadata", false,
		"Load also the metadata of the repositories, needed by the relaxed validation.")
	flags.Int("concurrency", 2, "Parallel requests for every repeater.")

	pflags := rootCmd.PersistentFlags()
	pflags.StringVar(&opts.config, "config", defaultConfig, "Config file of anise.")
	pflags.StringSliceVar(&opts.to, "to", []string{}, "Name or url of the repeater.")
	pflags.StringVar(&opts.token, "token", "",
		"Token of the repeaters. The env "+TokenEnv+" could be used too.")
	pflags.StringVar(&opts.tls.CA, "ca", "", "CA of the repeaters not defined in the config.")
	pflags.StringVar(&opts.tls.Fingerprint, "fingerprint", "",
		"Fingerprint of the repeater not defined in the config.")
	pflags.StringVar(&opts.tls.Cert, "cert", "",
		"Client certificate for the repeaters not defined in the config.")
	pflags.StringVar(&opts.tls.Key, "key", "", "Private key of the client certificate.")

	rootCmd.AddCommand(
		newCleanCommand(cfg, opts, false),
		newCleanCommand(cfg, opts, true),
	)

	if err := rootCmd.Execute(); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
}

// newClients creates the clients of the repeaters defined with --to.
func newClients(cfg *config.AniseConfig, opts *options,
	concurrency int) ([]*repeater.Client, error) {

	if len(opts.to) == 0 {
		return nil, errors.New("no repeaters defined, use --to")
	}
	ans := []*repeater.Client{}
	for _, to := range opts.to {
		r, err := getRepeater(cfg, to, opts)
		if err != nil {
			return nil, err
		}
		c, err := repeater.NewClient(r, concurrency, cfg.GetGeneral().ClientTimeout)
		if err != nil {
			return nil, fmt.Errorf("repeater %s: %s", to, err.Error())
		}
		ans = append(ans, c)
	}
	return ans, nil
}

func loadConfig(cfg *config.AniseConfig, file string) error {
	cfg.Viper.SetEnvPrefix(config.AniseEnvPrefix)
	cfg.Viper.SetEnvKeyReplacer(strings.NewReplacer(".", "__"))
	cfg.Viper.AutomaticEnv()
	cfg.Viper.SetTypeByDefaultValue(true)
	cfg.Viper.SetConfigType("yaml")
	cfg.Viper.SetConfigFile(file)
	cfg.Viper.Set("no_spinner", true)
	if _, err := os.Stat(file); err != nil {
		return err
	}
	return cmd.LoadConfig(cfg)
}

// getRepeater returns the repeater of the config or a new repeater
// for the url. For a new repeater all the repositories are used.
func getRepeater(cfg *config.AniseConfig, to string,
	opts *options) (*config.AniseRepeater, error) {

	uri := to
	if !strings.Contains(uri, "://") {
		uri = "https://" + uri
	}
	u, err := url.Parse(uri)
	if err != nil {
		return nil, err
	}
	if u.Port() == "" && u.Scheme == "https" {
		u.Host = net.JoinHostPort(u.Hostname(), repeater.DefaultPort)
	}
	uri = strings.TrimRight(u.String(), "/")

	var ans *config.AniseRepeater
	for idx := range cfg.Repeaters {
		r := cfg.Repeaters[idx]
		if r.Name == to || strings.TrimRight(r.Url, "/") == uri {
			ans = &r
			break
		}
	}
	if ans == nil {
		ans = &config.AniseRepeater{
			Name:         to,
			Url:          uri,
			Repositories: []string{"*"},
			Tls:          opts.tls,
		}
	}
	// The repeater answers only at the end of its download.
	ans.Timeout = cfg.GetGeneral().ClientTimeout
	if opts.token != "" {
		ans.Token = opts.token
	} else if token := os.Getenv(TokenEnv); token != "" {
		ans.Token = token
	}
	return ans, nil
}

func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func readPackages(r io.Reader) ([]string, error) {
	ans := []string{}
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		// Avoid to use the messages of anise as packages.
		if strings.ContainsAny(line, " \t") || !strings.Contains(line, "/") {
			Warning("Ignoring line: " + line)
			continue
		}
		ans = append(ans, line)
	}
	return ans, scanner.Err()
}

// newRequests searches the packages in the enabled repositories. A package
// available in more repositories is loaded from all of them.
func newRequests(cfg *config.AniseConfig, pkgs, repos []string,
	metadata bool) ([]*repeater.Request, int, error) {

	if len(pkgs) == 0 && !metadata {
		return nil, 0, errors.New("no packages defined")
	}

	ans := []*repeater.Request{}
	urls := map[string][]string{}
	for idx := range cfg.SystemRepositories {
		r := &cfg.SystemRepositories[idx]
		if !r.Enable || r.Type != wagon.HttpRepositoryType || !selected(repos, r.Name) {
			continue
		}
		urls[r.Name] = r.Urls

		if metadata {
			w := wagon.NewWagonRepository(r.Clone())
			err := w.ReadWagonIdentify(cfg.GetSystem().GetRepoDatabaseDirPath(r.Name))
			if err != nil {
				return nil, 0, err
			}
			ans = append(ans, &repeater.Request{
				Repository: r.Name,
				Upstreams:  r.Urls,
				File:       wagon.REPOSITORY_SPECFILE,
			})
			for _, doc := range w.Identity.RepositoryFiles {
				ans = append(ans, &repeater.Request{
					Repository: r.Name,
					Upstreams:  r.Urls,
					File:       doc.GetFileName(),
					Checksums:  doc.GetChecksums(),
				})
			}
		}
	}

	if len(pkgs) == 0 {
		return ans, 0, nil
	}

	opts := &wagon.StonesSearchOpts{Hidden: true, OnlyPackages: true}
	for _, p := range pkgs {
		pack, err := helpers.ParsePackageStr(nil, p)
		if err != nil {
			return nil, 0, fmt.Errorf("invalid package string %s: %s", p, err.Error())
		}
		opts.Packages = append(opts.Packages, pack)
	}

	searcher := wagon.NewSearcherSimple(cfg)
	defer searcher.Close()
	artifacts, err := searcher.SearchArtifacts(opts)
	if err != nil {
		return nil, 0, err
	}

	found := map[string]bool{}
	for _, a := range *artifacts {
		p := a.GetPackage()
		uris, ok := urls[p.Repository]
		if !ok {
			continue
		}
		found[p.PackageName()] = true
		ans = append(ans, &repeater.Request{
			Repository: p.Repository,
			Upstreams:  uris,
			File:       path.Base(a.Path),
			Checksums:  a.Checksums,
		})
		// Without checksums the clients could retrieve them from the repository.
		if len(a.ExtraMetadataChecksums) > 0 {
			ans = append(ans, &repeater.Request{
				Repository: p.Repository,
				Upstreams:  uris,
				File:       a.GetExtraMetadataFileName(),
				Checksums:  a.ExtraMetadataChecksums,
			})
		}
	}

	missing := 0
	for _, p := range opts.Packages {
		if !found[p.PackageName()] {
			missing++
			Warning(fmt.Sprintf("Package %s %s not available in the repositories.",
				p.PackageName(), p.Version))
		}
	}
	return ans, missing, nil
}

func selected(names []string, name string) bool {
	for _, n := range names {
		if n == name {
			return true
		}
	}
	return len(names) == 0
}

func load(clients []*repeater.Client, reqs []*repeater.Request, concurrency int) int {
	var failed atomic.Int64
	g := errgroup.Group{}

	for _, c := range clients {
		g.Go(func() error {
			rg := errgroup.Group{}
			rg.SetLimit(concurrency)
			for _, r := range reqs {
				req := *r
				req.Upstreams = c.Upstreams(r.Repository, r.Upstreams)
				if len(req.Upstreams) == 0 {
					Debug("Repository", req.Repository,
						"not defined for the repeater", c.Repeater.Name)
					continue
				}
				rg.Go(func() error {
					status, err := c.Prefetch(&req)
					msg := fmt.Sprintf("[%s] %s::%s", c.Repeater.Name,
						req.Repository, req.File)
					if err == nil {
						InfoC(msg + " " + status)
						return nil
					}
					failed.Add(1)
					// The reason is printed only the first time.
					if err != repeater.ErrDown {
						Error(msg + ": " + err.Error())
					}
					return nil
				})
			}
			return rg.Wait()
		})
	}
	g.Wait()
	return int(failed.Load())
}
