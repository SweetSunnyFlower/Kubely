package store

import (
	"context"
	"encoding/json"
	"time"
)

type AuditLog struct {
	ID          int64           `json:"id"`
	UserID      *int64          `json:"userId"`
	Username    string          `json:"username"`
	ProjectID   *int64          `json:"projectId"`
	ProjectName string          `json:"projectName"`
	Action      string          `json:"action"`
	Target      string          `json:"target"`
	Detail      json.RawMessage `json:"detail"`
	Status      int             `json:"status"`
	IP          string          `json:"ip"`
	CreatedAt   time.Time       `json:"createdAt"`
}

func (s *Store) InsertAudit(ctx context.Context, a *AuditLog) error {
	if len(a.Detail) == 0 {
		a.Detail = json.RawMessage(`{}`)
	}
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO audit_logs (user_id, username, project_id, action, target, detail, status, ip)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		a.UserID, a.Username, a.ProjectID, a.Action, a.Target, a.Detail, a.Status, a.IP)
	return err
}

type AuditFilter struct {
	ProjectID *int64
	UserID    *int64
	Action    string    // prefix match, e.g. "release"
	Before    int64     // keyset pagination: id < Before
	Since     time.Time // optional lower bound
	Limit     int
}

func (s *Store) ListAudit(ctx context.Context, f AuditFilter) ([]AuditLog, error) {
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	var before *int64
	if f.Before > 0 {
		before = &f.Before
	}
	var since *time.Time
	if !f.Since.IsZero() {
		since = &f.Since
	}
	rows, err := s.Pool.Query(ctx,
		`SELECT a.id, a.user_id, a.username, a.project_id, COALESCE(p.name, ''), a.action, a.target,
		        a.detail, a.status, a.ip, a.created_at
		 FROM audit_logs a LEFT JOIN projects p ON p.id = a.project_id
		 WHERE ($1::bigint IS NULL OR a.project_id = $1)
		   AND ($2::bigint IS NULL OR a.user_id = $2)
		   AND ($3 = '' OR a.action LIKE $3 || '%')
		   AND ($4::bigint IS NULL OR a.id < $4)
		   AND ($5::timestamptz IS NULL OR a.created_at >= $5)
		 ORDER BY a.id DESC LIMIT $6`,
		f.ProjectID, f.UserID, f.Action, before, since, f.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditLog{}
	for rows.Next() {
		var a AuditLog
		if err := rows.Scan(&a.ID, &a.UserID, &a.Username, &a.ProjectID, &a.ProjectName, &a.Action, &a.Target,
			&a.Detail, &a.Status, &a.IP, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
