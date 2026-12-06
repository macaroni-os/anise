/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package util

import (
	"fmt"
	"os"

	"charm.land/lipgloss/v2"
	"charm.land/lipgloss/v2/table"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/term"
)

// PackageRow is a row of the packages table.
type PackageRow struct {
	Category   string
	Name       string
	Version    string
	Repository string
}

var (
	tableBorderStyle  = lipgloss.NewStyle().Foreground(lipgloss.BrightBlack)
	tableHeaderStyle  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.BrightMagenta).Padding(0, 1)
	tableCellStyle    = lipgloss.NewStyle().Padding(0, 1)
	tableVersionStyle = tableCellStyle.Foreground(lipgloss.Green)
	tableRepoStyle    = tableCellStyle.Foreground(lipgloss.Blue)
	tablePackageStyle = tableCellStyle.Bold(true).Foreground(lipgloss.Yellow)
	tableFooterStyle  = lipgloss.NewStyle().Bold(true)
)

// RenderPackagesTable returns the table of the packages. If width is
// greater than 0 the table is reduced to the width if larger.
func RenderPackagesTable(rows []PackageRow, width int) string {
	t := table.New().
		Border(lipgloss.RoundedBorder()).
		BorderStyle(tableBorderStyle).
		Headers("Package", "Version", "Repository").
		StyleFunc(func(row, col int) lipgloss.Style {
			if row == table.HeaderRow {
				return tableHeaderStyle
			}
			switch col {
			case 0:
				return tablePackageStyle
			case 1:
				return tableVersionStyle
			case 2:
				return tableRepoStyle
			default:
				return tableCellStyle
			}
		})

	for _, r := range rows {
		t.Row(
			r.Category+"/"+r.Name,
			r.Version,
			r.Repository,
		)
	}

	ans := t.Render()
	if width > 0 && lipgloss.Width(ans) > width {
		ans = t.Width(width).Render()
	}

	footer := fmt.Sprintf("%d packages", len(rows))
	if len(rows) == 1 {
		footer = "1 package"
	}

	return ans + "\n" + tableFooterStyle.Render(footer)
}

// PrintPackagesTable prints the table of the packages to stdout. The
// colors are removed if disabled, if the stdout isn't a terminal or
// with the NO_COLOR environment variable.
func PrintPackagesTable(rows []PackageRow, color bool) {
	width := 0
	if w, _, err := term.GetSize(os.Stdout.Fd()); err == nil {
		width = w
	}

	writer := colorprofile.NewWriter(os.Stdout, os.Environ())
	if !color {
		writer.Profile = colorprofile.NoTTY
	}

	fmt.Fprintln(writer, RenderPackagesTable(rows, width))
}
