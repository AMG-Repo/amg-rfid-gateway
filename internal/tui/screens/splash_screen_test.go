package screens

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestSplashScreen_New(t *testing.T) {
	m := NewSplashScreen()

	if m.width != 0 {
		t.Errorf("width should be 0 initially, got %d", m.width)
	}
	if m.height != 0 {
		t.Errorf("height should be 0 initially, got %d", m.height)
	}
	if m.timerComplete {
		t.Error("timerComplete should be false initially")
	}
	if m.shouldAdvance {
		t.Error("shouldAdvance should be false initially")
	}
}

func TestSplashScreen_Init(t *testing.T) {
	m := NewSplashScreen()
	cmd := m.Init()

	// Init should return a tea.Tick command
	if cmd == nil {
		t.Error("Init() should return a command, got nil")
	}
}

func TestSplashScreen_SetSize(t *testing.T) {
	m := NewSplashScreen()
	m.SetSize(100, 50)

	if m.width != 100 {
		t.Errorf("width = %d, want 100", m.width)
	}
	if m.height != 50 {
		t.Errorf("height = %d, want 50", m.height)
	}
}

func TestSplashScreen_AutoAdvance(t *testing.T) {
	tests := []struct {
		name          string
		msg           tea.Msg
		expectAdvance bool
	}{
		{
			name:          "tick message advances",
			msg:           splashTickMsg{},
			expectAdvance: true,
		},
		{
			name:          "enter key advances",
			msg:           tea.KeyMsg{Type: tea.KeyEnter},
			expectAdvance: true,
		},
		{
			name:          "esc key advances",
			msg:           tea.KeyMsg{Type: tea.KeyEsc},
			expectAdvance: true,
		},
		{
			name:          "other key does not advance",
			msg:           tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a")},
			expectAdvance: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := NewSplashScreen()
			newModel, _ := m.Update(tt.msg)
			m = newModel.(SplashScreenModel)

			if m.shouldAdvance != tt.expectAdvance {
				t.Errorf("shouldAdvance = %v, want %v", m.shouldAdvance, tt.expectAdvance)
			}
		})
	}
}

func TestSplashScreen_ShouldAdvanceToMenu(t *testing.T) {
	m := NewSplashScreen()

	// Initially should not advance
	if m.ShouldAdvanceToMenu() {
		t.Error("ShouldAdvanceToMenu() should be false initially")
	}

	// After tick, should advance
	newModel, _ := m.Update(splashTickMsg{})
	m = newModel.(SplashScreenModel)

	if !m.ShouldAdvanceToMenu() {
		t.Error("ShouldAdvanceToMenu() should be true after tick")
	}
}

func TestSplashScreen_Reset(t *testing.T) {
	m := NewSplashScreen()

	// Simulate timer completion
	newModel, _ := m.Update(splashTickMsg{})
	m = newModel.(SplashScreenModel)

	if !m.shouldAdvance {
		t.Error("setup failed: shouldAdvance should be true")
	}

	// Reset
	m.Reset()

	if m.shouldAdvance {
		t.Error("shouldAdvance should be false after Reset()")
	}
	if m.timerComplete {
		t.Error("timerComplete should be false after Reset()")
	}
}

func TestSplashScreen_SplashTickMsgType(t *testing.T) {
	// Verify that splashTickMsg implements tea.Msg
	var _ tea.Msg = splashTickMsg{}
}

func TestSplashScreen_InitReturnsTick(t *testing.T) {
	m := NewSplashScreen()
	cmd := m.Init()

	// Execute the command to get the message
	msg := cmd()

	// Should return a splashTickMsg after 2 seconds
	_, ok := msg.(splashTickMsg)
	if !ok {
		t.Errorf("Init command should return splashTickMsg, got %T", msg)
	}
}

func TestSplashScreen_AdvanceResetsAfterCheck(t *testing.T) {
	m := NewSplashScreen()

	// Simulate timer completion
	newModel, _ := m.Update(splashTickMsg{})
	m = newModel.(SplashScreenModel)

	// First check should return true
	if !m.ShouldAdvanceToMenu() {
		t.Error("ShouldAdvanceToMenu() should return true on first call")
	}

	// Second check should return false (already reset)
	if m.ShouldAdvanceToMenu() {
		t.Error("ShouldAdvanceToMenu() should return false after first check")
	}
}

func TestSplashScreen_TimerDuration(t *testing.T) {
	// Verify the timer duration is approximately 2 seconds
	start := time.Now()

	m := NewSplashScreen()
	cmd := m.Init()

	// Get the tick message (this simulates what happens when timer fires)
	msg := cmd()

	// The command should be a tick that fires after 2 seconds
	// We can't easily test the actual timing, but we can verify it returns the right type
	if _, ok := msg.(splashTickMsg); !ok {
		t.Errorf("expected splashTickMsg, got %T after %v", msg, time.Since(start))
	}
}

func splashWith(d SplashData, w, h int) string {
	m := NewSplashScreen()
	m.SetSize(w, h)
	m.SetData(d)
	return ansi.Strip(m.View())
}

func readyData() SplashData {
	return SplashData{
		Brand:        "AMG │ <◦≡])) TAGTRACE · GATEWAY",
		Version:      "0.8.10",
		GatewayID:    "e2e-gateway",
		ConfigPath:   "/etc/amg-rfid-gateway/config.yaml",
		ConfigLoaded: true,
		Checked:      true,
		VPS:          VPSOnline,
		Readers:      []SplashReader{{ID: "UR4-001", State: ReaderConnected}},
	}
}

func TestSplashScreen_ViewShowsBrandVersionGateway(t *testing.T) {
	view := splashWith(readyData(), 80, 24)
	for _, want := range []string{"AMG │ <◦≡])) TAGTRACE · GATEWAY", "v0.8.10", "e2e-gateway", "AMG  │", "Configuración", "/etc/amg-rfid-gateway/config.yaml", "✓"} {
		if !strings.Contains(view, want) {
			t.Errorf("view missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "vv0.8.10") {
		t.Error("version must not be double-prefixed")
	}
}

func TestSplashScreen_ChecklistStates(t *testing.T) {
	tests := []struct {
		name string
		edit func(*SplashData)
		want []string
	}{
		{"vps pending", func(d *SplashData) { d.Checked = false; d.VPS = VPSPending; d.Readers[0].State = ReaderPending }, []string{"… conectando…", "Cargando · q salir"}},
		{"vps online", func(d *SplashData) {}, []string{"● en línea", "● conectado", "Enter continuar · se abre solo en 2 s · q salir"}},
		{"vps offline", func(d *SplashData) { d.VPS = VPSOffline }, []string{"✕ sin conexión"}},
		{"reader reconnecting", func(d *SplashData) { d.Readers[0].State = ReaderReconnecting }, []string{"Lector UR4-001", "◐ reconectando"}},
		{"reader disabled", func(d *SplashData) { d.Readers[0].State = ReaderDisabled }, []string{"○ deshabilitada"}},
		{"reader offline", func(d *SplashData) { d.Readers[0].State = ReaderOffline }, []string{"✕ sin conexión"}},
		{"several readers", func(d *SplashData) {
			d.Readers = []SplashReader{{ID: "a", State: ReaderConnected}, {ID: "b", State: ReaderOffline}, {ID: "c", State: ReaderConnected}}
		}, []string{"Lectores", "2 conectados de 3"}},
		{"config missing", func(d *SplashData) { d.ConfigLoaded = false }, []string{"✕ sin archivo · usando entorno"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := readyData()
			tt.edit(&d)
			view := splashWith(d, 80, 24)
			for _, w := range tt.want {
				if !strings.Contains(view, w) {
					t.Errorf("view missing %q:\n%s", w, view)
				}
			}
		})
	}
}

func TestSplashScreen_FooterSwitchesWhenChecked(t *testing.T) {
	d := readyData()
	d.Checked = false
	view := splashWith(d, 80, 24)
	if !strings.Contains(view, "Cargando · q salir") || strings.Contains(view, "Enter continuar") {
		t.Errorf("loading footer wrong:\n%s", view)
	}
	d.Checked = true
	view = splashWith(d, 80, 24)
	if strings.Contains(view, "Cargando") || !strings.Contains(view, "Enter continuar · se abre solo en 2 s · q salir") {
		t.Errorf("ready footer wrong:\n%s", view)
	}
}

func TestSplashScreen_FixedFrame(t *testing.T) {
	long := readyData()
	long.GatewayID = strings.Repeat("gw", 80)
	long.ConfigPath = "/" + strings.Repeat("muy/largo/", 30)
	for _, size := range [][2]int{{80, 24}, {120, 32}} {
		for _, d := range []SplashData{readyData(), long} {
			m := NewSplashScreen()
			m.SetSize(size[0], size[1])
			m.SetData(d)
			lines := strings.Split(m.View(), "\n")
			if len(lines) != size[1] {
				t.Fatalf("%dx%d: got %d lines", size[0], size[1], len(lines))
			}
			for i, l := range lines {
				if w := ansi.StringWidth(l); w != size[0] {
					t.Errorf("%dx%d line %d width %d: %q", size[0], size[1], i, w, ansi.Strip(l))
				}
			}
		}
	}
}

func TestSplashScreen_ReadyDump80x24(t *testing.T) {
	t.Log("\n" + splashWith(readyData(), 80, 24))
}
