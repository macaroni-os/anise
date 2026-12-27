/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package util

import (
	"encoding/json"
	"fmt"
	"os"

	cfg "github.com/macaroni-os/anise/pkg/config"
	. "github.com/macaroni-os/anise/pkg/logger"
	installer "github.com/macaroni-os/anise/pkg/v2/installer"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// ReportWriter prints the report of the operations in json or yaml.
type ReportWriter struct {
	format string
	stdout *os.File
}

func AddReportFlags(cmd *cobra.Command) {
	cmd.Flags().StringP("output", "o", "terminal",
		"Output format ( Defaults: terminal, available: json,yaml )")
}

// NewReportWriter creates the writer from the flags of the command.
// If the report is enabled only the errors are logged. The errors and the
// output of the finalizers go to stderr to have on stdout only the report.
func NewReportWriter(cmd *cobra.Command, config *cfg.AniseConfig) *ReportWriter {
	out, _ := cmd.Flags().GetString("output")
	ans := &ReportWriter{format: out, stdout: os.Stdout}
	if ans.Enabled() {
		os.Stdout = os.Stderr
		pretend, _ := cmd.Flags().GetBool("pretend")
		if !pretend && !config.Viper.GetBool("yes") {
			// The question isn't visible with the log level error.
			Fatal("The json and yaml output require --yes or --pretend.")
		}
		config.GetLogging().SetLogLevel("error")
	}
	return ans
}

func (w *ReportWriter) Enabled() bool {
	return w.format == "json" || w.format == "yaml"
}

// Write prints the report if it's enabled. If there is an error
// it's already in the report and the process ends.
func (w *ReportWriter) Write(report *installer.Report) {
	var data []byte
	var err error

	switch w.format {
	case "json":
		data, err = json.Marshal(report)
	case "yaml":
		data, err = yaml.Marshal(report)
	default:
		return
	}
	if err != nil {
		Fatal("Error on marshal report", err.Error())
	}
	fmt.Fprintln(w.stdout, string(data))
	if report.Error != "" {
		os.Exit(1)
	}
}
