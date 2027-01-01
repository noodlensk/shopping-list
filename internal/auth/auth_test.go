package auth_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/noodlensk/shopping-list/internal/auth"
)

func TestIncompleteSettingsAreRefused(t *testing.T) {
	t.Parallel()

	for name, change := range map[string]func(*auth.Config){
		"no https":         func(c *auth.Config) { c.PublicURL = "http://list.example" },
		"no host":          func(c *auth.Config) { c.PublicURL = "https://" },
		"a path":           func(c *auth.Config) { c.PublicURL += "/" },
		"a query":          func(c *auth.Config) { c.PublicURL += "?a=b" },
		"unreadable":       func(c *auth.Config) { c.PublicURL = "https://list.example:x" },
		"no email":         func(c *auth.Config) { c.AllowedEmail = "me" },
		"no client ID":     func(c *auth.Config) { c.Google.ClientID = "" },
		"no client secret": func(c *auth.Config) { c.Google.ClientSecret = "" },
	} {
		cfg := auth.Config{
			PublicURL: "https://list.example", AllowedEmail: "me@example.com",
			Google: auth.Google{ClientID: "id", ClientSecret: "secret"},
		}

		_, err := auth.New(cfg, nil, zap.NewNop().Sugar())
		require.NoError(t, err)

		change(&cfg)
		_, err = auth.New(cfg, nil, zap.NewNop().Sugar())
		require.Error(t, err, name)
	}
}
