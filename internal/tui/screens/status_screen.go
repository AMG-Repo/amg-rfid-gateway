package screens

import (
	"fmt"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// SystemStatus holds system information for display.
type SystemStatus struct {
	GatewayID         string
	CompanyID         string
	Version           string
	Uptime            time.Duration
	PendingReadings   int
	SyncStatus        string
	LastSync          time.Time
	AntennaCount      int
	ConnectedAntennas int
}

// StatusScreenModel renders the Sistema tab body: a Servicio box beside the
// VPS and Cola boxes, sized by SetSize.
type StatusScreenModel struct {
	status SystemStatus

	width  int
	height int

	theme Theme
}

// NewStatusScreen creates a new system status screen.
func NewStatusScreen() StatusScreenModel {
	// Start with empty status — will be populated from bridge data
	return StatusScreenModel{
		status: SystemStatus{
			GatewayID:         "—",
			CompanyID:         "—",
			Version:           "—",
			Uptime:            0,
			PendingReadings:   0,
			SyncStatus:        "waiting",
			AntennaCount:      0,
			ConnectedAntennas: 0,
		},
		theme: NoxTheme(),
	}
}

// Init initializes the screen.
func (m StatusScreenModel) Init() tea.Cmd {
	return nil
}

// Update handles messages.
func (m StatusScreenModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	// Status screen has no navigation, just display
	// In real implementation, could update uptime dynamically
	return m, nil
}

// View renders within width×height cells: lines are truncated, never wrapped.
func (m StatusScreenModel) View() string {
	t := m.theme
	width, height := bodySize(m.width, m.height)
	kv := func(k, v string) string {
		return PadRight(t, t.Dim.Render(k), 10) + v
	}
	st := m.status

	version := st.Version
	if version != "—" {
		version = withV(version)
	}
	leftW := (width - 1) / 2
	rightW := width - 1 - leftW
	left := Box(t, "Servicio", t.Heading, ColorBorderCtl, []string{
		kv("Gateway", t.Text.Render(st.GatewayID)),
		kv("Empresa", t.Text.Render(st.CompanyID)),
		kv("Versión", t.Text.Render(version)),
		kv("Uptime", t.Text.Render(formatDuration(st.Uptime))),
		kv("Antenas", t.Text.Render(fmt.Sprintf("%d/%d conectadas", st.ConnectedAntennas, st.AntennaCount))),
	}, leftW)

	var vps string
	switch st.SyncStatus {
	case "online":
		vps = t.Success.Render("● en línea")
	case "offline":
		vps = t.Error.Render("✕ sin conexión")
	case "syncing":
		vps = t.Warning.Render("◐ sincronizando")
	case "waiting":
		vps = t.Dim.Render("◌ esperando datos")
	default:
		vps = t.Warning.Render("? desconocido")
	}
	lastSync := "nunca"
	if !st.LastSync.IsZero() {
		lastSync = "hace " + formatDuration(time.Since(st.LastSync))
	}
	right := Box(t, "VPS", t.Heading, ColorBorderCtl, []string{
		kv("Estado", vps),
		kv("Últ. sync", t.Text.Render(lastSync)),
	}, rightW)
	right = append(right, Box(t, "Cola", t.Heading, ColorBorderCtl, []string{
		kv("Lecturas", t.Text.Render(fmt.Sprintf("%d pendientes", st.PendingReadings))),
	}, rightW)...)

	rows := make([]string, max(len(left), len(right)))
	for i := range rows {
		l, r := "", ""
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		rows[i] = PadRight(t, l, leftW) + t.Base.Render(" ") + r
	}
	return fitLines(rows, width, height)
}

// formatDuration formats a duration in a human-readable way.
func formatDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm %ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
	}
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	return fmt.Sprintf("%dd %dh", days, hours)
}

// SetSize updates the screen dimensions.
func (m *StatusScreenModel) SetSize(width, height int) {
	m.width = width
	m.height = height
}

// GetStatus returns the current system status.
func (m StatusScreenModel) GetStatus() SystemStatus {
	return m.status
}

// SetStatus updates the system status.
func (m *StatusScreenModel) SetStatus(status SystemStatus) {
	m.status = status
}
