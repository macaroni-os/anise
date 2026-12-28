/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package config

import (
	"errors"
	"fmt"
	"net/url"
	"path"
)

const (
	// RepeaterValidationStrict retrieves the repository.yaml always from
	// the urls of the repository and uses the repeater only for the files
	// with a checksum. The repeater can't alter the packages.
	RepeaterValidationStrict = "strict"

	// RepeaterValidationRelaxed retrieves from the repeater also the
	// repository.yaml and the files without a checksum. The repeater is
	// trusted like the server of the repository.
	RepeaterValidationRelaxed = "relaxed"

	// DefaultRepeaterTimeout is the max number of seconds without data.
	DefaultRepeaterTimeout = 60
)

// AniseRepeater defines a server used to retrieve the files of the
// repositories before trying the urls of the repositories.
type AniseRepeater struct {
	Name   string `json:"name" yaml:"name" mapstructure:"name"`
	Url    string `json:"url" yaml:"url" mapstructure:"url"`
	Enable bool   `json:"enable" yaml:"enable" mapstructure:"enable"`

	// Names of the repositories that use the repeater. They could contain
	// wildcards: with * all the repositories use it.
	Repositories []string `json:"repositories,omitempty" yaml:"repositories,omitempty" mapstructure:"repositories"`

	// Use the repeater only for the packages and their extra metadata with a
	// checksum. All the other files (repository.yaml, trees, etc.) are always
	// retrieved from the urls of the repository, also with the relaxed
	// validation.
	OnlyPackages bool `json:"only_packages,omitempty" yaml:"only_packages,omitempty" mapstructure:"only_packages"`

	// Validation of the files: strict (default) or relaxed.
	Validation string `json:"validation,omitempty" yaml:"validation,omitempty" mapstructure:"validation"`

	// Token sent to the repeater as Bearer token.
	Token string `json:"token,omitempty" yaml:"token,omitempty" mapstructure:"token"`

	// Max seconds without data received from the repeater. The max time
	// of a download is general.client_timeout.
	Timeout int `json:"timeout,omitempty" yaml:"timeout,omitempty" mapstructure:"timeout"`

	Tls AniseRepeaterTls `json:"tls,omitempty" yaml:"tls,omitempty" mapstructure:"tls"`
}

type AniseRepeaterTls struct {
	// CA used to verify the repeater. Default are the CAs of the system.
	CA string `json:"ca,omitempty" yaml:"ca,omitempty" mapstructure:"ca"`

	// Fingerprint of the public key of the repeater (sha256:<hex>).
	// Without a CA the fingerprint is the identity of the repeater.
	Fingerprint string `json:"fingerprint,omitempty" yaml:"fingerprint,omitempty" mapstructure:"fingerprint"`

	// Client certificate sent to the repeater.
	Cert string `json:"cert,omitempty" yaml:"cert,omitempty" mapstructure:"cert"`
	Key  string `json:"key,omitempty" yaml:"key,omitempty" mapstructure:"key"`

	// Disable the verification of the identity of the repeater.
	// Usable only with the strict validation.
	InsecureSkipVerify bool `json:"insecure_skip_verify,omitempty" yaml:"insecure_skip_verify,omitempty" mapstructure:"insecure_skip_verify"`
}

func (r *AniseRepeater) IsRelaxed() bool {
	return r.Validation == RepeaterValidationRelaxed
}

// HasRepository checks if the repository uses the repeater.
func (r *AniseRepeater) HasRepository(name string) bool {
	for _, p := range r.Repositories {
		if ok, _ := path.Match(p, name); ok || p == "*" {
			return true
		}
	}
	return false
}

func (r *AniseRepeater) GetTimeout() int {
	if r.Timeout <= 0 {
		return DefaultRepeaterTimeout
	}
	return r.Timeout
}

// Validate checks the options of the repeater. A repeater without a
// verified identity is accepted only if it can't alter the packages.
func (r *AniseRepeater) Validate() error {
	u, err := url.Parse(r.Url)
	if err != nil {
		return err
	}
	if (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return fmt.Errorf("invalid url %s", r.Url)
	}
	if u.User != nil {
		return errors.New("credentials in the url aren't supported, use token")
	}

	if len(r.Repositories) == 0 {
		return errors.New("no repositories defined, use * for all the repositories")
	}
	for _, p := range r.Repositories {
		if _, err := path.Match(p, ""); err != nil || p == "" {
			return fmt.Errorf("invalid repository name %q", p)
		}
	}

	switch r.Validation {
	case "", RepeaterValidationStrict, RepeaterValidationRelaxed:
	default:
		return fmt.Errorf("invalid validation %s", r.Validation)
	}

	if (r.Tls.Cert == "") != (r.Tls.Key == "") {
		return errors.New("tls.cert and tls.key must be defined together")
	}

	if u.Scheme == "http" && !r.Tls.InsecureSkipVerify {
		return errors.New(
			"an http url requires tls.insecure_skip_verify: the repeater isn't identified")
	}

	if r.Tls.InsecureSkipVerify {
		if r.Tls.CA != "" || r.Tls.Fingerprint != "" {
			return errors.New(
				"tls.insecure_skip_verify isn't usable with tls.ca or tls.fingerprint")
		}
		if r.IsRelaxed() {
			return errors.New(
				"the relaxed validation requires a verified identity of the repeater")
		}
		if r.Token != "" {
			return errors.New(
				"the token requires a verified identity of the repeater")
		}
	}

	return nil
}
