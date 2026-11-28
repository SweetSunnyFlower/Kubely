-- +goose Up
-- Per-app build settings.
ALTER TABLE applications ADD COLUMN build_spec JSONB NOT NULL DEFAULT '{}'; -- {dockerfile, context, autoBuildBranches}
-- Cluster where build pods run (one platform-wide build cluster for now).
ALTER TABLE clusters ADD COLUMN is_build_cluster BOOLEAN NOT NULL DEFAULT FALSE;
CREATE UNIQUE INDEX clusters_one_build ON clusters (is_build_cluster) WHERE is_build_cluster;

CREATE TABLE builds (
    id             BIGSERIAL PRIMARY KEY,
    application_id BIGINT NOT NULL REFERENCES applications(id) ON DELETE CASCADE,
    number         INT NOT NULL,              -- per app
    ref            TEXT NOT NULL,             -- branch/tag/sha requested
    commit_sha     TEXT NOT NULL DEFAULT '',
    commit_message TEXT NOT NULL DEFAULT '',
    image          TEXT NOT NULL,             -- target image ref
    status         TEXT NOT NULL DEFAULT 'pending', -- pending | running | succeeded | failed
    message        TEXT NOT NULL DEFAULT '',
    cluster_id     BIGINT REFERENCES clusters(id) ON DELETE SET NULL,
    pipeline_run   TEXT NOT NULL DEFAULT '',  -- namespace/name of Tekton PipelineRun
    trigger        TEXT NOT NULL DEFAULT 'manual', -- manual | webhook
    created_by     BIGINT REFERENCES users(id) ON DELETE SET NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at    TIMESTAMPTZ,
    UNIQUE (application_id, number)
);
CREATE INDEX builds_active_idx ON builds (status) WHERE status IN ('pending', 'running');

-- +goose Down
DROP TABLE builds;
DROP INDEX clusters_one_build;
ALTER TABLE clusters DROP COLUMN is_build_cluster;
ALTER TABLE applications DROP COLUMN build_spec;
