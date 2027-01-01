package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/noodlensk/shopping-list/internal/access"
)

// validClient accepts only client documents hosted by Claude. The document is not fetched: all it
// could tell us is the return address, and only one is allowed here anyway.
func validClient(id string) bool {
	u, err := url.Parse(id)

	return err == nil && len(id) <= maxField && utf8.ValidString(id) && u.Scheme == "https" && u.Host == claudeHost &&
		u.User == nil && u.Fragment == "" && len(u.Path) > 1
}

func (s *Server) validLoginRequest(q url.Values) bool {
	state := q.Get("state")
	challenge, err := base64.RawURLEncoding.DecodeString(q.Get("code_challenge"))

	return err == nil && len(challenge) == sha256.Size && q.Get("code_challenge_method") == "S256" &&
		q.Get("response_type") == "code" && s.validResource(q.Get("resource")) &&
		state != "" && len(state) <= maxField && utf8.ValidString(state) && !strings.ContainsRune(state, 0)
}

// authorize checks Claude's request and shows a page, so that a link someone else sends cannot
// connect their Claude without a click.
func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if !validClient(q.Get("client_id")) || q.Get("redirect_uri") != claudeCallback {
		s.log.Warnw("login refused", "reason", "unknown client or return address")
		s.page(w, http.StatusBadRequest, pageData{Message: "This login link does not come from Claude."})

		return
	}

	if !s.validLoginRequest(q) {
		s.log.Warnw("login refused", "reason", "incomplete request")
		s.page(w, http.StatusBadRequest, pageData{Message: "Claude sent an incomplete login request."})

		return
	}

	now := time.Now()
	login, id := access.NewLogin(q.Get("client_id"), q.Get("state"), q.Get("code_challenge"), now)

	if err := s.store.AddLogin(r.Context(), id, login, now); err != nil {
		s.fail(w, err)

		return
	}

	s.setLoginCookie(w, string(id), int(access.LoginTTL.Seconds()))
	s.page(w, http.StatusOK, pageData{Key: formKey(id)})
}

// formKey ties the button to the login its page was shown for. Without it another tab could swap
// the cookie, and the click would approve someone else's login.
func formKey(id access.Secret) string {
	return base64.RawURLEncoding.EncodeToString(("form " + id).Hash())
}

func (s *Server) toGoogle(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxField)

	if subtle.ConstantTimeCompare([]byte(r.PostFormValue("key")), []byte(formKey(loginID(r)))) != 1 {
		s.log.Warnw("login refused", "reason", "page belongs to another login")
		s.page(w, http.StatusBadRequest, pageData{Message: "This page is out of date. Start again from Claude."})

		return
	}

	login, err := s.store.Login(r.Context(), loginID(r), time.Now())
	if errors.Is(err, access.ErrNotFound) {
		s.page(w, http.StatusBadRequest, pageData{Message: "This login has expired. Start again from Claude."})

		return
	}

	if err != nil {
		s.fail(w, err)

		return
	}

	http.Redirect(w, r, s.cfg.Google.loginURL(s.googleCallback, login), http.StatusSeeOther)
}

func (s *Server) fromGoogle(w http.ResponseWriter, r *http.Request) {
	login, err := s.store.TakeLogin(r.Context(), loginID(r), time.Now())
	if err != nil && !errors.Is(err, access.ErrNotFound) {
		s.fail(w, err)

		return
	}

	s.setLoginCookie(w, "", -1)

	q := r.URL.Query()
	if err != nil || subtle.ConstantTimeCompare([]byte(login.GoogleState), []byte(q.Get("state"))) != 1 || q.Get("code") == "" {
		s.log.Warnw("login refused", "reason", "unknown or expired login")
		s.page(w, http.StatusBadRequest, pageData{Message: "This login has expired or was cancelled. Start again from Claude."})

		return
	}

	who, err := s.cfg.Google.identify(r.Context(), q.Get("code"), s.googleCallback, login, time.Now())
	if err != nil {
		s.log.Warnw("login refused", "reason", "google", "error", err)
		s.page(w, http.StatusBadGateway, pageData{Message: "Google did not confirm the login. Start again from Claude."})

		return
	}

	c, code := login.NewCode(time.Now())

	err = s.store.Grant(r.Context(), code, c, func(o *access.Owner) error { return o.Admit(who, s.cfg.AllowedEmail) })
	if errors.Is(err, access.ErrWrongAccount) {
		s.log.Warnw("login refused", "reason", "another google account")
		s.page(w, http.StatusForbidden, pageData{Message: "This Google account has no access."})

		return
	}

	if err != nil {
		s.fail(w, err)

		return
	}

	s.log.Infow("login accepted")

	back := url.Values{"code": {string(code)}, "state": {login.ClientState}, "iss": {s.cfg.PublicURL}}

	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, claudeCallback+"?"+back.Encode(), http.StatusSeeOther)
}

func loginID(r *http.Request) access.Secret {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return ""
	}

	return access.Secret(c.Value)
}

func (*Server) setLoginCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: value, Path: "/", MaxAge: maxAge, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
}
