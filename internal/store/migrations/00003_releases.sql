-- +goose Up
-- Per-app, per-environment deployment settings (what gets rendered into the CR besides the image).
CREATE TABLE app_env_configs (
    application_id BIGINT NOT NULL REFERENCES applications(id) ON DELETE CASCADE,
    environment_id BIGINT NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
    spec           JSONB NOT NULL DEFAULT '{}', -- replicas, port, env, resources, ingress
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (application_id, environment_id)
);

-- Immutable release history. Rollback = new release copying an older one's spec.
CREATE TABLE releases (
    id             BIGSERIAL PRIMARY KEY,
    application_id BIGINT NOT NULL REFERENCES applications(id) ON DELETE CASCADE,
    environment_id BIGINT NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
    version        INT NOT NULL,                -- 1, 2, 3 ... per app+env
    image          TEXT NOT NULL,
    spec           JSONB NOT NULL,              -- full rendered ApplicationSpec
    rollback_of    BIGINT REFERENCES releases(id) ON DELETE SET NULL,
    status         TEXT NOT NULL DEFAULT 'pending', -- pending | applied | failed
    message        TEXT NOT NULL DEFAULT '',
    created_by     BIGINT REFERENCES users(id) ON DELETE SET NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (application_id, environment_id, version)
);
CREATE INDEX releases_app_env_idx ON releases (application_id, environment_id, id DESC);

-- +goose Down
DROP TABLE releases;
DROP TABLE app_env_configs;
