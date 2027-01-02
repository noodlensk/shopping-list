package auth

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/noodlensk/shopping-list/internal/access"
)

var (
	errGrantType   = errors.New("unsupported grant type")
	errUnavailable = errors.New("temporarily unavailable")
)

type tokenResponse struct {
	AccessToken  access.Secret `json:"access_token"`
	TokenType    string        `json:"token_type"`
	ExpiresIn    int           `json:"expires_in"`
	RefreshToken access.Secret `json:"refresh_token,omitempty"`
}

// token gives tokens to one kind of client.
func (s *Server) token(to client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")

		r.Body = http.MaxBytesReader(w, r.Body, maxForm)
		if err := r.ParseForm(); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})

			return
		}

		f := r.PostForm
		if v := f.Get("resource"); v != "" && !s.validResource(v) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_target"})

			return
		}

		next, err := s.exchange(r.Context(), to, f)

		switch {
		case errors.Is(err, errGrantType):
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported_grant_type"})
		case errors.Is(err, access.ErrRefused), errors.Is(err, access.ErrNotFound), errors.Is(err, access.ErrEnded):
			s.log.Warnw("token refused", "grant_type", f.Get("grant_type"))
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
		case err != nil:
			s.log.Errorw("token", "error", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "server_error"})
		default:
			writeJSON(w, http.StatusOK, tokenResponse{
				AccessToken: next.Access, TokenType: "Bearer",
				ExpiresIn: int(next.AccessExpiresAt.Sub(next.IssuedAt).Seconds()), RefreshToken: next.Refresh,
			})
		}
	}
}

// exchange gives new tokens for a code or a refresh token.
func (s *Server) exchange(ctx context.Context, to client, f url.Values) (access.Tokens, error) {
	now := time.Now()
	clientID := f.Get("client_id")

	if c, known := findClient(clientID); !known || c != to {
		return access.Tokens{}, access.ErrRefused
	}

	next := access.NewTokens(now)
	if to == device {
		next = access.NewDeviceTokens(now)
	}

	var err error

	switch f.Get("grant_type") {
	case "authorization_code":
		if f.Get("redirect_uri") != to.callback {
			return access.Tokens{}, access.ErrRefused
		}

		err = s.store.RedeemCode(ctx, access.Secret(f.Get("code")), next, func(c *access.Code) error {
			return c.Redeem(clientID, f.Get("code_verifier"), now)
		})
	case "refresh_token":
		err = s.store.RotateRefreshToken(ctx, access.Secret(f.Get("refresh_token")), next, func(t *access.RefreshToken) error {
			return t.Rotate(clientID, now)
		})
		if errors.Is(err, access.ErrEnded) {
			s.log.Warnw("rotated refresh token used again, access ended")
		}
	default:
		err = errGrantType
	}

	if err != nil {
		return access.Tokens{}, err
	}

	return next, nil
}

// Verify checks Claude's access token.
func (s *Server) Verify(ctx context.Context, token string, _ *http.Request) (*sdkauth.TokenInfo, error) {
	return s.verify(ctx, token, claude)
}

// VerifyDevice checks a device's access token.
func (s *Server) VerifyDevice(ctx context.Context, token string, _ *http.Request) (*sdkauth.TokenInfo, error) {
	return s.verify(ctx, token, device)
}

func (s *Server) verify(ctx context.Context, token string, from client) (*sdkauth.TokenInfo, error) {
	clientID, expires, err := s.store.AccessToken(ctx, access.Secret(token), time.Now())
	if errors.Is(err, access.ErrNotFound) {
		return nil, sdkauth.ErrInvalidToken
	}

	if err != nil {
		s.log.Errorw("check token", "error", err)

		return nil, errUnavailable // the SDK sends this text to the caller
	}

	if c, known := findClient(clientID); !known || c != from {
		return nil, sdkauth.ErrInvalidToken
	}

	return &sdkauth.TokenInfo{Expiration: expires, UserID: "owner"}, nil
}
