// Package config loads server configuration from environment variables.
package config

import (
	"errors"
	"time"

	"github.com/caarlos0/env/v11"

	"github.com/kubely/kubely/internal/api"
	"github.com/kubely/kubely/internal/sso"
)

type Config struct {
	HTTPAddr    string        `env:"KUBELY_HTTP_ADDR" envDefault:":8080"`
	DatabaseURL string        `env:"KUBELY_DATABASE_URL" envDefault:"postgres://kubely:kubely@localhost:5432/kubely?sslmode=disable"`
	JWTSecret   string        `env:"KUBELY_JWT_SECRET"`
	JWTTTL      time.Duration `env:"KUBELY_JWT_TTL" envDefault:"12h"`
	// 32-byte key (hex or base64) encrypting kubeconfigs and integration credentials.
	// Losing it makes stored credentials unrecoverable. Generate: openssl rand -hex 32
	EncryptionKey string `env:"KUBELY_ENCRYPTION_KEY"`

	// Bootstrap admin, created on first start when the users table is empty.
	AdminUsername string `env:"KUBELY_ADMIN_USERNAME" envDefault:"admin"`
	AdminPassword string `env:"KUBELY_ADMIN_PASSWORD"`

	Build api.BuildConfig
	// Directory holding the built web UI (web/dist). Empty: API only.
	WebDir string `env:"KUBELY_WEB_DIR"`

	OIDC sso.OIDCConfig
	LDAP sso.LDAPConfig
	// When true, IdP admin-group membership also revokes platform admin on login.
	SSOManageAdmin bool `env:"KUBELY_SSO_MANAGE_ADMIN"`
}

func Load() (*Config, error) {
	var c Config
	if err := env.Parse(&c); err != nil {
		return nil, err
	}
	if len(c.JWTSecret) < 32 {
		return nil, errors.New("KUBELY_JWT_SECRET must be set and at least 32 characters")
	}
	return &c, nil
}
