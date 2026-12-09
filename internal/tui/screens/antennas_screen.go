package screens

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// AntennaInfo holds information about an antenna for display.
type AntennaInfo struct {
	ID           string
	Type         string
	IP           string
	Port         int
	Enabled      bool
	Connected    bool
	ReadingCount uint64
	LastTagEPC   string
	LastTagRSSI  int
	AutoReading  bool
	ErrorCount   uint64
	LastReadAt   *time.Time
	// HasData reports whether the bridge returned status for this antenna.
	HasData bool
}

// StatusBoxWidth is the fixed width of the "Estado" box on the Antenas tab.
const StatusBoxWidth = 26

// antennaBoxHeight is the number of rows each reader box occupies.
const antennaBoxHeight = 4

// AntennasScreenModel renders the Antenas tab body: one box per reader plus a
// fixed "Estado" box. Its size is the body rectangle set via SetSize.
type AntennasScreenModel struct {
	antennas []AntennaInfo
	status   SystemStatus
	bridgeOK bool
	version  string

	cursor int
	offset int

	width  int
	height int

	theme Theme
}

// NewAntennasScreen creates a new antenna status screen.
func NewAntennasScreen() AntennasScreenModel {
	return AntennasScreenModel{antennas: []AntennaInfo{}, theme: NoxTheme()}
}

// Init initializes the screen.
func (m AntennasScreenModel) Init() tea.Cmd { return nil }

// Update handles ↑/↓ (and k/j) to select a reader.
func (m AntennasScreenModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	keyMsg, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}
	switch keyMsg.String() {
	case "up", "k":
		m.cursor = moveCursor(m.cursor, len(m.antennas), -1)
	case "down", "j":
		m.cursor = moveCursor(m.cursor, len(m.antennas), 1)
	}
	m.clampOffset()
	return m, nil
}

func (m *AntennasScreenModel) visibleBoxes() int {
	return max(1, m.height/antennaBoxHeight)
}

func (m *AntennasScreenModel) clampOffset() {
	vis := m.visibleBoxes()
	if m.cursor < m.offset {
		m.offset = m.cursor
	}
	if m.cursor >= m.offset+vis {
		m.offset = m.cursor - vis + 1
	}
	if m.offset > max(0, len(m.antennas)-vis) {
		m.offset = max(0, len(m.antennas)-vis)
	}
}

// View renders exactly width×height cells (when a size is set).
func (m AntennasScreenModel) View() string {
	t := m.theme
	width, height := m.width, m.height
	if width <= 0 || height <= 0 {
		width, height = 80, 19
	}
	colW := width - StatusBoxWidth - 1

	var left []string
	if len(m.antennas) == 0 {
		left = append(left, t.Dim.Render("Sin antenas configuradas"))
	}
	vis := max(1, height/antennaBoxHeight)
	for i := m.offset; i < len(m.antennas) && i < m.offset+vis; i++ {
		left = append(left, m.renderAntenna(m.antennas[i], i == m.cursor && len(m.antennas) > 1, colW)...)
	}

	right := m.renderStatusBox()

	rows := make([]string, height)
	for i := range rows {
		l, r := "", ""
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		rows[i] = PadRight(t, l, colW) + t.Base.Render(" ") + PadRight(t, r, StatusBoxWidth)
	}
	return strings.Join(rows, "\n")
}

func (m AntennasScreenModel) antennaState(a AntennaInfo) (string, lipgloss.Style, lipgloss.Color) {
	t := m.theme
	switch {
	case !a.Enabled:
		return "○ deshabilitada", t.Dim, ColorTextSecondary
	case !m.bridgeOK || !a.HasData:
		return "✕ sin conexión", t.Error, ColorError
	case a.Connected:
		return "● conectado", t.Success, ColorSuccess
	default:
		return "◐ reconectando", t.Warning, ColorWarning
	}
}

func (m AntennasScreenModel) renderAntenna(a AntennaInfo, selected bool, width int) []string {
	t := m.theme
	label, style, border := m.antennaState(a)
	line1 := style.Render(label)
	if a.IP != "" {
		line1 += t.Base.Render(" ") + t.Dim.Render(fmt.Sprintf("%s:%d", a.IP, a.Port))
	}
	line2 := t.Dim.Render("Últ. ")
	if a.LastReadAt == nil || !m.bridgeOK {
		line2 += t.Dim.Render("sin lecturas")
	} else {
		tag := a.LastTagEPC
		if tag == "" {
			tag = a.ID
		}
		line2 += t.Text.Render(fmt.Sprintf("%s · %s · %d dBm", a.LastReadAt.Format("15:04:05"), tag, a.LastTagRSSI))
	}
	title := a.ID
	if selected {
		title = "▸ " + title
	}
	return Box(t, title, t.Heading, border, []string{line1, line2}, width)
}

func (m AntennasScreenModel) renderStatusBox() []string {
	t := m.theme
	kv := func(k, v string) string {
		return PadRight(t, t.Dim.Render(k), 9) + v
	}
	vps := t.Dim.Render("— sin datos")
	queue := t.Dim.Render("—")
	if m.bridgeOK {
		switch m.status.SyncStatus {
		case "online":
			vps = t.Success.Render("● en línea")
		case "syncing":
			vps = t.Warning.Render("◐ sincronizando")
		default:
			vps = t.Error.Render("✕ sin conexión")
		}
		queue = t.Text.Render(fmt.Sprintf("%d pendientes", m.status.PendingReadings))
	}
	version := m.status.Version
	if version == "" {
		version = m.version
	}
	lines := []string{
		kv("VPS", vps),
		kv("Cola", queue),
		kv("Versión", t.Text.Render(withV(version))),
		kv("Gateway", t.Text.Render(m.status.GatewayID)),
	}
	return Box(t, "Estado", t.Heading, ColorBorderCtl, lines, StatusBoxWidth)
}

func withV(v string) string { return FormatVersion(v) }

// FormatVersion adds a "v" prefix only to release numbers ("0.8.10" ->
// "v0.8.10"); placeholders ("-", "—") show as "—" and other values (a
// "dev" build) are shown as they are.
func FormatVersion(v string) string {
	switch {
	case v == "-" || v == "—":
		return "—"
	case v != "" && v[0] >= '0' && v[0] <= '9':
		return "v" + v
	}
	return v
}

// SetSize sets the body rectangle size.
func (m *AntennasScreenModel) SetSize(width, height int) {
	m.width = width
	m.height = height
	m.clampOffset()
}

// GetAntennas returns the current antenna list.
func (m AntennasScreenModel) GetAntennas() []AntennaInfo { return m.antennas }

// SetAntennas updates the antenna list.
func (m *AntennasScreenModel) SetAntennas(antennas []AntennaInfo) {
	m.antennas = antennas
	if m.cursor >= len(antennas) {
		m.cursor = 0
	}
	m.clampOffset()
}

// SetStatus updates the data shown in the Estado box.
func (m *AntennasScreenModel) SetStatus(status SystemStatus, bridgeOK bool, version string) {
	m.status = status
	m.bridgeOK = bridgeOK
	m.version = version
}
