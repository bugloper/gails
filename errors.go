package gails

import (
	"html/template"
	"mime"
	"net/http"
	"strings"

	"github.com/gails/gails/problem"
)

// wantsHTML reports whether the client prefers HTML over JSON, i.e. a
// browser navigation. Requests that mention JSON anywhere get problem+json.
func wantsHTML(r *http.Request) bool {
	accept := r.Header.Get("Accept")
	if strings.Contains(accept, "json") {
		return false
	}
	for _, part := range strings.Split(accept, ",") {
		mt, _, err := mime.ParseMediaType(strings.TrimSpace(part))
		if err == nil && (mt == "text/html" || mt == "application/xhtml+xml") {
			return true
		}
	}
	return false
}

var errorPage = template.Must(template.New("error").Parse(`<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Status}} {{.Title}}</title>
<style>body{font:16px/1.5 system-ui,sans-serif;max-width:40rem;margin:10vh auto;padding:0 1rem;color:#222}
h1{font-size:1.5rem}code{color:#666}</style></head>
<body><h1>{{.Status}} {{.Title}}</h1>{{with .Detail}}<p>{{.}}</p>{{end}}{{with .RequestID}}<p><code>Request ID: {{.}}</code></p>{{end}}</body>
</html>
`))

// renderHTMLError renders a minimal, escaped HTML error page. Application
// error templates replace it in Phase 4.
func renderHTMLError(w http.ResponseWriter, p *problem.Error) {
	title := p.Title
	if title == "" {
		title = http.StatusText(p.Status)
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Del("Content-Length")
	w.WriteHeader(p.Status)
	_ = errorPage.Execute(w, map[string]any{
		"Status": p.Status, "Title": title, "Detail": p.Detail,
		"RequestID": h.Get(problem.RequestIDHeader),
	})
}
