/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package progress

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	. "github.com/macaroni-os/anise/pkg/logger"

	"charm.land/bubbles/v2/progress"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
)

const (
	// Minimum interval between two updates of a bar.
	updateInterval = 100 * time.Millisecond

	defaultWidth = 80
	minBarWidth  = 25
	maxBarWidth  = 40
)

var (
	current     *Downloads = nil
	currentLock sync.RWMutex
)

// Current returns the downloads UI active or nil.
func Current() *Downloads {
	currentLock.RLock()
	defer currentLock.RUnlock()
	return current
}

// Downloads shows a progress bar for every active download. The bars
// are rendered only if the stdout is a terminal. While the UI is active
// the messages of the logger are printed above the bars.
type Downloads struct {
	program *tea.Program
	done    chan error

	mutex  sync.Mutex
	nextId int
}

// NewDownloads creates the downloads UI. It returns nil if the stdout
// is not a terminal.
func NewDownloads(color bool) *Downloads {
	if !term.IsTerminal(os.Stdout.Fd()) {
		return nil
	}

	opts := []tea.ProgramOption{
		// The input isn't needed and stdin must remain available.
		tea.WithInput(nil),
	}
	if !color {
		opts = append(opts, tea.WithColorProfile(colorprofile.Ascii))
	}

	return &Downloads{
		program: tea.NewProgram(newModel(), opts...),
		done:    make(chan error, 1),
	}
}

// Start starts the UI and redirects the messages of the logger
// to the UI.
func (d *Downloads) Start() {
	if d == nil {
		return
	}

	// The printer is set before starting the program because the
	// messages are queued until the program is ready.
	SetPrinter(func(msg string) {
		d.program.Println(msg)
	})

	currentLock.Lock()
	current = d
	currentLock.Unlock()

	go func() {
		_, err := d.program.Run()
		// Restore the stdout as soon as the program ends.
		SetPrinter(nil)
		if errors.Is(err, tea.ErrInterrupted) {
			// POST: the user pressed CTRL-C. The terminal is restored.
			Error("Interrupted by user.")
			os.Exit(130)
		}
		d.done <- err
	}()
}

// Stop stops the UI and restores the stdout for the logger.
func (d *Downloads) Stop() {
	if d == nil {
		return
	}

	currentLock.Lock()
	current = nil
	currentLock.Unlock()

	d.program.Quit()
	if err := <-d.done; err != nil {
		Warning(fmt.Sprintf("Error on downloads progress UI: %s", err.Error()))
	}
}

// NewBar adds a bar for a download of total bytes. If total is unknown
// (< 0) the bar shows only the bytes received.
func (d *Downloads) NewBar(msg string, total int64) *Bar {
	d.mutex.Lock()
	d.nextId++
	id := d.nextId
	d.mutex.Unlock()

	d.program.Send(addBarMsg{id: id, msg: msg, total: total})

	return &Bar{downloads: d, id: id}
}

// Bar is the writer of a download that updates the bar.
type Bar struct {
	downloads *Downloads
	id        int

	written  int64
	notified int64
	last     time.Time
}

func (b *Bar) Write(p []byte) (int, error) {
	b.written += int64(len(p))
	// Reduce the messages sent to the UI.
	if time.Since(b.last) >= updateInterval {
		b.notify()
	}
	return len(p), nil
}

func (b *Bar) notify() {
	if b.notified == b.written {
		return
	}
	b.downloads.program.Send(updateBarMsg{id: b.id, written: b.written})
	b.notified = b.written
	b.last = time.Now()
}

// Finish removes the bar.
func (b *Bar) Finish() {
	b.downloads.program.Send(removeBarMsg{id: b.id})
}

// Messages of the model.
type addBarMsg struct {
	id    int
	msg   string
	total int64
}

type updateBarMsg struct {
	id      int
	written int64
}

type removeBarMsg struct {
	id int
}

type bar struct {
	msg     string
	total   int64
	written int64
}

type model struct {
	bars     map[int]*bar
	progress progress.Model
	width    int
}

func newModel() *model {
	return &model{
		bars:     make(map[int]*bar, 0),
		progress: progress.New(progress.WithDefaultBlend()),
		width:    defaultWidth,
	}
}

func (m *model) Init() tea.Cmd { return nil }

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
	case addBarMsg:
		m.bars[msg.id] = &bar{msg: msg.msg, total: msg.total}
	case updateBarMsg:
		if b, ok := m.bars[msg.id]; ok {
			b.written = msg.written
		}
	case removeBarMsg:
		delete(m.bars, msg.id)
	}
	return m, nil
}

func (m *model) View() tea.View {
	if len(m.bars) == 0 {
		return tea.NewView("")
	}

	ids := []int{}
	for id := range m.bars {
		ids = append(ids, id)
	}
	sort.Ints(ids)

	lines := []string{}
	for _, id := range ids {
		lines = append(lines, m.renderBar(m.bars[id]))
	}

	return tea.NewView(strings.Join(lines, "\n"))
}

func (m *model) renderBar(b *bar) string {
	label := Emojize(fmt.Sprintf(":package:%s ", compact(b.msg)))

	if b.total <= 0 {
		return truncate(label, m.width-12) + humanBytes(b.written)
	}

	size := fmt.Sprintf(" %s/%s", humanBytes(b.written), humanBytes(b.total))
	// Space available for the label and the bar.
	available := m.width - lipgloss.Width(size) - 1

	width := available - lipgloss.Width(label)
	if width > maxBarWidth {
		width = maxBarWidth
	}
	if width < minBarWidth {
		// Not enough space: the label is truncated.
		width = minBarWidth
		label = truncate(label, available-width)
	}

	p := m.progress
	p.SetWidth(width)

	return label + p.ViewAs(float64(b.written)/float64(b.total)) + size
}

// compact removes the spaces used to align the columns of the message
// after the counter (for example "[  1 of  10]") to show more
// information near the bar.
func compact(msg string) string {
	prefix := ""
	if idx := strings.Index(msg, "] "); idx >= 0 {
		prefix = msg[:idx+2]
		msg = msg[idx+2:]
	}
	return prefix + strings.Join(strings.Fields(msg), " ")
}

// truncate truncates the string (with ANSI sequences) to w cells.
func truncate(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= w {
		return s
	}
	return ansi.Truncate(s, w-1, "…") + " "
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
