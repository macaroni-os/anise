/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package util

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestRenderPackagesTable(t *testing.T) {
	rows := []PackageRow{
		{"app-admin", "anise", "0.47.2", "macaroni-terragon"},
		{"dev-lang", "a-package-with-a-long-name", "1.2.3+4", "macaroni-terragon-dev"},
	}

	out := ansi.Strip(RenderPackagesTable(rows, 0))
	lines := strings.Split(out, "\n")

	for _, s := range []string{"Package", "Version", "Repository",
		"app-admin/anise", "0.47.2", "dev-lang/a-package-with-a-long-name",
		"macaroni-terragon-dev"} {
		if !strings.Contains(out, s) {
			t.Errorf("expected %q in the table:\n%s", s, out)
		}
	}
	if !strings.HasPrefix(lines[0], "╭") {
		t.Errorf("expected rounded border, got %q", lines[0])
	}
	if lines[len(lines)-1] != "2 packages" {
		t.Errorf("unexpected footer %q", lines[len(lines)-1])
	}

	// The table is reduced to the width of the terminal.
	out = RenderPackagesTable(rows, 50)
	for _, l := range strings.Split(out, "\n") {
		if w := lipgloss.Width(l); w > 50 {
			t.Errorf("line larger than 50 (%d): %q", w, ansi.Strip(l))
		}
	}

	out = ansi.Strip(RenderPackagesTable(rows[:1], 0))
	if !strings.HasSuffix(out, "\n1 package") {
		t.Errorf("unexpected footer for one package:\n%s", out)
	}
}
