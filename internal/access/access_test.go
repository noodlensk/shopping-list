package access_test

import (
	"crypto/sha256"
	"encoding/base64"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/noodlensk/shopping-list/internal/access"
)

const (
	client   = "https://claude.ai/client"
	verifier = "verifier"
)

func TestOnlyTheFirstAccountWithTheAllowedEmailIsAdmitted(t *testing.T) {
	t.Parallel()

	me := access.Person{Subject: "42", Email: "Me@example.com", EmailVerified: true}

	var owner access.Owner

	for name, p := range map[string]access.Person{
		"other email": {Subject: "42", Email: "you@example.com", EmailVerified: true},
		"unverified":  {Subject: "42", Email: "me@example.com"},
		"no account":  {Email: "me@example.com", EmailVerified: true},
	} {
		require.ErrorIs(t, owner.Admit(p, "me@example.com"), access.ErrWrongAccount, name)
		require.Empty(t, owner, name)
	}

	require.NoError(t, owner.Admit(me, "me@example.com"))
	require.Equal(t, access.Owner("42"), owner)
	require.NoError(t, owner.Admit(me, "me@example.com"), "and again")

	me.Subject = "43"
	require.ErrorIs(t, owner.Admit(me, "me@example.com"), access.ErrWrongAccount)
	require.Equal(t, access.Owner("42"), owner)
}

func TestCodeWorksOnceForAMinute(t *testing.T) {
	t.Parallel()

	start := time.Now()
	sum := sha256.Sum256([]byte(verifier))
	login, _ := access.NewLogin(client, "state", base64.RawURLEncoding.EncodeToString(sum[:]), start)
	require.Equal(t, start.Add(10*time.Minute), login.ExpiresAt)

	for name, c := range map[string]struct {
		client, verifier string
		after            time.Duration
		want             error
	}{
		"in time":        {client, verifier, time.Minute - 1, nil},
		"too late":       {client, verifier, time.Minute, access.ErrEnded},
		"other client":   {"https://claude.ai/other", verifier, 0, access.ErrEnded},
		"wrong verifier": {client, "guess", 0, access.ErrEnded},
	} {
		code, _ := login.NewCode(start)
		require.ErrorIs(t, code.Redeem(c.client, c.verifier, start.Add(c.after)), c.want, name)
		require.Equal(t, c.want == nil, code.Used, name)
	}

	code, _ := login.NewCode(start)
	require.NoError(t, code.Redeem(client, verifier, start))
	require.ErrorIs(t, code.Redeem(client, verifier, start), access.ErrEnded)
}

func TestRotatedRefreshTokenWorksForOneMoreMinute(t *testing.T) {
	t.Parallel()

	start := time.Now()
	token := access.RefreshToken{ClientID: client, ExpiresAt: start.Add(time.Hour)}

	require.ErrorIs(t, token.Rotate("https://claude.ai/other", start), access.ErrRefused)
	require.Nil(t, token.RotatedAt)

	require.NoError(t, token.Rotate(client, start))
	require.NoError(t, token.Rotate(client, start.Add(time.Minute)))
	require.Equal(t, start, *token.RotatedAt, "a retry does not give more time")
	require.ErrorIs(t, token.Rotate(client, start.Add(time.Minute+1)), access.ErrEnded)

	fresh := access.RefreshToken{ClientID: client, ExpiresAt: start.Add(time.Hour)}
	require.ErrorIs(t, fresh.Rotate(client, start.Add(time.Hour)), access.ErrRefused, "expired")
}

func TestTokensLastAnHourAndNinetyDays(t *testing.T) {
	t.Parallel()

	start := time.Now()
	got := access.NewTokens(start)
	require.Equal(t, start.Add(time.Hour), got.AccessExpiresAt)
	require.Equal(t, start.Add(90*24*time.Hour), got.RefreshExpiresAt)
	require.NotEqual(t, got.Access, got.Refresh)
}
