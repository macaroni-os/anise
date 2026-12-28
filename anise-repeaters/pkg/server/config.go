/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package server

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"slices"
	"time"

	"github.com/macaroni-os/anise/pkg/repeater"

	"gopkg.in/yaml.v3"
)

const (
	// ModePassive supplies only the files loaded by anise-repeaters-loader.
	// For the other files the clients use the urls of the repository.
	ModePassive = "passive"
	// ModeActive retrieves from the upstream also the files not available.
	ModeActive = "active"
)

// Config is the configuration of the repeater.
type Config struct {
	Listen   string `yaml:"listen,omitempty"`
	CacheDir string `yaml:"cache_dir,omitempty"`
	Mode     string `yaml:"mode,omitempty"`
	Debug    bool   `yaml:"debug,omitempty"`
	// Use the url received from the client (X-Anise-Upstream) for the
	// repositories not configured. If false the requests are refused.
	UseClientUpstream bool `yaml:"use_client_upstream,omitempty"`

	Tls    TlsConfig    `yaml:"tls,omitempty"`
	Auth   AuthConfig   `yaml:"auth,omitempty"`
	Acl    Acl          `yaml:"acl,omitempty"`
	Client ClientConfig `yaml:"client,omitempty"`

	// Default values of the repositories.
	Ttl         string `yaml:"ttl,omitempty"`
	MetadataTtl string `yaml:"metadata_ttl,omitempty"`
	// Interval between the removals of the expired files.
	GcInterval string `yaml:"gc_interval,omitempty"`

	Repositories []*Repository `yaml:"repositories,omitempty"`

	gcInterval time.Duration
	// Options of the repositories not configured.
	unknown *Repository
}

type TlsConfig struct {
	Cert string `yaml:"cert,omitempty"`
	Key  string `yaml:"key,omitempty"`
	// With a client CA only the clients with a valid certificate are accepted.
	ClientCA string `yaml:"client_ca,omitempty"`
	// Use http. The clients can't identify the repeater.
	Disable bool `yaml:"disable,omitempty"`
}

type AuthConfig struct {
	// Tokens permitted to retrieve the files.
	Tokens []string `yaml:"tokens,omitempty"`
	// Tokens permitted to prefetch the files. If empty the prefetch
	// has the same permissions of the download.
	LoaderTokens []string `yaml:"loader_tokens,omitempty"`
	// Tokens permitted to clean the cache of the repositories. If empty
	// the operations are disabled.
	AdminTokens []string `yaml:"admin_tokens,omitempty"`
}

func (a *AuthConfig) all() []string {
	return slices.Concat(a.Tokens, a.LoaderTokens, a.AdminTokens)
}

// ClientConfig contains the options of the requests to the upstreams.
type ClientConfig struct {
	Timeout int `yaml:"timeout,omitempty"`
	Retries int `yaml:"retries,omitempty"`
	// Max seconds without data received from the upstream.
	IdleTimeout int `yaml:"idle_timeout,omitempty"`
}

// Repository defines the upstreams permitted and their options.
type Repository struct {
	// Name of the repository received from the client. It could
	// contain wildcards. If empty match with every name.
	Name      string   `yaml:"name,omitempty"`
	Upstreams []string `yaml:"upstreams"`
	// Target is the url used instead of the upstream that matches. The
	// path after the upstream is maintained.
	Target string `yaml:"target,omitempty"`
	// Acl of the repository, checked after the global acl.
	Acl         Acl               `yaml:"acl,omitempty"`
	Ttl         string            `yaml:"ttl,omitempty"`
	MetadataTtl string            `yaml:"metadata_ttl,omitempty"`
	Auth        map[string]string `yaml:"auth,omitempty"`
	// Encode the + of the file names (default true).
	EncodeUrl *bool `yaml:"encode_url,omitempty"`

	ttl         time.Duration
	metadataTtl time.Duration
	target      *url.URL
}

// LoadConfig reads the configuration. The unknown options are refused
// to avoid that a typo disables a check.
func LoadConfig(file string) (*Config, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}

	ans := &Config{}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	err = dec.Decode(ans)
	if err != nil {
		return nil, fmt.Errorf("error on parse file %s: %s", file, err.Error())
	}

	err = ans.Init()
	if err != nil {
		return nil, fmt.Errorf("invalid file %s: %s", file, err.Error())
	}
	return ans, nil
}

func setDefault(v *string, def string) {
	if *v == "" {
		*v = def
	}
}

func parseTtl(v string) (time.Duration, error) {
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, err
	}
	if d < 0 {
		return 0, fmt.Errorf("negative duration %s", v)
	}
	return d, nil
}

// Init sets the default values and checks the options.
func (c *Config) Init() error {
	setDefault(&c.Listen, ":"+repeater.DefaultPort)
	setDefault(&c.CacheDir, "/var/cache/anise-repeater")
	setDefault(&c.Mode, ModeActive)
	setDefault(&c.Ttl, "168h")
	setDefault(&c.MetadataTtl, "5m")
	setDefault(&c.GcInterval, "1h")
	if c.Client.Timeout <= 0 {
		c.Client.Timeout = 3600
	}
	if c.Client.IdleTimeout <= 0 {
		c.Client.IdleTimeout = 60
	}
	if c.Client.Retries < 0 {
		c.Client.Retries = 0
	}

	if c.Mode != ModePassive && c.Mode != ModeActive {
		return fmt.Errorf("invalid mode %s", c.Mode)
	}
	if c.Tls.Disable {
		if c.Tls.Cert != "" || c.Tls.Key != "" || c.Tls.ClientCA != "" {
			return errors.New("tls.disable isn't usable with the other tls options")
		}
		if len(c.Auth.all()) > 0 {
			return errors.New("the tokens require tls")
		}
	} else if c.Tls.Cert == "" || c.Tls.Key == "" {
		return errors.New("tls.cert and tls.key are mandatory")
	}
	for _, t := range c.Auth.all() {
		if t == "" {
			return errors.New("empty token")
		}
	}

	var err error
	c.gcInterval, err = parseTtl(c.GcInterval)
	if err != nil {
		return fmt.Errorf("invalid gc_interval: %s", err.Error())
	}
	if c.gcInterval == 0 {
		return errors.New("gc_interval must be greater than 0")
	}

	err = c.Acl.Init()
	if err != nil {
		return err
	}

	if len(c.Repositories) == 0 && !c.UseClientUpstream {
		return errors.New("no repositories defined")
	}
	c.unknown = &Repository{}
	err = c.unknown.initTtl(c)
	if err != nil {
		return err
	}
	for i, r := range c.Repositories {
		if r == nil || len(r.Upstreams) == 0 {
			return fmt.Errorf("repository %d without upstreams", i+1)
		}
		if _, err = path.Match(r.Name, ""); err != nil {
			return fmt.Errorf("invalid repository name %s", r.Name)
		}
		for _, p := range r.Upstreams {
			u, err := url.Parse(p)
			if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
				return fmt.Errorf("invalid upstream %s", p)
			}
		}
		if r.Target != "" {
			r.target, err = repeater.NormalizeUpstream(r.Target)
			if err != nil {
				return fmt.Errorf("invalid target %s: %s", r.Target, err.Error())
			}
		}
		err = r.initTtl(c)
		if err != nil {
			return fmt.Errorf("repository %d: %s", i+1, err.Error())
		}
		err = r.Acl.Init()
		if err != nil {
			return fmt.Errorf("repository %d: %s", i+1, err.Error())
		}
	}
	return nil
}

func (r *Repository) initTtl(c *Config) error {
	var err error
	setDefault(&r.Ttl, c.Ttl)
	setDefault(&r.MetadataTtl, c.MetadataTtl)
	r.ttl, err = parseTtl(r.Ttl)
	if err != nil {
		return fmt.Errorf("invalid ttl: %s", err.Error())
	}
	r.metadataTtl, err = parseTtl(r.MetadataTtl)
	if err != nil {
		return fmt.Errorf("invalid metadata_ttl: %s", err.Error())
	}
	return nil
}

// Upstream is an url of the client with the repository that permits it.
type Upstream struct {
	// Source is the url received from the client.
	Source string
	// Url is the url used to retrieve the files.
	Url  *url.URL
	Repo *Repository
}

// Resolve returns the first repository that permits the url received from
// the client or nil. With use_client_upstream the url of a repository not
// configured is used as is.
func (c *Config) Resolve(name string, u *url.URL) *Upstream {
	for _, r := range c.Repositories {
		if r.Name != "" {
			if ok, _ := path.Match(r.Name, name); !ok {
				continue
			}
		}
		for _, p := range r.Upstreams {
			rest, ok := repeater.CutUrl(p, u)
			if !ok {
				continue
			}
			ans := &Upstream{Source: u.String(), Url: u, Repo: r}
			if r.target != nil {
				target := *r.target
				target.Path += rest
				ans.Url = &target
			}
			return ans
		}
	}
	if c.UseClientUpstream {
		return &Upstream{Source: u.String(), Url: u, Repo: c.unknown}
	}
	return nil
}

// permitRedirect checks if the url is under one of the upstreams.
func (c *Config) permitRedirect(u *url.URL) bool {
	target := *u
	target.RawQuery = ""
	for _, r := range c.Repositories {
		if repeater.MatchUrls(r.Upstreams, &target) ||
			(r.target != nil && repeater.MatchUrl(r.target.String(), &target)) {
			return true
		}
	}
	return false
}

// Expired checks the TTL of the file. With a TTL 0 the file never expires.
func (r *Repository) Expired(file string, fetched time.Time) bool {
	ttl := r.metadataTtl
	if repeater.IsPackageFile(file) {
		ttl = r.ttl
	}
	return ttl > 0 && time.Since(fetched) >= ttl
}
