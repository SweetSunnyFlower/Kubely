package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kubely/kubely/internal/api"
	"github.com/kubely/kubely/internal/auth"
	"github.com/kubely/kubely/internal/config"
	"github.com/kubely/kubely/internal/secret"
	"github.com/kubely/kubely/internal/sso"
	"github.com/kubely/kubely/internal/store"

	// Register providers.
	_ "github.com/kubely/kubely/internal/provider/git/github"
	_ "github.com/kubely/kubely/internal/provider/git/gitea"
	_ "github.com/kubely/kubely/internal/provider/git/gitlab"
	_ "github.com/kubely/kubely/internal/provider/registry/ecr"
	_ "github.com/kubely/kubely/internal/provider/registry/harbor"
	_ "github.com/kubely/kubely/internal/provider/registry/registryv2"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	box, err := secret.NewBox(cfg.EncryptionKey)
	if err != nil {
		return fmt.Errorf("KUBELY_ENCRYPTION_KEY: %w", err)
	}
	gin.SetMode(gin.ReleaseMode)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		return err
	}
	if err := bootstrapAdmin(ctx, st, cfg, log); err != nil {
		return err
	}

	apiSrv := api.New(st, auth.NewTokenManager(cfg.JWTSecret, cfg.JWTTTL), box, cfg.Build, log)
	ssoCfg := api.SSO{ManageAdmin: cfg.SSOManageAdmin}
	if cfg.OIDC.Enabled() {
		if ssoCfg.OIDC, err = sso.NewOIDC(ctx, cfg.OIDC); err != nil {
			log.Error("oidc", "err", err)
			os.Exit(1)
		}
		log.Info("oidc sign-in enabled", "issuer", cfg.OIDC.Issuer)
	}
	if cfg.LDAP.Enabled() {
		if ssoCfg.LDAP, err = sso.NewLDAP(cfg.LDAP); err != nil {
			log.Error("ldap", "err", err)
			os.Exit(1)
		}
		log.Info("ldap sign-in enabled", "url", cfg.LDAP.URL)
	}
	apiSrv.SetSSO(ssoCfg)
	apiSrv.ServeWeb(cfg.WebDir)
	go apiSrv.WatchBuilds(ctx)
	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           apiSrv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", cfg.HTTPAddr)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		log.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	}
	return nil
}

func bootstrapAdmin(ctx context.Context, st *store.Store, cfg *config.Config, log *slog.Logger) error {
	n, err := st.CountUsers(ctx)
	if err != nil || n > 0 {
		return err
	}
	if cfg.AdminPassword == "" {
		return errors.New("no users exist: set KUBELY_ADMIN_PASSWORD to create the initial admin")
	}
	hash, err := auth.HashPassword(cfg.AdminPassword)
	if err != nil {
		return err
	}
	u := &store.User{Username: cfg.AdminUsername, PasswordHash: hash, DisplayName: "Administrator", IsAdmin: true}
	if err := st.CreateUser(ctx, u); err != nil {
		return err
	}
	log.Info("created initial admin user", "username", u.Username)
	return nil
}
