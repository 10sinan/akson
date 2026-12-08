package db

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

// oldSchema is the deployments table as released before rollback support.
const oldSchema = `
CREATE TABLE services (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    image TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'stopped',
    ports TEXT NOT NULL DEFAULT '',
    env TEXT NOT NULL DEFAULT '',
    traefik_rule TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE deployments (
    id TEXT PRIMARY KEY,
    service_id TEXT NOT NULL,
    commit_hash TEXT NOT NULL DEFAULT '',
    branch TEXT NOT NULL DEFAULT 'main',
    status TEXT NOT NULL DEFAULT 'queued',
    log_excerpt TEXT NOT NULL DEFAULT '',
    triggered_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    completed_at DATETIME,
    FOREIGN KEY(service_id) REFERENCES services(id) ON DELETE CASCADE
);
INSERT INTO services (id, name, image) VALUES ('web', 'web', 'nginx');
INSERT INTO deployments (id, service_id, status) VALUES ('dep-old', 'web', 'success');
`

func TestNew_MigratesOldDeploymentsTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(oldSchema); err != nil {
		t.Fatal(err)
	}
	raw.Close()

	database, err := New(path)
	if err != nil {
		t.Fatalf("New on an old database: %v", err)
	}
	defer database.Close()

	old, err := database.GetDeployment("dep-old")
	if err != nil || old == nil {
		t.Fatalf("old row not readable: %v, %v", old, err)
	}
	if old.Image != "" || old.RollbackOf != "" {
		t.Errorf("old row should have empty new columns, got %+v", old)
	}

	// Opening again must not try to add the columns a second time.
	database.Close()
	again, err := New(path)
	if err != nil {
		t.Fatalf("second New: %v", err)
	}
	again.Close()
}

func TestDeployments_ImageAndRollbackRoundTrip(t *testing.T) {
	database, err := New(filepath.Join(t.TempDir(), "akson.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	if err := database.UpsertService(&Service{ID: "web", Name: "web", Image: "nginx"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	dep := &Deployment{
		ID: "dep-2", ServiceID: "web", CommitHash: "abc", Branch: "main", Status: "success",
		TriggeredAt: now, CompletedAt: &now, Image: "akson/web:dep-2", RollbackOf: "dep-1",
	}
	if err := database.CreateDeployment(dep); err != nil {
		t.Fatal(err)
	}

	got, err := database.GetDeployment("dep-2")
	if err != nil || got == nil {
		t.Fatalf("GetDeployment: %v, %v", got, err)
	}
	if got.Image != "akson/web:dep-2" || got.RollbackOf != "dep-1" || got.CompletedAt == nil {
		t.Errorf("unexpected deployment: %+v", got)
	}

	list, err := database.ListDeployments("web", 10)
	if err != nil || len(list) != 1 || list[0].Image != "akson/web:dep-2" {
		t.Fatalf("ListDeployments: %+v, %v", list, err)
	}

	if err := database.ClearDeploymentImage("dep-2"); err != nil {
		t.Fatal(err)
	}
	got, _ = database.GetDeployment("dep-2")
	if got.Image != "" {
		t.Errorf("image should be cleared, got %q", got.Image)
	}

	missing, err := database.GetDeployment("nope")
	if err != nil || missing != nil {
		t.Errorf("unknown id should return nil, nil; got %+v, %v", missing, err)
	}
}
