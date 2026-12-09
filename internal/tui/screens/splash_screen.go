package screens

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// splashTickMsg is sent when the splash screen timer completes.
type splashTickMsg struct{}

// VPSState is the VPS line of the loading checklist.
type VPSState int

const (
	// VPSPending means no bridge answer yet.
	VPSPending VPSState = iota
	// VPSOnline means the bridge reports the VPS link up.
	VPSOnline
	// VPSOffline means the bridge is unreachable or reports the VPS down.
	VPSOffline
)

// ReaderState is the state of one configured reader on the loading screen.
type ReaderState int

const (
	// ReaderPending means no bridge answer yet.
	ReaderPending ReaderState = iota
	// ReaderConnected means the bridge reports it connected.
	ReaderConnected
	// ReaderReconnecting means the bridge knows it but it is not connected.
	ReaderReconnecting
	// ReaderDisabled means it is disabled in the config.
	ReaderDisabled
	// ReaderOffline means no bridge data for it.
	ReaderOffline
)

// SplashReader is one reader line source.
type SplashReader struct {
	ID    string
	State ReaderState
}

// SplashData is everything the loading screen shows; the app fills it from
// the config and the bridge client.
type SplashData struct {
	// Brand is the pre-rendered header brand ("AMG │ TAGTRACE · GATEWAY").
	Brand        string
	Version      string
	GatewayID    string
	ConfigPath   string
	ConfigLoaded bool
	// Checked is true once the first bridge poll answered (ok or failed).
	Checked bool
	VPS     VPSState
	Readers []SplashReader
}

// SplashScreenModel represents the loading screen (C · Pantalla de carga).
type SplashScreenModel struct {
	width  int
	height int

	data  SplashData
	theme Theme

	timerComplete bool
	shouldAdvance bool
}

// NewSplashScreen creates a new splash screen.
func NewSplashScreen() SplashScreenModel {
	return SplashScreenModel{theme: NoxTheme()}
}

// Init starts the 2 s auto-advance timer.
func (m SplashScreenModel) Init() tea.Cmd {
	return tea.Tick(2*time.Second, func(time.Time) tea.Msg {
		return splashTickMsg{}
	})
}

// Update handles messages.
func (m SplashScreenModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case splashTickMsg:
		m.timerComplete = true
		m.shouldAdvance = true
	case tea.KeyMsg:
		switch msg.Type {
		case tea.KeyEnter, tea.KeyEsc:
			m.shouldAdvance = true
		}
	}
	return m, nil
}

// splashBoxWidth is the fixed box width; it shrinks only on narrow terminals.
const splashBoxWidth = 64

// View renders exactly width×height opaque cells.
func (m SplashScreenModel) View() string {
	t := m.theme
	w := min(splashBoxWidth, max(20, m.width-4))
	inner := w - 4
	ring := t.Base.Foreground(ColorRing)

	center := func(s string) string {
		gap := max(0, inner-ansi.StringWidth(s))
		return t.Base.Render(strings.Repeat(" ", gap/2)) + s
	}

	var lines []string
	logoPad := t.Base.Render(strings.Repeat(" ", max(0, (inner-splashLogoWidth)/2)))
	for _, l := range strings.Split(splashLogo, "\n") {
		lines = append(lines, logoPad+ring.Render(l))
	}
	lines = append(lines, "", center(t.Dim.Render(Truncate(m.data.GatewayID, inner))), "")
	lines = append(lines, m.checklist(inner)...)

	box := Box(t, "", t.Base, ColorRing, lines, w)
	box[0] = m.topBorder(w)

	footer := m.footer()
	content := strings.Join(box, "\n") + "\n" + lipgloss.PlaceHorizontal(w, lipgloss.Center, footer,
		lipgloss.WithWhitespaceBackground(ColorBgPrimary))
	placed := lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, content,
		lipgloss.WithWhitespaceBackground(ColorBgPrimary))
	return Frame(t, placed, m.width, m.height)
}

func (m SplashScreenModel) topBorder(w int) string {
	t := m.theme
	ring := t.Base.Foreground(ColorRing)
	v := m.data.Version
	if v != "" && !strings.HasPrefix(v, "v") {
		v = "v" + v
	}
	right := t.Dim.Render(v)
	left := m.data.Brand
	if max(0, w-8-ansi.StringWidth(right)-ansi.StringWidth(left)) < 1 {
		left = Truncate(left, max(1, w-9-ansi.StringWidth(right)))
	}
	fill := max(1, w-8-ansi.StringWidth(left)-ansi.StringWidth(right))
	return ring.Render("╭─ ") + left + ring.Render(" "+strings.Repeat("─", fill)+" ") + right + ring.Render(" ─╮")
}

// checkRow renders "<label padded> <glyph> <value>" so glyph+word read together.
func (m SplashScreenModel) checkRow(glyph string, style lipgloss.Style, label, value string, valueStyle lipgloss.Style, inner int) string {
	t := m.theme
	const labelW = 16
	row := t.Text.Render(fmt.Sprintf("%-*s", labelW, Truncate(label, labelW-1))) + style.Render(glyph) + t.Base.Render(" ")
	used := labelW + ansi.StringWidth(glyph) + 1
	return row + valueStyle.Render(Truncate(value, max(1, inner-used)))
}

func (m SplashScreenModel) checklist(inner int) []string {
	t := m.theme
	d := m.data
	var rows []string

	if d.ConfigLoaded {
		rows = append(rows, m.checkRow("✓", t.Success, "Configuración", truncateLeft(d.ConfigPath, inner-18), t.Dim, inner))
	} else {
		rows = append(rows, m.checkRow("✕", t.Warning, "Configuración", "sin archivo · usando entorno", t.Warning, inner))
	}

	switch d.VPS {
	case VPSOnline:
		rows = append(rows, m.checkRow("●", t.Success, "VPS", "en línea", t.Success, inner))
	case VPSOffline:
		rows = append(rows, m.checkRow("✕", t.Error, "VPS", "sin conexión", t.Error, inner))
	default:
		rows = append(rows, m.checkRow("…", t.Dim, "VPS", "conectando…", t.Dim, inner))
	}

	switch len(d.Readers) {
	case 0:
		rows = append(rows, m.checkRow("○", t.Dim, "Lector", "sin lectores configurados", t.Dim, inner))
	case 1:
		r := d.Readers[0]
		glyph, word, style := readerLabel(t, r.State)
		rows = append(rows, m.checkRow(glyph, style, "Lector "+r.ID, word, style, inner))
	default:
		rows = append(rows, m.readersSummary(inner))
	}
	return rows
}

func (m SplashScreenModel) readersSummary(inner int) string {
	t := m.theme
	connected, pending := 0, 0
	for _, r := range m.data.Readers {
		switch r.State {
		case ReaderConnected:
			connected++
		case ReaderPending:
			pending++
		}
	}
	total := len(m.data.Readers)
	if pending == total {
		return m.checkRow("…", t.Dim, "Lectores", "conectando…", t.Dim, inner)
	}
	value := fmt.Sprintf("%d conectados de %d", connected, total)
	switch {
	case connected == total:
		return m.checkRow("●", t.Success, "Lectores", value, t.Success, inner)
	case connected == 0:
		return m.checkRow("✕", t.Error, "Lectores", value, t.Error, inner)
	default:
		return m.checkRow("◐", t.Warning, "Lectores", value, t.Warning, inner)
	}
}

func readerLabel(t Theme, s ReaderState) (string, string, lipgloss.Style) {
	switch s {
	case ReaderConnected:
		return "●", "conectado", t.Success
	case ReaderReconnecting:
		return "◐", "reconectando", t.Warning
	case ReaderDisabled:
		return "○", "deshabilitada", t.Dim
	case ReaderOffline:
		return "✕", "sin conexión", t.Error
	default:
		return "…", "conectando…", t.Dim
	}
}

func (m SplashScreenModel) footer() string {
	t := m.theme
	k, d := t.Key.Render, t.Dim.Render
	if !m.data.Checked {
		return d("Cargando · ") + k("q") + d(" salir")
	}
	return k("Enter") + d(" continuar · se abre solo en 2 s · ") + k("q") + d(" salir")
}

// splashLogo is the radar logo (concentric rings).
// truncateLeft keeps the tail of a path ("…/config.yaml") within width cells.
func truncateLeft(s string, width int) string {
	if width <= 1 || ansi.StringWidth(s) <= width {
		return s
	}
	r := []rune(s)
	for ansi.StringWidth(string(r)) > width-1 {
		r = r[1:]
	}
	return "…" + string(r)
}

// splashLogoWidth is the widest logo line.
const splashLogoWidth = 17

const splashLogo = `          ·
       ·  │  ·
     · ───┼─── ·
    ·╭────┼────╮·
   ·╭┤ ╭──┴──╮ ├╮·
   ·│ │  AMG  │ │·
   ·╰┤ ╰─────╯ ├╯·
    ·╰─────────╯·
     · ─────── ·
       ·  │  ·
          ·`

// SetSize updates the screen dimensions.
func (m *SplashScreenModel) SetSize(width, height int) {
	m.width = width
	m.height = height
}

// SetData replaces the checklist data.
func (m *SplashScreenModel) SetData(d SplashData) {
	m.data = d
}

// ShouldAdvanceToMenu reports (once) that the splash should advance.
func (m *SplashScreenModel) ShouldAdvanceToMenu() bool {
	if m.shouldAdvance {
		m.shouldAdvance = false
		return true
	}
	return false
}

// Reset resets the screen state for next display.
func (m *SplashScreenModel) Reset() {
	m.timerComplete = false
	m.shouldAdvance = false
}

// IsTimerComplete returns whether the auto-advance timer has fired.
func (m SplashScreenModel) IsTimerComplete() bool {
	return m.timerComplete
}
