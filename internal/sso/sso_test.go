package sso

import "testing"

func TestOIDCIdentity(t *testing.T) {
	o := &OIDC{cfg: OIDCConfig{UsernameClaim: "preferred_username", GroupsClaim: "groups", AdminGroup: "ops"}}
	id, err := o.identity(map[string]any{"preferred_username": "alice", "email": "a@x", "groups": []any{"dev", "ops"}})
	if err != nil || id.Username != "alice" || !id.IsAdmin {
		t.Fatalf("id = %+v, %v", id, err)
	}
	id, _ = o.identity(map[string]any{"email": "bob@x", "groups": []any{"dev"}})
	if id.Username != "bob@x" || id.IsAdmin {
		t.Fatalf("fallback id = %+v", id)
	}
	if _, err := o.identity(map[string]any{"preferred_username": "bad name"}); err == nil {
		t.Fatal("want invalid username")
	}
}

func TestLDAPConfig(t *testing.T) {
	if _, err := NewLDAP(LDAPConfig{URL: "ldap://x", BaseDN: "dc=x", UserFilter: "(uid=%s)"}); err == nil {
		t.Fatal("plaintext ldap must be refused")
	}
	l, err := NewLDAP(LDAPConfig{URL: "ldaps://x", BaseDN: "dc=x", UserFilter: "(uid=%s)"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Authenticate("alice", ""); err != ErrInvalidCredentials {
		t.Fatal("empty password must be rejected before dialing")
	}
}
