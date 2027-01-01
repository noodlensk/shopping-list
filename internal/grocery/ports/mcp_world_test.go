package ports_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/boltdb/bolt"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/noodlensk/shopping-list/internal/auth"
	"github.com/noodlensk/shopping-list/internal/auth/boltstore"
	"github.com/noodlensk/shopping-list/internal/grocery/ports"
	"github.com/noodlensk/shopping-list/internal/grocery/service"
)

const (
	base     = "https://list.example"
	callback = "https://claude.ai/api/mcp/auth_callback"
	client   = "https://claude.ai/oauth/mcp-client"
	verifier = "a-code-verifier-that-is-long-enough-for-the-spec-0123456789"
	claudeIP = "160.79.104.10"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.b.String()
}

// world is the whole server behind TLS with a pretend Google.
type world struct {
	t       *testing.T
	db      *bolt.DB
	store   *boltstore.Store
	srv     *httptest.Server
	logs    *syncBuffer
	changes atomic.Int32
	claims  map[string]any // overrides for the next ID token
	ip      string
}

func newWorld(t *testing.T) *world {
	t.Helper()

	db, err := bolt.Open(filepath.Join(t.TempDir(), "test.db"), 0o600, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	st, err := boltstore.New(db)
	require.NoError(t, err)

	w := &world{t: t, db: db, store: st, logs: &syncBuffer{}, claims: map[string]any{}, ip: claudeIP}

	var asked url.Values // what the login page of Google was opened with

	google := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth" { // the person picks an account
			asked = r.URL.Query()
			http.Redirect(rw, r, r.URL.Query().Get("redirect_uri")+"?code=g&state="+r.URL.Query().Get("state"), http.StatusFound)

			return
		}

		sum := sha256.Sum256([]byte(r.PostFormValue("code_verifier")))
		want := url.Values{
			"grant_type": {"authorization_code"}, "code": {"g"}, "client_id": {"gid"}, "client_secret": {"gsecret"},
			"redirect_uri": {base + "/google/callback"}, "code_verifier": r.PostForm["code_verifier"],
		}

		if !maps.EqualFunc(want, r.PostForm, slices.Equal) || asked.Get("client_id") != "gid" || asked.Get("code_challenge_method") != "S256" ||
			asked.Get("code_challenge") != base64.RawURLEncoding.EncodeToString(sum[:]) {
			rw.WriteHeader(http.StatusBadRequest)

			return
		}

		c := map[string]any{
			"iss": "https://accounts.google.com", "aud": "gid", "exp": time.Now().Add(time.Hour).Unix(), "nonce": asked.Get("nonce"),
			"sub": "42", "email": "Me@example.com", "email_verified": true,
		}
		maps.Copy(c, w.claims)

		b, _ := json.Marshal(c)
		_ = json.NewEncoder(rw).Encode(map[string]string{"id_token": "h." + base64.RawURLEncoding.EncodeToString(b) + ".s"})
	}))
	t.Cleanup(google.Close)

	log := zap.New(zapcore.NewCore(zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()), zapcore.AddSync(w.logs), zap.DebugLevel)).Sugar()

	a, err := auth.New(auth.Config{PublicURL: base, AllowedEmail: "me@example.com", Google: auth.Google{
		ClientID: "gid", ClientSecret: "gsecret", AuthURL: google.URL + "/auth", TokenURL: google.URL + "/token",
	}}, w.store, log)
	require.NoError(t, err)

	application, err := service.NewApplication(db)
	require.NoError(t, err)

	w.srv = httptest.NewTLSServer(ports.NewMCPHandler(application, a, func() { w.changes.Add(1) }, log))
	t.Cleanup(w.srv.Close)

	return w
}

// browser sends list.example to the test server and stops before claude.ai.
func (w *world) browser() *http.Client {
	jar, err := cookiejar.New(nil)
	require.NoError(w.t, err)

	return &http.Client{Jar: jar, Transport: w.route(), CheckRedirect: func(r *http.Request, _ []*http.Request) error {
		if r.URL.Host == "claude.ai" {
			return http.ErrUseLastResponse
		}

		return nil
	}}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func (w *world) route() http.RoundTripper {
	inner := w.srv.Client().Transport

	return roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "list.example" {
			return http.DefaultTransport.RoundTrip(r)
		}

		r = r.Clone(r.Context())
		r.URL.Host = strings.TrimPrefix(w.srv.URL, "https://")
		r.Header.Set("X-Forwarded-For", w.ip)

		return inner.RoundTrip(r)
	})
}

func request(change map[string]string) string {
	sum := sha256.Sum256([]byte(verifier))

	q := url.Values{
		"response_type": {"code"}, "client_id": {client}, "redirect_uri": {callback}, "state": {"s1"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"}, "resource": {base + "/mcp"},
	}
	for k, v := range change {
		q.Set(k, v)
	}

	return base + "/authorize?" + q.Encode()
}

func (w *world) do(c *http.Client, method, u string, form url.Values) *http.Response {
	w.t.Helper()

	req, err := http.NewRequestWithContext(w.t.Context(), method, u, strings.NewReader(form.Encode()))
	require.NoError(w.t, err)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	res, err := c.Do(req)
	require.NoError(w.t, err)
	w.t.Cleanup(func() { _ = res.Body.Close() })

	return res
}

// login goes through the whole flow and returns the last answer.
func (w *world) login() *http.Response {
	w.t.Helper()

	b := w.browser()

	return w.do(b, http.MethodPost, base+"/authorize", w.open(b, nil))
}

// open shows the login page and returns the form behind its button.
func (w *world) open(b *http.Client, change map[string]string) url.Values {
	w.t.Helper()

	res := w.do(b, http.MethodGet, request(change), nil)
	require.Equal(w.t, http.StatusOK, res.StatusCode)

	page, err := io.ReadAll(res.Body)
	require.NoError(w.t, err)

	key := regexp.MustCompile(`name="key" value="([^"]+)"`).FindSubmatch(page)
	require.NotNil(w.t, key)

	return url.Values{"key": {string(key[1])}}
}

func (w *world) code() string {
	w.t.Helper()

	res := w.login()
	require.Equal(w.t, http.StatusSeeOther, res.StatusCode)

	to, err := res.Location()
	require.NoError(w.t, err)
	require.True(w.t, strings.HasPrefix(to.String(), callback+"?"))
	require.Equal(w.t, "s1", to.Query().Get("state"))
	require.Equal(w.t, base, to.Query().Get("iss"))

	return to.Query().Get("code")
}

type tokens struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	Expires int    `json:"expires_in"`
	Error   string `json:"error"`
}

func (w *world) token(form map[string]string) tokens {
	w.t.Helper()

	f := url.Values{"client_id": {client}, "resource": {base + "/mcp"}}
	for k, v := range form {
		f.Set(k, v)
	}

	res := w.do(w.browser(), http.MethodPost, base+"/token", f)
	require.Equal(w.t, "no-store", res.Header.Get("Cache-Control"))

	var out tokens
	require.NoError(w.t, json.NewDecoder(res.Body).Decode(&out))
	require.Equal(w.t, out.Error == "", res.StatusCode == http.StatusOK)

	return out
}

func (w *world) redeem(code string, change map[string]string) tokens {
	w.t.Helper()

	f := map[string]string{"grant_type": "authorization_code", "code": code, "redirect_uri": callback, "code_verifier": verifier}
	maps.Copy(f, change)

	return w.token(f)
}

func (w *world) refresh(token string) tokens {
	w.t.Helper()

	return w.token(map[string]string{"grant_type": "refresh_token", "refresh_token": token})
}

func (w *world) status(access string) int {
	w.t.Helper()

	req, err := http.NewRequestWithContext(w.t.Context(), http.MethodPost, base+"/mcp",
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	require.NoError(w.t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")

	if access != "" {
		req.Header.Set("Authorization", "Bearer "+access)
	}

	res, err := w.browser().Do(req)
	require.NoError(w.t, err)

	defer res.Body.Close()

	if res.StatusCode == http.StatusUnauthorized {
		require.Contains(w.t, res.Header.Get("WWW-Authenticate"), base+"/.well-known/oauth-protected-resource/mcp")
	}

	return res.StatusCode
}

// edit changes every stored record of a bucket, for example to let time pass.
func (w *world) edit(bucket string, change func(record map[string]any)) {
	w.t.Helper()

	require.NoError(w.t, w.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(bucket))
		changed := map[string][]byte{}

		if err := b.ForEach(func(k, raw []byte) error {
			var record map[string]any
			if err := json.Unmarshal(raw, &record); err != nil {
				return err
			}

			change(record)

			out, err := json.Marshal(record)
			changed[string(k)] = out

			return err
		}); err != nil {
			return err
		}

		for k, v := range changed {
			if err := b.Put([]byte(k), v); err != nil {
				return err
			}
		}

		return nil
	}))
}

// loginStates returns the secret Google state of every open login.
func (w *world) loginStates() []string {
	w.t.Helper()

	var states []string

	w.edit("auth_logins", func(r map[string]any) { states = append(states, r["GoogleState"].(string)) }) //nolint:forcetypeassert // a panic fails the test

	return states
}

func ago(d time.Duration) string { return time.Now().Add(-d).Format(time.RFC3339Nano) }

func expire(r map[string]any) { r["ExpiresAt"] = ago(time.Second) }

type bearer struct {
	inner http.RoundTripper
	token string
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)

	return b.inner.RoundTrip(r)
}

// connect logs in and opens an MCP session.
func (w *world) connect() *mcp.ClientSession {
	w.t.Helper()

	access := w.redeem(w.code(), nil).Access
	s, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(w.t.Context(), &mcp.StreamableClientTransport{
		Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearer{w.route(), access}}, DisableStandaloneSSE: true,
	}, nil)
	require.NoError(w.t, err)
	w.t.Cleanup(func() { _ = s.Close() })

	return s
}

// call decodes the tool's answer into out, or returns its error text.
func (w *world) call(s *mcp.ClientSession, tool string, args, out any) string {
	w.t.Helper()

	res, err := s.CallTool(w.t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
	require.NoError(w.t, err)

	if res.IsError {
		return res.Content[0].(*mcp.TextContent).Text //nolint:forcetypeassert // a panic fails the test
	}

	b, err := json.Marshal(res.StructuredContent)
	require.NoError(w.t, err)
	require.NoError(w.t, json.Unmarshal(b, out))

	return ""
}
