/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package config

import "fmt"

type BuildahOpts struct {
	// Isolation type: oci, rootless, chroot.
	// If empty the default of buildah is used.
	Isolation string `yaml:"isolation,omitempty" json:"isolation,omitempty" mapstructure:"isolation"`
	// Additional options for the command buildah run.
	Args []string `yaml:"args,omitempty" json:"args,omitempty" mapstructure:"args"`
}

func (o *BuildahOpts) GetFlags(binds, env []string) []string {
	ans := []string{
		// Same behaviour of the other backends.
		"--network=host",
	}

	if o.Isolation != "" {
		ans = append(ans, "--isolation="+o.Isolation)
	}

	for _, v := range binds {
		ans = append(ans, fmt.Sprintf("--volume=%s", v))
	}

	for _, e := range env {
		ans = append(ans, fmt.Sprintf("--env=%s", e))
	}

	return append(ans, o.Args...)
}
