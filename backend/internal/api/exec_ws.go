package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"

	"akson/internal/docker"
)

const (
	// execMaxMessage caps one message from the browser (pasted text, a resize request).
	execMaxMessage = 64 << 10
	// maxTermDim bounds cols/rows so a client cannot ask Docker for an absurd TTY.
	maxTermDim = 1000
)

// execPingInterval is how often the server pings the browser to notice dead connections.
var execPingInterval = 30 * time.Second

// execStream is the part of docker.ExecSession the bridge needs; tests use a fake.
type execStream interface {
	io.ReadWriteCloser
	Resize(ctx context.Context, cols, rows uint) error
}

// execTracker lets shutdown end every terminal session. http.Server.Shutdown does not
// wait for hijacked (WebSocket) connections, so without this the process would exit
// with the shells still running inside the containers.
type execTracker struct {
	ctx    context.Context // cancelled by CloseExecSessions
	stop   context.CancelFunc
	mu     sync.Mutex
	closed bool
	wg     sync.WaitGroup
}

// begin registers a session; false once shutdown has started.
func (t *execTracker) begin() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return false
	}
	t.wg.Add(1)
	return true
}

// CloseExecSessions ends all terminal sessions (killing their shells) and waits for
// them until ctx expires. Call it on shutdown, before http.Server.Shutdown.
func (s *Server) CloseExecSessions(ctx context.Context) {
	s.exec.mu.Lock()
	s.exec.closed = true
	s.exec.mu.Unlock()
	s.exec.stop()

	done := make(chan struct{})
	go func() { s.exec.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// controlMessage is a text frame from the browser. Keystrokes travel as binary frames.
type controlMessage struct {
	Type string `json:"type"`
	Cols uint   `json:"cols"`
	Rows uint   `json:"rows"`
}

// parseTermSize reads a cols/rows pair; ok is false when either is missing or out of range.
func parseTermSize(cols, rows uint) (uint, uint, bool) {
	if cols == 0 || rows == 0 || cols > maxTermDim || rows > maxTermDim {
		return 0, 0, false
	}
	return cols, rows, true
}

func queryUint(r *http.Request, key string) uint {
	n, err := strconv.ParseUint(r.URL.Query().Get(key), 10, 32)
	if err != nil {
		return 0
	}
	return uint(n)
}

// handleExecWS opens an interactive shell in a running, Akson-managed container and
// bridges it to a WebSocket.
//
// OriginGuard lets every GET through, and a WebSocket handshake is a GET that browsers
// send cross-site without CORS. So the origin check is repeated here: without it any
// website could open a shell in the user's containers.
func (s *Server) handleExecWS(w http.ResponseWriter, r *http.Request) {
	if strings.EqualFold(r.Header.Get("Sec-Fetch-Site"), "cross-site") || !originAllowed(r) {
		errorResponse(w, http.StatusForbidden, "Forbidden: cross-origin request")
		return
	}
	if s.docker == nil {
		errorResponse(w, http.StatusServiceUnavailable, "Docker is not available")
		return
	}
	if !s.exec.begin() {
		errorResponse(w, http.StatusServiceUnavailable, "Server is shutting down")
		return
	}
	defer s.exec.wg.Done()

	id := chi.URLParam(r, "id")
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	in, err := s.docker.InspectContainer(ctx, id)
	cancel()
	if err != nil {
		errorResponse(w, http.StatusNotFound, "Container not found: "+err.Error())
		return
	}
	if in.Config == nil || in.Config.Labels["akson.managed"] != "true" {
		errorResponse(w, http.StatusForbidden, "Terminal is only available for containers managed by Akson")
		return
	}
	if in.State == nil || !in.State.Running {
		errorResponse(w, http.StatusConflict, "Container is not running")
		return
	}

	cols, rows, ok := parseTermSize(queryUint(r, "cols"), queryUint(r, "rows"))
	if !ok {
		cols, rows = 80, 24
	}

	// The http.Server ReadTimeout deadline stays on the connection after hijacking;
	// clear it or the terminal drops after 15 seconds.
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})

	// The origin was checked above (including the Vite dev origins), so the library's
	// own same-host check is skipped.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return // Accept already wrote the HTTP error
	}
	conn.SetReadLimit(execMaxMessage)

	shCtx, shCancel := context.WithTimeout(r.Context(), 10*time.Second)
	sess, err := s.docker.StartShell(shCtx, id, cols, rows)
	shCancel()
	if err != nil {
		reason := "failed to start shell"
		if errors.Is(err, docker.ErrNoShell) {
			reason = "no shell in container"
		}
		log.Printf("exec %s: %v", docker.ShortID(id), err)
		conn.Close(websocket.StatusInternalError, reason)
		return
	}

	// End the session on shutdown as well as when the request ends.
	sessCtx, sessCancel := context.WithCancel(r.Context())
	defer sessCancel()
	defer context.AfterFunc(s.exec.ctx, sessCancel)()

	bridgeExec(sessCtx, conn, sess)
}

// bridgeExec copies the shell output to the WebSocket and the WebSocket input to the
// shell until either side ends. It returns only after every goroutine it started has
// returned and both the session and the connection are closed.
func bridgeExec(parent context.Context, conn *websocket.Conn, sess execStream) {
	// ctx only signals "stop". Reads and writes use ioCtx: the websocket library closes
	// the connection itself when a read/write context is cancelled, which would replace
	// the close code chosen below. They are unblocked by closing conn and sess instead.
	ioCtx := context.WithoutCancel(parent)
	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	var (
		once   sync.Once
		code   = websocket.StatusGoingAway
		reason = "connection closed"
	)
	finish := func(c websocket.StatusCode, why string) {
		once.Do(func() { code, reason = c, why })
		cancel()
	}

	var wg sync.WaitGroup
	wg.Add(3)

	// shell -> browser
	go func() {
		defer wg.Done()
		buf := make([]byte, 32<<10)
		for {
			n, err := sess.Read(buf)
			if n > 0 {
				if werr := conn.Write(ioCtx, websocket.MessageBinary, buf[:n]); werr != nil {
					finish(websocket.StatusGoingAway, "write failed")
					return
				}
			}
			if err != nil {
				finish(websocket.StatusNormalClosure, "session ended")
				return
			}
		}
	}()

	// browser -> shell
	go func() {
		defer wg.Done()
		for {
			typ, data, err := conn.Read(ioCtx)
			if err != nil {
				finish(websocket.StatusNormalClosure, "client closed")
				return
			}
			if typ == websocket.MessageBinary {
				if _, err := sess.Write(data); err != nil {
					finish(websocket.StatusNormalClosure, "session ended")
					return
				}
				continue
			}
			var msg controlMessage
			if json.Unmarshal(data, &msg) != nil || msg.Type != "resize" {
				continue // ignore unknown control messages
			}
			if cols, rows, ok := parseTermSize(msg.Cols, msg.Rows); ok {
				rctx, rcancel := context.WithTimeout(ioCtx, 5*time.Second)
				_ = sess.Resize(rctx, cols, rows)
				rcancel()
			}
		}
	}()

	// keepalive: notices a browser that vanished without closing the socket
	go func() {
		defer wg.Done()
		t := time.NewTicker(execPingInterval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				pctx, pcancel := context.WithTimeout(ioCtx, 10*time.Second)
				err := conn.Ping(pctx)
				pcancel()
				if err != nil {
					finish(websocket.StatusGoingAway, "ping timeout")
					return
				}
			}
		}
	}()

	<-ctx.Done()
	// Freeze code/reason first: closing the session below makes sess.Read fail, and that
	// must not turn a shutdown or a dropped client into a "session ended" close.
	once.Do(func() {})
	// Closing the session unblocks sess.Read; closing the conn unblocks conn.Read.
	sess.Close()
	conn.Close(code, reason)
	wg.Wait()
}
