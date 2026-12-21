package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/image"

	"akson/internal/docker"
)

func TestParseTermSize(t *testing.T) {
	tests := []struct {
		cols, rows uint
		ok         bool
	}{
		{80, 24, true},
		{1, 1, true},
		{maxTermDim, maxTermDim, true},
		{0, 24, false},
		{80, 0, false},
		{maxTermDim + 1, 24, false},
		{80, maxTermDim + 1, false},
	}
	for _, tc := range tests {
		if _, _, ok := parseTermSize(tc.cols, tc.rows); ok != tc.ok {
			t.Errorf("parseTermSize(%d, %d) ok = %v, want %v", tc.cols, tc.rows, ok, tc.ok)
		}
	}
}

func TestExecWS_RejectsBeforeUpgrade(t *testing.T) {
	tests := []struct {
		name    string
		token   string
		headers map[string]string
		want    int
	}{
		{"cross-site origin", "", map[string]string{"Origin": "http://evil.example"}, http.StatusForbidden},
		{"sec-fetch-site cross-site", "", map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		{"missing token", "secret", map[string]string{"Origin": "http://localhost:5173"}, http.StatusUnauthorized},
		{"allowed origin, no docker", "", map[string]string{"Origin": "http://localhost:5173"}, http.StatusServiceUnavailable},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := NewServer(nil, nil, nil)
			server.SetAuthToken(tc.token)
			req := httptest.NewRequest(http.MethodGet, "/api/v1/containers/abc/exec/ws", nil)
			req.Header.Set("Connection", "Upgrade")
			req.Header.Set("Upgrade", "websocket")
			req.Header.Set("Sec-WebSocket-Version", "13")
			req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			server.NewRouter().ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

// fakeExec stands in for a Docker exec session.
type fakeExec struct {
	outR *io.PipeReader // what the bridge reads (shell output)
	outW *io.PipeWriter

	mu      sync.Mutex
	input   bytes.Buffer
	resizes [][2]uint
	closed  chan struct{}
	once    sync.Once
}

func newFakeExec() *fakeExec {
	r, w := io.Pipe()
	return &fakeExec{outR: r, outW: w, closed: make(chan struct{})}
}

func (f *fakeExec) Read(p []byte) (int, error) { return f.outR.Read(p) }
func (f *fakeExec) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.input.Write(p)
}
func (f *fakeExec) Resize(_ context.Context, cols, rows uint) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.resizes = append(f.resizes, [2]uint{cols, rows})
	return nil
}
func (f *fakeExec) Close() error {
	f.once.Do(func() {
		f.outR.CloseWithError(io.EOF)
		close(f.closed)
	})
	return nil
}
func (f *fakeExec) snapshot() (string, [][2]uint) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.input.String(), append([][2]uint(nil), f.resizes...)
}

// bridgeServer serves one WebSocket that is bridged to fake; done closes when bridgeExec returns.
func bridgeServer(t *testing.T, fake *fakeExec) (url string, done chan struct{}) {
	t.Helper()
	done = make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		bridgeExec(r.Context(), conn, fake)
		close(done)
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http"), done
}

func waitClosed(t *testing.T, ch chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not finish", what)
	}
}

func TestBridgeExec_RelaysBothWaysAndResizes(t *testing.T) {
	fake := newFakeExec()
	url, done := bridgeServer(t, fake)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()

	if err := conn.Write(ctx, websocket.MessageBinary, []byte("ls\n")); err != nil {
		t.Fatal(err)
	}
	_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"resize","cols":120,"rows":40}`))
	_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"resize","cols":0,"rows":40}`))   // invalid: ignored
	_ = conn.Write(ctx, websocket.MessageText, []byte(`not json`))                               // ignored
	_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"resize","cols":5000,"rows":1}`)) // too large: ignored

	go fake.outW.Write([]byte("hello\r\n")) //nolint:errcheck
	typ, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if typ != websocket.MessageBinary || string(data) != "hello\r\n" {
		t.Fatalf("got %v %q", typ, data)
	}

	// Writes are processed in order; poll until the bridge has handled them all.
	deadline := time.Now().Add(2 * time.Second)
	var input string
	var resizes [][2]uint
	for time.Now().Before(deadline) {
		input, resizes = fake.snapshot()
		if input == "ls\n" && len(resizes) == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if input != "ls\n" {
		t.Errorf("shell input = %q", input)
	}
	if len(resizes) != 1 || resizes[0] != [2]uint{120, 40} {
		t.Errorf("resizes = %v, want [[120 40]]", resizes)
	}

	conn.Close(websocket.StatusNormalClosure, "bye")
	waitClosed(t, done, "bridgeExec after client close")
	waitClosed(t, fake.closed, "exec session close")
}

func TestBridgeExec_ShellExitClosesSocketNormally(t *testing.T) {
	fake := newFakeExec()
	url, done := bridgeServer(t, fake)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()

	fake.outW.Close() // the shell exited

	_, _, err = conn.Read(ctx)
	var ce websocket.CloseError
	if !errors.As(err, &ce) {
		t.Fatalf("expected a close frame, got %v", err)
	}
	if ce.Code != websocket.StatusNormalClosure || ce.Reason != "session ended" {
		t.Fatalf("close = %d %q, want 1000 \"session ended\"", ce.Code, ce.Reason)
	}
	waitClosed(t, done, "bridgeExec after shell exit")
}

func TestBridgeExec_DroppedClientEndsSession(t *testing.T) {
	fake := newFakeExec()
	url, done := bridgeServer(t, fake)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	conn.CloseNow() // TCP drop, no close handshake

	waitClosed(t, done, "bridgeExec after dropped client")
	waitClosed(t, fake.closed, "exec session close")
}

// liveDocker returns a Docker client or skips the test.
func liveDocker(t *testing.T) *docker.Client {
	t.Helper()
	cli, err := docker.NewClient()
	if err != nil {
		t.Skip("docker client unavailable")
	}
	t.Cleanup(func() { cli.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := cli.Ping(ctx); err != nil {
		t.Skip("docker daemon unreachable")
	}
	return cli
}

// startSleeper runs an alpine container that stays up; managed sets akson.managed=true.
func startSleeper(t *testing.T, cli *docker.Client, managed bool) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	raw := cli.RawClient()
	if _, _, err := raw.ImageInspectWithRaw(ctx, "alpine:latest"); err != nil {
		rc, err := raw.ImagePull(ctx, "alpine:latest", image.PullOptions{})
		if err != nil {
			t.Skipf("cannot pull alpine: %v", err)
		}
		io.Copy(io.Discard, rc) //nolint:errcheck
		rc.Close()
	}
	labels := map[string]string{}
	if managed {
		labels["akson.managed"] = "true"
	}
	name := fmt.Sprintf("akson-exec-test-%d", time.Now().UnixNano())
	created, err := raw.ContainerCreate(ctx, &container.Config{
		Image:  "alpine:latest",
		Cmd:    []string{"sleep", "300"},
		Labels: labels,
	}, nil, nil, nil, name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer ccancel()
		_ = cli.RemoveContainer(cctx, created.ID, true)
	})
	if err := raw.ContainerStart(ctx, created.ID, container.StartOptions{}); err != nil {
		t.Fatal(err)
	}
	return created.ID
}

func TestExecWS_Live(t *testing.T) {
	cli := liveDocker(t)
	managedID := startSleeper(t, cli, true)
	unmanagedID := startSleeper(t, cli, false)

	server := NewServer(nil, cli, nil)
	srv := httptest.NewUnstartedServer(server.NewRouter())
	// Same as production (15s) but short, to prove the deadline is cleared after upgrade.
	srv.Config.ReadTimeout = 500 * time.Millisecond
	srv.Start()
	defer srv.Close()
	base := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/containers/"

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	t.Run("unmanaged container is refused", func(t *testing.T) {
		_, resp, err := websocket.Dial(ctx, base+unmanagedID+"/exec/ws", nil)
		if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403, got resp=%v err=%v", resp, err)
		}
	})

	t.Run("shell round trip outlives read timeout and cleans up", func(t *testing.T) {
		conn, _, err := websocket.Dial(ctx, base+managedID+"/exec/ws?cols=100&rows=30", nil)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.CloseNow()

		time.Sleep(1200 * time.Millisecond) // longer than ReadTimeout

		if err := conn.Write(ctx, websocket.MessageBinary, []byte("echo akson-$((40+2)); stty size\n")); err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		for !strings.Contains(out.String(), "akson-42") || !strings.Contains(out.String(), "30 100") {
			_, data, err := conn.Read(ctx)
			if err != nil {
				t.Fatalf("read: %v (output so far %q)", err, out.String())
			}
			out.Write(data)
		}

		// Resize, then check the shell sees it.
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"resize","cols":132,"rows":43}`))
		time.Sleep(200 * time.Millisecond)
		_ = conn.Write(ctx, websocket.MessageBinary, []byte("stty size\n"))
		out.Reset()
		for !strings.Contains(out.String(), "43 132") {
			_, data, err := conn.Read(ctx)
			if err != nil {
				t.Fatalf("read after resize: %v (output %q)", err, out.String())
			}
			out.Write(data)
		}

		// Typing exit ends the session with a normal close.
		_ = conn.Write(ctx, websocket.MessageBinary, []byte("exit\n"))
		for {
			_, _, err := conn.Read(ctx)
			if err != nil {
				if websocket.CloseStatus(err) != websocket.StatusNormalClosure {
					t.Fatalf("expected normal close after exit, got %v", err)
				}
				break
			}
		}
	})

	t.Run("closing the socket stops the shell and its children", func(t *testing.T) {
		conn, _, err := websocket.Dial(ctx, base+managedID+"/exec/ws", nil)
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.Write(ctx, websocket.MessageBinary, []byte("sleep 777 &\necho ready\n"))
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(data), "ready") {
				break
			}
		}
		conn.CloseNow()

		waitNoShells(t, ctx, cli, managedID)
	})
	// Must run last: after CloseExecSessions the server refuses new sessions.
	t.Run("shutdown closes open sessions and kills their shells", func(t *testing.T) {
		conn, _, err := websocket.Dial(ctx, base+managedID+"/exec/ws", nil)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.CloseNow()
		_ = conn.Write(ctx, websocket.MessageBinary, []byte("sleep 777 &\necho ready\n"))
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(data), "ready") {
				break
			}
		}

		sctx, scancel := context.WithTimeout(ctx, 15*time.Second)
		server.CloseExecSessions(sctx)
		scancel()

		for {
			_, _, err := conn.Read(ctx)
			if err != nil {
				if websocket.CloseStatus(err) != websocket.StatusGoingAway {
					t.Fatalf("expected going-away close on shutdown, got %v", err)
				}
				break
			}
		}
		waitNoShells(t, ctx, cli, managedID)

		_, resp, err := websocket.Dial(ctx, base+managedID+"/exec/ws", nil)
		if err == nil || resp == nil || resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("expected 503 after shutdown, got resp=%v err=%v", resp, err)
		}
	})
}

// waitNoShells fails unless every exec process and its "sleep 777" child are gone.
func waitNoShells(t *testing.T, ctx context.Context, cli *docker.Client, containerID string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		in, err := cli.RawClient().ContainerInspect(ctx, containerID)
		if err != nil {
			t.Fatal(err)
		}
		running := 0
		for _, id := range in.ExecIDs {
			if ok, _ := cli.ExecRunning(ctx, id); ok {
				running++
			}
		}
		top, err := cli.RawClient().ContainerTop(ctx, containerID, nil)
		if err != nil {
			t.Fatal(err)
		}
		orphans := 0
		for _, p := range top.Processes {
			if strings.Contains(strings.Join(p, " "), "sleep 777") {
				orphans++
			}
		}
		if running == 0 && orphans == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d exec process(es), %d child process(es) still running", running, orphans)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
