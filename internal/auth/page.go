package auth

import (
	"html/template"
	"net/http"
)

var pageTemplate = template.Must(template.New("").Parse(`<!doctype html><html lang="en"><meta charset="utf-8">
<meta name="viewport" content="width=device-width"><title>Shopping list</title>
<style>body{font:17px/1.5 system-ui;max-width:26rem;margin:18vh auto;padding:0 1.5rem;color:#1c2330}
button{font:inherit;font-weight:600;padding:.7rem 1.2rem;border:0;border-radius:.5rem;background:#2457c5;color:#fff}</style>
<h1>Shopping list</h1>{{with .Message}}<p>{{.}}</p>{{else}}
{{with .Client}}<p>{{.Name}} is asking to read and change your shopping list. Access goes to <b>{{.Destination}}</b>.</p>{{end}}
<p>Continue only if you just started this yourself.</p>
<form method="post" action="/authorize"><input type="hidden" name="key" value="{{.Key}}"><button>Continue with Google</button></form>{{end}}</html>`))

type pageData struct {
	Message, Key string
	Client       client
}

func (s *Server) page(w http.ResponseWriter, status int, data pageData) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; frame-ancestors 'none'; "+
		"form-action 'self' https://accounts.google.com https://claude.ai http://127.0.0.1:8976")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(status)

	if err := pageTemplate.Execute(w, data); err != nil {
		s.log.Warnw("write page", "error", err)
	}
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	s.log.Errorw("login", "error", err)
	s.page(w, http.StatusInternalServerError, pageData{Message: "Something went wrong. Try again in a minute."})
}
