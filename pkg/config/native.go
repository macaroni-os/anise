/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package config

type NativeOpts struct {
	// Architecture of the rootfs (amd64, 386, arm64, arm, riscv64, ppc,
	// ppc64, ppc64le). If empty it's detected from the binaries.
	Arch string `yaml:"arch,omitempty" json:"arch,omitempty" mapstructure:"arch"`
	// CPU model used by QEMU when the architecture of the
	// rootfs is different from the host.
	Cpu string `yaml:"cpu,omitempty" json:"cpu,omitempty" mapstructure:"cpu"`
	// Disable the bind of /proc, /sys, /dev.
	NoBind bool `yaml:"nobind,omitempty" json:"nobind,omitempty" mapstructure:"nobind"`
	// Additional paths to bind from the host in the format
	// <path> or <source>:<target>.
	Mounts []string `yaml:"mounts,omitempty" json:"mounts,omitempty" mapstructure:"mounts"`
}

func (o *NativeOpts) GetFlags() []string {
	ans := []string{}
	if o.Arch != "" {
		ans = append(ans, "--arch="+o.Arch)
	}
	if o.Cpu != "" {
		ans = append(ans, "--cpu="+o.Cpu)
	}
	if o.NoBind {
		ans = append(ans, "--nobind")
	}
	return ans
}
