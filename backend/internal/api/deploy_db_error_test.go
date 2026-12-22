package api

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"akson/internal/db"
	"akson/internal/docker"
	"akson/internal/proxy"
)

// The app starts fine but its deployment cannot be saved: the deploy log must say so,
// instead of the version silently missing from the history.
func TestDeploy_ReportsDeploymentSaveError_Live(t *testing.T) {
	cli, err := docker.NewClient()
	if err != nil {
		t.Skip("docker client unavailable")
	}
	t.Cleanup(func() { cli.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if err := cli.Ping(ctx); err != nil {
		t.Skip("docker daemon unreachable")
	}

	oldWindow := stayUpWindow
	stayUpWindow = 2 * time.Second
	defer func() { stayUpWindow = oldWindow }()

	dbPath := filepath.Join(t.TempDir(), "akson.db")
	database, err := db.New(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })

	// Break the deployments table so saving the deployment fails.
	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec("DROP TABLE deployments"); err != nil {
		t.Fatal(err)
	}
	raw.Close()

	server := NewServer(database, cli, proxy.NewNetworkManager(cli.RawClient()))
	name := fmt.Sprintf("akson-dberr-test-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer ccancel()
		// The kept image is named after the deployment id, which only the container knows.
		if in, err := cli.InspectContainer(cctx, name); err == nil && in.Config != nil {
			if depID := in.Config.Labels[LabelDeployID]; depID != "" {
				defer func() { _ = cli.RemoveImage(cctx, snapshotTag(name, depID)) }()
			}
		}
		_ = cli.RemoveContainer(cctx, name, true)
	})

	_, events := postStream(t, server, "/api/v1/deployments/stream", map[string]any{"name": name, "image": "nginx:alpine"})
	if last := lastEvent(events); last.Type != "result" {
		t.Fatalf("the app itself runs, the deploy should succeed; got %+v", last)
	}

	found := false
	for _, ev := range events {
		if ev.Type == "log" && strings.Contains(ev.Line, "could not save this deployment") {
			found = true
		}
	}
	if !found {
		t.Fatalf("deploy log should report the failed save; events: %+v", events)
	}
}
