package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
)

type Role string

const (
	RoleViewer    Role = "viewer"
	RoleDeveloper Role = "developer"
	RoleOwner     Role = "owner"
)

func (r Role) Valid() bool { return r == RoleViewer || r == RoleDeveloper || r == RoleOwner }

// AtLeast reports whether r grants every permission of min.
func (r Role) AtLeast(min Role) bool { return rank(r) >= rank(min) }

func rank(r Role) int {
	switch r {
	case RoleOwner:
		return 3
	case RoleDeveloper:
		return 2
	case RoleViewer:
		return 1
	}
	return 0
}

// ---- Projects ----

type Project struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	DisplayName string    `json:"displayName"`
	Description string    `json:"description"`
	CreatedAt   time.Time `json:"createdAt"`
	// Role of the requesting user (empty for admins who are not members).
	MyRole Role `json:"myRole,omitempty"`
}

// ListProjects returns all projects for admins, otherwise only those userID belongs to.
func (s *Store) ListProjects(ctx context.Context, userID int64, all bool) ([]Project, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT p.id, p.name, p.display_name, p.description, p.created_at, COALESCE(m.role, '')
		 FROM projects p
		 LEFT JOIN project_members m ON m.project_id = p.id AND m.user_id = $1
		 WHERE $2 OR m.user_id IS NOT NULL
		 ORDER BY p.name`, userID, all)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Project, error) {
		var p Project
		err := r.Scan(&p.ID, &p.Name, &p.DisplayName, &p.Description, &p.CreatedAt, &p.MyRole)
		return p, err
	})
}

// GetProjectForUser returns the project by name and the user's role in it ("" if not a member).
func (s *Store) GetProjectForUser(ctx context.Context, name string, userID int64) (Project, error) {
	var p Project
	err := s.Pool.QueryRow(ctx,
		`SELECT p.id, p.name, p.display_name, p.description, p.created_at, COALESCE(m.role, '')
		 FROM projects p
		 LEFT JOIN project_members m ON m.project_id = p.id AND m.user_id = $2
		 WHERE p.name = $1`, name, userID).
		Scan(&p.ID, &p.Name, &p.DisplayName, &p.Description, &p.CreatedAt, &p.MyRole)
	return p, mapErr(err)
}

// CreateProject creates the project and makes creator its owner, atomically.
func (s *Store) CreateProject(ctx context.Context, p *Project, creator int64) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx,
			`INSERT INTO projects (name, display_name, description, created_by) VALUES ($1,$2,$3,$4)
			 RETURNING id, created_at`, p.Name, p.DisplayName, p.Description, creator).
			Scan(&p.ID, &p.CreatedAt)
		if err != nil {
			return mapErr(err)
		}
		_, err = tx.Exec(ctx, `INSERT INTO project_members (project_id, user_id, role) VALUES ($1,$2,'owner')`, p.ID, creator)
		p.MyRole = RoleOwner
		return mapErr(err)
	})
}

func (s *Store) UpdateProject(ctx context.Context, p *Project) error {
	return execOne(ctx, s, `UPDATE projects SET display_name=$2, description=$3 WHERE id=$1`,
		p.ID, p.DisplayName, p.Description)
}

func (s *Store) DeleteProject(ctx context.Context, id int64) error {
	return execOne(ctx, s, `DELETE FROM projects WHERE id = $1`, id)
}

// ---- Members ----

type Member struct {
	UserID      int64  `json:"userId"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Role        Role   `json:"role"`
}

func (s *Store) ListMembers(ctx context.Context, projectID int64) ([]Member, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT u.id, u.username, u.display_name, m.role FROM project_members m
		 JOIN users u ON u.id = m.user_id WHERE m.project_id = $1 ORDER BY u.username`, projectID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Member])
}

func (s *Store) UpsertMember(ctx context.Context, projectID, userID int64, role Role) error {
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO project_members (project_id, user_id, role) VALUES ($1,$2,$3)
		 ON CONFLICT (project_id, user_id) DO UPDATE SET role = EXCLUDED.role`, projectID, userID, role)
	return mapErr(err)
}

func (s *Store) RemoveMember(ctx context.Context, projectID, userID int64) error {
	return execOne(ctx, s, `DELETE FROM project_members WHERE project_id=$1 AND user_id=$2`, projectID, userID)
}

func (s *Store) CountOwners(ctx context.Context, projectID int64) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM project_members WHERE project_id=$1 AND role='owner'`, projectID).Scan(&n)
	return n, err
}

// ---- Environments ----

type Environment struct {
	ID          int64     `json:"id"`
	ProjectID   int64     `json:"projectId"`
	Name        string    `json:"name"`
	ClusterID   int64     `json:"clusterId"`
	ClusterName string    `json:"clusterName"`
	Namespace   string    `json:"namespace"`
	Protected   bool      `json:"protected"`
	CreatedAt   time.Time `json:"createdAt"`
}

func (s *Store) ListEnvironments(ctx context.Context, projectID int64) ([]Environment, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT e.id, e.project_id, e.name, e.cluster_id, c.name, e.namespace, e.protected, e.created_at
		 FROM environments e JOIN clusters c ON c.id = e.cluster_id
		 WHERE e.project_id = $1 ORDER BY e.id`, projectID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Environment])
}

func (s *Store) CreateEnvironment(ctx context.Context, e *Environment) error {
	return mapErr(s.Pool.QueryRow(ctx,
		`INSERT INTO environments (project_id, name, cluster_id, namespace, protected)
		 VALUES ($1,$2,$3,$4,$5) RETURNING id, created_at,
		 (SELECT name FROM clusters WHERE id = $3)`,
		e.ProjectID, e.Name, e.ClusterID, e.Namespace, e.Protected).Scan(&e.ID, &e.CreatedAt, &e.ClusterName))
}

func (s *Store) UpdateEnvironment(ctx context.Context, e *Environment) error {
	return execOne(ctx, s, `UPDATE environments SET protected=$3 WHERE id=$1 AND project_id=$2`,
		e.ID, e.ProjectID, e.Protected)
}

func (s *Store) DeleteEnvironment(ctx context.Context, projectID, id int64) error {
	return execOne(ctx, s, `DELETE FROM environments WHERE id=$1 AND project_id=$2`, id, projectID)
}

// ---- Applications ----

type Application struct {
	ID                    int64     `json:"id"`
	ProjectID             int64     `json:"projectId"`
	Name                  string    `json:"name"`
	Description           string    `json:"description"`
	GitIntegrationID      *int64    `json:"gitIntegrationId"`
	GitRepo               string    `json:"gitRepo"`
	RegistryIntegrationID *int64    `json:"registryIntegrationId"`
	ImageRepo             string    `json:"imageRepo"`
	CreatedAt             time.Time `json:"createdAt"`
	// BuildSpec: {"dockerfile","context","autoBuildBranches":[...]}
	BuildSpec json.RawMessage `json:"buildSpec"`
}

const appCols = `id, project_id, name, description, git_integration_id, git_repo, registry_integration_id, image_repo, created_at, build_spec`

func (s *Store) ListApplications(ctx context.Context, projectID int64) ([]Application, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+appCols+` FROM applications WHERE project_id=$1 ORDER BY name`, projectID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Application])
}

func (s *Store) GetApplication(ctx context.Context, projectID int64, name string) (Application, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+appCols+` FROM applications WHERE project_id=$1 AND name=$2`, projectID, name)
	if err != nil {
		return Application{}, err
	}
	a, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Application])
	return a, mapErr(err)
}

func (s *Store) CreateApplication(ctx context.Context, a *Application) error {
	return mapErr(s.Pool.QueryRow(ctx,
		`INSERT INTO applications (project_id, name, description, git_integration_id, git_repo, registry_integration_id, image_repo, build_spec)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id, created_at`,
		a.ProjectID, a.Name, a.Description, a.GitIntegrationID, a.GitRepo, a.RegistryIntegrationID, a.ImageRepo, a.buildSpec()).
		Scan(&a.ID, &a.CreatedAt))
}

func (s *Store) UpdateApplication(ctx context.Context, a *Application) error {
	return execOne(ctx, s,
		`UPDATE applications SET description=$3, git_integration_id=$4, git_repo=$5,
		   registry_integration_id=$6, image_repo=$7, build_spec=$8 WHERE id=$1 AND project_id=$2`,
		a.ID, a.ProjectID, a.Description, a.GitIntegrationID, a.GitRepo, a.RegistryIntegrationID, a.ImageRepo, a.buildSpec())
}

func (a *Application) buildSpec() json.RawMessage {
	if len(a.BuildSpec) == 0 || string(a.BuildSpec) == "null" {
		return json.RawMessage(`{}`)
	}
	return a.BuildSpec
}

func (s *Store) DeleteApplication(ctx context.Context, projectID, id int64) error {
	return execOne(ctx, s, `DELETE FROM applications WHERE id=$1 AND project_id=$2`, id, projectID)
}
