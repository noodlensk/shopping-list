package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/boltdb/bolt"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestSignOutNeedsTheAppToBeStopped(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	cfg, path := filepath.Join(dir, "config.yaml"), filepath.Join(dir, "test.db")
	require.NoError(t, os.WriteFile(cfg, []byte("Telegram: {Token: t, AllowedUsers: [1]}\nStorage: {Path: '"+path+"'}\n"), 0o600))

	running, err := bolt.Open(path, 0o600, nil)
	require.NoError(t, err)

	log := zap.NewNop().Sugar()
	require.ErrorContains(t, run([]string{cfg}, true, log), "already running")

	require.NoError(t, running.Close())
	require.NoError(t, run([]string{cfg}, true, log))
}
