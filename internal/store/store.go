// Package store owns the PostgreSQL connection pool and schema migrations.
package store

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

//go:embed migrations/*.sql
var migrations embed.FS

var ErrNotFound = errors.New("not found")

type Store struct {
	Pool *pgxpool.Pool
}

func Open(ctx context.Context, url string) (*Store, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping db: %w", err)
	}
	return &Store{Pool: pool}, nil
}

func (s *Store) Migrate(ctx context.Context) error {
	db := stdlib.OpenDBFromPool(s.Pool)
	defer db.Close()
	goose.SetBaseFS(migrations)
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}
	return goose.UpContext(ctx, db, "migrations")
}

func (s *Store) Close() { s.Pool.Close() }

type User struct {
	ID           int64     `json:"id"`
	Username     string    `json:"username"`
	PasswordHash string    `json:"-"`
	DisplayName  string    `json:"displayName"`
	IsAdmin      bool      `json:"isAdmin"`
	AuthSource   string    `json:"authSource"` // local | oidc | ldap
	Email        string    `json:"email"`
	CreatedAt    time.Time `json:"createdAt"`
}

const userCols = `id, username, password_hash, display_name, is_admin, auth_source, email, created_at`

func scanUser(row pgx.Row) (*User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.DisplayName, &u.IsAdmin, &u.AuthSource, &u.Email, &u.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &u, err
}

func (s *Store) GetUserByUsername(ctx context.Context, username string) (*User, error) {
	return scanUser(s.Pool.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE username = $1`, username))
}

func (s *Store) GetUserByID(ctx context.Context, id int64) (*User, error) {
	return scanUser(s.Pool.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE id = $1`, id))
}

func (s *Store) CountUsers(ctx context.Context) (int64, error) {
	var n int64
	err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&n)
	return n, err
}

func (s *Store) CreateUser(ctx context.Context, u *User) error {
	return s.Pool.QueryRow(ctx,
		`INSERT INTO users (username, password_hash, display_name, is_admin)
		 VALUES ($1, $2, $3, $4) RETURNING id, created_at`,
		u.Username, u.PasswordHash, u.DisplayName, u.IsAdmin,
	).Scan(&u.ID, &u.CreatedAt)
}

// UpsertExternalUser provisions or refreshes a user from an identity provider.
// A local account with the same username is never taken over: ErrConflict.
// Admin is granted by the IdP group but only revoked if the IdP manages admin (manageAdmin).
func (s *Store) UpsertExternalUser(ctx context.Context, source, username, display, email string, isAdmin, manageAdmin bool) (*User, error) {
	u, err := scanUser(s.Pool.QueryRow(ctx,
		`INSERT INTO users (username, password_hash, display_name, is_admin, auth_source, email)
		 VALUES ($1, '', $2, $3, $4, $5)
		 ON CONFLICT (username) DO UPDATE SET
		   display_name = EXCLUDED.display_name, email = EXCLUDED.email,
		   is_admin = CASE WHEN $6 THEN EXCLUDED.is_admin ELSE users.is_admin OR EXCLUDED.is_admin END,
		   updated_at = now()
		 WHERE users.auth_source = EXCLUDED.auth_source
		 RETURNING `+userCols, username, display, isAdmin, source, email, manageAdmin))
	if errors.Is(err, ErrNotFound) {
		return nil, ErrConflict // username exists with another auth source
	}
	return u, err
}
