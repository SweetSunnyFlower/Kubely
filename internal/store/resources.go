package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrConflict   = errors.New("already exists")
	ErrInvalidRef = errors.New("referenced resource does not exist or is in use")
)

// mapErr converts driver errors into store sentinels.
func mapErr(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		switch pe.Code {
		case "23505":
			return ErrConflict
		case "23503":
			return ErrInvalidRef
		}
	}
	return err
}

func execOne(ctx context.Context, s *Store, sql string, args ...any) error {
	tag, err := s.Pool.Exec(ctx, sql, args...)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- Users ----

func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+userCols+` FROM users ORDER BY username`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (User, error) {
		u, err := scanUser(r)
		return *u, err
	})
}

// ---- Clusters ----

type Cluster struct {
	ID            int64     `json:"id"`
	Name          string    `json:"name"`
	Description   string    `json:"description"`
	APIServer     string    `json:"apiServer"`
	KubeconfigEnc []byte    `json:"-"`
	IsBuild       bool      `json:"isBuildCluster"`
	PrometheusURL string    `json:"prometheusUrl"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

const clusterCols = `id, name, description, api_server, kubeconfig_enc, is_build_cluster, prometheus_url, created_at, updated_at`

func scanCluster(r pgx.Row) (Cluster, error) {
	var c Cluster
	err := r.Scan(&c.ID, &c.Name, &c.Description, &c.APIServer, &c.KubeconfigEnc, &c.IsBuild, &c.PrometheusURL, &c.CreatedAt, &c.UpdatedAt)
	return c, mapErr(err)
}

func (s *Store) ListClusters(ctx context.Context) ([]Cluster, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+clusterCols+` FROM clusters ORDER BY name`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Cluster, error) { return scanCluster(r) })
}

func (s *Store) GetCluster(ctx context.Context, id int64) (Cluster, error) {
	return scanCluster(s.Pool.QueryRow(ctx, `SELECT `+clusterCols+` FROM clusters WHERE id = $1`, id))
}

func (s *Store) CreateCluster(ctx context.Context, c *Cluster) error {
	return mapErr(s.Pool.QueryRow(ctx,
		`INSERT INTO clusters (name, description, api_server, kubeconfig_enc, prometheus_url) VALUES ($1,$2,$3,$4,$5)
		 RETURNING id, created_at, updated_at`,
		c.Name, c.Description, c.APIServer, c.KubeconfigEnc, c.PrometheusURL).Scan(&c.ID, &c.CreatedAt, &c.UpdatedAt))
}

// UpdateCluster updates metadata; kubeconfig is replaced only when KubeconfigEnc is non-nil.
func (s *Store) UpdateCluster(ctx context.Context, c *Cluster) error {
	return execOne(ctx, s,
		`UPDATE clusters SET name=$2, description=$3, prometheus_url=$6,
		   api_server = CASE WHEN $4::bytea IS NULL THEN api_server ELSE $5 END,
		   kubeconfig_enc = COALESCE($4, kubeconfig_enc), updated_at = now()
		 WHERE id = $1`,
		c.ID, c.Name, c.Description, c.KubeconfigEnc, c.APIServer, c.PrometheusURL)
}

// SetBuildCluster marks id as the single build cluster (0 clears it).
func (s *Store) SetBuildCluster(ctx context.Context, id int64) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE clusters SET is_build_cluster=false WHERE is_build_cluster`); err != nil {
			return err
		}
		if id == 0 {
			return nil
		}
		tag, err := tx.Exec(ctx, `UPDATE clusters SET is_build_cluster=true WHERE id=$1`, id)
		if err == nil && tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return err
	})
}

func (s *Store) BuildCluster(ctx context.Context) (Cluster, error) {
	return scanCluster(s.Pool.QueryRow(ctx, `SELECT `+clusterCols+` FROM clusters WHERE is_build_cluster`))
}

func (s *Store) DeleteCluster(ctx context.Context, id int64) error {
	return execOne(ctx, s, `DELETE FROM clusters WHERE id = $1`, id)
}

// ---- Integrations ----

type Integration struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Kind      string    `json:"kind"`
	Provider  string    `json:"provider"`
	ConfigEnc []byte    `json:"-"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

const integrationCols = `id, name, kind, provider, config_enc, created_at, updated_at`

func scanIntegration(r pgx.Row) (Integration, error) {
	var i Integration
	err := r.Scan(&i.ID, &i.Name, &i.Kind, &i.Provider, &i.ConfigEnc, &i.CreatedAt, &i.UpdatedAt)
	return i, mapErr(err)
}

func (s *Store) ListIntegrations(ctx context.Context, kind string) ([]Integration, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT `+integrationCols+` FROM integrations WHERE $1 = '' OR kind = $1 ORDER BY name`, kind)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Integration, error) { return scanIntegration(r) })
}

func (s *Store) GetIntegration(ctx context.Context, id int64) (Integration, error) {
	return scanIntegration(s.Pool.QueryRow(ctx, `SELECT `+integrationCols+` FROM integrations WHERE id = $1`, id))
}

func (s *Store) CreateIntegration(ctx context.Context, i *Integration) error {
	return mapErr(s.Pool.QueryRow(ctx,
		`INSERT INTO integrations (name, kind, provider, config_enc) VALUES ($1,$2,$3,$4)
		 RETURNING id, created_at, updated_at`,
		i.Name, i.Kind, i.Provider, i.ConfigEnc).Scan(&i.ID, &i.CreatedAt, &i.UpdatedAt))
}

func (s *Store) UpdateIntegration(ctx context.Context, i *Integration) error {
	return execOne(ctx, s,
		`UPDATE integrations SET name=$2, config_enc=$3, updated_at=now() WHERE id=$1`,
		i.ID, i.Name, i.ConfigEnc)
}

func (s *Store) DeleteIntegration(ctx context.Context, id int64) error {
	return execOne(ctx, s, `DELETE FROM integrations WHERE id = $1`, id)
}
