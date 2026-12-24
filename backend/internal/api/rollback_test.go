package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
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
)

// fakeImages maps image tags to image ids, standing in for the local Docker images.
func fakeImages(m map[string]string) imageLookup {
	return func(ref string) (string, bool) {
		id, ok := m[ref]
		return id, ok
	}
}

func dep(id, status, image string) db.Deployment {
	return db.Deployment{ID: id, ServiceID: "shop", Status: status, Image: image}
}

func TestPickRollbackTarget(t *testing.T) {
	images := fakeImages(map[string]string{
		"akson/shop:dep-5": "sha-running",
		"akson/shop:dep-2": "sha-running", // same image as the running one: pointless
		"akson/shop:dep-1": "sha-old",
		"akson/shop:dep-0": "sha-older",
	})
	deps := []db.Deployment{ // newest first
		dep("dep-5", "success", "akson/shop:dep-5"), // current
		dep("dep-4", "failed", ""),
		dep("dep-3", "success", "akson/shop:dep-3"), // copy removed by hand
		dep("dep-2", "success", "akson/shop:dep-2"),
		dep("dep-1", "success", "akson/shop:dep-1"),
		dep("dep-0", "success", "akson/shop:dep-0"),
	}
	got := pickRollbackTarget(deps, "dep-5", "sha-running", images)
	if got == nil || got.ID != "dep-1" {
		t.Fatalf("expected dep-1, got %+v", got)
	}

	if got := pickRollbackTarget(deps[:4], "dep-5", "sha-running", images); got != nil {
		t.Fatalf("expected no target, got %+v", got)
	}
}

func TestCheckRollbackTarget(t *testing.T) {
	images := fakeImages(map[string]string{"akson/shop:dep-1": "sha-old", "akson/shop:dep-3": "sha-running"})
	ok := dep("dep-1", "success", "akson/shop:dep-1")
	other := ok
	other.ServiceID = "blog"

	cases := []struct {
		name string
		t    *db.Deployment
		code int
	}{
		{"unknown", nil, http.StatusNotFound},
		{"other app", &other, http.StatusNotFound},
		{"current", ptr(dep("dep-9", "success", "akson/shop:dep-1")), http.StatusBadRequest},
		{"failed", ptr(dep("dep-2", "failed", "")), http.StatusBadRequest},
		{"no copy kept", ptr(dep("dep-2", "success", "")), http.StatusGone},
		{"copy removed", ptr(dep("dep-2", "success", "akson/shop:dep-2")), http.StatusGone},
		{"same image", ptr(dep("dep-3", "success", "akson/shop:dep-3")), http.StatusBadRequest},
		{"ok", &ok, 0},
	}
	for _, c := range cases {
		err := checkRollbackTarget(c.t, "shop", "dep-9", "sha-running", images)
		got := 0
		if err != nil {
			got = err.code
		}
		if got != c.code {
			t.Errorf("%s: expected %d, got %d (%v)", c.name, c.code, got, err)
		}
	}
}

func ptr(d db.Deployment) *db.Deployment { return &d }

func TestRollbackRequest_KeepsSettings(t *testing.T) {
	in := gitContainer(map[string]string{
		"akson.managed":                  "true",
		LabelGitURL:                      "https://github.com/a/shop",
		LabelGitBranch:                   "broken",
		LabelGitCommit:                   "bad",
		LabelDeployID:                    "dep-9",
		"traefik.http.routers.shop.rule": "Host(`shop.local`)",
	})
	target := db.Deployment{ID: "dep-1", ServiceID: "shop", Branch: "main", CommitHash: "good", Status: "success", Image: "akson/shop:dep-1"}

	req := rollbackRequest(in, target, []string{"PATH=/usr/bin"})

	if req.Image != "akson/shop:dep-1" || !req.LocalImage {
		t.Errorf("must deploy the kept local image, got %q local=%v", req.Image, req.LocalImage)
	}
	if req.RollbackOf != "dep-1" || req.Branch != "main" || req.CommitHash != "good" {
		t.Errorf("unexpected version fields: %+v", req)
	}
	if req.Labels[LabelGitBranch] != "main" || req.Labels[LabelGitCommit] != "good" {
		t.Errorf("git labels must describe the restored version: %v", req.Labels)
	}
	if req.Labels["traefik.http.routers.shop.rule"] == "" {
		t.Error("Traefik labels must be kept")
	}
	if _, ok := req.Env["PATH"]; ok {
		t.Error("env baked into the current image must not be carried over")
	}
	if req.Env["PORT"] != "3000" || req.Env["API_KEY"] != "k" {
		t.Errorf("user env must be kept: %v", req.Env)
	}
	if req.Name != "shop" || req.NetworkName != "akson-bridge" || req.MemoryLimitMB != 128 ||
		len(req.Ports) != 1 || req.Ports[0].PublicPort != 49200 {
		t.Errorf("name, network, limits and ports must be kept: %+v", req.DeployConfig)
	}
}

func TestRollbackRequest_ImageDeployKeepsNoGitLabels(t *testing.T) {
	in := gitContainer(map[string]string{"akson.managed": "true"})
	req := rollbackRequest(in, db.Deployment{ID: "dep-1", Image: "akson/shop:dep-1"}, nil)
	if _, ok := req.Labels[LabelGitBranch]; ok {
		t.Errorf("an app not deployed from git must not get git labels: %v", req.Labels)
	}
}

func TestBuildVersions(t *testing.T) {
	images := fakeImages(map[string]string{"akson/shop:dep-2": "sha-new", "akson/shop:dep-1": "sha-old"})
	d2 := dep("dep-2", "success", "akson/shop:dep-2")
	d2.LogExcerpt = "long build log"
	res := buildVersions("shop", "dep-2", "sha-new", []db.Deployment{d2, dep("dep-1", "success", "akson/shop:dep-1")}, images)

	if res.App != "shop" || res.CurrentID != "dep-2" || len(res.Versions) != 2 {
		t.Fatalf("unexpected: %+v", res)
	}
	if !res.Versions[0].Current || res.Versions[0].CanRollback {
		t.Errorf("the running version is current and not a rollback target: %+v", res.Versions[0])
	}
	if res.Versions[1].Current || !res.Versions[1].CanRollback {
		t.Errorf("the older version can be restored: %+v", res.Versions[1])
	}
	if res.Versions[0].LogExcerpt != "" {
		t.Error("logs must not be sent in the version list")
	}
}

func TestStaleSnapshots(t *testing.T) {
	var deps []db.Deployment
	for i := 9; i >= 1; i-- {
		deps = append(deps, dep(fmt.Sprintf("dep-%d", i), "success", fmt.Sprintf("akson/shop:dep-%d", i)))
	}
	deps = append(deps[:2], append([]db.Deployment{dep("dep-x", "failed", ""), dep("dep-y", "success", "")}, deps[2:]...)...)

	stale := staleSnapshots(deps, 5)
	if len(stale) != 4 || stale[0].ID != "dep-4" || stale[3].ID != "dep-1" {
		t.Fatalf("expected dep-4..dep-1 to go, got %+v", stale)
	}
	if got := staleSnapshots(deps[:3], 5); len(got) != 0 {
		t.Errorf("nothing to remove with fewer than 5 versions, got %+v", got)
	}
}

func TestSnapshotTag(t *testing.T) {
	if got := snapshotTag("My_App", "dep-1"); got != "akson/my-app:dep-1" {
		t.Errorf("got %q", got)
	}
}

func TestVersionEndpoints_NoDocker(t *testing.T) {
	router := NewServer(nil, nil, nil).NewRouter()

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/containers/abc/versions", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("versions: expected 503, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest("POST", "/api/v1/containers/abc/rollback", strings.NewReader(`{}`)))
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("rollback: expected 503, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest("POST", "/api/v1/containers/abc/rollback", strings.NewReader(`{bad`)))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("invalid JSON: expected 400, got %d", rec.Code)
	}
}

// postStream sends body to url and returns the NDJSON events, or the HTTP status when
// the server answered with a plain error.
func postStream(t *testing.T, server *Server, url string, body any) (int, []DeployEvent) {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, url, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	server.NewRouter().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		return rec.Code, nil
	}
	var events []DeployEvent
	sc := bufio.NewScanner(rec.Body)
	for sc.Scan() {
		var ev DeployEvent
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			t.Fatalf("line is not valid JSON: %q (%v)", sc.Text(), err)
		}
		events = append(events, ev)
	}
	return rec.Code, events
}

func lastEvent(events []DeployEvent) DeployEvent {
	if len(events) == 0 {
		return DeployEvent{}
	}
	return events[len(events)-1]
}

// A working version, then a version that crashes on start, then a rollback without
// naming a version: the app must run the first version's image again.
func TestRollback_RestoresLastWorkingVersion_Live(t *testing.T) {
	cli, err := docker.NewClient()
	if err != nil {
		t.Skip("docker client unavailable")
	}
	// Closed with t.Cleanup, not defer: the cleanup below still needs them.
	t.Cleanup(func() { cli.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if err := cli.Ping(ctx); err != nil {
		t.Skip("docker daemon unreachable")
	}

	oldWindow := stayUpWindow
	stayUpWindow = 2 * time.Second
	defer func() { stayUpWindow = oldWindow }()

	database, err := db.New(filepath.Join(t.TempDir(), "akson.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	server := NewServer(database, cli, proxy.NewNetworkManager(cli.RawClient()))

	name := fmt.Sprintf("akson-rollback-test-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer ccancel()
		_ = cli.RemoveContainer(cctx, name, true)
		_ = cli.RawClient().VolumeRemove(cctx, docker.VolumeName(name, "/veri"), true)
		deps, _ := database.ListDeployments(name, 50)
		for _, d := range deps {
			if d.Image != "" {
				_ = cli.RemoveImage(cctx, d.Image)
			}
		}
	})

	if _, events := postStream(t, server, "/api/v1/deployments/stream", map[string]any{"name": name, "image": "nginx:alpine", "persist_paths": []string{"/veri"}}); lastEvent(events).Type != "result" {
		t.Fatalf("first deploy should work, got %+v", lastEvent(events))
	}
	if _, events := postStream(t, server, "/api/v1/deployments/stream", map[string]any{"name": name, "image": "alpine:latest"}); lastEvent(events).Type != "error" {
		t.Fatalf("alpine exits at once, the second deploy should fail; got %+v", lastEvent(events))
	}

	deps, err := database.ListDeployments(name, 10)
	if err != nil || len(deps) != 2 {
		t.Fatalf("expected 2 versions, got %+v (%v)", deps, err)
	}
	working := deps[1]
	if working.Status != "success" || working.Image == "" {
		t.Fatalf("the first version should have a kept image: %+v", working)
	}
	if deps[0].Status != "failed" || deps[0].Image != "" {
		t.Fatalf("a failed version keeps no image: %+v", deps[0])
	}

	rec := httptest.NewRecorder()
	server.NewRouter().ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/containers/"+name+"/versions", nil))
	var versions VersionsResponse
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &versions) != nil {
		t.Fatalf("versions: %d %s", rec.Code, rec.Body.String())
	}
	if len(versions.Versions) != 2 || !versions.Versions[1].CanRollback || versions.Versions[0].CanRollback {
		t.Fatalf("only the working version can be restored: %+v", versions.Versions)
	}
	if !versions.Versions[0].Current {
		t.Errorf("the crashed container still belongs to the failed version: %+v", versions)
	}

	code, events := postStream(t, server, "/api/v1/containers/"+name+"/rollback", map[string]any{})
	if code != http.StatusOK || lastEvent(events).Type != "result" {
		t.Fatalf("rollback should work, got %d %+v", code, lastEvent(events))
	}

	in, err := cli.InspectContainer(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	wantID, err := cli.ImageID(ctx, working.Image)
	if err != nil {
		t.Fatal(err)
	}
	if in.Image != wantID || in.State == nil || !in.State.Running {
		t.Fatalf("the app should run the first version again: image %s (want %s), state %+v", in.Image, wantID, in.State)
	}

	if m := in.HostConfig.Mounts; len(m) != 1 || m[0].Target != "/veri" || m[0].Source != docker.VolumeName(name, "/veri") {
		t.Fatalf("the saved folder should still be attached after the rollback: %+v", m)
	}

	deps, _ = database.ListDeployments(name, 10)
	if len(deps) != 3 || deps[0].Status != "success" || deps[0].RollbackOf != working.ID {
		t.Fatalf("the rollback should be recorded as a new version: %+v", deps)
	}

	// The first version's image is running again: nothing earlier is left to restore.
	if code, _ := postStream(t, server, "/api/v1/containers/"+name+"/rollback", map[string]any{}); code != http.StatusNotFound {
		t.Errorf("second rollback: expected 404, got %d", code)
	}
}
