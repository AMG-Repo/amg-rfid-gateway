package screens

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestNetworkScreen_GetNetworkInfo(t *testing.T) {
	m := NewNetworkScreen()
	info := m.GetNetworkInfo()

	// Backend URL should be set
	if info.BackendURL == "" {
		t.Error("backend URL should not be empty")
	}

	// Backend status should be set
	if info.BackendStatus == "" {
		t.Error("backend status should not be empty")
	}
}

func TestNetworkScreen_SetNetworkInfo(t *testing.T) {
	m := NewNetworkScreen()

	newInfo := NetworkInfo{
		SSID:          "TestWiFi",
		IPAddress:     "192.168.1.100",
		Gateway:       "192.168.1.1",
		BackendStatus: "offline",
		BackendURL:    "wss://test.example.com",
	}

	m.SetNetworkInfo(newInfo)

	if m.info.SSID != "TestWiFi" {
		t.Errorf("SSID = %q, want 'TestWiFi'", m.info.SSID)
	}
	if m.info.IPAddress != "192.168.1.100" {
		t.Errorf("IPAddress = %q, want '192.168.1.100'", m.info.IPAddress)
	}
	if m.info.BackendStatus != "offline" {
		t.Errorf("BackendStatus = %q, want 'offline'", m.info.BackendStatus)
	}
}

func TestNetworkScreen_SetSize(t *testing.T) {
	m := NewNetworkScreen()
	m.SetSize(100, 40)

	if m.width != 100 {
		t.Errorf("width = %d, want 100", m.width)
	}
	if m.height != 40 {
		t.Errorf("height = %d, want 40", m.height)
	}
}

func TestNetworkScreen_View(t *testing.T) {
	m := NewNetworkScreen()
	view := m.View()

	if view == "" {
		t.Error("view should not be empty")
	}

	// Should contain network labels
	expectedLabels := []string{"WiFi", "Dirección IP", "Puerta de enlace", "VPS"}
	for _, label := range expectedLabels {
		if !contains(view, label) {
			t.Errorf("view should contain %q", label)
		}
	}
}

func TestNetworkScreen_DetectNetworkInfo(t *testing.T) {
	// Test that detectNetworkInfo returns valid info
	info := detectNetworkInfo()

	// Should have some backend URL
	if info.BackendURL == "" {
		t.Error("backend URL should not be empty")
	}

	// Backend status should be set
	if info.BackendStatus == "" {
		t.Error("backend status should not be empty")
	}
}

func TestNetworkScreen_SpanishBoxesFitWidth(t *testing.T) {
	m := NewNetworkScreen()
	m.SetSize(80, 20)
	m.SetNetworkInfo(NetworkInfo{
		SSID: "Planta", IPAddress: "192.168.1.100", Gateway: "192.168.1.1", BackendStatus: "online",
		BackendURL: "wss://cloud.amg-rfid.com/api/v1/ws/una/ruta/muy/larga/que/no/entra/en/ochenta/columnas",
	})
	view := m.View()
	t.Logf("Red 80×20 body:\n%s", ansi.Strip(view))
	plain := ansi.Strip(view)
	for _, want := range []string{"VPS", "● en línea", "Red local", "WiFi", "Dirección IP", "192.168.1.100", "Puerta de enlace", "…"} {
		if !strings.Contains(plain, want) {
			t.Errorf("view should contain %q", want)
		}
	}
	assertSpanishView(t, view)
	assertFits(t, view, 80, 20)

	m.SetNetworkInfo(NetworkInfo{BackendStatus: "offline"})
	if !strings.Contains(ansi.Strip(m.View()), "✕ sin conexión") {
		t.Error("offline VPS should show ✕ sin conexión")
	}
	assertFits(t, m.View(), 80, 20)
}
