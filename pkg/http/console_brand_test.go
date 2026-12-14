package http

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/http/api"
)

// The console page is shared by both listeners; the node keeps the LightStar
// title and favicon while the manager console test asserts the PolarStar pair.
func TestNodeConsoleKeepsLightStarBrand(t *testing.T) {
	old := api.GetStatic()
	api.SetStatic("static")
	t.Cleanup(func() { api.SetStatic(old) })

	w := httptest.NewRecorder()
	UI{}.Console(w, httptest.NewRequest("GET", "/ui/console?id=guest-1", nil))
	if w.Code != 200 {
		t.Fatalf("console = %d %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, "Console - LightStar") ||
		!strings.Contains(body, "/static/images/favicon.svg") ||
		strings.Contains(body, "polarstar-favicon.svg") {
		t.Fatalf("node console branding = %s", body)
	}
}
