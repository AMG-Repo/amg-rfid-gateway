package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/amg-rfid/amg-rfid-gateway/internal/events"
)

// syncPendingText is the chip shown for a confirmation still queued for the VPS.
const syncPendingText = "Guardada en el gateway · se enviará al VPS"

var assetRef = regexp.MustCompile(`(?:src|href)="([^"]+)"`)

func fetchBody(t *testing.T, srv *httptest.Server, path string) (int, string) {
	t.Helper()
	res, err := http.Get(srv.URL + path)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return res.StatusCode, string(body)
}

// TestPanelServesLanesDesign checks that "/" serves the lanes panel (design 09),
// that every asset it references is embedded, and that nothing loads from a
// third-party host (the gateway runs on a plant LAN, possibly without internet).
func TestPanelServesLanesDesign(t *testing.T) {
	bus := events.NewEventBus(10)
	defer bus.Close()
	srv := httptest.NewServer(NewServer("127.0.0.1", 0, bus, nil, nil, nil, "test-company").routes())
	defer srv.Close()

	code, index := fetchBody(t, srv, "/")
	if code != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", code)
	}
	for _, want := range []string{
		"Por confirmar",
		"Estado del sistema",
		"Tema de color",
		"Historial de hoy",
		"Estado y antenas",
		"Tags sin asignar",
		`id="go-hist"`,
		"Ver historial de hoy",
		`aria-label="AMG TagTrace · Gateway"`,
		">GATEWAY<",
		"Modo de confirmación",
		"Automático",
		`dataset.theme`,
		`amg-theme`,
	} {
		if !strings.Contains(index, want) {
			t.Errorf("index.html missing %q", want)
		}
	}
	// Section navigation: four tabs, one current, the movement filter inside the nav.
	navStart := strings.Index(index, `<nav aria-label="Secciones"`)
	if navStart < 0 {
		t.Fatal(`index.html has no <nav aria-label="Secciones">`)
	}
	nav := index[navStart:]
	nav = nav[:strings.Index(nav, "</nav>")]
	for _, view := range []string{"movimientos", "historial", "sin-asignar", "estado"} {
		if !strings.Contains(nav, `href="#`+view+`"`) {
			t.Errorf("nav missing tab #%s", view)
		}
		if !strings.Contains(index, `id="v-`+view+`"`) {
			t.Errorf("index.html missing section v-%s", view)
		}
	}
	if n := strings.Count(nav, `class="tab"`); n != 4 {
		t.Errorf("nav has %d tabs, want 4", n)
	}
	if n := strings.Count(nav, `aria-current="page"`); n != 1 {
		t.Errorf("nav has %d aria-current tabs, want 1", n)
	}
	if !strings.Contains(nav, `id="f-seg"`) {
		t.Error("movement filter #f-seg must live inside the nav")
	}
	if strings.Contains(index, "Últimas confirmadas") {
		t.Error("the «Últimas confirmadas» panel must not exist")
	}
	if strings.Contains(index, "htmx") {
		t.Error("index.html still references htmx")
	}

	refs := assetRef.FindAllStringSubmatch(index, -1)
	if len(refs) == 0 {
		t.Fatal("index.html references no assets")
	}
	assets := map[string]string{}
	for _, m := range refs {
		ref := m[1]
		if strings.Contains(ref, "://") || strings.HasPrefix(ref, "//") {
			t.Errorf("external asset %q: the panel must not load from other hosts", ref)
			continue
		}
		code, body := fetchBody(t, srv, ref)
		if code != http.StatusOK {
			t.Errorf("GET %s status = %d, want 200", ref, code)
		}
		assets[ref] = body
	}
	for _, ref := range []string{"/style.css", "/app.js"} {
		if _, ok := assets[ref]; !ok {
			t.Errorf("index.html does not reference %s", ref)
		}
	}

	js := assets["/app.js"]
	for _, want := range []string{
		"Entradas al almacén",
		"Salidas del almacén",
		"Requieren tu atención",
		"amgWebAuthToken",
		"/api/confirm",
		"/api/tags/assign",
		"/api/confirmations/requeue",
		"Reintentar",
		"/api/auto-confirm",
		"auto_confirmed",
		"confirmada automáticamente",
		syncPendingText,
		`COMPANY_EPC_PREFIX = "AE"`,
		"function isCompanyCard(",
		"aria-current",
		"hashchange",
		`h("span", "t-ok", "✓ "`,
		`"Sin " + m.plural + " por confirmar."`,
	} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js missing %q", want)
		}
	}
	// Reads are rendered with text nodes only; markup strings would reopen XSS.
	if strings.Contains(js, "innerHTML") {
		t.Error("app.js must not use innerHTML")
	}
	if strings.Contains(js, "Últimas confirmadas") {
		t.Error("app.js must not render an «Últimas confirmadas» panel")
	}
	// The attention zone lists only company (AE) cards among unassigned tags.
	if !strings.Contains(js, "un.filter(isCompanyCard)") {
		t.Error("attention zone must filter unassigned tags with isCompanyCard")
	}
	if strings.Contains(js, "window.prompt") {
		t.Error("app.js must use the inline token form, not window.prompt")
	}
}
