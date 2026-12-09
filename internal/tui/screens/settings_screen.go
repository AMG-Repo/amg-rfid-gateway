package screens

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/amg-rfid/amg-rfid-gateway/internal/config"
)

// settingsBackMsg is sent when user presses Esc to go back.
type settingsBackMsg struct{}

// settingsSaveMsg is sent when user confirms saving config.
type settingsSaveMsg struct {
	leaveAfterSave bool
}

// settingsDiscardChangesMsg is sent when user discards unsaved changes while leaving.
type settingsDiscardChangesMsg struct{}

// settingsStayMsg is sent when user stays on settings after an unsaved-exit prompt.
type settingsStayMsg struct{}

type settingsPromptMode int

const (
	settingsPromptNone settingsPromptMode = iota
	settingsPromptSaveConfirm
	settingsPromptUnsavedExit
)

type antennaEditorMode int

const (
	antennaEditorModeList antennaEditorMode = iota
	antennaEditorModeForm
	antennaEditorModeDeleteConfirm
)

type antennaFormField int

const (
	antennaFormFieldID antennaFormField = iota
	antennaFormFieldIP
	antennaFormFieldPort
	antennaFormFieldEnabled
	antennaFormFieldZone
	antennaFormFieldProtocol
	// Port location fields are only shown and reachable for the chainway protocol.
	antennaFormFieldPort1Location
	antennaFormFieldPort2Location
	antennaFormFieldPort3Location
	antennaFormFieldPort4Location
	antennaFormFieldCount
)

type antennaForm struct {
	id       string
	ip       string
	port     string
	enabled  bool
	zone     string
	protocol config.AntennaProtocol
	// locations holds the chainway location for ports 1..4 (index = port-1); empty means unmapped.
	locations [config.MaxPortLocation]string
}

type antennaEditorModel struct {
	mode       antennaEditorMode
	cursor     int
	formCursor antennaFormField
	draft      []config.AntennaConfig
	form       antennaForm
	editingIdx int
	err        string
	hasChanges bool
}

func newAntennaEditorModel(antennas []config.AntennaConfig) antennaEditorModel {
	draft := copyAntennas(antennas)
	return antennaEditorModel{mode: antennaEditorModeList, draft: draft, editingIdx: -1}
}

func copyAntennas(antennas []config.AntennaConfig) []config.AntennaConfig {
	if antennas == nil {
		return nil
	}
	draft := make([]config.AntennaConfig, len(antennas))
	copy(draft, antennas)
	for i := range draft {
		draft[i].Protocol = effectiveAntennaProtocol(draft[i].Protocol)
	}
	return draft
}

func (m antennaEditorModel) Update(msg tea.KeyMsg) antennaEditorModel {
	switch m.mode {
	case antennaEditorModeForm:
		return m.updateForm(msg)
	case antennaEditorModeDeleteConfirm:
		return m.updateDeleteConfirm(msg)
	default:
		return m.updateList(msg)
	}
}

func (m antennaEditorModel) updateList(msg tea.KeyMsg) antennaEditorModel {
	switch msg.Type {
	case tea.KeyUp:
		m.cursor = moveCursor(m.cursor, len(m.draft), -1)
	case tea.KeyDown:
		m.cursor = moveCursor(m.cursor, len(m.draft), 1)
	case tea.KeyEnter:
		m.startEdit()
	case tea.KeyRunes:
		switch string(msg.Runes) {
		case "j":
			m.cursor = moveCursor(m.cursor, len(m.draft), 1)
		case "k":
			m.cursor = moveCursor(m.cursor, len(m.draft), -1)
		case "a":
			m.startAdd()
		case "e":
			m.startEdit()
		case "d":
			if len(m.draft) > 0 {
				m.mode = antennaEditorModeDeleteConfirm
				m.err = ""
			}
		}
	}
	return m
}

func (m antennaEditorModel) updateDeleteConfirm(msg tea.KeyMsg) antennaEditorModel {
	switch msg.Type {
	case tea.KeyEsc:
		m.mode = antennaEditorModeList
	case tea.KeyRunes:
		switch strings.ToLower(string(msg.Runes)) {
		case "y":
			if m.cursor >= 0 && m.cursor < len(m.draft) {
				m.draft = append(m.draft[:m.cursor], m.draft[m.cursor+1:]...)
				if m.cursor >= len(m.draft) {
					m.cursor = len(m.draft) - 1
				}
				if m.cursor < 0 {
					m.cursor = 0
				}
				m.hasChanges = true
			}
			m.mode = antennaEditorModeList
		case "n":
			m.mode = antennaEditorModeList
		}
	}
	return m
}

func (m antennaEditorModel) updateForm(msg tea.KeyMsg) antennaEditorModel {
	switch msg.Type {
	case tea.KeyEsc:
		m.mode = antennaEditorModeList
		m.err = ""
	case tea.KeyUp:
		m.formCursor = antennaFormField(moveCursor(int(m.formCursor), m.formFieldCount(), -1))
	case tea.KeyDown, tea.KeyTab:
		m.formCursor = antennaFormField(moveCursor(int(m.formCursor), m.formFieldCount(), 1))
	case tea.KeyLeft:
		if m.formCursor == antennaFormFieldProtocol {
			m.form.cycleProtocol(-1)
		}
	case tea.KeyRight, tea.KeySpace:
		if m.formCursor == antennaFormFieldEnabled {
			m.form.enabled = !m.form.enabled
		} else if m.formCursor == antennaFormFieldProtocol {
			m.form.cycleProtocol(1)
		}
	case tea.KeyEnter:
		if m.formCursor == antennaFormFieldEnabled {
			m.form.enabled = !m.form.enabled
			return m
		}
		if m.formCursor == antennaFormFieldProtocol {
			m.form.cycleProtocol(1)
			return m
		}
		return m.commitForm()
	case tea.KeyBackspace:
		m.trimCurrentFormField()
	case tea.KeyRunes:
		switch string(msg.Runes) {
		case "j":
			m.formCursor = antennaFormField(moveCursor(int(m.formCursor), m.formFieldCount(), 1))
		case "k":
			m.formCursor = antennaFormField(moveCursor(int(m.formCursor), m.formFieldCount(), -1))
		default:
			m.appendCurrentFormField(string(msg.Runes))
		}
	}
	return m
}

// formFieldCount returns how many form fields are reachable; the port
// location fields only exist for chainway.
func (m antennaEditorModel) formFieldCount() int {
	if m.form.protocol == config.ProtocolChainway {
		return int(antennaFormFieldCount)
	}
	return int(antennaFormFieldProtocol) + 1
}

// cycleProtocol moves the protocol selector and drops the port locations
// when the protocol is no longer chainway.
func (f *antennaForm) cycleProtocol(delta int) {
	f.protocol = cycleAntennaProtocol(f.protocol, delta)
	if f.protocol != config.ProtocolChainway {
		f.locations = [config.MaxPortLocation]string{}
	}
}

func (m *antennaEditorModel) startAdd() {
	m.mode = antennaEditorModeForm
	m.formCursor = antennaFormFieldID
	m.editingIdx = -1
	m.err = ""
	m.form = antennaForm{port: "8080", enabled: true, protocol: config.ProtocolGeneric}
}

func (m *antennaEditorModel) startEdit() {
	if len(m.draft) == 0 || m.cursor < 0 || m.cursor >= len(m.draft) {
		return
	}
	ant := m.draft[m.cursor]
	m.mode = antennaEditorModeForm
	m.formCursor = antennaFormFieldID
	m.editingIdx = m.cursor
	m.err = ""
	m.form = antennaForm{id: ant.ID, ip: ant.IP, port: strconv.Itoa(ant.Port), enabled: ant.Enabled, zone: ant.Zone, protocol: effectiveAntennaProtocol(ant.Protocol)}
	for port, location := range ant.PortLocations {
		if port >= config.MinPortLocation && port <= config.MaxPortLocation {
			m.form.locations[port-config.MinPortLocation] = location
		}
	}
}

func (m antennaEditorModel) commitForm() antennaEditorModel {
	ant, err := m.form.toAntennaConfig()
	if err != nil {
		m.err = err.Error()
		return m
	}
	for i, existing := range m.draft {
		if i != m.editingIdx && existing.ID == ant.ID {
			m.err = fmt.Sprintf("id de antena duplicado %q", ant.ID)
			return m
		}
	}
	if m.editingIdx >= 0 && m.editingIdx < len(m.draft) {
		m.draft[m.editingIdx] = ant
		m.cursor = m.editingIdx
	} else {
		m.draft = append(m.draft, ant)
		m.cursor = len(m.draft) - 1
	}
	m.mode = antennaEditorModeList
	m.err = ""
	m.hasChanges = true
	return m
}

func (f antennaForm) toAntennaConfig() (config.AntennaConfig, error) {
	id := strings.TrimSpace(f.id)
	ip := strings.TrimSpace(f.ip)
	zone := strings.TrimSpace(f.zone)
	port, err := strconv.Atoi(strings.TrimSpace(f.port))
	if err != nil {
		return config.AntennaConfig{}, errors.New("el puerto de la antena debe ser un número")
	}
	ant := config.AntennaConfig{ID: id, IP: ip, Port: port, Enabled: f.enabled, Zone: zone, Protocol: effectiveAntennaProtocol(f.protocol)}
	if !config.IsSupportedAntennaProtocol(ant.Protocol) {
		return config.AntennaConfig{}, errors.New("el protocolo de la antena debe ser: generic, zebra, chainway")
	}
	if ant.Protocol == config.ProtocolChainway {
		for i, location := range f.locations {
			if location = strings.TrimSpace(location); location != "" {
				if ant.PortLocations == nil {
					ant.PortLocations = make(map[int]string, config.MaxPortLocation)
				}
				ant.PortLocations[i+config.MinPortLocation] = location
			}
		}
	}
	if err := ant.Validate(); err != nil {
		return config.AntennaConfig{}, err
	}
	return ant, nil
}

func (m *antennaEditorModel) appendCurrentFormField(value string) {
	switch m.formCursor {
	case antennaFormFieldID:
		m.form.id += value
	case antennaFormFieldIP:
		m.form.ip += value
	case antennaFormFieldPort:
		m.form.port += value
	case antennaFormFieldZone:
		m.form.zone += value
	case antennaFormFieldPort1Location, antennaFormFieldPort2Location, antennaFormFieldPort3Location, antennaFormFieldPort4Location:
		m.form.locations[m.formCursor-antennaFormFieldPort1Location] += value
	}
}

func (m *antennaEditorModel) trimCurrentFormField() {
	trim := func(value string) string {
		if len(value) == 0 {
			return value
		}
		return value[:len(value)-1]
	}
	switch m.formCursor {
	case antennaFormFieldID:
		m.form.id = trim(m.form.id)
	case antennaFormFieldIP:
		m.form.ip = trim(m.form.ip)
	case antennaFormFieldPort:
		m.form.port = trim(m.form.port)
	case antennaFormFieldZone:
		m.form.zone = trim(m.form.zone)
	case antennaFormFieldPort1Location, antennaFormFieldPort2Location, antennaFormFieldPort3Location, antennaFormFieldPort4Location:
		idx := m.formCursor - antennaFormFieldPort1Location
		m.form.locations[idx] = trim(m.form.locations[idx])
	}
}

func cycleAntennaProtocol(current config.AntennaProtocol, delta int) config.AntennaProtocol {
	protocols := []config.AntennaProtocol{config.ProtocolGeneric, config.ProtocolZebra, config.ProtocolChainway}
	idx := 0
	for i, protocol := range protocols {
		if effectiveAntennaProtocol(current) == protocol {
			idx = i
			break
		}
	}
	return protocols[moveCursor(idx, len(protocols), delta)]
}

// IsSettingsSaveMsg reports whether msg is a settings save confirmation.
func IsSettingsSaveMsg(msg tea.Msg) bool {
	_, ok := msg.(settingsSaveMsg)
	return ok
}

// SettingsSaveLeavesAfterSave reports whether a save confirmation should navigate away after persisting.
func SettingsSaveLeavesAfterSave(msg tea.Msg) bool {
	saveMsg, ok := msg.(settingsSaveMsg)
	return ok && saveMsg.leaveAfterSave
}

// IsSettingsBackMsg reports whether msg requests leaving settings without unsaved changes.
func IsSettingsBackMsg(msg tea.Msg) bool {
	_, ok := msg.(settingsBackMsg)
	return ok
}

// IsSettingsDiscardChangesMsg reports whether msg requests discarding unsaved settings changes.
func IsSettingsDiscardChangesMsg(msg tea.Msg) bool {
	_, ok := msg.(settingsDiscardChangesMsg)
	return ok
}

// IsSettingsStayMsg reports whether msg cancels leaving settings.
func IsSettingsStayMsg(msg tea.Msg) bool {
	_, ok := msg.(settingsStayMsg)
	return ok
}

// settingsField represents a single editable field.
type settingsField struct {
	label       string
	key         string
	required    bool
	validator   func(string) error
	placeholder string
}

// SettingsScreenModel represents the settings configuration screen.
type SettingsScreenModel struct {
	// Terminal dimensions
	width  int
	height int

	// Configuration
	config   *config.GatewayConfig
	original *config.GatewayConfig

	// Field definitions and values
	fields []settingsField
	values []string

	// Cursor position
	cursor int

	// Editing state
	editing    bool
	editBuffer string
	editError  string

	// Operator prompt state
	promptMode settingsPromptMode

	// Change tracking
	hasChanges bool

	// Staged antenna CRUD editor
	antennaEditor antennaEditorModel

	// Last save/validation error shown to operator
	saveError string

	// Styles
	styles *SettingsScreenStyles
	theme  Theme
}

// SettingsScreenStyles holds the Nox styles for the settings screen.
type SettingsScreenStyles struct {
	FieldLabel lipgloss.Style
	FieldValue lipgloss.Style
	FieldEdit  lipgloss.Style
	FieldError lipgloss.Style
	Selected   lipgloss.Style
	Help       lipgloss.Style
	Confirm    lipgloss.Style
	Changed    lipgloss.Style
}

// NewSettingsScreenStyles creates the Nox styles. No widths or margins: rows
// are laid out and truncated by View so nothing wraps.
func NewSettingsScreenStyles() *SettingsScreenStyles {
	t := NoxTheme()
	return &SettingsScreenStyles{
		FieldLabel: t.Dim,
		FieldValue: t.Text,
		FieldEdit:  t.Base.Background(ColorBgSecondary).Foreground(ColorTextPrimary),
		FieldError: t.Error,
		Selected:   t.Base.Foreground(ColorRing).Bold(true),
		Help:       t.Dim,
		Confirm:    t.Warning.Bold(true),
		Changed:    t.Warning,
	}
}

// NewSettingsScreen creates a new settings screen.
func NewSettingsScreen(cfg *config.GatewayConfig) SettingsScreenModel {
	if cfg == nil {
		cfg = &config.GatewayConfig{}
	}

	// Deep copy the config to preserve original
	original := copyConfig(cfg)

	// Get queue cap values as strings
	queueCap := "10000"
	if cfg.MaxPendingConfirmations != nil {
		if *cfg.MaxPendingConfirmations == 0 {
			queueCap = "0 (sin límite)"
		} else {
			queueCap = strconv.Itoa(*cfg.MaxPendingConfirmations)
		}
	}

	warningThreshold := "1000"
	if cfg.PendingWarningThreshold != nil {
		if *cfg.PendingWarningThreshold == 0 {
			warningThreshold = "0 (nunca)"
		} else {
			warningThreshold = strconv.Itoa(*cfg.PendingWarningThreshold)
		}
	}

	webAccessMode := cfg.WebAccessMode
	if webAccessMode == "" {
		webAccessMode = "local"
	}

	fields, values := settingsFieldsAndValues(cfg, queueCap, warningThreshold, webAccessMode)

	return SettingsScreenModel{
		config:        cfg,
		original:      original,
		fields:        fields,
		values:        values,
		cursor:        0,
		editing:       false,
		antennaEditor: newAntennaEditorModel(cfg.Antennas),
		styles:        NewSettingsScreenStyles(),
		theme:         NoxTheme(),
	}
}

func settingsFieldsAndValues(cfg *config.GatewayConfig, queueCap, warningThreshold, webAccessMode string) ([]settingsField, []string) {
	fields := []settingsField{
		{label: "Gateway ID", key: "gateway_id", required: true, validator: validateNotEmpty},
		{label: "ID de empresa", key: "company_id", required: false, validator: nil},
		{label: "URL del VPS", key: "cloud_url", required: true, validator: validateWSSURL},
		{label: "Acceso panel web", key: "web_access_mode", required: true, validator: validateWebAccessMode},
		{label: "Token panel web", key: "web_auth_token", required: false, validator: nil},
		{label: "Nivel de log", key: "log_level", required: false, validator: validateLogLevel},
		{label: "Límite de cola", key: "queue_cap", required: false, validator: validateQueueCap},
		{label: "Umbral de aviso", key: "warning_threshold", required: false, validator: validateQueueCap},
	}

	values := []string{
		cfg.GatewayID,
		cfg.CompanyID,
		cfg.CloudURL,
		webAccessMode,
		cfg.WebAuthToken,
		cfg.LogLevel,
		queueCap,
		warningThreshold,
	}

	for _, ant := range cfg.Antennas {
		fields = append(fields, settingsField{
			label:     "Protocolo antena " + ant.ID,
			key:       antennaProtocolFieldKey(ant.ID),
			required:  true,
			validator: validateAntennaProtocol,
		})
		values = append(values, string(effectiveAntennaProtocol(ant.Protocol)))
	}

	return fields, values
}

// copyConfig creates a deep copy of the config, preserving ALL fields.
func copyConfig(cfg *config.GatewayConfig) *config.GatewayConfig {
	if cfg == nil {
		return nil
	}

	// Copy all scalar fields
	cp := &config.GatewayConfig{
		GatewayID:                 cfg.GatewayID,
		CompanyID:                 cfg.CompanyID,
		CloudURL:                  cfg.CloudURL,
		GatewayCredentialFile:     cfg.GatewayCredentialFile,
		SyncInterval:              cfg.SyncInterval,
		BatchSize:                 cfg.BatchSize,
		MaxRetries:                cfg.MaxRetries,
		HealthPort:                cfg.HealthPort,
		DataPath:                  cfg.DataPath,
		ListenMode:                cfg.ListenMode,
		HeartbeatInterval:         cfg.HeartbeatInterval,
		HeartbeatSilenceThreshold: cfg.HeartbeatSilenceThreshold,
		AdaptiveDelayRecent:       cfg.AdaptiveDelayRecent,
		AdaptiveDelayRecentWindow: cfg.AdaptiveDelayRecentWindow,
		AdaptiveDelayStale:        cfg.AdaptiveDelayStale,
		AdaptiveDelayStaleWindow:  cfg.AdaptiveDelayStaleWindow,
		AdaptiveDelayAutoReading:  cfg.AdaptiveDelayAutoReading,
		ReconnectInitialBackoff:   cfg.ReconnectInitialBackoff,
		ReconnectMaxBackoff:       cfg.ReconnectMaxBackoff,
		SocketPath:                cfg.SocketPath,
		WebEnabled:                cfg.WebEnabled,
		WebPort:                   cfg.WebPort,
		WebAccessMode:             cfg.WebAccessMode,
		WebListenAddr:             cfg.WebListenAddr,
		WebAuthToken:              cfg.WebAuthToken,
		VPSAPIURL:                 cfg.VPSAPIURL,
		SyncToolsInterval:         cfg.SyncToolsInterval,
		ConfirmationRetryInterval: cfg.ConfirmationRetryInterval,
		LogLevel:                  cfg.LogLevel,
	}

	// Deep copy pointer fields
	if cfg.MaxPendingConfirmations != nil {
		val := *cfg.MaxPendingConfirmations
		cp.MaxPendingConfirmations = &val
	}
	if cfg.PendingWarningThreshold != nil {
		val := *cfg.PendingWarningThreshold
		cp.PendingWarningThreshold = &val
	}

	// Deep copy antennas slice
	if cfg.Antennas != nil {
		cp.Antennas = make([]config.AntennaConfig, len(cfg.Antennas))
		copy(cp.Antennas, cfg.Antennas)
	}

	return cp
}

// Init initializes the screen.
func (m SettingsScreenModel) Init() tea.Cmd {
	return nil
}

// Update handles messages.
func (m SettingsScreenModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	// Handle save confirmation dialog
	if m.promptMode == settingsPromptSaveConfirm {
		switch msg := msg.(type) {
		case tea.KeyMsg:
			switch {
			case msg.Type == tea.KeyRunes && (string(msg.Runes) == "y" || string(msg.Runes) == "Y"):
				m.promptMode = settingsPromptNone
				return m, func() tea.Msg { return settingsSaveMsg{} }
			case msg.Type == tea.KeyRunes && (string(msg.Runes) == "n" || string(msg.Runes) == "N"):
				m.promptMode = settingsPromptNone
				return m, nil
			case msg.Type == tea.KeyEsc:
				m.promptMode = settingsPromptNone
				return m, nil
			}
		}
		return m, nil
	}

	if m.promptMode == settingsPromptUnsavedExit {
		switch msg := msg.(type) {
		case tea.KeyMsg:
			switch {
			case msg.Type == tea.KeyRunes && (string(msg.Runes) == "y" || string(msg.Runes) == "Y"):
				m.promptMode = settingsPromptNone
				return m, func() tea.Msg { return settingsSaveMsg{leaveAfterSave: true} }
			case msg.Type == tea.KeyRunes && (string(msg.Runes) == "d" || string(msg.Runes) == "D"):
				m.promptMode = settingsPromptNone
				return m, func() tea.Msg { return settingsDiscardChangesMsg{} }
			case msg.Type == tea.KeyRunes && (string(msg.Runes) == "n" || string(msg.Runes) == "N"):
				m.promptMode = settingsPromptNone
				return m, func() tea.Msg { return settingsStayMsg{} }
			case msg.Type == tea.KeyEsc:
				m.promptMode = settingsPromptNone
				return m, func() tea.Msg { return settingsStayMsg{} }
			}
		}
		return m, nil
	}

	if saveErr, ok := msg.(error); ok {
		m.saveError = saveErr.Error()
		return m, nil
	}

	// Handle editing mode
	if m.editing {
		switch msg := msg.(type) {
		case tea.KeyMsg:
			switch msg.Type {
			case tea.KeyEsc:
				// Cancel editing, restore original value
				m.editing = false
				m.editBuffer = m.values[m.cursor]
				m.editError = ""
				return m, nil

			case tea.KeyEnter:
				// Validate and save
				if err := m.validateCurrentField(); err != nil {
					m.editError = err.Error()
					return m, nil
				}
				// Save the value
				if m.values[m.cursor] != m.editBuffer {
					m.values[m.cursor] = m.editBuffer
					m.hasChanges = true
				}
				m.editing = false
				m.editError = ""
				return m, nil

			case tea.KeyBackspace:
				if len(m.editBuffer) > 0 {
					m.editBuffer = m.editBuffer[:len(m.editBuffer)-1]
				}
				return m, nil

			default:
				// Add character to buffer
				if msg.Type == tea.KeyRunes {
					m.editBuffer += string(msg.Runes)
				}
				return m, nil
			}
		}
		return m, nil
	}

	// Handle normal navigation
	switch msg := msg.(type) {
	case tea.KeyMsg:
		if m.shouldRouteToAntennaEditor(msg) {
			before := m.antennaEditor.hasChanges
			m.antennaEditor = m.antennaEditor.Update(msg)
			if !before && m.antennaEditor.hasChanges {
				m.hasChanges = true
			}
			m.syncProtocolFieldsFromDraft()
			return m, nil
		}

		switch msg.Type {
		case tea.KeyUp:
			m.cursor = moveCursor(m.cursor, len(m.fields), -1)
		case tea.KeyDown:
			m.cursor = moveCursor(m.cursor, len(m.fields), 1)
		case tea.KeyTab:
			m.cursor = moveCursor(m.cursor, len(m.fields), 1)
		case tea.KeyShiftTab:
			m.cursor = moveCursor(m.cursor, len(m.fields), -1)
		case tea.KeyLeft:
			if m.isAntennaProtocolField() {
				m.cycleCurrentAntennaProtocol(-1)
			}
		case tea.KeyRight, tea.KeySpace:
			if m.isAntennaProtocolField() {
				m.cycleCurrentAntennaProtocol(1)
			}
		case tea.KeyEnter:
			if m.isAntennaProtocolField() {
				m.cycleCurrentAntennaProtocol(1)
				return m, nil
			}
			// Start editing the current field
			m.editing = true
			m.editBuffer = m.values[m.cursor]
			m.editError = ""
		case tea.KeyEsc:
			if m.hasChanges {
				m.promptMode = settingsPromptUnsavedExit
				return m, nil
			}
			m.saveError = ""
			// Go back to main menu
			return m, func() tea.Msg { return settingsBackMsg{} }
		default:
			// Handle rune keys (like 's' for save)
			if msg.Type == tea.KeyRunes && string(msg.Runes) == "j" {
				m.cursor = moveCursor(m.cursor, len(m.fields), 1)
			} else if msg.Type == tea.KeyRunes && string(msg.Runes) == "k" {
				m.cursor = moveCursor(m.cursor, len(m.fields), -1)
			} else if msg.Type == tea.KeyRunes && string(msg.Runes) == "s" {
				// Show save confirmation if there are changes
				if m.hasChanges {
					m.promptMode = settingsPromptSaveConfirm
				}
			}
		}
	}

	return m, nil
}

// CapturesKey reports whether Settings must receive msg instead of the shell:
// while a field or antenna form is being edited, a prompt is open, or ←/→
// cycle the protocol of the selected antenna field.
func (m SettingsScreenModel) CapturesKey(msg tea.KeyMsg) bool {
	if m.editing || m.promptMode != settingsPromptNone || m.antennaEditor.mode != antennaEditorModeList {
		return true
	}
	if msg.Type == tea.KeyLeft || msg.Type == tea.KeyRight {
		return m.isAntennaProtocolField()
	}
	return false
}

func (m SettingsScreenModel) shouldRouteToAntennaEditor(msg tea.KeyMsg) bool {
	if m.antennaEditor.mode != antennaEditorModeList {
		return true
	}
	switch msg.Type {
	case tea.KeyUp, tea.KeyDown, tea.KeyEnter:
		return m.isAntennaProtocolField() && len(m.antennaEditor.draft) > 0
	case tea.KeyRunes:
		switch string(msg.Runes) {
		case "a":
			return true
		case "e", "d", "j", "k":
			return m.isAntennaProtocolField() && len(m.antennaEditor.draft) > 0
		}
	}
	return false
}

// settingsGroup returns the box title a field is grouped under.
func settingsGroup(key string) string {
	switch {
	case key == "gateway_id" || key == "company_id":
		return "Gateway"
	case key == "cloud_url":
		return "VPS"
	case key == "web_access_mode" || key == "web_auth_token":
		return "Panel web"
	case strings.HasPrefix(key, "antenna_protocol:"):
		return "Protocolos"
	default:
		return "Registro y cola"
	}
}

// settingsLabelWidth is the label column inside a settings box.
const settingsLabelWidth = 24

// View renders the screen as bordered boxes. Every line fits the width set by
// SetSize (long values end in "…"); the shell clips the height around the
// first "▸", which is always the active cursor.
func (m SettingsScreenModel) View() string {
	width, _ := bodySize(m.width, m.height)
	if m.promptMode == settingsPromptSaveConfirm {
		return m.renderConfirmDialog()
	}
	if m.promptMode == settingsPromptUnsavedExit {
		return m.renderUnsavedExitDialog()
	}
	t := m.theme
	fieldCursor := m.antennaEditor.mode == antennaEditorModeList

	out := []string{t.Heading.Render("Configuración") + t.Dim.Render(" · cambios marcados con •")}
	var group string
	var rows []string
	flush := func() {
		if group != "" {
			out = append(out, Box(t, group, t.Heading, ColorBorderCtl, rows, width)...)
		}
		rows = nil
	}
	for i, field := range m.fields {
		if g := settingsGroup(field.key); g != group {
			flush()
			group = g
		}
		isSelected := i == m.cursor
		isChanged := m.values[i] != m.getOriginalValue(i)

		var value string
		switch {
		case m.editing && isSelected:
			value = m.styles.FieldEdit.Render(m.editBuffer + "█")
		case isChanged:
			value = m.styles.Changed.Render(m.values[i] + " •")
		default:
			value = m.styles.FieldValue.Render(m.values[i])
		}

		cursor := t.Base.Render("  ")
		label := m.styles.FieldLabel.Render(field.label)
		if isSelected && fieldCursor {
			cursor = m.styles.Selected.Render("▸ ")
			label = m.styles.Selected.Render(field.label)
		}
		rows = append(rows, cursor+PadRight(t, label, settingsLabelWidth)+value)

		if isSelected && m.editing && m.editError != "" {
			rows = append(rows, t.Base.Render("  ")+m.styles.FieldError.Render("✕ "+m.editError))
		}
	}
	flush()

	out = append(out, Box(t, "Editor de antenas", t.Heading, ColorBorderCtl, m.renderAntennaEditor(), width)...)

	if m.saveError != "" {
		out = append(out, m.styles.FieldError.Render("✕ Error al guardar: "+m.saveError))
	}
	out = append(out, m.styles.Help.Render(m.renderHelp()))
	return fitLines(out, width, 0)
}

// renderAntennaEditor returns the rows of the "Editor de antenas" box.
func (m SettingsScreenModel) renderAntennaEditor() []string {
	t := m.theme
	var rows []string
	add := func(row string) { rows = append(rows, strings.TrimSuffix(row, "\n")) }
	switch m.antennaEditor.mode {
	case antennaEditorModeForm:
		form := m.antennaEditor.form
		status := "Nueva antena"
		if m.antennaEditor.editingIdx >= 0 {
			statusID := form.id
			if statusID == "" && m.antennaEditor.editingIdx < len(m.antennaEditor.draft) {
				statusID = m.antennaEditor.draft[m.antennaEditor.editingIdx].ID
			}
			status = "Editando antena " + statusID
		}
		add(t.Heading.Render(status))
		add(m.renderAntennaFormField(antennaFormFieldID, "ID", form.id))
		add(m.renderAntennaFormField(antennaFormFieldIP, "IP", form.ip))
		add(m.renderAntennaFormField(antennaFormFieldPort, "Puerto", form.port))
		add(m.renderAntennaFormField(antennaFormFieldEnabled, "Habilitada", yesNo(form.enabled)))
		add(m.renderAntennaFormField(antennaFormFieldZone, "Zona", form.zone))
		add(m.renderAntennaFormField(antennaFormFieldProtocol, "Protocolo", string(effectiveAntennaProtocol(form.protocol))))
		if form.protocol == config.ProtocolChainway {
			for i, location := range form.locations {
				add(m.renderAntennaFormField(antennaFormFieldPort1Location+antennaFormField(i), fmt.Sprintf("Ubicación puerto %d", i+config.MinPortLocation), location))
			}
		}
		if m.antennaEditor.err != "" {
			add(m.styles.FieldError.Render("✕ " + m.antennaEditor.err))
		}
	case antennaEditorModeDeleteConfirm:
		if len(m.antennaEditor.draft) > 0 {
			add(m.styles.Confirm.Render(fmt.Sprintf("▸ ¿Eliminar antena %s? (y/n)", m.antennaEditor.draft[m.antennaEditor.cursor].ID)))
		}
	default:
		if len(m.antennaEditor.draft) == 0 {
			add(t.Dim.Render("Sin antenas configuradas"))
		}
		for i, ant := range m.antennaEditor.draft {
			status := "deshabilitada"
			if ant.Enabled {
				status = "habilitada"
			}
			cursor := "  "
			if i == m.antennaEditor.cursor {
				cursor = "▸ "
			}
			add(t.Text.Render(cursor + fmt.Sprintf("%s %s:%d (%s) Zona: %s Protocolo: %s", ant.ID, ant.IP, ant.Port, status, ant.Zone, effectiveAntennaProtocol(ant.Protocol))))
		}
	}
	return rows
}

func yesNo(v bool) string {
	if v {
		return "sí"
	}
	return "no"
}

func (m SettingsScreenModel) renderAntennaFormField(field antennaFormField, label string, value string) string {
	if m.antennaEditor.formCursor == field {
		return m.styles.Selected.Render("▸ "+fmt.Sprintf("%s: %s", label, value)) + "\n"
	}
	return "  " + fmt.Sprintf("%s: %s\n", label, value)
}

// renderHelp returns the help text based on current state. Keys never change;
// only the words describing them are localized.
func (m SettingsScreenModel) renderHelp() string {
	if m.antennaEditor.mode == antennaEditorModeForm {
		return "↑/k ↓/j campo  ←/→ protocolo  espacio alterna  enter guardar  esc cancelar"
	}
	if m.antennaEditor.mode == antennaEditorModeDeleteConfirm {
		return "y confirmar  n/esc cancelar"
	}
	if len(m.antennaEditor.draft) == 0 {
		return "a agregar antena  esc volver"
	}
	if m.editing {
		return "enter guardar  esc cancelar  escribí para editar"
	}
	if m.isAntennaProtocolField() {
		return "↑/k subir  ↓/j bajar  a agregar antena  e/enter editar  d eliminar  esc volver"
	}
	return "↑/k subir  ↓/j bajar  tab/shift+tab navegar  enter editar  s guardar  esc volver"
}

func (m SettingsScreenModel) isAntennaProtocolField() bool {
	if m.cursor < 0 || m.cursor >= len(m.fields) {
		return false
	}
	return strings.HasPrefix(m.fields[m.cursor].key, "antenna_protocol:")
}

func (m *SettingsScreenModel) cycleCurrentAntennaProtocol(delta int) {
	if !m.isAntennaProtocolField() {
		return
	}

	protocols := []string{string(config.ProtocolGeneric), string(config.ProtocolZebra), string(config.ProtocolChainway)}
	current := strings.ToLower(strings.TrimSpace(m.values[m.cursor]))
	currentIndex := 0
	for i, protocol := range protocols {
		if current == protocol {
			currentIndex = i
			break
		}
	}

	next := moveCursor(currentIndex, len(protocols), delta)
	if m.values[m.cursor] != protocols[next] {
		m.values[m.cursor] = protocols[next]
		m.hasChanges = true
		m.setDraftProtocol(m.fields[m.cursor].key, config.AntennaProtocol(protocols[next]))
	}
}

// setDraftProtocol writes a protocol selected in the settings list through to
// the staged antenna, clearing its port locations unless it is chainway.
func (m *SettingsScreenModel) setDraftProtocol(fieldKey string, protocol config.AntennaProtocol) {
	antennaID, ok := strings.CutPrefix(fieldKey, "antenna_protocol:")
	if !ok {
		return
	}
	for i := range m.antennaEditor.draft {
		if m.antennaEditor.draft[i].ID == antennaID {
			m.antennaEditor.draft[i].Protocol = protocol
			if protocol != config.ProtocolChainway {
				m.antennaEditor.draft[i].PortLocations = nil
			}
			return
		}
	}
}

// syncProtocolFieldsFromDraft refreshes the per-antenna protocol fields after
// the antenna editor staged a change, so GetConfig does not revert it.
func (m *SettingsScreenModel) syncProtocolFieldsFromDraft() {
	for i, field := range m.fields {
		antennaID, ok := strings.CutPrefix(field.key, "antenna_protocol:")
		if !ok {
			continue
		}
		for _, ant := range m.antennaEditor.draft {
			if ant.ID == antennaID {
				m.values[i] = string(effectiveAntennaProtocol(ant.Protocol))
				break
			}
		}
	}
}

// renderConfirmDialog renders the save confirmation dialog.
func (m SettingsScreenModel) renderConfirmDialog() string {
	t := m.theme
	return m.renderDialog("Guardar", []string{
		m.styles.Confirm.Render("¿Guardar cambios? (y/n)"),
		t.Key.Render("y") + t.Dim.Render(" guardar · ") + t.Key.Render("n/esc") + t.Dim.Render(" cancelar"),
	})
}

func (m SettingsScreenModel) renderUnsavedExitDialog() string {
	t := m.theme
	return m.renderDialog("Cambios sin guardar", []string{
		m.styles.Confirm.Render("Cambios sin guardar. ¿Guardar y salir?"),
		t.Key.Render("y") + t.Dim.Render(" guardar · ") + t.Key.Render("d") + t.Dim.Render(" descartar · ") +
			t.Key.Render("n") + t.Dim.Render(" quedarse"),
	})
}

// renderDialog centers a warning-bordered box in the body rectangle.
func (m SettingsScreenModel) renderDialog(title string, lines []string) string {
	t := m.theme
	width, height := bodySize(m.width, m.height)
	boxW := min(width, 50)
	box := Box(t, title, t.Heading, ColorWarning, lines, boxW)
	pad := t.Base.Render(strings.Repeat(" ", (width-boxW)/2))
	var out []string
	for range max(0, (height-len(box))/2) {
		out = append(out, "")
	}
	for _, l := range box {
		out = append(out, pad+l)
	}
	return fitLines(out, width, height)
}

// validateCurrentField validates the current edit buffer.
func (m SettingsScreenModel) validateCurrentField() error {
	if m.cursor >= len(m.fields) {
		return nil
	}

	field := m.fields[m.cursor]

	// Check required
	if field.required && strings.TrimSpace(m.editBuffer) == "" {
		return errors.New("no puede estar vacío")
	}

	// Run custom validator if present
	if field.validator != nil {
		return field.validator(m.editBuffer)
	}

	return nil
}

// getOriginalValue gets the original value for a field.
func (m SettingsScreenModel) getOriginalValue(idx int) string {
	if m.original == nil {
		return ""
	}

	if idx < 0 || idx >= len(m.fields) {
		return ""
	}

	field := m.fields[idx]
	switch field.key {
	case "gateway_id":
		return m.original.GatewayID
	case "company_id":
		return m.original.CompanyID
	case "cloud_url":
		return m.original.CloudURL
	case "web_access_mode":
		return m.original.WebAccessMode
	case "web_auth_token":
		return m.original.WebAuthToken
	case "log_level":
		return m.original.LogLevel
	case "queue_cap":
		if m.original.MaxPendingConfirmations != nil {
			return strconv.Itoa(*m.original.MaxPendingConfirmations)
		}
		return "10000"
	case "warning_threshold":
		if m.original.PendingWarningThreshold != nil {
			return strconv.Itoa(*m.original.PendingWarningThreshold)
		}
		return "1000"
	default:
		if antennaID, ok := strings.CutPrefix(field.key, "antenna_protocol:"); ok {
			for _, ant := range m.original.Antennas {
				if ant.ID == antennaID {
					return string(effectiveAntennaProtocol(ant.Protocol))
				}
			}
		}
	}
	return ""
}

// HasChanges returns true if any field has been modified.
func (m SettingsScreenModel) HasChanges() bool {
	return m.hasChanges || m.antennaEditor.hasChanges
}

// GetConfig returns the modified configuration.
func (m SettingsScreenModel) GetConfig() *config.GatewayConfig {
	cfg := copyConfig(m.original)

	cfg.GatewayID = m.values[0]
	cfg.CompanyID = m.values[1]
	cfg.CloudURL = m.values[2]
	cfg.WebAccessMode = m.values[3]
	cfg.WebAuthToken = m.values[4]
	cfg.LogLevel = m.values[5]

	if cfg.WebAccessMode == "local" {
		cfg.WebListenAddr = "127.0.0.1"
	} else if cfg.WebAccessMode == "lan" {
		cfg.WebListenAddr = "0.0.0.0"
	}

	// Parse queue cap
	if val, err := parseQueueCap(m.values[6]); err == nil {
		cfg.MaxPendingConfirmations = val
	}

	// Parse warning threshold
	if val, err := parseQueueCap(m.values[7]); err == nil {
		cfg.PendingWarningThreshold = val
	}

	cfg.Antennas = copyAntennas(m.antennaEditor.draft)

	for i, field := range m.fields {
		antennaID, ok := strings.CutPrefix(field.key, "antenna_protocol:")
		if !ok {
			continue
		}
		for antennaIdx := range cfg.Antennas {
			if cfg.Antennas[antennaIdx].ID == antennaID {
				cfg.Antennas[antennaIdx].Protocol = config.AntennaProtocol(strings.ToLower(strings.TrimSpace(m.values[i])))
				break
			}
		}
	}

	return cfg
}

// GetOriginalConfig returns the original unmodified configuration.
func (m SettingsScreenModel) GetOriginalConfig() *config.GatewayConfig {
	return m.original
}

// SetConfig updates the screen with a new configuration.
func (m *SettingsScreenModel) SetConfig(cfg *config.GatewayConfig) {
	if cfg == nil {
		return
	}

	m.config = cfg
	m.original = copyConfig(cfg)

	queueCap := "10000"
	if cfg.MaxPendingConfirmations != nil {
		if *cfg.MaxPendingConfirmations == 0 {
			queueCap = "0 (sin límite)"
		} else {
			queueCap = strconv.Itoa(*cfg.MaxPendingConfirmations)
		}
	}

	warningThreshold := "1000"
	if cfg.PendingWarningThreshold != nil {
		if *cfg.PendingWarningThreshold == 0 {
			warningThreshold = "0 (nunca)"
		} else {
			warningThreshold = strconv.Itoa(*cfg.PendingWarningThreshold)
		}
	}

	webAccessMode := cfg.WebAccessMode
	if webAccessMode == "" {
		webAccessMode = "local"
	}
	m.fields, m.values = settingsFieldsAndValues(cfg, queueCap, warningThreshold, webAccessMode)
	m.antennaEditor = newAntennaEditorModel(cfg.Antennas)
	if m.cursor >= len(m.fields) {
		m.cursor = len(m.fields) - 1
	}

	m.hasChanges = false
	m.editing = false
	m.editBuffer = ""
	m.editError = ""
	m.promptMode = settingsPromptNone
	m.saveError = ""
}

// SetSaveError sets the operator-visible save error message.
func (m *SettingsScreenModel) SetSaveError(err error) {
	if err == nil {
		m.saveError = ""
		return
	}
	m.saveError = err.Error()
}

// SetSize updates the screen dimensions.
func (m *SettingsScreenModel) SetSize(width, height int) {
	m.width = width
	m.height = height
}

// Validator functions

func validateNotEmpty(value string) error {
	if strings.TrimSpace(value) == "" {
		return errors.New("no puede estar vacío")
	}
	return nil
}

func validateWSSURL(value string) error {
	u, err := url.Parse(value)
	if err != nil {
		return errors.New("URL inválida")
	}
	if u.Scheme != "wss" {
		return errors.New("debe usar el esquema wss://")
	}
	return nil
}

func validateLogLevel(value string) error {
	validLevels := []string{"debug", "info", "warn", "error", ""}
	value = strings.ToLower(strings.TrimSpace(value))
	for _, level := range validLevels {
		if value == level {
			return nil
		}
	}
	return errors.New("debe ser: debug, info, warn, error")
}

func validateWebAccessMode(value string) error {
	mode := strings.ToLower(strings.TrimSpace(value))
	if mode == "local" || mode == "lan" {
		return nil
	}
	return errors.New("debe ser: local, lan")
}

func validateQueueCap(value string) error {
	// Handle special cases
	value = strings.ToLower(strings.TrimSpace(value))
	if strings.Contains(value, "unlimited") || strings.Contains(value, "never") ||
		strings.Contains(value, "sin límite") || strings.Contains(value, "nunca") {
		return nil
	}

	// Try to parse as integer
	if _, err := strconv.Atoi(value); err != nil {
		return errors.New("debe ser un número")
	}
	return nil
}

func validateAntennaProtocol(value string) error {
	protocol := config.AntennaProtocol(strings.ToLower(strings.TrimSpace(value)))
	if config.IsSupportedAntennaProtocol(protocol) {
		return nil
	}
	return errors.New("debe ser: generic, zebra, chainway")
}

func antennaProtocolFieldKey(antennaID string) string {
	return "antenna_protocol:" + antennaID
}

func effectiveAntennaProtocol(protocol config.AntennaProtocol) config.AntennaProtocol {
	if protocol == "" {
		return config.ProtocolGeneric
	}
	return protocol
}

// parseQueueCap parses a queue cap value string.
func parseQueueCap(value string) (*int, error) {
	value = strings.ToLower(strings.TrimSpace(value))

	// Handle special cases
	if strings.Contains(value, "unlimited") || value == "0 (never)" ||
		strings.Contains(value, "sin límite") || value == "0 (nunca)" {
		zero := 0
		return &zero, nil
	}

	// Remove any parenthetical text
	if idx := strings.Index(value, " "); idx != -1 {
		value = value[:idx]
	}

	// Parse integer
	val, err := strconv.Atoi(value)
	if err != nil {
		return nil, err
	}

	return &val, nil
}
