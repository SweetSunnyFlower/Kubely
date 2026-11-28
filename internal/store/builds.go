package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

type Build struct {
	ID            int64      `json:"id"`
	ApplicationID int64      `json:"applicationId"`
	Number        int        `json:"number"`
	Ref           string     `json:"ref"`
	CommitSHA     string     `json:"commitSha"`
	CommitMessage string     `json:"commitMessage"`
	Image         string     `json:"image"`
	Status        string     `json:"status"`
	Message       string     `json:"message"`
	ClusterID     *int64     `json:"clusterId"`
	PipelineRun   string     `json:"pipelineRun"`
	Trigger       string     `json:"trigger"`
	CreatedBy     *int64     `json:"createdBy"`
	CreatedByName string     `json:"createdByName"`
	CreatedAt     time.Time  `json:"createdAt"`
	FinishedAt    *time.Time `json:"finishedAt"`
}

const (
	BuildPending   = "pending"
	BuildRunning   = "running"
	BuildSucceeded = "succeeded"
	BuildFailed    = "failed"
)

const buildSelect = `SELECT b.id, b.application_id, b.number, b.ref, b.commit_sha, b.commit_message, b.image,
	b.status, b.message, b.cluster_id, b.pipeline_run, b.trigger, b.created_by, COALESCE(u.username, ''),
	b.created_at, b.finished_at FROM builds b LEFT JOIN users u ON u.id = b.created_by `

// CreateBuild allocates the next per-app number; image may contain "{number}" which is substituted.
func (s *Store) CreateBuild(ctx context.Context, b *Build) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(42, $1)`, int32(b.ApplicationID)); err != nil {
			return err
		}
		return mapErr(tx.QueryRow(ctx,
			`INSERT INTO builds (application_id, number, ref, commit_sha, commit_message, image, cluster_id, trigger, created_by)
			 VALUES ($1, (SELECT COALESCE(MAX(number),0)+1 FROM builds WHERE application_id=$1),
			         $2,$3,$4, replace($5, '{number}', (SELECT COALESCE(MAX(number),0)+1 FROM builds WHERE application_id=$1)::text),
			         $6,$7,$8)
			 RETURNING id, number, image, status, created_at`,
			b.ApplicationID, b.Ref, b.CommitSHA, b.CommitMessage, b.Image, b.ClusterID, b.Trigger, b.CreatedBy).
			Scan(&b.ID, &b.Number, &b.Image, &b.Status, &b.CreatedAt))
	})
}

func (s *Store) SetBuildRun(ctx context.Context, id int64, run string) error {
	return execOne(ctx, s, `UPDATE builds SET pipeline_run=$2, status='running' WHERE id=$1`, id, run)
}

// FinishBuild records a terminal status; no-op if already finished.
func (s *Store) FinishBuild(ctx context.Context, id int64, status, msg string) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE builds SET status=$2, message=$3, finished_at=now() WHERE id=$1 AND finished_at IS NULL`, id, status, msg)
	return err
}

func (s *Store) GetBuild(ctx context.Context, appID, id int64) (Build, error) {
	rows, err := s.Pool.Query(ctx, buildSelect+`WHERE b.id=$1 AND b.application_id=$2`, id, appID)
	if err != nil {
		return Build{}, err
	}
	b, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Build])
	return b, mapErr(err)
}

func (s *Store) ListBuilds(ctx context.Context, appID int64, limit int) ([]Build, error) {
	rows, err := s.Pool.Query(ctx, buildSelect+`WHERE b.application_id=$1 ORDER BY b.id DESC LIMIT $2`, appID, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Build])
}

func (s *Store) ActiveBuilds(ctx context.Context) ([]Build, error) {
	rows, err := s.Pool.Query(ctx, buildSelect+`WHERE b.status IN ('pending','running') ORDER BY b.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Build])
}

// AppsByRepo finds applications linked to a git integration + repo (for webhooks).
func (s *Store) AppsByRepo(ctx context.Context, integrationID int64, repo string) ([]Application, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+appCols+` FROM applications
		WHERE git_integration_id=$1 AND lower(git_repo)=lower($2)`, integrationID, repo)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Application])
}
