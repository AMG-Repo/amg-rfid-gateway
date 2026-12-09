package tui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/amg-rfid/amg-rfid-gateway/internal/config"
	"github.com/amg-rfid/amg-rfid-gateway/internal/tui/screens"
)

func TestNewAppUsesConfiguredBridgeSocketPath(t *testing.T) {
	const socketPath = "/run/amg-rfid-gateway/tui.sock"

	configPath := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(configPath, []byte("socket_path: "+socketPath+"\n"), 0o600))

	app, err := NewApp(configPath, "test")
	require.NoError(t, err)
	assert.Equal(t, socketPath, app.bridgeClient.socketPath)
}

func TestApp_SettingsResizeReachesSettingsScreen(t *testing.T) {
	cfg := validTUITestConfig()
	app := &App{settings: screens.NewSettingsScreen(cfg)}

	newModel, _ := app.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	app = newModel.(*App)

	view := app.settings.View()
	assert.NotContains(t, view, "Loading")
}

func TestApp_SettingsProtocolEditRoundTripsAfterSave(t *testing.T) {
	cfg := validTUITestConfig()
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, cfg.SaveToYAML(configPath))

	app := &App{
		currentScreen: ScreenSettings,
		settings:      screens.NewSettingsScreen(cfg),
		cfg:           cfg,
		configPath:    configPath,
	}

	for range 8 {
		newModel, _ := app.Update(tea.KeyMsg{Type: tea.KeyDown})
		app = newModel.(*App)
	}

	newModel, _ := app.Update(tea.KeyMsg{Type: tea.KeyRight})
	app = newModel.(*App)
	app = saveSettingsChanges(t, app, true)

	loaded, err := config.LoadFromYAML(configPath)
	require.NoError(t, err)
	require.Len(t, loaded.Antennas, 2)
	assert.Equal(t, config.ProtocolZebra, loaded.Antennas[0].Protocol)
	assert.Equal(t, config.ProtocolGeneric, loaded.Antennas[1].Protocol)
	assert.Equal(t, "192.168.1.10", loaded.Antennas[0].IP)
	assert.Equal(t, "entrada", loaded.Antennas[0].Zone)
	assert.Equal(t, "gateway-original", loaded.GatewayID)

	app.settings.SetSize(100, 25)
	assert.Contains(t, app.settings.View(), "zebra")
}

func TestApp_SettingsProtocolSelectorRegression(t *testing.T) {
	tests := []struct {
		name               string
		loadConfig         func(t *testing.T, path string) *config.GatewayConfig
		edit               func(t *testing.T, app *App) *App
		save               bool
		wantProtocols      []config.AntennaProtocol
		wantViewContains   string
		wantViewNotContain string
	}{
		{
			name: "selector only cycles generic and zebra",
			loadConfig: func(t *testing.T, _ string) *config.GatewayConfig {
				return validTUITestConfig()
			},
			edit: func(t *testing.T, app *App) *App {
				app = moveCursorToAntennaFields(t, app)
				newModel, _ := app.Update(tea.KeyMsg{Type: tea.KeyRight})
				return newModel.(*App)
			},
			save:               true,
			wantProtocols:      []config.AntennaProtocol{config.ProtocolZebra, config.ProtocolGeneric},
			wantViewContains:   "zebra",
			wantViewNotContain: "foo",
		},
		{
			name: "legacy missing protocol displays generic by default",
			loadConfig: func(t *testing.T, path string) *config.GatewayConfig {
				legacyYAML := "gateway_id: gateway-original\ncompany_id: company-original\ncloud_url: wss://example.com\ngateway_credential_file: /etc/amg-rfid-gateway/gateway.secret\nvps_api_url: https://vps.example.com\nlog_level: info\nantennas:\n  - id: dock\n    ip: 192.168.1.10\n    port: 8080\n    enabled: true\n    zone: entrada\n"
				require.NoError(t, os.WriteFile(path, []byte(legacyYAML), 0o644))
				cfg, err := config.LoadFromYAML(path)
				require.NoError(t, err)
				return cfg
			},
			edit:             func(t *testing.T, app *App) *App { return app },
			save:             false,
			wantProtocols:    []config.AntennaProtocol{config.ProtocolGeneric},
			wantViewContains: "generic",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			configPath := filepath.Join(t.TempDir(), "config.yaml")
			cfg := tt.loadConfig(t, configPath)
			require.NoError(t, cfg.SaveToYAML(configPath))

			app := &App{currentScreen: ScreenSettings, settings: screens.NewSettingsScreen(cfg), cfg: cfg, configPath: configPath}
			app.settings.SetSize(100, 25)
			app = tt.edit(t, app)
			if tt.save {
				app = saveSettingsChanges(t, app, true)
			}

			loaded, err := config.LoadFromYAML(configPath)
			require.NoError(t, err)
			require.Len(t, loaded.Antennas, len(tt.wantProtocols))
			for i, wantProtocol := range tt.wantProtocols {
				assert.Equal(t, wantProtocol, loaded.Antennas[i].Protocol)
			}
			view := app.settings.View()
			assert.Contains(t, view, tt.wantViewContains)
			if tt.wantViewNotContain != "" {
				assert.NotContains(t, view, tt.wantViewNotContain)
			}
		})
	}
}

func TestApp_SettingsExplicitSaveControlsPersistence(t *testing.T) {
	tests := []struct {
		name              string
		edit              func(t *testing.T, app *App) *App
		save              bool
		wantSaveCommand   bool
		wantGatewayID     string
		wantScreenGateway string
	}{
		{
			name: "editing a valid field marks dirty without persisting",
			edit: func(t *testing.T, app *App) *App {
				return editSettingsField(t, app, 0, "gateway-edited")
			},
			wantGatewayID:     "gateway-original",
			wantScreenGateway: "gateway-edited",
		},
		{
			name: "save intent plus confirmation persists edited field",
			edit: func(t *testing.T, app *App) *App {
				return editSettingsField(t, app, 0, "gateway-saved")
			},
			save:              true,
			wantSaveCommand:   true,
			wantGatewayID:     "gateway-saved",
			wantScreenGateway: "gateway-saved",
		},
		{
			name: "invalid edit cannot be committed or persisted",
			edit: func(t *testing.T, app *App) *App {
				return attemptInvalidSettingsFieldEdit(t, app, 2, "http://not-secure.example.com")
			},
			save:              true,
			wantSaveCommand:   false,
			wantGatewayID:     "gateway-original",
			wantScreenGateway: "gateway-original",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validTUITestConfig()
			configPath := filepath.Join(t.TempDir(), "config.yaml")
			require.NoError(t, cfg.SaveToYAML(configPath))

			app := &App{
				currentScreen: ScreenSettings,
				settings:      screens.NewSettingsScreen(cfg),
				cfg:           cfg,
				configPath:    configPath,
			}

			app = tt.edit(t, app)

			if tt.save {
				app = saveSettingsChanges(t, app, tt.wantSaveCommand)
			}

			loaded, err := config.LoadFromYAML(configPath)
			require.NoError(t, err)
			assert.Equal(t, tt.wantGatewayID, loaded.GatewayID)
			assert.Equal(t, tt.wantScreenGateway, app.settings.GetConfig().GatewayID)
		})
	}
}

func TestApp_SettingsUnsavedExitProtection(t *testing.T) {
	tests := []struct {
		name          string
		decisionKey   tea.KeyMsg
		wantScreen    Screen
		wantPersisted string
		wantVisible   string
	}{
		{
			name:          "save confirms changes and leaves settings",
			decisionKey:   tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")},
			wantScreen:    ScreenAntennas,
			wantPersisted: "gateway-unsaved",
			wantVisible:   "gateway-unsaved",
		},
		{
			name:          "discard leaves settings without saving",
			decisionKey:   tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("d")},
			wantScreen:    ScreenAntennas,
			wantPersisted: "gateway-original",
			wantVisible:   "gateway-original",
		},
		{
			name:          "stay cancels navigation and keeps unsaved edit visible",
			decisionKey:   tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("n")},
			wantScreen:    ScreenSettings,
			wantPersisted: "gateway-original",
			wantVisible:   "gateway-unsaved",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validTUITestConfig()
			configPath := filepath.Join(t.TempDir(), "config.yaml")
			require.NoError(t, cfg.SaveToYAML(configPath))

			app := &App{
				currentScreen: ScreenSettings,
				settings:      screens.NewSettingsScreen(cfg),
				cfg:           cfg,
				configPath:    configPath,
			}

			app = editSettingsField(t, app, 0, "gateway-unsaved")
			newModel, cmd := app.Update(tea.KeyMsg{Type: tea.KeyEsc})
			app = newModel.(*App)
			require.Nil(t, cmd)
			require.Equal(t, ScreenSettings, app.currentScreen)

			newModel, cmd = app.Update(tt.decisionKey)
			app = newModel.(*App)
			if cmd != nil {
				newModel, _ = app.Update(cmd())
				app = newModel.(*App)
			}

			loaded, err := config.LoadFromYAML(configPath)
			require.NoError(t, err)
			assert.Equal(t, tt.wantPersisted, loaded.GatewayID)
			assert.Equal(t, tt.wantScreen, app.currentScreen)
			assert.Equal(t, tt.wantVisible, app.settings.GetConfig().GatewayID)
		})
	}
}

func TestApp_SettingsUnsavedExitSaveValidationFailurePreservesEdits(t *testing.T) {
	cfg := validTUITestConfig()
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, cfg.SaveToYAML(configPath))

	app := &App{
		currentScreen: ScreenSettings,
		settings:      screens.NewSettingsScreen(cfg),
		cfg:           cfg,
		configPath:    configPath,
	}

	app = editSettingsField(t, app, 1, "")
	newModel, cmd := app.Update(tea.KeyMsg{Type: tea.KeyEsc})
	app = newModel.(*App)
	require.Nil(t, cmd)
	require.Equal(t, ScreenSettings, app.currentScreen)

	newModel, cmd = app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	app = newModel.(*App)
	require.NotNil(t, cmd)

	newModel, _ = app.Update(cmd())
	app = newModel.(*App)

	loaded, err := config.LoadFromYAML(configPath)
	require.NoError(t, err)
	assert.Equal(t, "company-original", loaded.CompanyID)
	assert.Equal(t, ScreenSettings, app.currentScreen)
	assert.Empty(t, app.settings.GetConfig().CompanyID)
}

func TestApp_SettingsSaveIntentWithAntennaCRUDDrafts(t *testing.T) {
	tests := []struct {
		name              string
		edit              func(t *testing.T, app *App) *App
		save              bool
		wantSavedIDs      []string
		wantCurrentScreen Screen
		wantErrorContains string
	}{
		{
			name: "invalid antenna edit stays in settings and does not persist",
			edit: func(t *testing.T, app *App) *App {
				app = addAntenna(t, app, "yard", "192.168.1.20", "9090", true, "yard", config.ProtocolGeneric)
				return editSettingsField(t, app, 1, "")
			},
			save:              true,
			wantSavedIDs:      []string{"dock", "exit"},
			wantCurrentScreen: ScreenSettings,
			wantErrorContains: "company_id cannot be empty",
		},
		{
			name: "valid antenna create persists after save",
			edit: func(t *testing.T, app *App) *App {
				return addAntenna(t, app, "yard", "192.168.1.20", "9090", true, "yard", config.ProtocolZebra)
			},
			save:              true,
			wantSavedIDs:      []string{"dock", "exit", "yard"},
			wantCurrentScreen: ScreenSettings,
		},
		{
			name: "valid antenna edit persists after save",
			edit: func(t *testing.T, app *App) *App {
				return editAntennaByIndex(t, app, 1, "exit", "192.168.1.44", "8081", false, "salida", config.ProtocolGeneric)
			},
			save:              true,
			wantSavedIDs:      []string{"dock", "exit"},
			wantCurrentScreen: ScreenSettings,
		},
		{
			name: "valid antenna delete persists after save",
			edit: func(t *testing.T, app *App) *App {
				return deleteAntennaByIndex(t, app, 1)
			},
			save:              true,
			wantSavedIDs:      []string{"dock"},
			wantCurrentScreen: ScreenSettings,
		},
		{
			name: "discard while antennas dirty keeps persisted config unchanged",
			edit: func(t *testing.T, app *App) *App {
				return addAntenna(t, app, "temp", "192.168.1.30", "9091", true, "temp", config.ProtocolGeneric)
			},
			save:              false,
			wantSavedIDs:      []string{"dock", "exit"},
			wantCurrentScreen: ScreenAntennas,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validTUITestConfig()
			configPath := filepath.Join(t.TempDir(), "config.yaml")
			require.NoError(t, cfg.SaveToYAML(configPath))

			app := &App{currentScreen: ScreenSettings, settings: screens.NewSettingsScreen(cfg), cfg: cfg, configPath: configPath}
			app.settings.SetSize(100, 30)
			app = tt.edit(t, app)

			if tt.save {
				app = saveSettingsChanges(t, app, true)
			} else {
				newModel, _ := app.Update(tea.KeyMsg{Type: tea.KeyEsc})
				app = newModel.(*App)
				newModel, cmd := app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("d")})
				app = newModel.(*App)
				require.NotNil(t, cmd)
				newModel, _ = app.Update(cmd())
				app = newModel.(*App)
			}

			loaded, err := config.LoadFromYAML(configPath)
			require.NoError(t, err)
			assert.Equal(t, tt.wantSavedIDs, antennaIDs(loaded.Antennas))
			assert.Equal(t, tt.wantCurrentScreen, app.currentScreen)
			if tt.wantErrorContains != "" {
				assert.Contains(t, app.settings.View(), tt.wantErrorContains)
			}
		})
	}
}

func TestApp_SettingsEscWithoutUnsavedChangesGoesBack(t *testing.T) {
	cfg := validTUITestConfig()
	app := &App{
		currentScreen: ScreenSettings,
		settings:      screens.NewSettingsScreen(cfg),
		cfg:           cfg,
	}

	newModel, cmd := app.Update(tea.KeyMsg{Type: tea.KeyEsc})
	app = newModel.(*App)
	if cmd != nil {
		newModel, _ = app.Update(cmd())
		app = newModel.(*App)
	}

	assert.Equal(t, ScreenAntennas, app.currentScreen)
}

func TestApp_PollDataStatusUptimeUpdatesStatusScreen(t *testing.T) {
	app := &App{
		currentScreen: ScreenAntennas,
		status:        screens.NewStatusScreen(),
	}

	newModel, cmd := app.Update(pollDataMsg{
		status: screens.SystemStatus{
			GatewayID: "gateway-polled",
			Uptime:    time.Hour + 23*time.Minute,
		},
	})
	app = newModel.(*App)

	require.NotNil(t, cmd, "the 1 s refresh loop schedules the next tick")
	assert.Equal(t, time.Hour+23*time.Minute, app.lastStatus.Uptime)
	assert.Equal(t, time.Hour+23*time.Minute, app.status.GetStatus().Uptime)
	assert.Contains(t, app.status.View(), "1h 23m")
}

func validTUITestConfig() *config.GatewayConfig {
	maxPending := 10000
	warning := 1000
	return &config.GatewayConfig{
		GatewayID:               "gateway-original",
		CompanyID:               "company-original",
		CloudURL:                "wss://example.com",
		GatewayCredentialFile:   "/etc/amg-rfid-gateway/gateway.secret",
		SyncInterval:            30,
		BatchSize:               100,
		MaxRetries:              5,
		HealthPort:              8080,
		DataPath:                "/tmp/amg-rfid-gateway-test",
		ListenMode:              "auto",
		WebEnabled:              true,
		WebPort:                 9090,
		WebAccessMode:           "local",
		WebListenAddr:           "127.0.0.1",
		WebAuthToken:            "token",
		VPSAPIURL:               "https://vps.example.com",
		MaxPendingConfirmations: &maxPending,
		PendingWarningThreshold: &warning,
		LogLevel:                "info",
		Antennas: []config.AntennaConfig{
			{ID: "dock", IP: "192.168.1.10", Port: 8080, Enabled: true, Zone: "entrada", Protocol: config.ProtocolGeneric},
			{ID: "exit", IP: "192.168.1.11", Port: 8081, Enabled: false, Zone: "salida", Protocol: config.ProtocolGeneric},
		},
	}
}

func editSettingsField(t *testing.T, app *App, field int, value string) *App {
	t.Helper()
	app.settings = screens.NewSettingsScreen(app.cfg)
	app.settings.SetSize(100, 25)
	for range field {
		newModel, _ := app.Update(tea.KeyMsg{Type: tea.KeyDown})
		app = newModel.(*App)
	}
	newModel, _ := app.Update(tea.KeyMsg{Type: tea.KeyEnter})
	app = newModel.(*App)
	for range len(currentSettingsFieldValue(t, app, field)) {
		newModel, _ = app.Update(tea.KeyMsg{Type: tea.KeyBackspace})
		app = newModel.(*App)
	}
	newModel, _ = app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(value)})
	app = newModel.(*App)
	newModel, _ = app.Update(tea.KeyMsg{Type: tea.KeyEnter})
	app = newModel.(*App)
	return app
}

func currentSettingsFieldValue(t *testing.T, app *App, field int) string {
	t.Helper()
	cfg := app.settings.GetConfig()
	switch field {
	case 0:
		return cfg.GatewayID
	case 1:
		return cfg.CompanyID
	case 2:
		return cfg.CloudURL
	case 3:
		return cfg.WebAccessMode
	case 4:
		return cfg.WebAuthToken
	case 5:
		return cfg.LogLevel
	default:
		t.Fatalf("field %d is not supported by test helper", field)
		return ""
	}
}

func attemptInvalidSettingsFieldEdit(t *testing.T, app *App, field int, value string) *App {
	t.Helper()
	return editSettingsField(t, app, field, value)
}

func saveSettingsChanges(t *testing.T, app *App, wantSaveCommand bool) *App {
	t.Helper()
	newModel, _ := app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	app = newModel.(*App)
	newModel, cmd := app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	app = newModel.(*App)
	if !wantSaveCommand {
		require.Nil(t, cmd)
		return app
	}
	require.NotNil(t, cmd)
	newModel, _ = app.Update(cmd())
	app = newModel.(*App)
	return app
}

func addAntenna(t *testing.T, app *App, id, ip, port string, enabled bool, zone string, protocol config.AntennaProtocol) *App {
	t.Helper()
	newModel, _ := app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a")})
	app = newModel.(*App)
	return fillAntennaForm(t, app, id, ip, port, enabled, zone, protocol)
}

func editAntennaByIndex(t *testing.T, app *App, idx int, id, ip, port string, enabled bool, zone string, protocol config.AntennaProtocol) *App {
	t.Helper()
	app = moveCursorToAntennaFields(t, app)
	for range idx {
		newModel, _ := app.Update(tea.KeyMsg{Type: tea.KeyDown})
		app = newModel.(*App)
	}
	newModel, _ := app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("e")})
	app = newModel.(*App)
	return fillAntennaForm(t, app, id, ip, port, enabled, zone, protocol)
}

func deleteAntennaByIndex(t *testing.T, app *App, idx int) *App {
	t.Helper()
	app = moveCursorToAntennaFields(t, app)
	for range idx {
		newModel, _ := app.Update(tea.KeyMsg{Type: tea.KeyDown})
		app = newModel.(*App)
	}
	newModel, _ := app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("d")})
	app = newModel.(*App)
	newModel, _ = app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	return newModel.(*App)
}

func fillAntennaForm(t *testing.T, app *App, id, ip, port string, enabled bool, zone string, protocol config.AntennaProtocol) *App {
	t.Helper()
	setField := func(value string) {
		for range 40 {
			newModel, _ := app.Update(tea.KeyMsg{Type: tea.KeyBackspace})
			app = newModel.(*App)
		}
		if value != "" {
			newModel, _ := app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(value)})
			app = newModel.(*App)
		}
		newModel, _ := app.Update(tea.KeyMsg{Type: tea.KeyDown})
		app = newModel.(*App)
	}

	setField(id)
	setField(ip)
	setField(port)
	if !enabled {
		newModel, _ := app.Update(tea.KeyMsg{Type: tea.KeyRight})
		app = newModel.(*App)
	}
	newModel, _ := app.Update(tea.KeyMsg{Type: tea.KeyDown})
	app = newModel.(*App)
	setField(zone)
	if protocol == config.ProtocolZebra {
		newModel, _ := app.Update(tea.KeyMsg{Type: tea.KeyRight})
		app = newModel.(*App)
	}
	newModel, _ = app.Update(tea.KeyMsg{Type: tea.KeyUp})
	app = newModel.(*App)
	newModel, _ = app.Update(tea.KeyMsg{Type: tea.KeyEnter})
	return newModel.(*App)
}

func antennaIDs(antennas []config.AntennaConfig) []string {
	ids := make([]string, 0, len(antennas))
	for _, ant := range antennas {
		ids = append(ids, ant.ID)
	}
	return ids
}

func moveCursorToAntennaFields(t *testing.T, app *App) *App {
	t.Helper()
	for range 8 {
		newModel, _ := app.Update(tea.KeyMsg{Type: tea.KeyDown})
		app = newModel.(*App)
	}
	return app
}
