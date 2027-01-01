package ports_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLoginGivesAccess(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	require.Equal(t, http.StatusUnauthorized, w.status(""))
	require.Equal(t, http.StatusUnauthorized, w.status("guess"))

	got := w.redeem(w.code(), nil)
	require.Equal(t, 3600, got.Expires)
	require.Equal(t, http.StatusOK, w.status(got.Access))
	require.Equal(t, http.StatusUnauthorized, w.status(got.Refresh), "a refresh token is not an access token")

	next := w.refresh(got.Refresh)
	require.Equal(t, http.StatusOK, w.status(next.Access))

	require.NoError(t, w.store.SignOut(t.Context()))
	require.Equal(t, http.StatusUnauthorized, w.status(next.Access))
	require.Equal(t, "invalid_grant", w.refresh(next.Refresh).Error)
}

func TestSecretsAreNotStoredOrLogged(t *testing.T) {
	t.Parallel()

	w := newWorld(t)

	page := w.do(w.browser(), http.MethodGet, request(nil), nil) // a login that is still open
	code := w.code()
	got := w.redeem(code, nil)

	// The whole file, so also what was deleted or went through a free page.
	raw, err := os.ReadFile(w.db.Path())
	require.NoError(t, err)

	dump := string(raw)
	require.Contains(t, dump, "auth_tokens")

	for name, secret := range map[string]string{
		"login": page.Cookies()[0].Value, "code": code, "access": got.Access, "refresh": got.Refresh, "google": "gsecret",
	} {
		require.NotEmpty(t, secret, name)
		require.NotContains(t, dump, secret, name)
		require.NotContains(t, dump, base64.StdEncoding.EncodeToString([]byte(secret)), "%s, as JSON shows bytes", name)
		require.NotContains(t, w.logs.String(), secret, name)
	}
}

func TestOtherPeopleAreRefused(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		claims map[string]any
		status int
	}{
		"another account":    {map[string]any{"email": "you@example.com"}, http.StatusForbidden},
		"unverified email":   {map[string]any{"email_verified": false}, http.StatusForbidden},
		"another issuer":     {map[string]any{"iss": "https://evil.example"}, http.StatusBadGateway},
		"token of other app": {map[string]any{"aud": "other"}, http.StatusBadGateway},
		"expired":            {map[string]any{"exp": 1}, http.StatusBadGateway},
		"replayed":           {map[string]any{"nonce": "old"}, http.StatusBadGateway},
		"no subject":         {map[string]any{"sub": ""}, http.StatusBadGateway},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			w := newWorld(t)
			w.claims = c.claims
			require.Equal(t, c.status, w.login().StatusCode)
		})
	}
}

func TestSameEmailOnAnotherGoogleAccountIsRefused(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	w.code()

	w.claims["sub"] = "43"
	require.Equal(t, http.StatusForbidden, w.login().StatusCode)
}

func TestBadLoginRequestsAreRefusedWithoutRedirect(t *testing.T) {
	t.Parallel()

	w := newWorld(t)

	for name, change := range map[string]map[string]string{
		"other client":      {"client_id": "https://evil.example/client"},
		"lookalike client":  {"client_id": "https://claude.ai.evil.example/client"},
		"user info trick":   {"client_id": "https://claude.ai@evil.example/client"},
		"client with user":  {"client_id": "https://x@claude.ai/client"},
		"client over http":  {"client_id": "http://claude.ai/client"},
		"client fragment":   {"client_id": "https://claude.ai/client#x"},
		"client not text":   {"client_id": "https://claude.ai/\xff"},
		"no code wanted":    {"response_type": "token"},
		"huge state":        {"state": strings.Repeat("x", 3000)},
		"zero byte":         {"state": "a\x00"},
		"state not text":    {"state": "\xff"},
		"other return":      {"redirect_uri": "https://evil.example/cb"},
		"return with extra": {"redirect_uri": callback + "?x=1"},
		"plain challenge":   {"code_challenge_method": "plain"},
		"no challenge":      {"code_challenge": ""},
		"other resource":    {"resource": "https://other.example/mcp"},
		"no state":          {"state": ""},
	} {
		res := w.do(w.browser(), http.MethodGet, request(change), nil)
		require.Equal(t, http.StatusBadRequest, res.StatusCode, name)
		require.Empty(t, res.Header.Get("Location"), name)
	}
}

func TestLoginIsBoundToTheBrowserThatStartedIt(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	require.Equal(t, http.StatusOK, w.do(w.browser(), http.MethodGet, request(nil), nil).StatusCode)

	state := w.loginStates()[0]

	// Another browser knows even the secret state, but has no cookie.
	require.Equal(t, http.StatusBadRequest,
		w.do(w.browser(), http.MethodGet, base+"/google/callback?code=g&state="+state, nil).StatusCode)

	// The right browser with a wrong state is refused, and that login is used up.
	b := w.browser()
	form := w.open(b, nil)
	require.Equal(t, http.StatusBadRequest, w.do(b, http.MethodGet, base+"/google/callback?code=g&state=x", nil).StatusCode)
	require.Equal(t, http.StatusBadRequest, w.do(b, http.MethodPost, base+"/authorize", form).StatusCode)

	require.Len(t, w.loginStates(), 1, "only the login that was never answered is left")
}

func TestClickOnlyApprovesTheLoginOnThatPage(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	b := w.browser()
	mine := w.open(b, nil)
	theirs := w.open(b, map[string]string{"state": "attacker"}) // a second tab swaps the cookie

	require.Equal(t, http.StatusBadRequest, w.do(b, http.MethodPost, base+"/authorize", mine).StatusCode)
	require.Equal(t, http.StatusBadRequest, w.do(b, http.MethodPost, base+"/authorize", nil).StatusCode, "no page, no login")
	require.Equal(t, http.StatusSeeOther, w.do(b, http.MethodPost, base+"/authorize", theirs).StatusCode)
}

func TestDatabaseErrorsStayInTheLog(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	require.NoError(t, w.db.Close())

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base+"/mcp", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer x")

	res, err := w.browser().Do(req)
	require.NoError(t, err)

	defer res.Body.Close()

	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	require.Equal(t, http.StatusInternalServerError, res.StatusCode)
	require.Equal(t, "temporarily unavailable", strings.TrimSpace(string(body)))
	require.Contains(t, w.logs.String(), "database not open")
}

func TestCodesWorkOnceAndOnlyWithTheRightVerifier(t *testing.T) {
	t.Parallel()

	w := newWorld(t)

	for name, change := range map[string]map[string]string{
		"wrong verifier": {"code_verifier": "nope"},
		"other client":   {"client_id": "https://claude.ai/other"},
		"other return":   {"redirect_uri": "https://evil.example"},
	} {
		require.Equal(t, "invalid_grant", w.redeem(w.code(), change).Error, name)
	}

	require.Equal(t, "invalid_target", w.redeem(w.code(), map[string]string{"resource": "https://other.example"}).Error)
	require.Equal(t, "invalid_grant", w.redeem("unknown", nil).Error)
	require.Equal(t, "unsupported_grant_type", w.token(map[string]string{"grant_type": "password"}).Error)

	code := w.code()
	got := w.redeem(code, nil)
	require.Equal(t, "invalid_grant", w.redeem(code, nil).Error)
	require.Equal(t, http.StatusUnauthorized, w.status(got.Access), "a code used twice ends the access it gave")
}

func TestExpiry(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	code := w.code()
	w.edit("auth_codes", expire)
	require.Equal(t, "invalid_grant", w.redeem(code, nil).Error)

	got := w.redeem(w.code(), nil)
	w.edit("auth_tokens", func(r map[string]any) {
		if r["Refresh"] == false {
			expire(r)
		}
	})
	require.Equal(t, http.StatusUnauthorized, w.status(got.Access))
	require.Empty(t, w.refresh(got.Refresh).Error)

	w.edit("auth_tokens", expire)
	require.Equal(t, "invalid_grant", w.refresh(got.Refresh).Error)
}

func TestExpiredLoginIsRefused(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	b := w.browser()
	form := w.open(b, nil)

	state := w.loginStates()[0]
	w.edit("auth_logins", expire)

	res := w.do(b, http.MethodPost, base+"/authorize", form)
	require.Equal(t, http.StatusBadRequest, res.StatusCode)
	require.Equal(t, "/authorize", res.Request.URL.Path, "refused before going to Google")
	require.Equal(t, http.StatusBadRequest, w.do(b, http.MethodGet, base+"/google/callback?code=g&state="+state, nil).StatusCode)
}

func TestRefreshTokenBelongsToOneClient(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	got := w.redeem(w.code(), nil)

	require.Equal(t, "invalid_grant", w.token(map[string]string{
		"grant_type": "refresh_token", "refresh_token": got.Refresh, "client_id": "https://claude.ai/other",
	}).Error)
	require.Empty(t, w.refresh(got.Refresh).Error)
}

func TestStolenRefreshTokenEndsAccess(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	first := w.redeem(w.code(), nil)
	second := w.refresh(first.Refresh)
	require.Empty(t, w.refresh(first.Refresh).Error, "a retry within a minute still works")

	w.edit("auth_tokens", func(r map[string]any) {
		if r["RotatedAt"] != nil {
			r["RotatedAt"] = ago(2 * time.Minute)
		}
	})
	require.Equal(t, "invalid_grant", w.refresh(first.Refresh).Error)
	require.Equal(t, http.StatusUnauthorized, w.status(second.Access))
	require.Equal(t, "invalid_grant", w.refresh(second.Refresh).Error)
}

func TestOnlyClaudesAddresses(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	got := w.redeem(w.code(), nil)

	for ip, want := range map[string]int{
		claudeIP: http.StatusOK, "::ffff:" + claudeIP: http.StatusOK, "1.2.3.4, " + claudeIP: http.StatusOK,
		"1.2.3.4": http.StatusForbidden, claudeIP + ", 1.2.3.4": http.StatusForbidden, "": http.StatusForbidden, "x": http.StatusForbidden,
	} {
		w.ip = ip
		require.Equal(t, want, w.status(got.Access), "address %q", ip)
	}

	w.ip = "1.2.3.4"
	require.Equal(t, http.StatusForbidden, w.do(w.browser(), http.MethodPost, base+"/token", nil).StatusCode)
}

func TestLoginPageCannotBeEmbedded(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	res := w.do(w.browser(), http.MethodGet, request(nil), nil)
	require.Contains(t, res.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'")
	require.Equal(t, "no-store", res.Header.Get("Cache-Control"))

	c := res.Cookies()[0]
	require.True(t, c.HttpOnly && c.Secure && c.SameSite == http.SameSiteLaxMode)
}

func TestLoginCookieIsRemovedAfterUse(t *testing.T) {
	t.Parallel()

	cookies := newWorld(t).login().Cookies()
	require.Len(t, cookies, 1)
	require.Negative(t, cookies[0].MaxAge)
}

func TestHugeCallsAreRefused(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	access := w.redeem(w.code(), nil).Access

	for size, want := range map[int]int{1 << 20: http.StatusOK, 9 << 20: http.StatusRequestEntityTooLarge} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base+"/mcp",
			strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`+strings.Repeat(" ", size)))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Authorization", "Bearer "+access)

		res, err := w.browser().Do(req)
		require.NoError(t, err)
		require.NoError(t, res.Body.Close())
		require.Equal(t, want, res.StatusCode, "%d bytes", size)
	}
}

func TestTooManyLoginAttempts(t *testing.T) {
	t.Parallel()

	for name, ask := range map[string]struct{ method, url string }{
		"page":   {http.MethodGet, request(nil)},
		"button": {http.MethodPost, base + "/authorize"},
		"google": {http.MethodGet, base + "/google/callback"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			w := newWorld(t)
			b := w.browser()

			got := make([]int, 40)

			for i := range got {
				w.ip = fmt.Sprintf("2001:db8:1:1::%x", i+1) // one connection usually owns all of these
				got[i] = w.do(b, ask.method, ask.url, nil).StatusCode
			}

			// Not always the last one: a slow computer earns a new attempt every second.
			require.Contains(t, got, http.StatusTooManyRequests)
			require.NotContains(t, got[:20], http.StatusTooManyRequests, "a person who retries is not locked out")

			w.ip = "2001:db8:1:1::1, 5.6.7.8"
			require.NotEqual(t, http.StatusTooManyRequests, w.do(b, ask.method, ask.url, nil).StatusCode, "others can still log in")
		})
	}
}

func TestHugeFormsAreRefused(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	b := w.browser()

	form := w.open(b, nil)
	form.Set("a", strings.Repeat("x", 3000)) // read before the key, because forms are sorted
	require.Equal(t, http.StatusBadRequest, w.do(b, http.MethodPost, base+"/authorize", form).StatusCode)

	require.Equal(t, "invalid_request", w.redeem(w.code(), map[string]string{"a": strings.Repeat("x", 70_000)}).Error)
}

func TestMetadata(t *testing.T) {
	t.Parallel()

	w := newWorld(t)

	var m map[string]any
	require.NoError(t, json.NewDecoder(w.do(w.browser(), http.MethodGet, base+"/.well-known/oauth-authorization-server", nil).Body).Decode(&m))
	require.Equal(t, base, m["issuer"])
	require.Equal(t, true, m["client_id_metadata_document_supported"])
	require.Equal(t, []any{"none"}, m["token_endpoint_auth_methods_supported"])
	require.Equal(t, []any{"S256"}, m["code_challenge_methods_supported"])
	require.NotContains(t, m, "registration_endpoint")

	require.NoError(t, json.NewDecoder(w.do(w.browser(), http.MethodGet, base+"/.well-known/oauth-protected-resource/mcp", nil).Body).Decode(&m))
	require.Equal(t, base+"/mcp", m["resource"])
}

func TestEndingOneLoginKeepsTheOthers(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	code := w.code()
	stolen, other := w.redeem(code, nil), w.redeem(w.code(), nil)

	require.Equal(t, "invalid_grant", w.redeem(code, nil).Error)
	require.Equal(t, http.StatusUnauthorized, w.status(stolen.Access))
	require.Equal(t, http.StatusOK, w.status(other.Access))
}
