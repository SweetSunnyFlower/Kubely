// Package sso authenticates users against external identity providers
// (OIDC and LDAP) and returns a normalized Identity for provisioning.
package sso

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-ldap/ldap/v3"
	"golang.org/x/oauth2"
)

// Identity is what a provider asserts about a user.
type Identity struct {
	Source      string // "oidc" | "ldap"
	Username    string
	DisplayName string
	Email       string
	IsAdmin     bool
}

var ErrInvalidCredentials = errors.New("invalid username or password")

// usernameRe matches what we accept as a platform username.
var usernameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@-]{0,127}$`)

func ValidUsername(u string) bool { return usernameRe.MatchString(u) }

// ---------- OIDC ----------

type OIDCConfig struct {
	Issuer       string   `env:"KUBELY_OIDC_ISSUER"`
	ClientID     string   `env:"KUBELY_OIDC_CLIENT_ID"`
	ClientSecret string   `env:"KUBELY_OIDC_CLIENT_SECRET"`
	RedirectURL  string   `env:"KUBELY_OIDC_REDIRECT_URL"` // https://kubely.example.com/api/v1/auth/oidc/callback
	Scopes       []string `env:"KUBELY_OIDC_SCOPES" envDefault:"openid,profile,email,groups"`
	// Claim used as the username (preferred_username, email, sub ...).
	UsernameClaim string `env:"KUBELY_OIDC_USERNAME_CLAIM" envDefault:"preferred_username"`
	GroupsClaim   string `env:"KUBELY_OIDC_GROUPS_CLAIM" envDefault:"groups"`
	// Members of this group become platform admins. Empty: never grant admin.
	AdminGroup string `env:"KUBELY_OIDC_ADMIN_GROUP"`
	// Display name on the login button.
	Name string `env:"KUBELY_OIDC_NAME" envDefault:"SSO"`
}

func (c OIDCConfig) Enabled() bool { return c.Issuer != "" }

type OIDC struct {
	cfg      OIDCConfig
	oauth    oauth2.Config
	verifier *oidc.IDTokenVerifier
}

func NewOIDC(ctx context.Context, c OIDCConfig) (*OIDC, error) {
	if c.ClientID == "" || c.RedirectURL == "" {
		return nil, errors.New("oidc: KUBELY_OIDC_CLIENT_ID and KUBELY_OIDC_REDIRECT_URL are required")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	p, err := oidc.NewProvider(ctx, c.Issuer)
	if err != nil {
		return nil, fmt.Errorf("oidc: discovery: %w", err)
	}
	return &OIDC{cfg: c, verifier: p.Verifier(&oidc.Config{ClientID: c.ClientID}),
		oauth: oauth2.Config{ClientID: c.ClientID, ClientSecret: c.ClientSecret, Endpoint: p.Endpoint(),
			RedirectURL: c.RedirectURL, Scopes: c.Scopes}}, nil
}

func (o *OIDC) Name() string { return o.cfg.Name }

// AuthURL builds the authorization redirect with state, nonce and PKCE.
func (o *OIDC) AuthURL(state, nonce, verifier string) string {
	return o.oauth.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier))
}

// Exchange redeems the code and verifies the ID token and nonce.
func (o *OIDC) Exchange(ctx context.Context, code, nonce, verifier string) (*Identity, error) {
	tok, err := o.oauth.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return nil, fmt.Errorf("oidc: exchange: %w", err)
	}
	raw, ok := tok.Extra("id_token").(string)
	if !ok {
		return nil, errors.New("oidc: no id_token in response")
	}
	idt, err := o.verifier.Verify(ctx, raw)
	if err != nil {
		return nil, fmt.Errorf("oidc: verify: %w", err)
	}
	if idt.Nonce != nonce {
		return nil, errors.New("oidc: nonce mismatch")
	}
	var claims map[string]any
	if err := idt.Claims(&claims); err != nil {
		return nil, err
	}
	return o.identity(claims)
}

func (o *OIDC) identity(claims map[string]any) (*Identity, error) {
	str := func(k string) string { s, _ := claims[k].(string); return s }
	id := &Identity{Source: "oidc", Username: str(o.cfg.UsernameClaim), DisplayName: str("name"), Email: str("email")}
	if id.Username == "" {
		id.Username = str("email")
	}
	if !ValidUsername(id.Username) {
		return nil, fmt.Errorf("oidc: claim %q is missing or not a valid username", o.cfg.UsernameClaim)
	}
	if o.cfg.AdminGroup != "" {
		groups, _ := claims[o.cfg.GroupsClaim].([]any)
		for _, g := range groups {
			if g == o.cfg.AdminGroup {
				id.IsAdmin = true
			}
		}
	}
	return id, nil
}

// ---------- LDAP ----------

type LDAPConfig struct {
	URL          string `env:"KUBELY_LDAP_URL"` // ldaps://ldap.example.com:636 or ldap://...:389
	StartTLS     bool   `env:"KUBELY_LDAP_START_TLS"`
	InsecureTLS  bool   `env:"KUBELY_LDAP_INSECURE_SKIP_VERIFY"`
	BindDN       string `env:"KUBELY_LDAP_BIND_DN"` // service account used to search
	BindPassword string `env:"KUBELY_LDAP_BIND_PASSWORD"`
	BaseDN       string `env:"KUBELY_LDAP_BASE_DN"`
	// %s is replaced by the escaped username.
	UserFilter   string `env:"KUBELY_LDAP_USER_FILTER" envDefault:"(&(objectClass=person)(uid=%s))"`
	NameAttr     string `env:"KUBELY_LDAP_NAME_ATTR" envDefault:"cn"`
	EmailAttr    string `env:"KUBELY_LDAP_EMAIL_ATTR" envDefault:"mail"`
	AdminGroupDN string `env:"KUBELY_LDAP_ADMIN_GROUP_DN"` // matched against memberOf
}

func (c LDAPConfig) Enabled() bool { return c.URL != "" }

type LDAP struct{ cfg LDAPConfig }

func NewLDAP(c LDAPConfig) (*LDAP, error) {
	if c.BaseDN == "" || !strings.Contains(c.UserFilter, "%s") {
		return nil, errors.New("ldap: KUBELY_LDAP_BASE_DN and a USER_FILTER containing %s are required")
	}
	if !strings.HasPrefix(c.URL, "ldaps://") && !c.StartTLS {
		return nil, errors.New("ldap: use ldaps:// or KUBELY_LDAP_START_TLS=true; plaintext binds are refused")
	}
	return &LDAP{cfg: c}, nil
}

func (l *LDAP) dial() (*ldap.Conn, error) {
	tc := &tls.Config{InsecureSkipVerify: l.cfg.InsecureTLS} //nolint:gosec // opt-in for lab setups
	conn, err := ldap.DialURL(l.cfg.URL, ldap.DialWithTLSConfig(tc))
	if err != nil {
		return nil, fmt.Errorf("ldap: dial: %w", err)
	}
	conn.SetTimeout(10 * time.Second)
	if l.cfg.StartTLS {
		if err := conn.StartTLS(tc); err != nil {
			conn.Close()
			return nil, fmt.Errorf("ldap: starttls: %w", err)
		}
	}
	return conn, nil
}

// Authenticate searches for the user with the service account, then binds as them.
func (l *LDAP) Authenticate(username, password string) (*Identity, error) {
	// An empty password would be an unauthenticated bind, which many servers accept.
	if !ValidUsername(username) || password == "" {
		return nil, ErrInvalidCredentials
	}
	conn, err := l.dial()
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if l.cfg.BindDN != "" {
		if err := conn.Bind(l.cfg.BindDN, l.cfg.BindPassword); err != nil {
			return nil, fmt.Errorf("ldap: service bind: %w", err)
		}
	}
	res, err := conn.Search(ldap.NewSearchRequest(l.cfg.BaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases,
		2, 10, false, fmt.Sprintf(l.cfg.UserFilter, ldap.EscapeFilter(username)),
		[]string{"dn", l.cfg.NameAttr, l.cfg.EmailAttr, "memberOf"}, nil))
	if err != nil {
		return nil, fmt.Errorf("ldap: search: %w", err)
	}
	if len(res.Entries) != 1 {
		return nil, ErrInvalidCredentials
	}
	e := res.Entries[0]
	if err := conn.Bind(e.DN, password); err != nil {
		if ldap.IsErrorWithCode(err, ldap.LDAPResultInvalidCredentials) {
			return nil, ErrInvalidCredentials
		}
		return nil, fmt.Errorf("ldap: user bind: %w", err)
	}
	id := &Identity{Source: "ldap", Username: username, DisplayName: e.GetAttributeValue(l.cfg.NameAttr),
		Email: e.GetAttributeValue(l.cfg.EmailAttr)}
	if l.cfg.AdminGroupDN != "" {
		for _, g := range e.GetAttributeValues("memberOf") {
			if strings.EqualFold(g, l.cfg.AdminGroupDN) {
				id.IsAdmin = true
			}
		}
	}
	return id, nil
}
