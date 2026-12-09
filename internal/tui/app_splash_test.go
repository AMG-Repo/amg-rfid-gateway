package tui

import (
	"path/filepath"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newSplashApp(t *testing.T, width, height int) *App {
	t.Helper()
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, validTUITestConfig().SaveToYAML(cfgPath))
	app, err := NewApp(cfgPath, "0.8.10")
	require.NoError(t, err)
	require.Equal(t, ScreenSplash, app.currentScreen)
	model, _ := app.Update(tea.WindowSizeMsg{Width: width, Height: height})
	return model.(*App)
}

func update(app *App, msg tea.Msg) (*App, tea.Cmd) {
	m, cmd := app.Update(msg)
	return m.(*App), cmd
}

func TestSplash_LoadingThenReady(t *testing.T) {
	app := newSplashApp(t, 80, 24)
	view := ansi.Strip(app.View())
	assert.Contains(t, view, "AMG │ <◦≡])) TAGTRACE · GATEWAY")
	assert.Contains(t, view, "v0.8.10")
	assert.Contains(t, view, "gateway-original")
	assert.Contains(t, view, "config.yaml")
	assert.Contains(t, view, "… conectando…")
	assert.Contains(t, view, "Cargando · q salir")

	app, _ = update(app, connectedPoll())
	view = ansi.Strip(app.View())
	assert.Contains(t, view, "● en línea")
	assert.Contains(t, view, "Lectores")
	assert.Contains(t, view, "1 conectados de 2")
	assert.Contains(t, view, "Enter continuar · se abre solo en 2 s · q salir")
	assert.NotContains(t, view, "Cargando")
}

func TestSplash_SingleReaderAndFailures(t *testing.T) {
	app := newSplashApp(t, 80, 24)
	app.cfg.Antennas = app.cfg.Antennas[:1]
	app, _ = update(app, connectedPoll())
	assert.Contains(t, ansi.Strip(app.View()), "Lector dock")
	assert.Contains(t, ansi.Strip(app.View()), "● conectado")

	app, _ = update(app, pollDataMsg{unavailable: true})
	view := ansi.Strip(app.View())
	assert.Contains(t, view, "VPS             ✕ sin conexión")
	assert.Contains(t, view, "Enter continuar")
}

func TestSplash_EnterAndTickAdvanceEvenWhenVPSFailed(t *testing.T) {
	app := newSplashApp(t, 80, 24)
	app, _ = update(app, pollDataMsg{unavailable: true})
	app, _ = update(app, tea.KeyMsg{Type: tea.KeyEnter})
	assert.Equal(t, ScreenAntennas, app.currentScreen)

	app = newSplashApp(t, 80, 24)
	app, _ = update(app, pollDataMsg{unavailable: true})
	tick := app.splash.Init()()
	app, _ = update(app, tick)
	assert.Equal(t, ScreenAntennas, app.currentScreen)
}

func TestSplash_QQuits(t *testing.T) {
	app := newSplashApp(t, 80, 24)
	_, cmd := update(app, runeKey("q"))
	assert.True(t, isQuitCmd(cmd))
}

func TestSplash_FixedFrameAndResizeNotice(t *testing.T) {
	for _, s := range [][2]int{{80, 24}, {120, 32}} {
		app := newSplashApp(t, s[0], s[1])
		assertFixedFrame(t, app.View(), s[0], s[1])
		app, _ = update(app, connectedPoll())
		assertFixedFrame(t, app.View(), s[0], s[1])
	}
	app := newSplashApp(t, 64, 18)
	view := app.View()
	assert.Contains(t, view, "⚠ Agrandá la terminal")
	assert.Contains(t, view, "Mínimo 80×24 · ahora 64×18")
	assert.NotContains(t, view, "TAGTRACE")
	assertFixedFrame(t, view, 64, 18)
}
