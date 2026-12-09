package screens

import (
	"net"
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// NetworkInfo holds network information for display.
type NetworkInfo struct {
	SSID          string
	IPAddress     string
	Gateway       string
	BackendStatus string
	BackendURL    string
}

// NetworkScreenModel renders the Red tab body: a VPS connection box and a
// local network box, sized by SetSize.
type NetworkScreenModel struct {
	info NetworkInfo

	width  int
	height int

	theme Theme
}

// NewNetworkScreen creates a new network status screen.
func NewNetworkScreen() NetworkScreenModel {
	return NetworkScreenModel{
		info:  detectNetworkInfo(),
		theme: NoxTheme(),
	}
}

// detectNetworkInfo attempts to detect network information from the OS.
func detectNetworkInfo() NetworkInfo {
	info := NetworkInfo{
		SSID:          "—",
		IPAddress:     "—",
		Gateway:       "—",
		BackendStatus: "—",
		BackendURL:    "wss://cloud.amg-rfid.com/api/v1/ws",
	}

	// Try to get IP address
	addrs, err := net.InterfaceAddrs()
	if err == nil {
		for _, addr := range addrs {
			if ipnet, ok := addr.(*net.IPNet); ok && !ipnet.IP.IsLoopback() {
				if ipnet.IP.To4() != nil {
					info.IPAddress = ipnet.IP.String()
					break
				}
			}
		}
	}

	// Try to get default gateway
	if out, err := exec.Command("ip", "route", "show", "default").Output(); err == nil {
		parts := strings.Fields(string(out))
		for i, part := range parts {
			if part == "via" && i+1 < len(parts) {
				info.Gateway = parts[i+1]
				break
			}
		}
	}

	// Try to get SSID (Linux with iw)
	if out, err := exec.Command("iwgetid", "-r").Output(); err == nil {
		ssid := strings.TrimSpace(string(out))
		if ssid != "" {
			info.SSID = ssid
		}
	}

	// Check backend connection (mock - would actually test in real implementation)
	info.BackendStatus = "online"

	return info
}

// Init initializes the screen.
func (m NetworkScreenModel) Init() tea.Cmd {
	return nil
}

// Update handles messages.
func (m NetworkScreenModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	// Network screen has no navigation, just display
	return m, nil
}

// View renders within width×height cells: lines are truncated, never wrapped.
func (m NetworkScreenModel) View() string {
	t := m.theme
	width, height := bodySize(m.width, m.height)
	kv := func(k, v string) string {
		return PadRight(t, t.Dim.Render(k), 18) + t.Text.Render(v)
	}

	state := t.Success.Render("● en línea")
	if m.info.BackendStatus != "online" {
		state = t.Error.Render("✕ sin conexión")
	}
	lines := Box(t, "VPS", t.Heading, ColorBorderCtl, []string{
		kv("Estado", "") + state,
		kv("URL", m.info.BackendURL),
	}, width)
	lines = append(lines, Box(t, "Red local", t.Heading, ColorBorderCtl, []string{
		kv("WiFi", m.info.SSID),
		kv("Dirección IP", m.info.IPAddress),
		kv("Puerta de enlace", m.info.Gateway),
	}, width)...)
	lines = append(lines, t.Dim.Render("La red se configura con ")+t.Key.Render("sudo raspi-config"))
	return fitLines(lines, width, height)
}

// bodySize returns the size set by the shell, or 80×19 when none was set.
func bodySize(width, height int) (int, int) {
	if width <= 0 || height <= 0 {
		return 80, 19
	}
	return width, height
}

// fitLines keeps at most height lines, each truncated to width cells.
func fitLines(lines []string, width, height int) string {
	if height > 0 && len(lines) > height {
		lines = lines[:height]
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = Truncate(l, width)
	}
	return strings.Join(out, "\n")
}

// SetSize updates the screen dimensions.
func (m *NetworkScreenModel) SetSize(width, height int) {
	m.width = width
	m.height = height
}

// GetNetworkInfo returns the current network info.
func (m NetworkScreenModel) GetNetworkInfo() NetworkInfo {
	return m.info
}

// SetNetworkInfo updates the network info.
func (m *NetworkScreenModel) SetNetworkInfo(info NetworkInfo) {
	m.info = info
}
