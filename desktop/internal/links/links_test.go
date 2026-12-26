package links

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandler(t *testing.T) {
	const link = "https://open.spotify.com/track/1?a=b"
	for _, tc := range []struct {
		name, contentType, body string
		fail                    error
		status                  int
		opened                  string
	}{
		{"a link", "application/json", `{"url":"` + link + `"}`, nil, http.StatusNoContent, link},
		{"the browser fails", "application/json", `{"url":"` + link + `"}`, errors.New("no"), http.StatusBadGateway, link},
		{"a form", "text/plain", `{"url":"` + link + `"}`, nil, http.StatusUnsupportedMediaType, ""},
		{"not JSON", "application/json", `url`, nil, http.StatusBadRequest, ""},
		{"http", "application/json", `{"url":"http://example.com"}`, nil, http.StatusBadRequest, ""},
		{"a file", "application/json", `{"url":"file:///etc/hosts"}`, nil, http.StatusBadRequest, ""},
		{"an app", "application/json", `{"url":"spotify:track:1"}`, nil, http.StatusBadRequest, ""},
		{"no host", "application/json", `{"url":"https:///x"}`, nil, http.StatusBadRequest, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opened := ""
			h := Handler(func(u string) error { opened = u; return tc.fail })
			r := httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/desktop/open",
				strings.NewReader(tc.body),
			)
			r.Header.Set("Content-Type", tc.contentType)
			w := httptest.NewRecorder()
			h(w, r)
			if w.Code != tc.status || opened != tc.opened {
				t.Errorf("status %d, opened %q; want %d, %q", w.Code, opened, tc.status, tc.opened)
			}
		})
	}
}
