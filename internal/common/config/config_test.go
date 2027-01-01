package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/noodlensk/shopping-list/internal/common/config"
	"github.com/stretchr/testify/require"
)

const basic = "Telegram: {Token: t, AllowedUsers: [1]}\nStorage: {Path: x.db}\n"

func parse(t *testing.T, text string) (*config.Config, error) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(text), 0o600))

	return config.Parse(path)
}

func TestExampleIsValid(t *testing.T) {
	t.Parallel()

	cfg, err := config.Parse("../../../config.example.yaml")
	require.NoError(t, err)
	require.Equal(t, "https://shopping-list.example.com", cfg.MCP.PublicURL)
}

func TestMCPIsOptionalButComplete(t *testing.T) {
	t.Parallel()

	// A leftover Alice section must not stop the app.
	cfg, err := parse(t, basic+"Alice: {Listen: ':8080', SkillID: x}\n")
	require.NoError(t, err)
	require.Empty(t, cfg.MCP.Listen)

	fields := []string{"Listen: ':8080'", "PublicURL: 'https://x'", "AllowedEmail: me@x", "GoogleClientID: id", "GoogleClientSecret: s"}
	_, err = parse(t, basic+"MCP: {"+strings.Join(fields, ", ")+"}\n")
	require.NoError(t, err)

	for i := 1; i < len(fields); i++ {
		missing := append(append([]string{}, fields[:i]...), fields[i+1:]...)
		_, err := parse(t, basic+"MCP: {"+strings.Join(missing, ", ")+"}\n")
		require.ErrorContains(t, err, "MCP.PublicURL", "without %s", fields[i])
	}
}
