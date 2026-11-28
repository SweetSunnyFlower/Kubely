package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
)

func (s *Store) GetAppEnvConfig(ctx context.Context, appID, envID int64) (json.RawMessage, error) {
	var spec json.RawMessage
	err := s.Pool.QueryRow(ctx,
		`SELECT spec FROM app_env_configs WHERE application_id=$1 AND environment_id=$2`, appID, envID).Scan(&spec)
	if err == pgx.ErrNoRows {
		return json.RawMessage(`{}`), nil
	}
	return spec, mapErr(err)
}

func (s *Store) PutAppEnvConfig(ctx context.Context, appID, envID int64, spec json.RawMessage) error {
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO app_env_configs (application_id, environment_id, spec) VALUES ($1,$2,$3)
		 ON CONFLICT (application_id, environment_id) DO UPDATE SET spec=EXCLUDED.spec, updated_at=now()`,
		appID, envID, spec)
	return mapErr(err)
}

func (s *Store) GetEnvironment(ctx context.Context, projectID, id int64) (Environment, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT e.id, e.project_id, e.name, e.cluster_id, c.name, e.namespace, e.protected, e.created_at
		 FROM environments e JOIN clusters c ON c.id = e.cluster_id WHERE e.id=$1 AND e.project_id=$2`, id, projectID)
	if err != nil {
		return Environment{}, err
	}
	e, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Environment])
	return e, mapErr(err)
}

type Release struct {
	ID            int64           `json:"id"`
	ApplicationID int64           `json:"applicationId"`
	EnvironmentID int64           `json:"environmentId"`
	Version       int             `json:"version"`
	Image         string          `json:"image"`
	Spec          json.RawMessage `json:"spec"`
	RollbackOf    *int64          `json:"rollbackOf"`
	Status        string          `json:"status"`
	Message       string          `json:"message"`
	CreatedBy     *int64          `json:"createdBy"`
	CreatedByName string          `json:"createdByName"`
	CreatedAt     time.Time       `json:"createdAt"`
}

const releaseSelect = `SELECT r.id, r.application_id, r.environment_id, r.version, r.image, r.spec, r.rollback_of,
	r.status, r.message, r.created_by, COALESCE(u.username, ''), r.created_at
	FROM releases r LEFT JOIN users u ON u.id = r.created_by `

// CreateRelease allocates the next version atomically. The advisory lock serializes
// concurrent releases of the same app+env so versions never collide.
func (s *Store) CreateRelease(ctx context.Context, r *Release) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1, $2)`, int32(r.ApplicationID), int32(r.EnvironmentID)); err != nil {
			return err
		}
		return mapErr(tx.QueryRow(ctx,
			`INSERT INTO releases (application_id, environment_id, version, image, spec, rollback_of, created_by)
			 VALUES ($1,$2,(SELECT COALESCE(MAX(version),0)+1 FROM releases WHERE application_id=$1 AND environment_id=$2),$3,$4,$5,$6)
			 RETURNING id, version, status, created_at`,
			r.ApplicationID, r.EnvironmentID, r.Image, r.Spec, r.RollbackOf, r.CreatedBy).
			Scan(&r.ID, &r.Version, &r.Status, &r.CreatedAt))
	})
}

func (s *Store) SetReleaseStatus(ctx context.Context, id int64, status, msg string) error {
	return execOne(ctx, s, `UPDATE releases SET status=$2, message=$3 WHERE id=$1`, id, status, msg)
}

func (s *Store) ListReleases(ctx context.Context, appID, envID int64, limit int) ([]Release, error) {
	rows, err := s.Pool.Query(ctx, releaseSelect+
		`WHERE r.application_id=$1 AND ($2 = 0 OR r.environment_id=$2) ORDER BY r.id DESC LIMIT $3`, appID, envID, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Release])
}

func (s *Store) GetRelease(ctx context.Context, appID, id int64) (Release, error) {
	rows, err := s.Pool.Query(ctx, releaseSelect+`WHERE r.id=$1 AND r.application_id=$2`, id, appID)
	if err != nil {
		return Release{}, err
	}
	r, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Release])
	return r, mapErr(err)
}
