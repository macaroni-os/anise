/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package util

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	cfg "github.com/macaroni-os/anise/pkg/config"
	. "github.com/macaroni-os/anise/pkg/logger"
	installer "github.com/macaroni-os/anise/pkg/v2/installer"
	solver "github.com/macaroni-os/anise/pkg/v2/solver"

	"github.com/spf13/cobra"
)

func TestReportWriter(t *testing.T) {
	report := &installer.Report{
		Operations: []*installer.OperationResult{
			{Action: solver.AddPackage, Category: "test", Name: "a", Version: "1", Done: true},
		},
		Reasons: []*solver.SolverReason{},
	}

	for format, expected := range map[string]string{
		"json": `{"operations":[{"action":"N","category":"test","name":"a",` +
			`"version":"1","done":true}],"reasons":[]}` + "\n",
		"yaml": "operations:\n    - action: \"N\"\n      category: test\n      name: a\n" +
			"      version: \"1\"\n      done: true\nreasons: []\n\n",
		"terminal": "",
	} {
		t.Run(format, func(t *testing.T) {
			out, err := os.Create(filepath.Join(t.TempDir(), "out"))
			if err != nil {
				t.Fatal(err)
			}
			defer out.Close()

			config := cfg.NewAniseConfig(nil)
			config.Viper.Set("yes", true)
			cmd := &cobra.Command{}
			AddReportFlags(cmd)
			cmd.Flags().Set("output", format)

			stdout, level := os.Stdout, cfg.AniseCfg.GetLogging().Level
			defer func() {
				os.Stdout = stdout
				cfg.AniseCfg.GetLogging().SetLogLevel(level)
			}()
			os.Stdout = out
			w := NewReportWriter(cmd, config)
			if w.Enabled() {
				// Messages and finalizers must not be mixed with the report.
				Error("error message")
				fmt.Println("finalizer output")
			}
			w.Write(report)

			data, err := os.ReadFile(out.Name())
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != expected {
				t.Errorf("expected %q, got %q", expected, data)
			}
		})
	}
}
