/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package progress

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestHumanBytes(t *testing.T) {
	for _, test := range []struct {
		n        int64
		expected string
	}{
		{0, "0 B"},
		{1023, "1023 B"},
		{1024, "1.0 KiB"},
		{1536, "1.5 KiB"},
		{5 * 1024 * 1024, "5.0 MiB"},
		{3 * 1024 * 1024 * 1024, "3.0 GiB"},
	} {
		if got := humanBytes(test.n); got != test.expected {
			t.Errorf("humanBytes(%d): expected %s, got %s", test.n, test.expected, got)
		}
	}
}

func TestCompact(t *testing.T) {
	for _, test := range []struct {
		msg      string
		expected string
	}{
		{"[  1 of  10] app/a::repo         - 1.0      ", "[  1 of  10] app/a::repo - 1.0"},
		{"app/a::repo     - 1.0", "app/a::repo - 1.0"},
		{"", ""},
	} {
		if got := compact(test.msg); got != test.expected {
			t.Errorf("compact(%q): expected %q, got %q", test.msg, test.expected, got)
		}
	}
}

func viewLines(m *model) []string {
	v := m.View().Content
	if v == "" {
		return []string{}
	}
	return strings.Split(ansi.Strip(v), "\n")
}

func TestModelBars(t *testing.T) {
	m := newModel()
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})

	if len(viewLines(m)) != 0 {
		t.Fatal("expected empty view without bars")
	}

	m.Update(addBarMsg{id: 2, msg: "pkg-b", total: 2048})
	m.Update(addBarMsg{id: 1, msg: "pkg-a", total: 1024})
	m.Update(addBarMsg{id: 3, msg: "pkg-c", total: -1})
	m.Update(updateBarMsg{id: 1, written: 512})
	m.Update(updateBarMsg{id: 3, written: 3000})
	// An update of a removed/unknown bar is ignored.
	m.Update(updateBarMsg{id: 9, written: 10})

	lines := viewLines(m)
	if len(lines) != 3 {
		t.Fatalf("expected 3 bars, got %d: %q", len(lines), lines)
	}
	// The bars are sorted by id.
	for i, name := range []string{"pkg-a", "pkg-b", "pkg-c"} {
		if !strings.Contains(lines[i], name) {
			t.Errorf("line %d: expected %s, got %q", i, name, lines[i])
		}
	}
	if !strings.Contains(lines[0], "50%") || !strings.Contains(lines[0], "512 B/1.0 KiB") {
		t.Errorf("unexpected bar %q", lines[0])
	}
	if !strings.Contains(lines[1], "0%") {
		t.Errorf("unexpected bar %q", lines[1])
	}
	// Without size only the bytes are shown.
	if strings.Contains(lines[2], "%") || !strings.HasSuffix(lines[2], "2.9 KiB") {
		t.Errorf("unexpected bar without size %q", lines[2])
	}
	for _, l := range lines {
		if w := lipgloss.Width(l); w > 100 {
			t.Errorf("line larger than the terminal (%d): %q", w, l)
		}
	}

	m.Update(removeBarMsg{id: 1})
	m.Update(removeBarMsg{id: 2})
	m.Update(removeBarMsg{id: 3})
	if len(viewLines(m)) != 0 {
		t.Error("expected empty view after remove of all bars")
	}
}

func TestModelNarrowTerminal(t *testing.T) {
	m := newModel()
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 30})
	m.Update(addBarMsg{id: 1,
		msg:   "[  1 of 100] dev-perl/A-Very-Long-Package-Name::macaroni-terragon-dev - 1.0.0",
		total: 1024})

	lines := viewLines(m)
	if len(lines) != 1 {
		t.Fatalf("expected 1 bar, got %d", len(lines))
	}
	if w := lipgloss.Width(lines[0]); w > 60 {
		t.Errorf("line larger than the terminal (%d): %q", w, lines[0])
	}
	if !strings.Contains(lines[0], "0 B/1.0 KiB") {
		t.Errorf("expected the size in the bar %q", lines[0])
	}
	if !strings.Contains(lines[0], "…") {
		t.Errorf("expected the label truncated %q", lines[0])
	}
	if !strings.Contains(lines[0], "0%") {
		t.Errorf("expected the percentage in the bar %q", lines[0])
	}
}
