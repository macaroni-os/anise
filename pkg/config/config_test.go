/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/

package config_test

import (
	"os"
	"path/filepath"
	"strings"

	config "github.com/macaroni-os/anise/pkg/config"
	fileHelper "github.com/macaroni-os/anise/pkg/helpers/file"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/spf13/viper"
)

var _ = Describe("Config", func() {

	Context("Solver options", func() {

		load := func(data string) *config.AniseConfig {
			v := viper.New()
			v.SetConfigType("yaml")
			Expect(v.ReadConfig(strings.NewReader(data))).To(Succeed())
			cfg := config.NewAniseConfig(v)
			Expect(v.Unmarshal(cfg)).To(Succeed())
			return cfg
		}

		It("Use the default of max_attempts", func() {
			cfg := load("general:\n  debug: false\n")
			Expect(cfg.Solver.MaxAttempts).To(Equal(config.DefaultSolverMaxAttempts))
			Expect(cfg.GetSolverOptions().GetMaxAttempts()).To(Equal(50))
		})

		It("Read max_attempts from the config", func() {
			cfg := load("solver:\n  max_attempts: 200\n")
			Expect(cfg.GetSolverOptions().GetMaxAttempts()).To(Equal(200))
		})

		It("Use the default with values not valid", func() {
			Expect(config.NewAniseConfig(nil).GetSolverOptions().GetMaxAttempts()).To(Equal(50))
			for _, v := range []string{"0", "-1"} {
				cfg := load("solver:\n  max_attempts: " + v + "\n")
				Expect(cfg.GetSolverOptions().GetMaxAttempts()).To(Equal(50))
			}
		})
	})

	Context("Simple temporary directory creation", func() {

		It("Create Temporary directory", func() {
			// PRE: tmpdir_base contains default value.

			tmpDir, err := config.AniseCfg.GetSystem().TempDir("test1")
			Expect(err).ToNot(HaveOccurred())
			Expect(strings.HasPrefix(tmpDir, filepath.Join(os.TempDir(), "tmpanise"))).To(BeTrue())
			Expect(fileHelper.Exists(tmpDir)).To(BeTrue())

			defer os.RemoveAll(tmpDir)
		})

		It("Create Temporary file", func() {
			// PRE: tmpdir_base contains default value.

			tmpFile, err := config.AniseCfg.GetSystem().TempFile("testfile1")
			Expect(err).ToNot(HaveOccurred())
			Expect(strings.HasPrefix(tmpFile.Name(), filepath.Join(os.TempDir(), "tmpanise"))).To(BeTrue())
			Expect(fileHelper.Exists(tmpFile.Name())).To(BeTrue())

			defer os.Remove(tmpFile.Name())
		})

		It("Config1", func() {
			cfg := config.AniseCfg

			cfg.GetLogging().Color = false
			Expect(cfg.GetLogging().Color).To(BeFalse())
		})

	})

})
