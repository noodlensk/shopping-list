package config

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/viper"
)

type Config struct {
	Telegram struct {
		Token        string
		AllowedUsers []int64
	}
	Storage struct {
		Path string
	}
	// MCP is optional: with an empty Listen there is no Claude connector and no web server.
	MCP struct {
		Listen             string
		PublicURL          string // https://host, no slash at the end
		AllowedEmail       string // the one Google account that gets in
		GoogleClientID     string
		GoogleClientSecret string
	}
}

func Parse(paths ...string) (*Config, error) {
	if len(paths) == 0 {
		return nil, errors.New("empty path")
	}

	vp := viper.New()

	for _, path := range paths {
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("file %q does not exist", path)
		}

		vp.SetConfigFile(path)

		if err := vp.MergeInConfig(); err != nil {
			return nil, fmt.Errorf("read config: %w", err)
		}
	}

	cfg := &Config{}

	if err := vp.Unmarshal(cfg); err != nil {
		return nil, fmt.Errorf("unmarshal config to obj: %w", err)
	}

	var validationErrs []string

	if cfg.Telegram.Token == "" {
		validationErrs = append(validationErrs, "Telegram.Token should not be empty")
	}

	if len(cfg.Telegram.AllowedUsers) == 0 {
		validationErrs = append(validationErrs, "Telegram.AllowedUsers should not be empty")
	}

	if cfg.Storage.Path == "" {
		validationErrs = append(validationErrs, "Storage.Path should not be empty")
	}

	if m := cfg.MCP; m.Listen != "" && (m.PublicURL == "" || m.AllowedEmail == "" || m.GoogleClientID == "" || m.GoogleClientSecret == "") {
		validationErrs = append(validationErrs,
			"MCP.PublicURL, MCP.AllowedEmail, MCP.GoogleClientID and MCP.GoogleClientSecret are required when MCP.Listen is set")
	}

	if len(validationErrs) > 0 {
		return nil, errors.New("validation failed: " + strings.Join(validationErrs, ", "))
	}

	return cfg, nil
}
