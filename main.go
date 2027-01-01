package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/boltdb/bolt"
	"github.com/noodlensk/shopping-list/internal/auth"
	"github.com/noodlensk/shopping-list/internal/auth/boltstore"
	"github.com/noodlensk/shopping-list/internal/common/config"
	"github.com/noodlensk/shopping-list/internal/common/logs"
	"github.com/noodlensk/shopping-list/internal/grocery/adapters"
	"github.com/noodlensk/shopping-list/internal/grocery/app"
	"github.com/noodlensk/shopping-list/internal/grocery/ports"
	"github.com/noodlensk/shopping-list/internal/grocery/service"
	"go.uber.org/zap"
)

const (
	dbOpenTimeout = 5 * time.Second

	readHeaderTimeout = 5 * time.Second
	readTimeout       = 15 * time.Second
	writeTimeout      = 30 * time.Second
	idleTimeout       = 2 * time.Minute
)

type stringList []string

func (i *stringList) String() string { return strings.Join(*i, ", ") }

func (i *stringList) Set(value string) error {
	*i = append(*i, value)

	return nil
}

func main() {
	logger := logs.NewLogger()

	var configFiles stringList

	flag.Var(&configFiles, "config", "Path to config file")
	signOut := flag.Bool("signout", false, "End all access given to Claude and exit; stop the app first")
	flag.Parse()

	if err := run(configFiles, *signOut, logger); err != nil {
		logger.Fatal(err)
	}
}

func run(configFiles []string, signOut bool, logger *zap.SugaredLogger) error {
	cfg, err := config.Parse(configFiles...)
	if err != nil {
		return fmt.Errorf("parse config: %w", err)
	}

	db, err := bolt.Open(cfg.Storage.Path, os.FileMode(0o600), &bolt.Options{Timeout: dbOpenTimeout})
	if err != nil {
		return fmt.Errorf("open %s (is the app already running?): %w", cfg.Storage.Path, err)
	}
	defer db.Close()

	logins, err := boltstore.New(db)
	if err != nil {
		return err
	}

	if signOut {
		if err := logins.SignOut(context.Background()); err != nil {
			return err
		}

		logger.Info("All access given to Claude has ended")

		return nil
	}

	application, err := service.NewApplication(db)
	if err != nil {
		return err
	}

	lists, err := adapters.NewTelegramListsBoltDB(db)
	if err != nil {
		return err
	}

	refresh := ports.NewRefresh()

	if cfg.MCP.Listen != "" {
		srv, err := newMCPServer(cfg, application, logins, refresh, logger)
		if err != nil {
			return err
		}

		go func() {
			logger.Infof("MCP listening on %s", srv.Addr)
			logger.Fatal(srv.ListenAndServe())
		}()
	}

	return ports.NewTelegram(cfg.Telegram.Token, cfg.Telegram.AllowedUsers, application, lists, refresh, logger)
}

func newMCPServer(
	cfg *config.Config, application *app.Application, logins auth.Store, refresh ports.Refresh, logger *zap.SugaredLogger,
) (*http.Server, error) {
	login, err := auth.New(auth.Config{
		PublicURL: cfg.MCP.PublicURL, AllowedEmail: cfg.MCP.AllowedEmail,
		Google: auth.Google{ClientID: cfg.MCP.GoogleClientID, ClientSecret: cfg.MCP.GoogleClientSecret},
	}, logins, logger)
	if err != nil {
		return nil, fmt.Errorf("MCP login: %w", err)
	}

	return &http.Server{
		Addr: cfg.MCP.Listen, Handler: ports.NewMCPHandler(application, login, refresh.Ask, logger),
		ReadHeaderTimeout: readHeaderTimeout, ReadTimeout: readTimeout, WriteTimeout: writeTimeout, IdleTimeout: idleTimeout,
	}, nil
}
