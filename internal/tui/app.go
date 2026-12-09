// Package tui provides the Bubbletea-based terminal UI for gateway configuration.
package tui

import (
	"fmt"
	"log"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/amg-rfid/amg-rfid-gateway/internal/antenna"
	"github.com/amg-rfid/amg-rfid-gateway/internal/config"
	"github.com/amg-rfid/amg-rfid-gateway/internal/tui/screens"
)

// RefreshInterval is the single status refresh tick (S7: one 1 s loop, no per-reading events).
const RefreshInterval = time.Second

// Minimum terminal size for the shell layout.
const (
	MinWidth  = 80
	MinHeight = 24
)

// Screen represents the current active screen in the TUI.
type Screen int

const (
	// ScreenAntennas shows antenna status (tab 1).
	ScreenAntennas Screen = iota
	// ScreenNetwork shows network status (tab 2).
	ScreenNetwork
	// ScreenStatus shows system status (tab 3).
	ScreenStatus
	// ScreenSettings is the settings configuration screen (tab 4).
	ScreenSettings
	// ScreenSplash is the splash screen.
	ScreenSplash
)

// tabs is the ordered tab bar; "5 Salir" quits and is not a screen.
var tabs = []struct {
	screen Screen
	key    string
	label  string
}{
	{ScreenAntennas, "1", "Antenas"},
	{ScreenNetwork, "2", "Red"},
	{ScreenStatus, "3", "Sistema"},
	{ScreenSettings, "4", "Configuración"},
}

// leaveTarget is where the shell goes once Settings lets it leave.
type leaveTarget struct {
	quit   bool
	screen Screen
}

// App is the main TUI application model.
type App struct {
	currentScreen Screen

	antennas screens.AntennasScreenModel
	network  screens.NetworkScreenModel
	status   screens.StatusScreenModel
	splash   screens.SplashScreenModel
	settings screens.SettingsScreenModel

	width  int
	height int

	cfg        *config.GatewayConfig
	configPath string
	version    string
	theme      screens.Theme

	bridgeClient *BridgeClient

	lastStatus   screens.SystemStatus
	lastAntennas []screens.AntennaInfo
	bridgeOK     bool
	// polled is true once the bridge answered (ok or failed) at least once.
	polled bool
	// cfgLoaded is true when the config came from the YAML file.
	cfgLoaded bool

	// pending is where to go after Settings resolves its unsaved-changes prompt.
	pending *leaveTarget
}

// NewApp creates a new TUI application.
func NewApp(cfgPath string, version string) (*App, error) {
	// Try to load config
	cfg, err := config.LoadFromYAML(cfgPath)
	cfgLoaded := err == nil
	if err != nil {
		// Fallback to env
		cfg = config.LoadFromEnv()
	}

	// Create bridge client
	bridgeClient := NewBridgeClient(cfg.SocketPath)

	app := &App{
		currentScreen: ScreenSplash,
		antennas:      screens.NewAntennasScreen(),
		network:       screens.NewNetworkScreen(),
		status:        screens.NewStatusScreen(),
		splash:        screens.NewSplashScreen(),
		settings:      screens.NewSettingsScreen(cfg),
		cfg:           cfg,
		configPath:    cfgPath,
		version:       version,
		theme:         screens.NoxTheme(),
		bridgeClient:  bridgeClient,
		cfgLoaded:     cfgLoaded,
	}

	// Initialize with default data
	app.lastStatus = app.status.GetStatus()
	app.lastAntennas = app.antennas.GetAntennas()

	return app, nil
}

// Init initializes the TUI application.
func (a *App) Init() tea.Cmd {
	// Initialize all screens
	cmds := []tea.Cmd{
		a.antennas.Init(),
		a.network.Init(),
		a.status.Init(),
		a.splash.Init(),
		a.settings.Init(),
		// Start polling for data
		a.pollData(),
	}

	return tea.Batch(cmds...)
}

// pollDataMsg is sent when data is polled from the bridge.
type pollDataMsg struct {
	status      screens.SystemStatus
	antennas    []screens.AntennaInfo
	err         error
	unavailable bool
}

type settingsSaveErrorMsg struct {
	err error
}

// pollData fetches data from the bridge server.
func (a *App) pollData() tea.Cmd {
	return func() tea.Msg {
		// Check if bridge is available
		if !a.bridgeClient.IsAvailable() {
			return pollDataMsg{unavailable: true}
		}

		// Fetch status
		healthStatus, err := a.bridgeClient.GetStatus()
		if err != nil {
			return pollDataMsg{err: err}
		}

		// Fetch antennas
		antennaStatuses, err := a.bridgeClient.GetAntennas()
		if err != nil {
			return pollDataMsg{err: err}
		}

		// Convert to screen types
		status := screens.SystemStatus{
			GatewayID:         healthStatus.GatewayID,
			CompanyID:         healthStatus.CompanyID,
			Version:           healthStatus.Version,
			Uptime:            time.Duration(healthStatus.Uptime) * time.Second,
			PendingReadings:   healthStatus.CacheSize,
			AntennaCount:      len(antennaStatuses),
			ConnectedAntennas: countConnectedAntennas(antennaStatuses),
		}

		// Determine sync status
		switch healthStatus.Status {
		case "online":
			status.SyncStatus = "online"
		case "offline":
			status.SyncStatus = "offline"
		case "syncing":
			status.SyncStatus = "syncing"
		default:
			status.SyncStatus = "unknown"
		}

		// Convert antennas to screen format
		antennas := make([]screens.AntennaInfo, len(antennaStatuses))
		for i, ant := range antennaStatuses {
			antennas[i] = screens.AntennaInfo{
				ID:           ant.ID,
				Connected:    ant.Connected,
				ReadingCount: ant.ReadingCount,
				LastTagEPC:   ant.LastTagEPC,
				LastTagRSSI:  ant.LastTagRSSI,
				AutoReading:  ant.AutoReading,
				ErrorCount:   ant.ErrorCount,
				LastReadAt:   ant.LastReadAt,
			}
		}

		return pollDataMsg{
			status:   status,
			antennas: antennas,
		}
	}
}

// countConnectedAntennas counts the number of connected antennas.
func countConnectedAntennas(antennas []antenna.AntennaStatus) int {
	count := 0
	for _, ant := range antennas {
		if ant.Connected {
			count++
		}
	}
	return count
}

// refreshTick schedules the next poll; it is the only refresh loop.
func (a *App) refreshTick() tea.Cmd {
	return tea.Tick(RefreshInterval, func(time.Time) tea.Msg {
		return a.pollData()()
	})
}

// mergeAntennas combines configured antennas (ID, IP:port, enabled) with live bridge status.
func (a *App) mergeAntennas(live []screens.AntennaInfo) []screens.AntennaInfo {
	if a.cfg == nil || len(a.cfg.Antennas) == 0 {
		out := make([]screens.AntennaInfo, len(live))
		for i, l := range live {
			l.Enabled, l.HasData = true, true
			out[i] = l
		}
		return out
	}
	byID := make(map[string]screens.AntennaInfo, len(live))
	for _, l := range live {
		byID[l.ID] = l
	}
	out := make([]screens.AntennaInfo, 0, len(a.cfg.Antennas))
	for _, c := range a.cfg.Antennas {
		info, ok := byID[c.ID]
		info.ID, info.IP, info.Port, info.Enabled, info.HasData = c.ID, c.IP, c.Port, c.Enabled, ok
		out = append(out, info)
	}
	return out
}

func (a *App) refreshAntennasScreen() {
	merged := a.mergeAntennas(a.lastAntennas)
	a.antennas.SetAntennas(merged)
	a.antennas.SetStatus(a.lastStatus, a.bridgeOK, a.version)
	a.splash.SetData(a.splashData(merged))
}

// splashData builds the loading checklist from the config and the last poll.
func (a *App) splashData(merged []screens.AntennaInfo) screens.SplashData {
	d := screens.SplashData{
		Brand:        brand(a.theme),
		Version:      a.version,
		ConfigPath:   a.configPath,
		ConfigLoaded: a.cfgLoaded,
		Checked:      a.polled,
	}
	if a.cfg != nil {
		d.GatewayID = a.cfg.GatewayID
	}
	switch {
	case !a.polled:
		d.VPS = screens.VPSPending
	case a.bridgeOK && (a.lastStatus.SyncStatus == "online" || a.lastStatus.SyncStatus == "syncing"):
		d.VPS = screens.VPSOnline
	default:
		d.VPS = screens.VPSOffline
	}
	for _, ant := range merged {
		r := screens.SplashReader{ID: ant.ID}
		switch {
		case !ant.Enabled:
			r.State = screens.ReaderDisabled
		case !a.polled:
			r.State = screens.ReaderPending
		case !a.bridgeOK || !ant.HasData:
			r.State = screens.ReaderOffline
		case ant.Connected:
			r.State = screens.ReaderConnected
		default:
			r.State = screens.ReaderReconnecting
		}
		d.Readers = append(d.Readers, r)
	}
	return d
}

// Update handles messages and updates the application state.
func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyMsg); ok && key.Type == tea.KeyCtrlC {
		return a, tea.Quit
	}

	if size, ok := msg.(tea.WindowSizeMsg); ok {
		a.width, a.height = size.Width, size.Height
		bodyW, bodyH := a.bodySize()
		a.antennas.SetSize(bodyW, bodyH)
		a.network.SetSize(bodyW, bodyH)
		a.status.SetSize(bodyW, bodyH)
		a.settings.SetSize(bodyW, bodyH)
		a.splash.SetSize(a.width, a.height)
		a.refreshAntennasScreen()
		return a, nil
	}

	if pollMsg, ok := msg.(pollDataMsg); ok {
		a.polled = true
		switch {
		case pollMsg.unavailable || pollMsg.err != nil:
			a.bridgeOK = false
		default:
			a.bridgeOK = true
			a.lastStatus = pollMsg.status
			a.lastAntennas = pollMsg.antennas
			a.status.SetStatus(pollMsg.status)
		}
		a.refreshAntennasScreen()
		return a, a.refreshTick()
	}

	if a.currentScreen == ScreenSettings {
		if saveErr, ok := msg.(settingsSaveErrorMsg); ok {
			a.settings.SetSaveError(saveErr.err)
			a.pending = nil
			return a, nil
		}
		if screens.IsSettingsSaveMsg(msg) {
			return a.handleSettingsSave(msg)
		}
		if screens.IsSettingsBackMsg(msg) {
			return a, a.leaveSettings()
		}
		if screens.IsSettingsDiscardChangesMsg(msg) {
			a.settings.SetConfig(a.cfg)
			a.settings.SetSaveError(nil)
			return a, a.leaveSettings()
		}
		if screens.IsSettingsStayMsg(msg) {
			a.pending = nil
			return a, nil
		}
	}

	if key, ok := msg.(tea.KeyMsg); ok && a.currentScreen == ScreenSplash && key.String() == "q" {
		return a, tea.Quit
	}

	if key, ok := msg.(tea.KeyMsg); ok && a.currentScreen != ScreenSplash {
		if model, cmd, handled := a.handleShellKey(key); handled {
			return model, cmd
		}
	}

	switch a.currentScreen {
	case ScreenAntennas:
		newModel, cmd := a.antennas.Update(msg)
		a.antennas = newModel.(screens.AntennasScreenModel)
		return a, cmd
	case ScreenNetwork:
		newModel, cmd := a.network.Update(msg)
		a.network = newModel.(screens.NetworkScreenModel)
		return a, cmd
	case ScreenStatus:
		newModel, cmd := a.status.Update(msg)
		a.status = newModel.(screens.StatusScreenModel)
		return a, cmd
	case ScreenSplash:
		newModel, cmd := a.splash.Update(msg)
		a.splash = newModel.(screens.SplashScreenModel)
		if a.splash.ShouldAdvanceToMenu() {
			a.currentScreen = ScreenAntennas
		}
		return a, cmd
	case ScreenSettings:
		newModel, cmd := a.settings.Update(msg)
		a.settings = newModel.(screens.SettingsScreenModel)
		return a, cmd
	}
	return a, nil
}

// handleShellKey processes tab/quit keys. Settings keeps keys while editing or prompting.
func (a *App) handleShellKey(key tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	if a.currentScreen == ScreenSettings && a.settings.CapturesKey(key) {
		return a, nil, false
	}
	var target *leaveTarget
	switch s := key.String(); s {
	case "q", "5":
		target = &leaveTarget{quit: true}
	case "1", "2", "3", "4":
		target = &leaveTarget{screen: tabs[int(s[0]-'1')].screen}
	case "left":
		if a.currentScreen > ScreenAntennas {
			target = &leaveTarget{screen: a.currentScreen - 1}
		}
	case "right":
		if a.currentScreen < ScreenSettings {
			target = &leaveTarget{screen: a.currentScreen + 1}
		}
	}
	if target == nil {
		// ←/→ at the ends are no-ops for the shell, not content keys.
		return a, nil, key.Type == tea.KeyLeft || key.Type == tea.KeyRight
	}
	if !target.quit && target.screen == a.currentScreen {
		return a, nil, true
	}
	if a.currentScreen == ScreenSettings && a.settings.HasChanges() {
		// Reuse Settings' own unsaved-changes prompt (opened by Esc).
		a.pending = target
		newModel, cmd := a.settings.Update(tea.KeyMsg{Type: tea.KeyEsc})
		a.settings = newModel.(screens.SettingsScreenModel)
		return a, cmd, true
	}
	return a, a.goTo(*target), true
}

func (a *App) goTo(t leaveTarget) tea.Cmd {
	if t.quit {
		return tea.Quit
	}
	a.currentScreen = t.screen
	return nil
}

// leaveSettings applies the pending target (Esc alone returns to Antenas).
func (a *App) leaveSettings() tea.Cmd {
	t := leaveTarget{screen: ScreenAntennas}
	if a.pending != nil {
		t = *a.pending
	}
	a.pending = nil
	return a.goTo(t)
}

func (a *App) handleSettingsSave(msg tea.Msg) (tea.Model, tea.Cmd) {
	newCfg := a.settings.GetConfig()
	if err := newCfg.Validate(); err != nil {
		log.Printf("[TUI] Config validation failed: %v", err)
		a.settings.SetSaveError(err)
		return a, func() tea.Msg { return settingsSaveErrorMsg{err: err} }
	}

	if err := newCfg.SaveToYAML(a.configPath); err != nil {
		log.Printf("[TUI] Failed to save config: %v", err)
		a.settings.SetSaveError(err)
		return a, func() tea.Msg { return settingsSaveErrorMsg{err: err} }
	}

	log.Printf("[TUI] Config saved to %s", a.configPath)
	a.cfg = newCfg
	a.settings.SetConfig(newCfg)
	a.settings.SetSaveError(nil)
	a.refreshAntennasScreen()
	if screens.SettingsSaveLeavesAfterSave(msg) {
		return a, a.leaveSettings()
	}
	return a, nil
}

// header is 3 rows, footer 1 row.
func (a *App) bodySize() (int, int) {
	return a.width, max(0, a.height-4)
}

// View renders the full frame: exactly width×height opaque cells.
func (a *App) View() string {
	t := a.theme
	if a.width == 0 || a.height == 0 {
		return "Cargando…"
	}
	if a.width < MinWidth || a.height < MinHeight {
		return screens.Frame(t, a.renderTooSmall(), a.width, a.height)
	}
	if a.currentScreen == ScreenSplash {
		return a.splash.View()
	}

	bodyW, bodyH := a.bodySize()
	var body string
	switch a.currentScreen {
	case ScreenAntennas:
		body = a.antennas.View()
	case ScreenNetwork:
		body = a.network.View()
	case ScreenStatus:
		body = a.status.View()
	case ScreenSettings:
		body = clipAroundCursor(a.settings.View(), bodyH)
	}
	parts := append(a.renderHeader(), screens.Frame(t, body, bodyW, bodyH), a.renderFooter())
	return screens.Frame(t, strings.Join(parts, "\n"), a.width, a.height)
}

func (a *App) renderHeader() []string {
	t := a.theme
	w := a.width
	ring := t.Base.Foreground(screens.ColorRing)
	gw := ""
	if a.cfg != nil {
		gw = a.cfg.GatewayID
	}
	version := screens.FormatVersion(a.version)
	// Brand + borders take priority; the right side truncates first.
	right := t.Dim.Render(screens.Truncate(version+" · "+gw, max(1, w-lipgloss.Width(brand(t))-12)))
	left := brand(t)
	rw := lipgloss.Width(right)
	lw := lipgloss.Width(left)
	top := ring.Render("╭─ ") + left + ring.Render(" "+strings.Repeat("─", max(1, w-lw-rw-8))+" ") + right + ring.Render(" ─╮")

	var tabLine []string
	for _, tab := range tabs {
		if tab.screen == a.currentScreen {
			tabLine = append(tabLine, t.TabActive.Render(" "+tab.key+" "+tab.label+" "))
		} else {
			tabLine = append(tabLine, t.Base.Render(" ")+t.Key.Render(tab.key)+t.Text.Render(" "+tab.label+" "))
		}
	}
	tabLine = append(tabLine, t.Base.Render(" ")+t.Key.Render("5")+t.Text.Render(" Salir "))
	mid := ring.Render("│") + t.Base.Render(" ") + screens.PadRight(t, strings.Join(tabLine, t.Dim.Render("·")), w-4) + t.Base.Render(" ") + ring.Render("│")
	bottom := ring.Render("╰" + strings.Repeat("─", w-2) + "╯")
	return []string{top, mid, bottom}
}

func (a *App) renderFooter() string {
	t := a.theme
	k, d := t.Key.Render, t.Dim.Render
	left := k("←/→") + d(" o ") + k("1-5") + d(" sección  ")
	if a.currentScreen == ScreenAntennas {
		left += k("↑/↓") + d(" lector  ")
	}
	left += k("q") + d(" salir")
	return screens.SpreadLine(t, left, d("actualiza c/ 1 s"), a.width)
}

func (a *App) renderTooSmall() string {
	t := a.theme
	msg := t.Warning.Render("⚠ Agrandá la terminal") + "\n" +
		t.Dim.Render(fmt.Sprintf("Mínimo %d×%d · ahora %d×%d", MinWidth, MinHeight, a.width, a.height))
	return lipgloss.Place(a.width, a.height, lipgloss.Center, lipgloss.Center, msg,
		lipgloss.WithWhitespaceBackground(screens.ColorBgPrimary))
}

// clipAroundCursor keeps long tab content within height rows, scrolling so the
// "▸" cursor line stays visible.
func clipAroundCursor(content string, height int) string {
	lines := strings.Split(content, "\n")
	if len(lines) <= height || height <= 0 {
		return content
	}
	cur := 0
	for i, l := range lines {
		if strings.Contains(l, "▸") {
			cur = i
			break
		}
	}
	start := 0
	if cur >= height {
		start = cur - height + 1
	}
	return strings.Join(lines[start:start+height], "\n")
}

// brand renders the TagTrace text brand "AMG │ <◦≡])) TAGTRACE · GATEWAY": a red M,
// and the tag icon (notch, chip hole, lines) with its RFID waves in red.
func brand(t screens.Theme) string {
	return t.Text.Bold(true).Render("A") + t.Error.Bold(true).Render("M") + t.Text.Bold(true).Render("G") +
		t.Base.Foreground(screens.ColorBorder).Render(" │ ") +
		t.Text.Render("<◦≡]") + t.Error.Bold(true).Render("))") + t.Text.Render(" ") +
		t.Text.Bold(true).Render("TAGTRACE") + t.Dim.Render(" · GATEWAY")
}
