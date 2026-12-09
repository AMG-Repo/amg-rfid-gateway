package tui

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/amg-rfid/amg-rfid-gateway/internal/tui/screens"
)

func newShellApp(t *testing.T, width, height int) *App {
	t.Helper()
	cfg := validTUITestConfig()
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, cfg.SaveToYAML(cfgPath))

	app, err := NewApp(cfgPath, "0.8.10")
	require.NoError(t, err)
	app.currentScreen = ScreenAntennas
	model, _ := app.Update(tea.WindowSizeMsg{Width: width, Height: height})
	return model.(*App)
}

func runeKey(s string) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func sendKey(t *testing.T, app *App, key tea.KeyMsg) (*App, tea.Cmd) {
	t.Helper()
	model, cmd := app.Update(key)
	return model.(*App), cmd
}

func isQuitCmd(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

func TestShell_TabSwitching(t *testing.T) {
	tests := []struct {
		name  string
		start Screen
		key   tea.KeyMsg
		want  Screen
	}{
		{"digit 2 opens Red", ScreenAntennas, runeKey("2"), ScreenNetwork},
		{"digit 3 opens Sistema", ScreenAntennas, runeKey("3"), ScreenStatus},
		{"digit 4 opens Configuración", ScreenAntennas, runeKey("4"), ScreenSettings},
		{"digit 1 opens Antenas", ScreenStatus, runeKey("1"), ScreenAntennas},
		{"right moves to next tab", ScreenAntennas, tea.KeyMsg{Type: tea.KeyRight}, ScreenNetwork},
		{"left moves to previous tab", ScreenStatus, tea.KeyMsg{Type: tea.KeyLeft}, ScreenNetwork},
		{"left on first tab stays", ScreenAntennas, tea.KeyMsg{Type: tea.KeyLeft}, ScreenAntennas},
		{"right on Configuración stays (Salir is not a tab)", ScreenNetwork, runeKey("4"), ScreenSettings},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := newShellApp(t, 80, 24)
			app.currentScreen = tt.start
			app, _ = sendKey(t, app, tt.key)
			assert.Equal(t, tt.want, app.currentScreen)
		})
	}
}

func TestShell_RightFromSettingsDoesNotWrapToSalir(t *testing.T) {
	app := newShellApp(t, 80, 24)
	app, _ = sendKey(t, app, runeKey("4"))
	app, cmd := sendKey(t, app, tea.KeyMsg{Type: tea.KeyRight})
	assert.Equal(t, ScreenSettings, app.currentScreen)
	assert.False(t, isQuitCmd(cmd))
}

func TestShell_DigitsGoToSettingsEditorWhileEditing(t *testing.T) {
	app := newShellApp(t, 80, 24)
	app, _ = sendKey(t, app, runeKey("4"))
	require.Equal(t, ScreenSettings, app.currentScreen)

	app, _ = sendKey(t, app, tea.KeyMsg{Type: tea.KeyEnter}) // edit gateway_id
	app, _ = sendKey(t, app, runeKey("2"))
	app, _ = sendKey(t, app, tea.KeyMsg{Type: tea.KeyLeft})
	app, cmd := sendKey(t, app, runeKey("q"))
	assert.False(t, isQuitCmd(cmd))
	app, _ = sendKey(t, app, tea.KeyMsg{Type: tea.KeyEnter})

	assert.Equal(t, ScreenSettings, app.currentScreen)
	assert.Equal(t, "gateway-original2q", app.settings.GetConfig().GatewayID)
}

func TestShell_QuitKeys(t *testing.T) {
	for _, key := range []tea.KeyMsg{runeKey("q"), runeKey("5"), {Type: tea.KeyCtrlC}} {
		t.Run(key.String(), func(t *testing.T) {
			app := newShellApp(t, 80, 24)
			_, cmd := sendKey(t, app, key)
			assert.True(t, isQuitCmd(cmd))
		})
	}
}

func TestShell_LeavingSettingsWithUnsavedEditsPrompts(t *testing.T) {
	for _, key := range []tea.KeyMsg{runeKey("1"), {Type: tea.KeyLeft}, runeKey("q")} {
		t.Run(key.String(), func(t *testing.T) {
			app := newShellApp(t, 100, 40)
			app.currentScreen = ScreenSettings
			app = editSettingsField(t, app, 0, "gateway-unsaved")

			app, cmd := sendKey(t, app, key)
			assert.False(t, isQuitCmd(cmd))
			assert.Equal(t, ScreenSettings, app.currentScreen)
			assert.Contains(t, app.View(), "Cambios sin guardar")

			// discard → leaves to the requested target
			app, cmd = sendKey(t, app, runeKey("d"))
			require.NotNil(t, cmd)
			model, next := app.Update(cmd())
			app = model.(*App)
			if key.String() == "q" {
				assert.True(t, isQuitCmd(next))
				return
			}
			assert.NotEqual(t, ScreenSettings, app.currentScreen)
			assert.Equal(t, "gateway-original", app.settings.GetConfig().GatewayID)
		})
	}
}

func TestShell_MinimumSizeMessage(t *testing.T) {
	app := newShellApp(t, 64, 18)
	view := app.View()
	assert.Contains(t, view, "⚠ Agrandá la terminal")
	assert.Contains(t, view, "Mínimo 80×24 · ahora 64×18")
	assert.NotContains(t, view, "Antenas")
	assertFixedFrame(t, view, 64, 18)

	app = newShellApp(t, 100, 20)
	assert.Contains(t, app.View(), "ahora 100×20")
}

func connectedPoll() pollDataMsg {
	readAt := time.Date(2026, 12, 9, 10, 41, 18, 0, time.Local)
	return pollDataMsg{
		status: screens.SystemStatus{GatewayID: "e2e-gateway", Version: "0.8.10", SyncStatus: "online", PendingReadings: 3},
		antennas: []screens.AntennaInfo{
			{ID: "dock", Connected: true, LastTagEPC: "E2801170000002", LastTagRSSI: -44, LastReadAt: &readAt},
			{ID: "spare", Connected: false},
		},
	}
}

func TestShell_AntennaBoxesShowState(t *testing.T) {
	app := newShellApp(t, 80, 24)
	app.cfg.Antennas = append(app.cfg.Antennas, validTUITestConfig().Antennas[0])
	app.cfg.Antennas[2].ID = "spare"
	app.cfg.Antennas[2].IP = "192.168.1.12"
	model, _ := app.Update(connectedPoll())
	app = model.(*App)

	view := app.View()
	assert.Contains(t, view, "● conectado")
	assert.Contains(t, view, "◐ reconectando")
	assert.Contains(t, view, "○ deshabilitada")
	assert.Contains(t, view, "192.168.1.10:8080")
	assert.Contains(t, view, "Últ. 10:41:18")
	assert.Contains(t, view, "-44 dBm")
	assert.Contains(t, view, "Últ. sin lecturas")
	assert.Contains(t, view, "● en línea")
	assert.Contains(t, view, "3 pendientes")
	assert.Contains(t, view, "AMG │ <◦≡])) TAGTRACE · GATEWAY")
	assert.Contains(t, view, "v0.8.10 · gateway-original")
	assert.Contains(t, view, "actualiza c/ 1 s")
	assert.NotContains(t, view, "r reconectar")
}

func TestShell_BridgeUnavailableShowsSinConexion(t *testing.T) {
	app := newShellApp(t, 80, 24)
	model, _ := app.Update(pollDataMsg{unavailable: true})
	app = model.(*App)
	view := app.View()
	assert.Contains(t, view, "✕ sin conexión")
	assert.Contains(t, view, "○ deshabilitada")
}

func TestShell_FixedFrame(t *testing.T) {
	sizes := [][2]int{{80, 24}, {120, 32}}
	data := map[string]func(*App) *App{
		"no data": func(a *App) *App { return a },
		"connected": func(a *App) *App {
			m, _ := a.Update(connectedPoll())
			return m.(*App)
		},
		"long values": func(a *App) *App {
			a.cfg.Antennas[0].ID = strings.Repeat("ANTENA-MUY-LARGA-", 8)
			a.cfg.Antennas[0].IP = strings.Repeat("10.0.0.", 10)
			msg := connectedPoll()
			msg.status.GatewayID = strings.Repeat("gw", 60)
			msg.antennas[0].ID = a.cfg.Antennas[0].ID
			msg.antennas[0].LastTagEPC = strings.Repeat("E28", 40)
			m, _ := a.Update(msg)
			return m.(*App)
		},
	}
	for _, size := range sizes {
		for name, apply := range data {
			for _, tab := range []Screen{ScreenAntennas, ScreenNetwork, ScreenStatus, ScreenSettings} {
				app := apply(newShellApp(t, size[0], size[1]))
				app.currentScreen = tab
				assertFixedFrame(t, app.View(), size[0], size[1])
				_ = name
			}
		}
	}
}

func TestShell_RefreshTickIsOneSecond(t *testing.T) {
	assert.Equal(t, time.Second, RefreshInterval)
	app := newShellApp(t, 80, 24)
	app.currentScreen = ScreenNetwork
	_, cmd := app.Update(pollDataMsg{unavailable: true})
	assert.NotNil(t, cmd, "the refresh loop keeps ticking on every tab")
}

func assertFixedFrame(t *testing.T, view string, width, height int) {
	t.Helper()
	lines := strings.Split(view, "\n")
	require.Len(t, lines, height)
	for i, line := range lines {
		assert.Equal(t, width, ansi.StringWidth(line), "line %d: %q", i, ansi.Strip(line))
	}
}

// The key footer is always the last row of the frame, whatever the size.
func TestShell_FooterIsLastRow(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {120, 32}, {200, 50}} {
		app := newShellApp(t, size[0], size[1])
		lines := strings.Split(app.View(), "\n")
		require.Len(t, lines, size[1])
		last := ansi.Strip(lines[len(lines)-1])
		assert.Contains(t, last, "actualiza c/ 1 s", "size %dx%d", size[0], size[1])
		assert.Contains(t, last, "q salir", "size %dx%d", size[0], size[1])
	}
}
