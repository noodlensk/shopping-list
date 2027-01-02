// Package auth lets Claude in after one specific Google account has signed in.
//
// It is an OAuth 2.1 authorization server cut down to a single case: one person, one kind of
// client (Claude's hosted apps), one return address. There is no client registration.
package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/noodlensk/shopping-list/internal/access"
	"go.uber.org/zap"
	"golang.org/x/time/rate"
)

const (
	cookieName = "__Host-shopping-list-login"
	maxField   = 2048
	maxForm    = 64 << 10
)

// Config describes the one allowed setup.
type Config struct {
	PublicURL    string // https://host, no slash at the end
	AllowedEmail string
	Google       Google
}

// Store keeps what a login leaves behind. Secrets are stored as hashes. The functions decide while
// the record is locked; when they return access.ErrEnded, all access given by that login is removed.
type Store interface {
	AddLogin(ctx context.Context, id access.Secret, l access.Login, now time.Time) error
	Login(ctx context.Context, id access.Secret, now time.Time) (access.Login, error)
	TakeLogin(ctx context.Context, id access.Secret, now time.Time) (access.Login, error)
	Grant(ctx context.Context, code access.Secret, c access.Code, admit func(*access.Owner) error) error
	RedeemCode(ctx context.Context, code access.Secret, next access.Tokens, redeem func(*access.Code) error) error
	RotateRefreshToken(ctx context.Context, token access.Secret, next access.Tokens, rotate func(*access.RefreshToken) error) error
	AccessToken(ctx context.Context, token access.Secret, now time.Time) (clientID string, expires time.Time, err error)
}

// Server serves the login endpoints and checks access tokens.
type Server struct {
	cfg    Config
	store  Store
	log    *zap.SugaredLogger
	limits *limits

	googleCallback string
}

// New returns a Server. The store keeps logins, codes and tokens.
func New(cfg Config, st Store, log *zap.SugaredLogger) (*Server, error) {
	u, err := url.Parse(cfg.PublicURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Path != "" || u.RawQuery != "" {
		return nil, errors.New("the public URL must look like https://host")
	}

	if !strings.Contains(cfg.AllowedEmail, "@") || cfg.Google.ClientID == "" || cfg.Google.ClientSecret == "" {
		return nil, errors.New("the allowed email and the Google client ID and secret are required")
	}

	return &Server{
		cfg: cfg, store: st, log: log, limits: &limits{by: map[netip.Prefix]*rate.Limiter{}},
		googleCallback: cfg.PublicURL + "/google/callback",
	}, nil
}

func (s *Server) resource() string { return s.cfg.PublicURL + "/mcp" }

// ResourceMetadataURL is announced to clients that come without a token.
func (s *Server) ResourceMetadataURL() string {
	return s.cfg.PublicURL + "/.well-known/oauth-protected-resource/mcp"
}

// Register adds the endpoints. token wraps the one endpoint only Claude's servers call. A device has
// its own, because its address can be any.
func (s *Server) Register(mux *http.ServeMux, token func(http.Handler) http.Handler) {
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", s.resourceMetadata)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", s.resourceMetadata)
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", s.serverMetadata)
	mux.Handle("GET /authorize", s.limit(s.authorize))
	mux.Handle("POST /authorize", s.limit(s.toGoogle))
	mux.Handle("GET /google/callback", s.limit(s.fromGoogle))
	mux.Handle("POST /token", token(s.token(claude)))
	mux.Handle("POST /device/token", s.limit(s.token(device)))
}

func (s *Server) limit(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.limits.allow(ClientAddr(r)) {
			s.page(w, http.StatusTooManyRequests, pageData{Message: "Too many attempts. Wait a minute and try again."})

			return
		}

		next(w, r)
	})
}

func (s *Server) resourceMetadata(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"resource":                 s.resource(),
		"authorization_servers":    []string{s.cfg.PublicURL},
		"bearer_methods_supported": []string{"header"},
	})
}

func (s *Server) serverMetadata(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                         s.cfg.PublicURL,
		"authorization_endpoint":                         s.cfg.PublicURL + "/authorize",
		"token_endpoint":                                 s.cfg.PublicURL + "/token",
		"response_types_supported":                       []string{"code"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"client_id_metadata_document_supported":          true,
		"authorization_response_iss_parameter_supported": true,
	})
}

func (s *Server) validResource(v string) bool {
	return strings.TrimSuffix(v, "/") == s.resource()
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	_ = json.NewEncoder(w).Encode(v) //nolint:errchkjson // the status is already sent
}
