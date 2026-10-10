package spa

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestHandler(t *testing.T) {
	assets := fstest.MapFS{
		"index.html":      {Data: []byte("<html>app</html>")},
		"assets/app-1.js": {Data: []byte("console.log(1)")},
		"favicon.svg":     {Data: []byte("<svg/>")},
	}
	h := Handler(assets)
	cases := []struct {
		path   string
		status int
		body   string
	}{
		{"/", 200, "app"},
		{"/albums/12", 200, "app"},
		{"/assets/app-1.js", 200, "console.log"},
		{"/favicon.svg", 200, "svg"},
		{"/missing.js", 404, ""},
		{"/assets/app-2.js", 404, ""},
		{"/folders/1/Mr.%20Bungle", 200, "app"},
		{"/folders/1/Album.zip", 200, "app"},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, c.path, nil))
		if rec.Code != c.status {
			t.Errorf("%s: status %d, want %d", c.path, rec.Code, c.status)
		}
		if !strings.Contains(rec.Body.String(), c.body) {
			t.Errorf("%s: body %q", c.path, rec.Body.String())
		}
	}
}

func TestPlaceholder(t *testing.T) {
	rec := httptest.NewRecorder()
	Handler(nil).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "musicd") {
		t.Fatalf("placeholder: %d %q", rec.Code, rec.Body.String())
	}
}
