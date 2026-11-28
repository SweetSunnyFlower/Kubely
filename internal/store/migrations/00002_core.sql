-- +goose Up
-- Integration configs contain credentials; store them encrypted.
ALTER TABLE integrations DROP COLUMN config;
ALTER TABLE integrations ADD COLUMN config_enc BYTEA NOT NULL;
ALTER TABLE integrations ADD CONSTRAINT integrations_kind_chk CHECK (kind IN ('git', 'registry'));

CREATE TABLE clusters (
    id             BIGSERIAL PRIMARY KEY,
    name           TEXT NOT NULL UNIQUE,
    description    TEXT NOT NULL DEFAULT '',
    api_server     TEXT NOT NULL DEFAULT '',
    kubeconfig_enc BYTEA NOT NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE projects (
    id           BIGSERIAL PRIMARY KEY,
    name         TEXT NOT NULL UNIQUE,
    display_name TEXT NOT NULL DEFAULT '',
    description  TEXT NOT NULL DEFAULT '',
    created_by   BIGINT REFERENCES users(id) ON DELETE SET NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE project_members (
    project_id BIGINT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    user_id    BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role       TEXT NOT NULL CHECK (role IN ('owner', 'developer', 'viewer')),
    PRIMARY KEY (project_id, user_id)
);

CREATE TABLE environments (
    id         BIGSERIAL PRIMARY KEY,
    project_id BIGINT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    cluster_id BIGINT NOT NULL REFERENCES clusters(id) ON DELETE RESTRICT,
    namespace  TEXT NOT NULL,
    protected  BOOLEAN NOT NULL DEFAULT FALSE, -- e.g. prod: only owners may release
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (project_id, name),
    UNIQUE (cluster_id, namespace)
);

CREATE TABLE applications (
    id                      BIGSERIAL PRIMARY KEY,
    project_id              BIGINT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    name                    TEXT NOT NULL,
    description             TEXT NOT NULL DEFAULT '',
    git_integration_id      BIGINT REFERENCES integrations(id) ON DELETE SET NULL,
    git_repo                TEXT NOT NULL DEFAULT '',
    registry_integration_id BIGINT REFERENCES integrations(id) ON DELETE SET NULL,
    image_repo              TEXT NOT NULL DEFAULT '',
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (project_id, name)
);

-- +goose Down
DROP TABLE applications;
DROP TABLE environments;
DROP TABLE project_members;
DROP TABLE projects;
DROP TABLE clusters;
ALTER TABLE integrations DROP CONSTRAINT integrations_kind_chk;
ALTER TABLE integrations DROP COLUMN config_enc;
ALTER TABLE integrations ADD COLUMN config JSONB NOT NULL DEFAULT '{}';
