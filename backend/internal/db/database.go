package db

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"akson/internal/redact"

	_ "modernc.org/sqlite"
)

// DB wraps the SQL connection pool and exposes high-level database operations.
type DB struct {
	conn *sql.DB
}

// New opens or creates an SQLite database at dbPath and initializes the schema in WAL mode.
func New(dbPath string) (*DB, error) {
	// Ensure parent directory exists if a path with directories was provided
	dir := filepath.Dir(dbPath)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return nil, fmt.Errorf("failed to create database directory: %w", err)
		}
	}

	conn, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("failed to open sqlite database: %w", err)
	}

	// Optimize connection pool for SQLite single-writer semantics
	conn.SetMaxOpenConns(1)
	conn.SetMaxIdleConns(1)
	conn.SetConnMaxLifetime(0)

	db := &DB{conn: conn}

	// Enable WAL mode and performance optimizations
	pragmas := []string{
		"PRAGMA journal_mode = WAL;",
		"PRAGMA synchronous = NORMAL;",
		"PRAGMA foreign_keys = ON;",
		"PRAGMA busy_timeout = 5000;",
	}
	for _, pragma := range pragmas {
		if _, err := conn.Exec(pragma); err != nil {
			conn.Close()
			return nil, fmt.Errorf("failed to apply %s: %w", pragma, err)
		}
	}

	// Create missing tables
	if _, err := conn.Exec(schemaDDL); err != nil {
		conn.Close()
		return nil, fmt.Errorf("failed to initialize schema: %w", err)
	}

	// Before migrate, so the backup it makes never contains secrets.
	if err := db.scrubStoredSecrets(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("failed to scrub stored secrets: %w", err)
	}

	if err := db.migrate(addedColumns); err != nil {
		conn.Close()
		return nil, fmt.Errorf("failed to migrate schema: %w", err)
	}

	if _, err := conn.Exec(indexDDL); err != nil {
		conn.Close()
		return nil, fmt.Errorf("failed to create indexes: %w", err)
	}

	return db, nil
}

// Close gracefully closes the database connection.
func (db *DB) Close() error {
	return db.conn.Close()
}

// Ping verifies that the database connection is alive.
func (db *DB) Ping() error {
	return db.conn.Ping()
}

// ListServices returns all registered services ordered by creation time descending.
func (db *DB) ListServices() ([]Service, error) {
	query := `SELECT id, name, image, status, ports, env, traefik_rule, created_at, updated_at FROM services ORDER BY created_at DESC`
	rows, err := db.conn.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var services []Service
	for rows.Next() {
		var s Service
		if err := rows.Scan(&s.ID, &s.Name, &s.Image, &s.Status, &s.Ports, &s.Env, &s.TraefikRule, &s.CreatedAt, &s.UpdatedAt); err != nil {
			return nil, err
		}
		services = append(services, s)
	}
	return services, rows.Err()
}

// GetService retrieves a single service by ID.
func (db *DB) GetService(id string) (*Service, error) {
	query := `SELECT id, name, image, status, ports, env, traefik_rule, created_at, updated_at FROM services WHERE id = ?`
	row := db.conn.QueryRow(query, id)

	var s Service
	if err := row.Scan(&s.ID, &s.Name, &s.Image, &s.Status, &s.Ports, &s.Env, &s.TraefikRule, &s.CreatedAt, &s.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &s, nil
}

// UpsertService creates or updates a service entry.
func (db *DB) UpsertService(s *Service) error {
	now := time.Now().UTC()
	if s.CreatedAt.IsZero() {
		s.CreatedAt = now
	}
	s.UpdatedAt = now
	// Docker keeps the real values; the database only needs the variable names.
	s.Env = redact.EnvValues(s.Env)
	s.Image = redact.URLCredentials(s.Image)

	query := `
	INSERT INTO services (id, name, image, status, ports, env, traefik_rule, created_at, updated_at)
	VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(id) DO UPDATE SET
		name = excluded.name,
		image = excluded.image,
		status = excluded.status,
		ports = excluded.ports,
		env = excluded.env,
		traefik_rule = excluded.traefik_rule,
		updated_at = excluded.updated_at
	`
	_, err := db.conn.Exec(query, s.ID, s.Name, s.Image, s.Status, s.Ports, s.Env, s.TraefikRule, s.CreatedAt, s.UpdatedAt)
	return err
}

// DeleteService removes a service by ID (cascades to related deployments).
func (db *DB) DeleteService(id string) error {
	_, err := db.conn.Exec("DELETE FROM services WHERE id = ?", id)
	return err
}

// deploymentColumns is the column list every deployment query reads, in scanDeployment order.
const deploymentColumns = `id, service_id, commit_hash, branch, status, log_excerpt, triggered_at, completed_at, image, rollback_of`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanDeployment(r rowScanner) (Deployment, error) {
	var d Deployment
	var completedAt sql.NullTime
	if err := r.Scan(&d.ID, &d.ServiceID, &d.CommitHash, &d.Branch, &d.Status, &d.LogExcerpt, &d.TriggeredAt, &completedAt, &d.Image, &d.RollbackOf); err != nil {
		return d, err
	}
	if completedAt.Valid {
		d.CompletedAt = &completedAt.Time
	}
	return d, nil
}

// ListDeployments returns recent deployment events. If serviceID is provided, it filters by service.
func (db *DB) ListDeployments(serviceID string, limit int) ([]Deployment, error) {
	if limit <= 0 {
		limit = 50
	}

	var rows *sql.Rows
	var err error

	if serviceID != "" {
		query := `SELECT ` + deploymentColumns + ` FROM deployments WHERE service_id = ? ORDER BY triggered_at DESC LIMIT ?`
		rows, err = db.conn.Query(query, serviceID, limit)
	} else {
		query := `SELECT ` + deploymentColumns + ` FROM deployments ORDER BY triggered_at DESC LIMIT ?`
		rows, err = db.conn.Query(query, limit)
	}

	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []Deployment
	for rows.Next() {
		d, err := scanDeployment(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, d)
	}
	return list, rows.Err()
}

// GetDeployment returns one deployment, or nil when the id is unknown.
func (db *DB) GetDeployment(id string) (*Deployment, error) {
	d, err := scanDeployment(db.conn.QueryRow(`SELECT `+deploymentColumns+` FROM deployments WHERE id = ?`, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &d, nil
}

// CreateDeployment registers a new deployment run.
func (db *DB) CreateDeployment(d *Deployment) error {
	d.LogExcerpt = redact.URLCredentials(d.LogExcerpt)
	if d.TriggeredAt.IsZero() {
		d.TriggeredAt = time.Now().UTC()
	}
	query := `INSERT INTO deployments (` + deploymentColumns + `) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	_, err := db.conn.Exec(query, d.ID, d.ServiceID, d.CommitHash, d.Branch, d.Status, d.LogExcerpt, d.TriggeredAt, d.CompletedAt, d.Image, d.RollbackOf)
	return err
}

// ClearDeploymentImage forgets the kept image of a deployment (after it was removed),
// so it is no longer offered as a rollback target.
func (db *DB) ClearDeploymentImage(id string) error {
	_, err := db.conn.Exec(`UPDATE deployments SET image = '' WHERE id = ?`, id)
	return err
}

// UpdateDeploymentStatus updates the progress, status, and log excerpt of a deployment.
func (db *DB) UpdateDeploymentStatus(id string, status string, logExcerpt string, completedAt *time.Time) error {
	logExcerpt = redact.URLCredentials(logExcerpt)
	query := `UPDATE deployments SET status = ?, log_excerpt = ?, completed_at = ? WHERE id = ?`
	_, err := db.conn.Exec(query, status, logExcerpt, completedAt, id)
	return err
}

// GetSetting retrieves a configuration value by key.
func (db *DB) GetSetting(key string) (string, error) {
	row := db.conn.QueryRow("SELECT value FROM settings WHERE key = ?", key)
	var val string
	if err := row.Scan(&val); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil
		}
		return "", err
	}
	return val, nil
}

// SetSetting saves or updates a configuration value.
func (db *DB) SetSetting(key, val string) error {
	query := `
	INSERT INTO settings (key, value, updated_at)
	VALUES (?, ?, ?)
	ON CONFLICT(key) DO UPDATE SET
		value = excluded.value,
		updated_at = excluded.updated_at
	`
	_, err := db.conn.Exec(query, key, val, time.Now().UTC())
	return err
}

// migrate adds the given columns that a database created by an older version does not
// have yet. The file is backed up first, and either all columns are added or none.
// It is idempotent and runs on every start.
func (db *DB) migrate(columns []addedColumn) error {
	var missing []addedColumn
	for _, c := range columns {
		exists, err := db.hasColumn(c.table, c.column)
		if err != nil {
			return err
		}
		if !exists {
			missing = append(missing, c)
		}
	}
	if len(missing) == 0 {
		return nil
	}

	backup, err := db.backup()
	if err != nil {
		return fmt.Errorf("back up database before migrating: %w", err)
	}
	if err := db.addColumns(missing); err != nil {
		// Nothing changed, so the copy is redundant. Without this a server that keeps
		// restarting would leave one behind every time.
		os.Remove(backup) //nolint:errcheck
		return err
	}
	log.Printf("Database upgraded (%d new columns); the previous version is kept at %s", len(missing), backup)
	return nil
}

// addColumns adds all columns in one transaction.
func (db *DB) addColumns(columns []addedColumn) error {
	tx, err := db.conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	for _, c := range columns {
		if _, err := tx.Exec(fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", c.table, c.column, c.ddl)); err != nil {
			return fmt.Errorf("add column %s.%s: %w", c.table, c.column, err)
		}
	}
	return tx.Commit()
}

// backup writes a consistent copy of the database next to it, readable only by its
// owner, and returns the path of the copy.
func (db *DB) backup() (string, error) {
	var file string
	if err := db.conn.QueryRow("SELECT file FROM pragma_database_list WHERE name = 'main'").Scan(&file); err != nil {
		return "", err
	}
	path := file + ".yedek-" + time.Now().Format("20060102-150405")

	// VACUUM INTO accepts an existing empty file, so create it with the right mode first.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := db.conn.Exec("VACUUM INTO ?", path); err != nil {
		os.Remove(path) //nolint:errcheck
		return "", err
	}
	if err := f.Sync(); err != nil {
		os.Remove(path) //nolint:errcheck
		return "", err
	}
	return path, nil
}

func (db *DB) hasColumn(table, column string) (bool, error) {
	rows, err := db.conn.Query(fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			cid, notNull, pk int
			name, typ        string
			dflt             sql.NullString
		)
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

// scrubStoredSecrets masks secrets written by older versions: environment variable
// values in services.env, and credentials embedded in git URLs (services.image,
// deployments.log_excerpt). It is idempotent and runs on every start.
func (db *DB) scrubStoredSecrets() error {
	tx, err := db.conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck

	type row struct{ id, a, b string }
	collect := func(query string) ([]row, error) {
		rows, err := tx.Query(query)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []row
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.id, &r.a, &r.b); err != nil {
				return nil, err
			}
			out = append(out, r)
		}
		return out, rows.Err()
	}

	services, err := collect(`SELECT id, env, image FROM services`)
	if err != nil {
		return err
	}
	for _, r := range services {
		env, image := redact.EnvValues(r.a), redact.URLCredentials(r.b)
		if env != r.a || image != r.b {
			if _, err := tx.Exec(`UPDATE services SET env = ?, image = ? WHERE id = ?`, env, image, r.id); err != nil {
				return err
			}
		}
	}

	deployments, err := collect(`SELECT id, log_excerpt, '' FROM deployments`)
	if err != nil {
		return err
	}
	for _, r := range deployments {
		if clean := redact.URLCredentials(r.a); clean != r.a {
			if _, err := tx.Exec(`UPDATE deployments SET log_excerpt = ? WHERE id = ?`, clean, r.id); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}
