package connect

import (
	"bytes"
	_ "embed"
	"html/template"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"
)

//go:embed page.html
var pageHTML string

var page = template.Must(template.New("page").Parse(pageHTML))

// ErrorPage returns the page that says the app could not start, for a window of its own.
func ErrorPage(msg string) string {
	msg = sentence(msg)
	var b bytes.Buffer
	if err := page.Execute(&b, struct{ Fatal string }{msg}); err != nil {
		return template.HTMLEscapeString(msg)
	}
	return b.String()
}

func servePage(w http.ResponseWriter, fatal string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = page.Execute(w, struct{ Fatal string }{fatal})
}

// sentence capitalises msg, an error message, and ends it with a full stop. The name musicd stays
// lower case.
func sentence(msg string) string {
	if msg == "" {
		return msg
	}
	if r, n := utf8.DecodeRuneInString(msg); !strings.HasPrefix(msg, "musicd") {
		msg = string(unicode.ToUpper(r)) + msg[n:]
	}
	if !strings.HasSuffix(msg, ".") {
		msg += "."
	}
	return msg
}
