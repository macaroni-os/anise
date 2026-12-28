/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/

package config_test

import (
	config "github.com/macaroni-os/anise/pkg/config"
	pkg "github.com/macaroni-os/anise/pkg/package"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Config", func() {

	Context("Test config protect", func() {

		It("Protect1", func() {

			files := []string{
				"etc/foo/my.conf",
				"usr/bin/foo",
				"usr/share/doc/foo.md",
			}

			cp := config.NewConfigProtect("/etc")
			cp.Map(files)

			Expect(cp.Protected("etc/foo/my.conf")).To(BeTrue())
			Expect(cp.Protected("/etc/foo/my.conf")).To(BeTrue())
			Expect(cp.Protected("usr/bin/foo")).To(BeFalse())
			Expect(cp.Protected("/usr/bin/foo")).To(BeFalse())
			Expect(cp.Protected("/usr/share/doc/foo.md")).To(BeFalse())

			Expect(cp.GetProtectFiles(false)).To(Equal(
				[]string{
					"etc/foo/my.conf",
				},
			))

			Expect(cp.GetProtectFiles(true)).To(Equal(
				[]string{
					"/etc/foo/my.conf",
				},
			))
		})

		It("Protect2", func() {

			files := []string{
				"etc/foo/my.conf",
				"usr/bin/foo",
				"usr/share/doc/foo.md",
			}

			cp := config.NewConfigProtect("")
			cp.Map(files)

			Expect(cp.Protected("etc/foo/my.conf")).To(BeFalse())
			Expect(cp.Protected("/etc/foo/my.conf")).To(BeFalse())
			Expect(cp.Protected("usr/bin/foo")).To(BeFalse())
			Expect(cp.Protected("/usr/bin/foo")).To(BeFalse())
			Expect(cp.Protected("/usr/share/doc/foo.md")).To(BeFalse())

			Expect(cp.GetProtectFiles(false)).To(Equal(
				[]string{},
			))

			Expect(cp.GetProtectFiles(true)).To(Equal(
				[]string{},
			))
		})

		It("Protect3: Annotation dir without initial slash", func() {

			files := []string{
				"etc/foo/my.conf",
				"usr/bin/foo",
				"usr/share/doc/foo.md",
			}

			cp := config.NewConfigProtect("etc")
			cp.Map(files)

			Expect(cp.Protected("etc/foo/my.conf")).To(BeTrue())
			Expect(cp.Protected("/etc/foo/my.conf")).To(BeTrue())
			Expect(cp.Protected("usr/bin/foo")).To(BeFalse())
			Expect(cp.Protected("/usr/bin/foo")).To(BeFalse())
			Expect(cp.Protected("/usr/share/doc/foo.md")).To(BeFalse())

			Expect(cp.GetProtectFiles(false)).To(Equal(
				[]string{
					"etc/foo/my.conf",
				},
			))

			Expect(cp.GetProtectFiles(true)).To(Equal(
				[]string{
					"/etc/foo/my.conf",
				},
			))
		})

	})

	Context("Test config protect mask", func() {

		var origConfs []config.ConfigProtectConfFile
		var origSkip bool

		BeforeEach(func() {
			origConfs = config.AniseCfg.ConfigProtectConfFiles
			origSkip = config.AniseCfg.ConfigProtectSkip
			config.AniseCfg.ConfigProtectConfFiles = nil
			config.AniseCfg.ConfigProtectSkip = false
		})

		AfterEach(func() {
			config.AniseCfg.ConfigProtectConfFiles = origConfs
			config.AniseCfg.ConfigProtectSkip = origSkip
		})

		addConf := func(dirs, excludes []string) {
			config.AniseCfg.AddConfigProtectConfFile(&config.ConfigProtectConfFile{
				Name:        "test",
				Directories: dirs,
				Excludes:    excludes,
			})
		}

		// Decode the package from YAML and pass through JSON as done
		// for the packages stored on the database.
		protect := func(annotations string, files ...string) []string {
			p, err := pkg.DefaultPackageFromYaml([]byte(
				"name: a\ncategory: test\nversion: \"1.0\"\n" + annotations))
			Expect(err).ToNot(HaveOccurred())
			data, err := p.JSON()
			Expect(err).ToNot(HaveOccurred())
			p2, err := pkg.DefaultPackageFromYaml(data)
			Expect(err).ToNot(HaveOccurred())

			cp, err := config.NewConfigProtectFromPackage(&p2)
			Expect(err).ToNot(HaveOccurred())
			cp.Map(files)
			return cp.GetProtectFiles(false)
		}

		It("Global excludes on directories and files", func() {
			addConf([]string{"/etc/"}, nil)
			// The excludes are applied to the dirs of the other files too.
			addConf(nil, []string{"/etc/env.d/", "etc/gconf", "/etc/a.conf"})

			Expect(protect("",
				"etc/env.d/50foo", "etc/env.d.conf", "etc/gconf/x/y",
				"etc/a.conf", "etc/a.conf.d/b", "etc/b.conf", "usr/bin/foo",
			)).To(ConsistOf("etc/env.d.conf", "etc/a.conf.d/b", "etc/b.conf"))
		})

		It("The excludes win over a more specific protected path", func() {
			addConf([]string{"/etc", "/etc/env.d/local"}, []string{"/etc/env.d"})

			Expect(protect("",
				"etc/env.d/50foo", "etc/env.d/local/a", "etc/b.conf",
			)).To(ConsistOf("etc/b.conf"))
		})

		It("The mask wins with equal paths", func() {
			addConf([]string{"/etc/foo"}, []string{"/etc/foo/"})
			Expect(protect("", "etc/foo/a")).To(BeEmpty())
		})

		It("The package mask has precedence over the global config", func() {
			addConf([]string{"/etc", "/etc/foo/bar"}, nil)

			Expect(protect(
				"annotations:\n  config_protect_mask:\n  - /etc/foo\n  - etc/x.conf\n",
				"etc/foo/a", "etc/foo/bar/b", "etc/x.conf", "etc/b.conf",
			)).To(ConsistOf("etc/b.conf"))
		})

		It("A masked directory excludes all the files under it", func() {
			addConf([]string{"/etc"}, []string{"/etc/global"})

			for _, dir := range []string{"/etc/foo", "/etc/foo/", "etc/foo"} {
				Expect(protect(
					"annotations:\n  config_protect_mask:\n  - "+dir+"\n",
					"etc/foo/a", "etc/foo/b/c", "etc/foo/b/c/d/e.conf",
					"etc/global/a", "etc/global/b/c/d",
					"etc/foobar/a", "etc/foo.conf",
				)).To(ConsistOf("etc/foobar/a", "etc/foo.conf"))
			}
		})

		It("The package mask is applied to the package config_protect", func() {
			Expect(protect(
				"annotations:\n  config_protect: /opt/etc\n  config_protect_mask:\n  - /opt/etc/env.d\n",
				"opt/etc/env.d/a", "opt/etc/conf",
			)).To(ConsistOf("opt/etc/conf"))

			Expect(protect(
				"annotations:\n  config_protect: /opt/etc/a\n  config_protect_mask:\n  - /opt/etc\n",
				"opt/etc/a/conf", "opt/etc/b",
			)).To(BeEmpty())
		})

		It("The global excludes are applied to the package config_protect", func() {
			addConf([]string{"/etc"}, []string{"/opt/etc/env.d"})

			Expect(protect(
				"annotations:\n  config_protect: /opt/etc\n",
				"opt/etc/env.d/a", "opt/etc/conf",
			)).To(ConsistOf("opt/etc/conf"))
		})

		It("Ignores an annotation with a wrong format", func() {
			addConf([]string{"/etc"}, nil)

			for _, v := range []interface{}{
				"/etc",
				[]interface{}{"/etc", 1},
			} {
				p := &pkg.DefaultPackage{Name: "a", Category: "test", Version: "1.0"}
				p.AddAnnotation("config_protect_mask", v)

				cp, err := config.NewConfigProtectFromPackage(p)
				Expect(err).To(HaveOccurred())
				cp.Map([]string{"etc/a.conf"})
				Expect(cp.Protected("etc/a.conf")).To(BeTrue())
			}
		})

		It("Accepts a nil package", func() {
			addConf([]string{"/etc"}, nil)
			cp, err := config.NewConfigProtectFromPackage(nil)
			Expect(err).ToNot(HaveOccurred())
			cp.Map([]string{"etc/a.conf"})
			Expect(cp.Protected("etc/a.conf")).To(BeTrue())
		})
	})

})
