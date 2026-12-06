/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package logger

import (
	"testing"

	. "github.com/macaroni-os/anise/pkg/config"
)

func TestSetPrinter(t *testing.T) {
	AniseCfg.GetLogging().Level = "info"
	AniseCfg.GetLogging().Color = false
	AniseCfg.GetLogging().EnableEmoji = false

	lines := []string{}
	SetPrinter(func(msg string) {
		lines = append(lines, msg)
	})
	defer SetPrinter(nil)

	Info("message", 1)
	Error("failure")
	// Filtered by the level.
	Debug("hidden")

	if len(lines) != 2 {
		t.Fatalf("expected 2 lines, got %d: %q", len(lines), lines)
	}
	if lines[0] != "message 1" || lines[1] != "failure" {
		t.Errorf("unexpected lines %q", lines)
	}

	// After the restore the printer isn't used.
	SetPrinter(nil)
	Info("stdout")
	if len(lines) != 2 {
		t.Errorf("unexpected line after restore: %q", lines)
	}
}
