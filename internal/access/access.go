// Package access holds who may reach the list and for how long. It knows nothing about HTTP or
// the database.
package access

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"strings"
	"time"
)

// How long each step of getting access lasts.
const (
	LoginTTL   = 10 * time.Minute
	CodeTTL    = time.Minute
	AccessTTL  = time.Hour
	RefreshTTL = 90 * 24 * time.Hour
	// DeviceTTL is long because a speaker that loses power while renewing would lose its access.
	DeviceTTL = 10 * 365 * 24 * time.Hour
	// RefreshGrace is how long a rotated refresh token still works, in case Claude never got the answer.
	RefreshGrace = time.Minute
)

// Errors a caller can act on.
var (
	ErrNotFound     = errors.New("no such login, code or token")
	ErrRefused      = errors.New("access refused")
	ErrWrongAccount = errors.New("the list belongs to another account")
	// ErrEnded means a secret leaked or was misused, so everything its login gave has to end.
	ErrEnded = errors.New("access ended")
)

// Secret is a random value that proves something to whoever knows it. Only its hash is stored.
type Secret string

// NewSecret returns a value nobody can guess.
func NewSecret() Secret { return Secret(rand.Text() + rand.Text()) }

// Hash is what may be stored.
func (s Secret) Hash() []byte {
	sum := sha256.Sum256([]byte(s))

	return sum[:]
}

// Person is who Google says has signed in.
type Person struct {
	Subject       string // the Google account; an email address can move to another one
	Email         string
	EmailVerified bool
}

// Owner is the Google account the list belongs to. It is empty until the first login.
type Owner string

// Admit lets in only the person with the allowed email. The first account to get here becomes the
// owner, and any other one is refused, even if it gets hold of the same email address.
func (o *Owner) Admit(p Person, allowedEmail string) error {
	if p.Subject == "" || !p.EmailVerified || !strings.EqualFold(p.Email, allowedEmail) {
		return ErrWrongAccount
	}

	if *o == "" {
		*o = Owner(p.Subject)
	}

	if *o != Owner(p.Subject) {
		return ErrWrongAccount
	}

	return nil
}

// Login is one attempt to sign in, from Claude's request until Google confirms the person.
type Login struct {
	GoogleState, GoogleVerifier, Nonce string
	ClientID, ClientState, Challenge   string
	ExpiresAt                          time.Time
}

// NewLogin starts a login for a client. The secret ties it to one browser.
func NewLogin(clientID, clientState, challenge string, now time.Time) (Login, Secret) {
	return Login{
		GoogleState: rand.Text(), GoogleVerifier: string(NewSecret()), Nonce: rand.Text(),
		ClientID: clientID, ClientState: clientState, Challenge: challenge, ExpiresAt: now.Add(LoginTTL),
	}, NewSecret()
}

// NewCode returns the code that Claude exchanges for tokens after this login.
func (l Login) NewCode(now time.Time) (Code, Secret) {
	return Code{ClientID: l.ClientID, Challenge: l.Challenge, ExpiresAt: now.Add(CodeTTL)}, NewSecret()
}

// Code is a one-time authorization code.
type Code struct {
	ClientID, Challenge string
	Used                bool
	ExpiresAt           time.Time
}

// Redeem uses the code up. Any wrong attempt means that the code leaked, so it ends the access.
func (c *Code) Redeem(clientID, verifier string, now time.Time) error {
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])

	matches := subtle.ConstantTimeCompare([]byte(challenge), []byte(c.Challenge)) == 1
	if c.Used || c.ClientID != clientID || !matches || !now.Before(c.ExpiresAt) {
		return ErrEnded
	}

	c.Used = true

	return nil
}

// RefreshToken can be exchanged for new tokens. RotatedAt is nil until then.
type RefreshToken struct {
	ClientID  string
	RotatedAt *time.Time
	ExpiresAt time.Time
}

// Rotate exchanges the token. Using a rotated one later means that it leaked, so it ends
// the access.
func (t *RefreshToken) Rotate(clientID string, now time.Time) error {
	if t.ClientID != clientID || !now.Before(t.ExpiresAt) {
		return ErrRefused
	}

	if t.RotatedAt == nil {
		t.RotatedAt = &now
	}

	if now.Sub(*t.RotatedAt) > RefreshGrace {
		return ErrEnded
	}

	return nil
}

// Tokens is what one exchange gives. A device gets no refresh token.
type Tokens struct {
	Access, Refresh                             Secret
	IssuedAt, AccessExpiresAt, RefreshExpiresAt time.Time
}

// NewTokens returns a new pair.
func NewTokens(now time.Time) Tokens {
	return Tokens{
		Access: NewSecret(), Refresh: NewSecret(),
		IssuedAt: now, AccessExpiresAt: now.Add(AccessTTL), RefreshExpiresAt: now.Add(RefreshTTL),
	}
}

// NewDeviceTokens returns the access of a device, which lasts until the owner signs out.
func NewDeviceTokens(now time.Time) Tokens {
	return Tokens{Access: NewSecret(), IssuedAt: now, AccessExpiresAt: now.Add(DeviceTTL)}
}
