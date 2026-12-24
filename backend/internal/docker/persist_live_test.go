package docker

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/api/types/volume"
)

// liveClient returns a client for the local Docker, or skips the test.
func liveClient(t *testing.T) (*Client, context.Context) {
	t.Helper()
	c, err := NewClient()
	if err != nil {
		t.Skipf("docker client creation failed: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(func() { cancel(); _ = c.Close() })
	if err := c.Ping(ctx); err != nil {
		t.Skipf("docker not reachable: %v", err)
	}
	if _, err := c.ImageID(ctx, liveImage); err != nil {
		rd, err := c.cli.ImagePull(ctx, liveImage, image.PullOptions{})
		if err != nil {
			t.Skipf("cannot pull %s: %v", liveImage, err)
		}
		_, _ = io.Copy(io.Discard, rd)
		_ = rd.Close()
	}
	return c, ctx
}

// cleanApp removes the named test container and the exact volumes listed, now and at the end.
func cleanApp(t *testing.T, c *Client, app string, volumes ...string) {
	t.Helper()
	clean := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = c.RemoveContainer(ctx, app, true)
		for _, v := range volumes {
			_ = c.cli.VolumeRemove(ctx, v, true)
		}
	}
	clean()
	t.Cleanup(clean)
}

// sh runs a shell command in a running container and returns its output.
func sh(t *testing.T, c *Client, ctx context.Context, id, script string) string {
	t.Helper()
	ex, err := c.cli.ContainerExecCreate(ctx, id, container.ExecOptions{Cmd: []string{"sh", "-c", script}, Tty: true, AttachStdout: true})
	if err != nil {
		t.Fatalf("exec %q: %v", script, err)
	}
	conn, err := c.cli.ContainerExecAttach(ctx, ex.ID, container.ExecAttachOptions{Tty: true})
	if err != nil {
		t.Fatalf("exec %q: %v", script, err)
	}
	defer conn.Close()
	out, err := io.ReadAll(conn.Reader)
	if err != nil {
		t.Fatalf("exec %q: %v", script, err)
	}
	return strings.TrimSpace(string(out))
}

const liveImage = "nginx:alpine"

func TestPersist_FilesSurviveRecreation_Live(t *testing.T) {
	c, ctx := liveClient(t)
	app := "akson-test-persist"
	cleanApp(t, c, app, VolumeName(app, "/veri"))

	deploy := func(paths ...string) string {
		t.Helper()
		res, err := c.DeployContainer(ctx, DeployConfig{Name: app, Image: liveImage, LocalImage: true, PersistPaths: paths})
		if err != nil {
			t.Fatalf("deploy: %v", err)
		}
		return res.Container.ID
	}
	check := func(when, id string) {
		t.Helper()
		if got := sh(t, c, ctx, id, "cat /veri/not.txt 2>/dev/null || echo YOK"); got != "merhaba" {
			t.Fatalf("%s: saved file is %q, want merhaba", when, got)
		}
	}

	id := deploy("/veri")
	sh(t, c, ctx, id, "echo merhaba > /veri/not.txt; echo gecici > /tmp/baska.txt")

	id = deploy("/veri")
	check("redeploy", id)
	if got := sh(t, c, ctx, id, "cat /tmp/baska.txt 2>/dev/null || echo YOK"); got != "YOK" {
		t.Fatalf("a file outside the saved folder survived: %q", got)
	}

	id = deploy() // the form was left empty
	check("redeploy with no paths", id)

	res, err := c.UpdateEnv(ctx, id, map[string]string{"A": "1"})
	if err != nil {
		t.Fatalf("UpdateEnv: %v", err)
	}
	check("env update", res.Container.ID)

	if err := c.RemoveContainer(ctx, app, true); err != nil {
		t.Fatal(err)
	}
	check("delete and reinstall", deploy())
}

func TestPersist_RetryAfterFailedStart_Live(t *testing.T) {
	c, ctx := liveClient(t)
	app := "akson-test-persist-retry"
	cleanApp(t, c, app, VolumeName(app, "/veri"))

	res, err := c.DeployContainer(ctx, DeployConfig{Name: app, Image: liveImage, LocalImage: true, PersistPaths: []string{"/veri"}})
	if err != nil {
		t.Fatal(err)
	}
	sh(t, c, ctx, res.Container.ID, "echo merhaba > /veri/not.txt")

	// 192.0.2.1 is not an address of this machine, so the container cannot start and is removed.
	bad := DeployConfig{Name: app, Image: liveImage, LocalImage: true, Ports: []PortMapping{{IP: "192.0.2.1", PrivatePort: 80, Type: "tcp"}}}
	if _, err := c.DeployContainer(ctx, bad); err == nil {
		t.Fatal("expected the start to fail")
	}
	res, err = c.DeployContainer(ctx, DeployConfig{Name: app, Image: liveImage, LocalImage: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := sh(t, c, ctx, res.Container.ID, "cat /veri/not.txt"); got != "merhaba" {
		t.Fatalf("saved file is %q after a failed start", got)
	}
}

// A refused folder must leave the running app alone.
func TestPersist_RefusalKeepsOldContainer_Live(t *testing.T) {
	c, ctx := liveClient(t)
	app := "akson-test-persist-refuse"
	foreign := VolumeName(app, "/yabanci")
	cleanApp(t, c, app, foreign)

	res, err := c.DeployContainer(ctx, DeployConfig{Name: app, Image: liveImage, LocalImage: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.cli.VolumeCreate(ctx, volume.CreateOptions{Name: foreign}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/yabanci", "/etc", "veri", "/etc/nginx/nginx.conf", "/etc/os-release"} {
		_, err := c.DeployContainer(ctx, DeployConfig{Name: app, Image: liveImage, LocalImage: true, PersistPaths: []string{p}})
		if err == nil || !strings.Contains(err.Error(), "saved folder") {
			t.Errorf("folder %q: expected a refusal, got %v", p, err)
		}
	}
	in, err := c.InspectContainer(ctx, res.Container.ID)
	if err != nil || !in.State.Running {
		t.Fatalf("the old container was touched: %v", err)
	}
}

func TestListSavedFolders_Live(t *testing.T) {
	c, ctx := liveClient(t)
	app := "akson-test-persist-list"
	cleanApp(t, c, app, VolumeName(app, "/veri"))
	if _, err := c.DeployContainer(ctx, DeployConfig{Name: app, Image: liveImage, LocalImage: true, PersistPaths: []string{"/veri"}}); err != nil {
		t.Fatal(err)
	}
	find := func() *SavedFolder {
		t.Helper()
		list, err := c.ListSavedFolders(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for i := range list {
			if list[i].App == app {
				return &list[i]
			}
		}
		return nil
	}
	if f := find(); f == nil || f.Path != "/veri" || !f.AppExists || !f.Attached {
		t.Fatalf("unexpected folder: %+v", f)
	}
	_ = c.RemoveContainer(ctx, app, true)
	if f := find(); f == nil || f.AppExists {
		t.Fatalf("after deleting the app: %+v", f)
	}
}

// The client going away must not leave the app stopped and not recreated.
func TestPersist_FinishesWhenClientLeaves_Live(t *testing.T) {
	c, ctx := liveClient(t)
	app := "akson-test-persist-cancel"
	cleanApp(t, c, app, VolumeName(app, "/veri"))
	res, err := c.DeployContainer(ctx, DeployConfig{Name: app, Image: liveImage, LocalImage: true, PersistPaths: []string{"/veri"}})
	if err != nil {
		t.Fatal(err)
	}
	const workersUp = "until [ $(pgrep nginx | wc -l) -gt 1 ]; do sleep 0.1; done; "
	// Frozen workers make the stop take its full 10 seconds: the cancel lands in the middle.
	sh(t, c, ctx, res.Container.ID, workersUp+"kill -STOP $(pgrep nginx | grep -vx 1)")

	reqCtx, cancel := context.WithCancel(ctx)
	time.AfterFunc(time.Second, cancel)
	if _, err := c.DeployContainer(reqCtx, DeployConfig{Name: app, Image: liveImage, LocalImage: true}); err != nil {
		t.Fatalf("redeploy after the client left: %v", err)
	}
	if reqCtx.Err() == nil {
		t.Fatal("the stop was too fast: this test did not check anything")
	}
	in, err := c.InspectContainer(ctx, app)
	if err != nil || !in.State.Running || in.ID == res.Container.ID {
		t.Fatalf("the app was not recreated: %v", err)
	}
	sh(t, c, ctx, in.ID, workersUp) // so the cleanup can stop it quickly
}
