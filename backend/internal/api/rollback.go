package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"akson/internal/db"
	"akson/internal/docker"
	"akson/internal/proxy"

	"github.com/docker/docker/api/types"
	"github.com/go-chi/chi/v5"
)

// LabelDeployID records on a container the deployment that created it, so the version
// history can tell which version is running.
const LabelDeployID = "akson.deploy.id"

// keptVersions is how many successful versions of an app keep their image for rollback.
const keptVersions = 5

// VersionInfo is one entry of GET /containers/{id}/versions.
type VersionInfo struct {
	db.Deployment
	Current     bool `json:"current"`
	CanRollback bool `json:"can_rollback"`
}

// VersionsResponse is an app's deployment history, newest first.
type VersionsResponse struct {
	App       string        `json:"app"`
	CurrentID string        `json:"current_id"`
	Versions  []VersionInfo `json:"versions"`
}

// imageLookup returns the id of a local image reference, or false when it is gone.
type imageLookup func(ref string) (string, bool)

func (s *Server) imageLookup(ctx context.Context) imageLookup {
	return func(ref string) (string, bool) {
		id, err := s.docker.ImageID(ctx, ref)
		return id, err == nil
	}
}

// managedApp returns the name of an Akson-managed container.
func managedApp(in *types.ContainerJSON) (string, error) {
	if in == nil || in.Config == nil || in.Config.Labels["akson.managed"] != "true" {
		return "", fmt.Errorf("container is not managed by Akson")
	}
	return strings.TrimPrefix(in.Name, "/"), nil
}

// rollbackable reports whether d can be restored on a container that runs runningImage
// and was created by deployment current: it succeeded, its kept image still exists and
// is not the image already running.
func rollbackable(d db.Deployment, current, runningImage string, lookup imageLookup) bool {
	if d.Status != "success" || d.Image == "" || d.ID == current {
		return false
	}
	id, ok := lookup(d.Image)
	return ok && id != runningImage
}

func buildVersions(app, current, runningImage string, deps []db.Deployment, lookup imageLookup) VersionsResponse {
	res := VersionsResponse{App: app, CurrentID: current, Versions: make([]VersionInfo, 0, len(deps))}
	for _, d := range deps {
		d.LogExcerpt = "" // the list stays small; logs are not shown here
		res.Versions = append(res.Versions, VersionInfo{
			Deployment:  d,
			Current:     d.ID == current,
			CanRollback: rollbackable(d, current, runningImage, lookup),
		})
	}
	return res
}

// pickRollbackTarget returns the newest version that can be restored, or nil.
// deps must be ordered newest first, as db.ListDeployments returns them.
func pickRollbackTarget(deps []db.Deployment, current, runningImage string, lookup imageLookup) *db.Deployment {
	for i := range deps {
		if rollbackable(deps[i], current, runningImage, lookup) {
			return &deps[i]
		}
	}
	return nil
}

// checkRollbackTarget validates a version the user picked for app.
func checkRollbackTarget(t *db.Deployment, app, current, runningImage string, lookup imageLookup) *deployError {
	switch {
	case t == nil || t.ServiceID != app:
		return &deployError{code: http.StatusNotFound, msg: "Version not found for this app"}
	case t.ID == current:
		return &deployError{code: http.StatusBadRequest, msg: "This version is already running"}
	case t.Status != "success":
		return &deployError{code: http.StatusBadRequest, msg: "This version failed to deploy and cannot be restored"}
	case t.Image == "":
		return &deployError{code: http.StatusGone, msg: "No copy of this version was kept (it is older than the last " + fmt.Sprint(keptVersions) + " versions)"}
	}
	id, ok := lookup(t.Image)
	if !ok {
		return &deployError{code: http.StatusGone, msg: "The kept copy of this version was removed"}
	}
	if id == runningImage {
		return &deployError{code: http.StatusBadRequest, msg: "This version is already running"}
	}
	return nil
}

// rollbackRequest builds the deploy request that recreates container in from the kept
// image of target, keeping its name, user env vars, ports, limits, network and labels.
func rollbackRequest(in *types.ContainerJSON, target db.Deployment, imageEnv []string) DeployContainerRequest {
	cfg := docker.ConfigFromInspect(in)
	cfg.Image = target.Image
	cfg.LocalImage = true
	cfg.Env = docker.UserEnv(cfg.Env, imageEnv)
	if cfg.Labels[LabelGitURL] != "" {
		cfg.Labels[LabelGitBranch] = target.Branch
		cfg.Labels[LabelGitCommit] = target.CommitHash
	}
	return DeployContainerRequest{
		DeployConfig: cfg,
		Branch:       target.Branch,
		CommitHash:   target.CommitHash,
		RollbackOf:   target.ID,
	}
}

// inspectApp inspects an Akson-managed container for the version endpoints, answering
// the request itself (and returning ok=false) when that is not possible.
func (s *Server) inspectApp(ctx context.Context, w http.ResponseWriter, id string) (*types.ContainerJSON, string, bool) {
	if s.docker == nil || s.db == nil {
		errorResponse(w, http.StatusServiceUnavailable, "Docker or the database is not configured")
		return nil, "", false
	}
	in, err := s.docker.InspectContainer(ctx, id)
	if err != nil {
		errorResponse(w, http.StatusNotFound, "Container not found: "+err.Error())
		return nil, "", false
	}
	app, err := managedApp(in)
	if err != nil {
		errorResponse(w, http.StatusNotFound, err.Error())
		return nil, "", false
	}
	return in, app, true
}

// handleListVersions lists an app's recent deployments and which ones can be restored.
func (s *Server) handleListVersions(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	in, app, ok := s.inspectApp(ctx, w, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	deps, err := s.db.ListDeployments(app, 20)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to list versions: "+err.Error())
		return
	}
	respond(w, http.StatusOK, buildVersions(app, in.Config.Labels[LabelDeployID], in.Image, deps, s.imageLookup(ctx)))
}

// handleRollback recreates an app from the kept image of an earlier version: the one
// named by deployment_id, or else the newest one that can be restored. Progress is
// streamed as NDJSON exactly like POST /deployments/stream.
func (s *Server) handleRollback(w http.ResponseWriter, r *http.Request) {
	var body struct {
		DeploymentID string `json:"deployment_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		errorResponse(w, http.StatusBadRequest, "Invalid JSON payload: "+err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	in, app, ok := s.inspectApp(ctx, w, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	current := in.Config.Labels[LabelDeployID]
	lookup := s.imageLookup(ctx)

	var target *db.Deployment
	if id := strings.TrimSpace(body.DeploymentID); id != "" {
		t, err := s.db.GetDeployment(id)
		if err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to read version: "+err.Error())
			return
		}
		if derr := checkRollbackTarget(t, app, current, in.Image, lookup); derr != nil {
			errorResponse(w, derr.code, derr.msg)
			return
		}
		target = t
	} else {
		deps, err := s.db.ListDeployments(app, 50)
		if err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to list versions: "+err.Error())
			return
		}
		if target = pickRollbackTarget(deps, current, in.Image, lookup); target == nil {
			errorResponse(w, http.StatusNotFound, "No earlier working version of this app to roll back to")
			return
		}
	}

	// Best effort: without it every current env var is carried over.
	imageEnv, _ := s.docker.ImageEnv(ctx, in.Image)
	req := rollbackRequest(in, *target, imageEnv)
	// A folder added by the failed version may be what broke it: detach it, keeping its files.
	req.DetachVolumes = s.unprovenVolumes(in)
	s.streamDeployRun(w, r, req)
}

// unprovenVolumes returns the saved folders added by the deployment that created in, if
// that deployment failed and the app has not run since. In any doubt it returns none.
func (s *Server) unprovenVolumes(in *types.ContainerJSON) []string {
	volumes := docker.UnprovenVolumes(in)
	if len(volumes) == 0 || s.db == nil {
		return nil
	}
	dep, err := s.db.GetDeployment(in.Config.Labels[LabelDeployID])
	if err != nil || dep == nil || !neverRanAfter(in, dep) {
		return nil
	}
	return volumes
}

// neverRanAfter reports whether dep failed and its container in ended with it. A deployment
// can also be recorded as failed while its app keeps running, so the end time counts.
func neverRanAfter(in *types.ContainerJSON, dep *db.Deployment) bool {
	if dep.Status != "failed" || dep.CompletedAt == nil || in.ContainerJSONBase == nil || in.State == nil || in.State.Running {
		return false
	}
	started, err1 := time.Parse(time.RFC3339Nano, in.State.StartedAt)
	finished, err2 := time.Parse(time.RFC3339Nano, in.State.FinishedAt)
	return err1 == nil && err2 == nil && !finished.Before(started) && !finished.After(*dep.CompletedAt)
}

// snapshotTag is the local tag that keeps the image of one deployment of app.
func snapshotTag(app, depID string) string {
	return fmt.Sprintf("akson/%s:%s", strings.ToLower(proxy.SanitizeName(app)), depID)
}

// snapshotImage tags the image a freshly deployed container runs, so this version can
// be restored after the app's other tags (such as :latest) have moved on.
func (s *Server) snapshotImage(ctx context.Context, app, containerID, depID string) (string, error) {
	in, err := s.docker.InspectContainer(ctx, containerID)
	if err != nil {
		return "", err
	}
	tag := snapshotTag(app, depID)
	if err := s.docker.TagImage(ctx, in.Image, tag); err != nil {
		return "", err
	}
	return tag, nil
}

// staleSnapshots returns the versions whose kept image should go: every successful
// version with an image after the newest keep ones. deps must be newest first.
func staleSnapshots(deps []db.Deployment, keep int) []db.Deployment {
	var stale []db.Deployment
	kept := 0
	for _, d := range deps {
		if d.Status != "success" || d.Image == "" {
			continue
		}
		if kept < keep {
			kept++
			continue
		}
		stale = append(stale, d)
	}
	return stale
}

// pruneSnapshots removes the kept images of app beyond the newest keptVersions.
func (s *Server) pruneSnapshots(ctx context.Context, app string) {
	deps, err := s.db.ListDeployments(app, 200)
	if err != nil {
		log.Printf("⚠️  could not list versions of %s: %v", app, err)
		return
	}
	for _, d := range staleSnapshots(deps, keptVersions) {
		if err := s.docker.RemoveImage(ctx, d.Image); err != nil {
			if _, stillThere := s.imageLookup(ctx)(d.Image); stillThere {
				log.Printf("⚠️  could not remove old version %s: %v", d.Image, err)
				continue // in use or locked: keep offering it
			}
		}
		if err := s.db.ClearDeploymentImage(d.ID); err != nil {
			log.Printf("⚠️  could not update version %s: %v", d.ID, err)
		}
	}
}
