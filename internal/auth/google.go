package auth

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/noodlensk/shopping-list/internal/access"
)

const (
	googleTimeout   = 10 * time.Second
	maxGoogleAnswer = 1 << 20
)

// Google is the OAuth client registered in Google Cloud. The URLs are only changed in tests.
type Google struct {
	ClientID, ClientSecret string
	AuthURL, TokenURL      string
}

func (g Google) loginURL(callback string, login access.Login) string {
	sum := sha256.Sum256([]byte(login.GoogleVerifier))

	return cmp.Or(g.AuthURL, "https://accounts.google.com/o/oauth2/v2/auth") + "?" + url.Values{
		"client_id": {g.ClientID}, "redirect_uri": {callback}, "response_type": {"code"}, "scope": {"openid email"},
		"state": {login.GoogleState}, "nonce": {login.Nonce}, "prompt": {"select_account"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
	}.Encode()
}

// identify trades Google's code for the identity of the person. The ID token comes straight from
// Google over TLS, which OpenID Connect accepts in place of checking its signature (Core 3.1.3.7).
func (g Google) identify(ctx context.Context, code, callback string, login access.Login, now time.Time) (access.Person, error) {
	ctx, cancel := context.WithTimeout(ctx, googleTimeout)
	defer cancel()

	form := url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {callback},
		"client_id": {g.ClientID}, "client_secret": {g.ClientSecret}, "code_verifier": {login.GoogleVerifier},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cmp.Or(g.TokenURL, "https://oauth2.googleapis.com/token"),
		strings.NewReader(form.Encode()))
	if err != nil {
		return access.Person{}, fmt.Errorf("token request: %w", err)
	}

	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return access.Person{}, errors.New("token request failed")
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		return access.Person{}, fmt.Errorf("token request answered %d", res.StatusCode)
	}

	var out struct {
		IDToken string `json:"id_token"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxGoogleAnswer)).Decode(&out); err != nil {
		return access.Person{}, errors.New("unreadable token answer")
	}

	claims, err := readClaims(out.IDToken)
	if err != nil {
		return access.Person{}, err
	}

	if err := claims.check(g.ClientID, login.Nonce, now); err != nil {
		return access.Person{}, err
	}

	return access.Person{Subject: claims.Subject, Email: claims.Email, EmailVerified: claims.EmailVerified}, nil
}

type idClaims struct {
	Subject       string `json:"sub"`
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`

	Issuer   string `json:"iss"`
	Audience string `json:"aud"`
	Expires  int64  `json:"exp"`
	Nonce    string `json:"nonce"`
}

func readClaims(idToken string) (idClaims, error) {
	parts := strings.Split(idToken, ".")
	if len(parts) != 3 {
		return idClaims{}, errors.New("no ID token")
	}

	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return idClaims{}, errors.New("unreadable ID token")
	}

	var c idClaims
	if err := json.Unmarshal(payload, &c); err != nil {
		return idClaims{}, errors.New("unreadable ID token")
	}

	return c, nil
}

// check makes sure the token was issued by Google, now, for this app and this login.
func (c idClaims) check(clientID, nonce string, now time.Time) error {
	switch {
	case c.Issuer != "https://accounts.google.com" && c.Issuer != "accounts.google.com":
		return errors.New("ID token from another issuer")
	case c.Audience != clientID:
		return errors.New("ID token for another app")
	case now.Unix() >= c.Expires:
		return errors.New("expired ID token")
	case c.Nonce != nonce:
		return errors.New("ID token for another login")
	case c.Subject == "":
		return errors.New("ID token without a subject")
	}

	return nil
}
