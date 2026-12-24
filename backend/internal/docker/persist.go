package docker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/api/types/mount"
	"github.com/docker/docker/api/types/volume"
	"github.com/docker/docker/errdefs"
)

// labelPersistPath marks a Docker volume as a saved folder and records where it is mounted.
// Together with akson.service it is the only record of an app's saved folders, so they are
// found again after any kind of recreation, a failed start or a reinstall.
const labelPersistPath = "akson.persist.path"

// Two lists of volumes kept on a container. DeployContainer sets both on every container,
// even when empty, because Docker would otherwise take them from the image's labels.
const (
	// labelUnproven: first attached by this deployment. If the app never comes up with
	// them, a rollback detaches them (see UnprovenVolumes).
	labelUnproven = "akson.persist.new"
	// labelDetached: left out by a rollback. They keep their files and stay detached until
	// the user asks for the folder again.
	labelDetached = "akson.persist.detached"
)

// SavedFolder is a folder of an app whose files outlive its container.
type SavedFolder struct {
	Volume string `json:"volume"`
	App    string `json:"app"`
	Path   string `json:"path"`
	// AppExists is false when the app was deleted and only its files are left.
	AppExists bool `json:"app_exists"`
	// Attached is false when a rollback detached the folder from the existing app.
	Attached bool `json:"attached"`
}

// systemDirs cannot be saved themselves; folders inside them can (e.g. /var/lib/mysql).
var systemDirs = map[string]bool{
	"/": true, "/bin": true, "/boot": true, "/etc": true, "/lib": true, "/lib64": true,
	"/opt": true, "/run": true, "/sbin": true, "/usr": true, "/usr/bin": true,
	"/usr/lib": true, "/usr/local": true, "/usr/local/bin": true, "/usr/local/lib": true,
	"/usr/sbin": true, "/var": true, "/var/lib": true, "/var/run": true,
}

// NormalizePersistPaths cleans the folders the user wants to keep: blank entries and
// duplicates are dropped, anything that is not a usable container folder is an error.
func NormalizePersistPaths(paths []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, raw := range paths {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		if !strings.HasPrefix(p, "/") || strings.Contains(p, ":") || strings.ContainsFunc(p, unicode.IsControl) {
			return nil, fmt.Errorf("saved folder %q must be a full path inside the container, like /app/data", raw)
		}
		p = path.Clean(p)
		top, _, _ := strings.Cut(p[1:], "/")
		if systemDirs[p] || top == "proc" || top == "sys" || top == "dev" {
			return nil, fmt.Errorf("saved folder %q is a system folder", p)
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out, nil
}

// VolumeName returns the Docker volume that keeps folder p of an app.
func VolumeName(app, p string) string {
	sum := sha256.Sum256([]byte(p))
	return fmt.Sprintf("akson-%s-%s", app, hex.EncodeToString(sum[:6]))
}

// checkNotCodeFolder refuses to save the folder holding the app's own code: the volume
// would keep the first version's files and hide every later version. A folder the image
// itself declares as a VOLUME is data, even when it is also the WORKDIR (redis: /data).
func checkNotCodeFolder(p string, img *container.Config) error {
	if img == nil || img.WorkingDir == "" {
		return nil
	}
	for v := range img.Volumes {
		if path.Clean(v) == p {
			return nil
		}
	}
	wd := path.Clean(img.WorkingDir)
	if wd == p || strings.HasPrefix(wd, p+"/") {
		return fmt.Errorf("saved folder %q holds the app's own code (WORKDIR %s): choose a folder with only data", p, wd)
	}
	return nil
}

// checkNestedVolumes refuses a folder when the image declares a VOLUME below it that is not
// saved too: Docker would put a throwaway volume there, and the app's data with it
// (postgres: /var/lib/postgresql is not enough, the data is in /var/lib/postgresql/data).
func checkNestedVolumes(saved map[string]string, img *container.Config) error {
	if img == nil {
		return nil
	}
	for v := range img.Volumes {
		v = path.Clean(v)
		if _, ok := saved[v]; ok {
			continue
		}
		for p := range saved {
			if strings.HasPrefix(v, p+"/") {
				return fmt.Errorf("saved folder %q would not keep the image's own data folder: use %q", p, v)
			}
		}
	}
	return nil
}

// checkAreFolders refuses paths that are files in the image: a volume cannot be mounted
// over a file. It looks inside a container that is created but never started.
func (c *Client) checkAreFolders(ctx context.Context, imageRef string, paths []string) error {
	tmp, err := c.cli.ContainerCreate(ctx, &container.Config{Image: imageRef}, nil, nil, nil, "")
	if err != nil {
		return fmt.Errorf("failed to look inside image %s: %w", imageRef, err)
	}
	defer func() {
		rmCtx, cancel := cleanupContext()
		defer cancel()
		// RemoveVolumes only covers the anonymous volumes of this temporary container.
		_ = c.cli.ContainerRemove(rmCtx, tmp.ID, container.RemoveOptions{Force: true, RemoveVolumes: true})
	}()
	for _, p := range paths {
		st, err := c.cli.ContainerStatPath(ctx, tmp.ID, p)
		if errdefs.IsNotFound(err) {
			continue // Docker creates it
		}
		if err != nil {
			return fmt.Errorf("failed to check saved folder %q: %w", p, err)
		}
		if st.Mode&os.ModeSymlink != 0 && st.LinkTarget != "" {
			// Judge the target; Docker creates a missing one.
			if target, err := c.cli.ContainerStatPath(ctx, tmp.ID, st.LinkTarget); err == nil {
				st = target
			}
		}
		if !st.Mode.IsDir() && st.Mode&os.ModeSymlink == 0 {
			return fmt.Errorf("saved folder %q is a file in the image, not a folder", p)
		}
	}
	return nil
}

// savedVolumes lists the volumes Akson created for saved folders, of one app or ("") of all.
func (c *Client) savedVolumes(ctx context.Context, app string) ([]*volume.Volume, error) {
	f := filters.NewArgs(filters.Arg("label", "akson.managed=true"), filters.Arg("label", labelPersistPath))
	if app != "" {
		f.Add("label", "akson.service="+app)
	}
	res, err := c.cli.VolumeList(ctx, volume.ListOptions{Filters: f})
	if err != nil {
		return nil, fmt.Errorf("failed to list saved folders: %w", err)
	}
	return res.Volumes, nil
}

// preparedMounts is what prepareMounts worked out for a new container.
type preparedMounts struct {
	mounts   []mount.Mount
	created  []string // volumes that did not exist before
	attached []string // volumes the app did not have before: created or attached again
	detached []string // volumes left out
}

// prepareMounts works out the mounts for an app: every folder already saved for it plus
// the requested ones, whose volumes are created. Volumes in detach are left out unless
// their folder is requested. On an error nothing new is left behind.
func (c *Client) prepareMounts(ctx context.Context, app, imageRef string, requested, detach []string) (pm preparedMounts, err error) {
	paths, err := NormalizePersistPaths(requested)
	if err != nil {
		return pm, err
	}
	saved, err := c.savedVolumes(ctx, app)
	if err != nil {
		return pm, err
	}
	byPath := map[string]string{}
	for _, v := range saved {
		p := v.Labels[labelPersistPath]
		switch {
		case !slices.Contains(detach, v.Name):
			byPath[p] = v.Name
		case slices.Contains(paths, p):
			byPath[p] = v.Name
			pm.attached = append(pm.attached, v.Name)
		default:
			pm.detached = append(pm.detached, v.Name)
		}
	}

	var added []string
	for _, p := range paths {
		if byPath[p] == "" {
			added = append(added, p)
			byPath[p] = VolumeName(app, p)
		}
	}
	if len(byPath) > 0 {
		img, _, err := c.cli.ImageInspectWithRaw(ctx, imageRef)
		if err != nil {
			return pm, fmt.Errorf("failed to inspect image %s: %w", imageRef, err)
		}
		for _, p := range added {
			if err := checkNotCodeFolder(p, img.Config); err != nil {
				return pm, err
			}
		}
		if err := checkNestedVolumes(byPath, img.Config); err != nil {
			return pm, err
		}
	}
	if len(added) > 0 {
		if err := c.checkAreFolders(ctx, imageRef, added); err != nil {
			return pm, err
		}
	}

	defer func() {
		if err != nil {
			c.removeNewVolumes(pm.created)
		}
	}()
	for _, p := range added {
		name := byPath[p]
		// Creating a volume that exists returns the existing one: its labels tell whose it is.
		v, err := c.cli.VolumeCreate(ctx, volume.CreateOptions{Name: name, Labels: map[string]string{
			"akson.managed":  "true",
			"akson.service":  app,
			labelPersistPath: p,
		}})
		if err != nil {
			return pm, fmt.Errorf("failed to create saved folder %q: %w", p, err)
		}
		if v.Labels["akson.managed"] != "true" || v.Labels["akson.service"] != app || v.Labels[labelPersistPath] != p {
			return pm, fmt.Errorf("saved folder %q cannot be used: volume %s was not created by Akson", p, name)
		}
		pm.created = append(pm.created, name)
		pm.attached = append(pm.attached, name)
	}

	for p, name := range byPath {
		pm.mounts = append(pm.mounts, mount.Mount{Type: mount.TypeVolume, Source: name, Target: p})
	}
	sort.Slice(pm.mounts, func(i, j int) bool { return pm.mounts[i].Target < pm.mounts[j].Target })
	return pm, nil
}

// volumesInLabel reads a list written by DeployContainer.
func volumesInLabel(labels map[string]string, key string) []string {
	if labels[key] == "" {
		return nil
	}
	return strings.Split(labels[key], ",")
}

// UnprovenVolumes returns the volumes first attached to container in, or to a failed
// deployment right before it. The caller must know that the app never came up with them.
func UnprovenVolumes(in *types.ContainerJSON) []string {
	if in == nil || in.Config == nil {
		return nil
	}
	return volumesInLabel(in.Config.Labels, labelUnproven)
}

// removeNewVolumes deletes volumes created for a container that never ran, so a folder
// that made the start fail is not attached again on the next try.
func (c *Client) removeNewVolumes(names []string) {
	ctx, cancel := cleanupContext()
	defer cancel()
	for _, n := range names {
		_ = c.cli.VolumeRemove(ctx, n, false)
	}
}

// hasSavedFolders reports whether an Akson container has saved folders attached.
func hasSavedFolders(in types.ContainerJSON) bool {
	return in.Config != nil && in.Config.Labels["akson.managed"] == "true" &&
		in.ContainerJSONBase != nil && in.HostConfig != nil && len(in.HostConfig.Mounts) > 0
}

// ListSavedFolders returns every saved folder, sorted by app and path.
func (c *Client) ListSavedFolders(ctx context.Context) ([]SavedFolder, error) {
	vols, err := c.savedVolumes(ctx, "")
	if err != nil {
		return nil, err
	}
	containers, err := c.ListContainers(ctx, true)
	if err != nil {
		return nil, err
	}
	apps := map[string]map[string]string{} // labels by app name
	for _, ct := range containers {
		if ct.Labels["akson.managed"] == "true" {
			apps[ct.Name] = ct.Labels
		}
	}
	out := make([]SavedFolder, 0, len(vols))
	for _, v := range vols {
		app := v.Labels["akson.service"]
		labels, exists := apps[app]
		out = append(out, SavedFolder{
			Volume:    v.Name,
			App:       app,
			Path:      v.Labels[labelPersistPath],
			AppExists: exists,
			Attached:  exists && !slices.Contains(volumesInLabel(labels, labelDetached), v.Name),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].App != out[j].App {
			return out[i].App < out[j].App
		}
		return out[i].Path < out[j].Path
	})
	return out, nil
}
