package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"akson/internal/db"
	"akson/internal/docker"
	"akson/internal/proxy"

	"github.com/docker/docker/api/types"
)

func TestDeployStream_RejectsBadSavedFolder(t *testing.T) {
	events := streamDeploy(t, NewServer(nil, nil, nil), map[string]any{
		"name": "x", "image": "nginx:alpine", "persist_paths": []string{"/etc"},
	})
	last := events[len(events)-1]
	if last.Type != "error" || !strings.Contains(last.Message, "saved folder") {
		t.Fatalf("expected a saved folder error, got %+v", last)
	}
}

func TestSavedFolders_NoDocker(t *testing.T) {
	rec := httptest.NewRecorder()
	NewServer(nil, nil, nil).NewRouter().ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/saved-folders", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("expected 503, got %d", rec.Code)
	}
}

func TestNeverRanAfter(t *testing.T) {
	end := time.Date(2026, 1, 1, 12, 0, 10, 0, time.UTC)
	cases := []struct {
		name     string
		status   string
		started  string
		finished string
		running  bool
		want     bool
	}{
		{"crashed during the deploy", "failed", "2026-01-01T12:00:05.123456789Z", "2026-01-01T12:00:06Z", false, true},
		{"started by hand later", "failed", "2026-01-01T12:30:00Z", "2026-01-01T12:40:00Z", false, false},
		{"recorded as failed but ran for days", "failed", "2026-01-01T12:00:05Z", "2026-01-04T12:00:00Z", false, false},
		{"running now", "failed", "2026-01-01T12:00:05Z", "0001-01-01T00:00:00Z", true, false},
		{"never finished", "failed", "2026-01-01T12:00:05Z", "0001-01-01T00:00:00Z", false, false},
		{"deploy worked", "success", "2026-01-01T12:00:05Z", "2026-01-01T12:00:06Z", false, false},
		{"unknown times", "failed", "", "", false, false},
	}
	for _, c := range cases {
		in := &types.ContainerJSON{ContainerJSONBase: &types.ContainerJSONBase{
			State: &types.ContainerState{Running: c.running, StartedAt: c.started, FinishedAt: c.finished},
		}}
		if got := neverRanAfter(in, &db.Deployment{Status: c.status, CompletedAt: &end}); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// A folder added by a version that never came up is detached by the rollback, also after a
// second failed try, and stays detached until it is asked for again. Its files are kept.
// A folder of the working version stays.
func TestRollback_DetachesFoldersOfFailedVersion_Live(t *testing.T) {
	cli, err := docker.NewClient()
	if err != nil {
		t.Skip("docker client unavailable")
	}
	t.Cleanup(func() { cli.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := cli.Ping(ctx); err != nil {
		t.Skip("docker daemon unreachable")
	}
	oldWindow := stayUpWindow
	stayUpWindow = time.Second
	defer func() { stayUpWindow = oldWindow }()

	database, err := db.New(filepath.Join(t.TempDir(), "akson.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	server := NewServer(database, cli, proxy.NewNetworkManager(cli.RawClient()))

	name := fmt.Sprintf("akson-folder-test-%d", time.Now().UnixNano())
	kept, bad := docker.VolumeName(name, "/veri"), docker.VolumeName(name, "/yeni")
	t.Cleanup(func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer ccancel()
		_ = cli.RemoveContainer(cctx, name, true)
		_ = cli.RawClient().VolumeRemove(cctx, kept, true)
		_ = cli.RawClient().VolumeRemove(cctx, bad, true)
		deps, _ := database.ListDeployments(name, 50)
		for _, d := range deps {
			if d.Image != "" {
				_ = cli.RemoveImage(cctx, d.Image)
			}
		}
	})
	deploy := func(image, want string, paths ...string) {
		t.Helper()
		_, events := postStream(t, server, "/api/v1/deployments/stream", map[string]any{"name": name, "image": image, "persist_paths": paths})
		if last := lastEvent(events); last.Type != want {
			t.Fatalf("deploy %s %v: want %s, got %+v", image, paths, want, last)
		}
	}
	mounts := func() string {
		t.Helper()
		in, err := cli.InspectContainer(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, m := range in.HostConfig.Mounts {
			out = append(out, m.Target)
		}
		return strings.Join(out, " ")
	}

	deploy("nginx:alpine", "result", "/veri")
	deploy("alpine:latest", "error", "/yeni") // alpine exits at once
	deploy("alpine:latest", "error")
	if got := mounts(); got != "/veri /yeni" {
		t.Fatalf("mounts after the failed deploys: %q", got)
	}
	if _, events := postStream(t, server, "/api/v1/containers/"+name+"/rollback", map[string]any{}); lastEvent(events).Type != "result" {
		t.Fatalf("rollback failed: %+v", lastEvent(events))
	}
	if got := mounts(); got != "/veri" {
		t.Fatalf("mounts after the rollback: %q", got)
	}
	if _, err := cli.RawClient().VolumeInspect(ctx, bad); err != nil {
		t.Errorf("the detached folder's files must be kept: %v", err)
	}
	folders, err := cli.ListSavedFolders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range folders {
		if f.App == name && f.Attached != (f.Path == "/veri") {
			t.Errorf("wrong attached state: %+v", f)
		}
	}
	if _, err := cli.UpdateEnv(ctx, name, map[string]string{"A": "1"}); err != nil {
		t.Fatal(err)
	}
	if got := mounts(); got != "/veri" {
		t.Fatalf("an env update attached the folder again: %q", got)
	}
	deploy("nginx:alpine", "result", "/yeni")
	if got := mounts(); got != "/veri /yeni" {
		t.Fatalf("mounts after asking for the folder again: %q", got)
	}
}
