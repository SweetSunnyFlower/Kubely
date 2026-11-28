-- +goose Up
CREATE TABLE audit_logs (
    id          BIGSERIAL PRIMARY KEY,
    user_id     BIGINT REFERENCES users(id) ON DELETE SET NULL,
    username    TEXT NOT NULL DEFAULT '',      -- kept even if the user is deleted
    project_id  BIGINT REFERENCES projects(id) ON DELETE SET NULL,
    action      TEXT NOT NULL,                 -- e.g. release.create, rollout.abort, terminal.open
    target      TEXT NOT NULL DEFAULT '',      -- human-readable object, e.g. app/env/pod
    detail      JSONB NOT NULL DEFAULT '{}',
    status      INT NOT NULL DEFAULT 0,        -- HTTP status of the request
    ip          TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX audit_logs_created ON audit_logs (created_at DESC);
CREATE INDEX audit_logs_project ON audit_logs (project_id, created_at DESC);
CREATE INDEX audit_logs_user ON audit_logs (user_id, created_at DESC);

-- External identities (OIDC / LDAP). Local users keep auth_source='local'.
ALTER TABLE users ADD COLUMN auth_source TEXT NOT NULL DEFAULT 'local';
ALTER TABLE users ADD COLUMN email TEXT NOT NULL DEFAULT '';

-- Per-cluster Prometheus endpoint for time-series metrics (optional).
ALTER TABLE clusters ADD COLUMN prometheus_url TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE clusters DROP COLUMN prometheus_url;
ALTER TABLE users DROP COLUMN email;
ALTER TABLE users DROP COLUMN auth_source;
DROP TABLE audit_logs;
