/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/

package config

import (
	"fmt"
	"path/filepath"
	"strings"

	pkg "github.com/macaroni-os/anise/pkg/package"
)

type ConfigProtectConfFile struct {
	Filename string

	Name        string   `mapstructure:"name" yaml:"name" json:"name"`
	Directories []string `mapstructure:"dirs" yaml:"dirs" json:"dirs"`

	// Paths (directories or files) to exclude from the config protect.
	// A directory excludes all the files under it, at any level.
	// Like for the Gentoo CONFIG_PROTECT_MASK the excludes are applied to
	// the directories of all config protect files, but they always win, also
	// over a more specific protected path.
	Excludes []string `mapstructure:"excludes" yaml:"excludes,omitempty" json:"excludes,omitempty"`
}

func NewConfigProtectConfFile(filename string) *ConfigProtectConfFile {
	return &ConfigProtectConfFile{
		Filename:    filename,
		Name:        "",
		Directories: []string{},
		Excludes:    []string{},
	}
}

func (c *ConfigProtectConfFile) String() string {
	return fmt.Sprintf("[%s] filename: %s, dirs: %s, excludes: %s",
		c.Name, c.Filename, c.Directories, c.Excludes)
}

type ConfigProtect struct {
	AnnotationDir string
	// Paths excluded by the package annotation config_protect_mask.
	AnnotationMask []string
	MapProtected   map[string]bool
}

func NewConfigProtect(annotationDir string) *ConfigProtect {
	if len(annotationDir) > 0 && annotationDir[0:1] != "/" {
		annotationDir = "/" + annotationDir
	}
	return &ConfigProtect{
		AnnotationDir: annotationDir,
		MapProtected:  make(map[string]bool, 0),
	}
}

// NewConfigProtectFromPackage creates a ConfigProtect with the annotations
// config_protect and config_protect_mask of the package in input (that could
// be nil). The returned object is always valid: the error describes an
// annotation with a wrong format that is been ignored.
func NewConfigProtectFromPackage(p *pkg.DefaultPackage) (*ConfigProtect, error) {
	if p == nil {
		return NewConfigProtect(""), nil
	}

	dir, _ := p.GetAnnotationByKey(string(pkg.ConfigProtectAnnnotation)).(string)
	ans := NewConfigProtect(dir)

	switch mask := p.GetAnnotationByKey(string(pkg.ConfigProtectMaskAnnotation)).(type) {
	case nil:
	case []string:
		ans.AnnotationMask = mask
	case []interface{}:
		paths := make([]string, 0, len(mask))
		for _, v := range mask {
			path, ok := v.(string)
			if !ok {
				return ans, fmt.Errorf("invalid value %v on annotation %s",
					v, pkg.ConfigProtectMaskAnnotation)
			}
			paths = append(paths, path)
		}
		ans.AnnotationMask = paths
	default:
		return ans, fmt.Errorf("annotation %s is not a list of paths",
			pkg.ConfigProtectMaskAnnotation)
	}

	return ans, nil
}

func (c *ConfigProtect) AddAnnotationDir(d string) {
	c.AnnotationDir = d
}

func (c *ConfigProtect) GetAnnotationDir() string {
	return c.AnnotationDir
}

func (c *ConfigProtect) Map(files []string) {
	if AniseCfg.ConfigProtectSkip {
		return
	}

	for _, file := range files {

		if file[0:1] != "/" {
			file = "/" + file
		}

		if c.isProtected(file) {
			c.MapProtected[file] = true
		}
	}

}

// isProtected checks if the file (with the initial slash) must be protected.
// The excludes (the config_protect_mask annotation of the package and the
// excludes of the config protect files) always win over the protected paths.
func (c *ConfigProtect) isProtected(file string) bool {
	if isMasked(file, c.AnnotationMask) {
		return false
	}

	protected := c.AnnotationDir != "" &&
		strings.HasPrefix(file, filepath.Clean(c.AnnotationDir))

	for _, conf := range AniseCfg.GetConfigProtectConfFiles() {
		if isMasked(file, conf.Excludes) {
			return false
		}
		for _, dir := range conf.Directories {
			if strings.HasPrefix(file, filepath.Clean(dir)) {
				protected = true
				break
			}
		}
	}

	return protected
}

// isMasked returns true if one of the paths is the file itself or one of its
// parent directories. The match is on the whole path elements: /etc/foo must
// not unprotect /etc/foo.conf.
func isMasked(file string, paths []string) bool {
	for _, path := range paths {
		if path == "" {
			continue
		}
		path = filepath.Join("/", path)
		if path == "/" || file == path || strings.HasPrefix(file, path+"/") {
			return true
		}
	}
	return false
}

func (c *ConfigProtect) Protected(file string) bool {
	if file[0:1] != "/" {
		file = "/" + file
	}
	_, ans := c.MapProtected[file]
	return ans
}

func (c *ConfigProtect) GetProtectFiles(withSlash bool) []string {
	ans := []string{}

	for key, _ := range c.MapProtected {
		if withSlash {
			ans = append(ans, key)
		} else {
			ans = append(ans, key[1:])
		}
	}
	return ans
}
