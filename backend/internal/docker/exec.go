package docker

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/client"
)

// ErrNoShell means the container has neither /bin/sh nor /bin/bash.
var ErrNoShell = errors.New("no shell found in container (/bin/sh or /bin/bash)")

// ExecSession is an interactive TTY shell running inside a container.
// Read returns the terminal output, Write sends keystrokes. Close ends the session.
//
// Docker does not stop an exec process when its attach connection closes, so an
// abandoned shell would keep running in the container. Every session therefore gets a
// unique AKSON_EXEC marker in its environment (inherited by its children), and Close
// kills the processes that carry it.
type ExecSession struct {
	ID string

	cli         *client.Client
	containerID string
	shell       string
	marker      string
	conn        types.HijackedResponse
	closeOnce   sync.Once
}

const execMarkerEnv = "AKSON_EXEC"

func newMarker() (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// pickShell returns /bin/sh, or /bin/bash when sh is missing.
func (c *Client) pickShell(ctx context.Context, containerID string) (string, error) {
	for _, sh := range []string{"/bin/sh", "/bin/bash"} {
		if _, err := c.cli.ContainerStatPath(ctx, containerID, sh); err == nil {
			return sh, nil
		}
	}
	return "", ErrNoShell
}

// StartShell opens an interactive shell in a running container with the given
// terminal size. The caller must Close the session.
func (c *Client) StartShell(ctx context.Context, containerID string, cols, rows uint) (*ExecSession, error) {
	shell, err := c.pickShell(ctx, containerID)
	if err != nil {
		return nil, err
	}

	marker, err := newMarker()
	if err != nil {
		return nil, err
	}

	opts := container.ExecOptions{
		Cmd:          []string{shell},
		Tty:          true,
		AttachStdin:  true,
		AttachStdout: true,
		AttachStderr: true,
		Env:          []string{"TERM=xterm-256color", execMarkerEnv + "=" + marker},
	}
	if cols > 0 && rows > 0 {
		opts.ConsoleSize = &[2]uint{rows, cols}
	}
	created, err := c.cli.ContainerExecCreate(ctx, containerID, opts)
	if err != nil {
		return nil, fmt.Errorf("failed to create exec in container %s: %w", containerID, err)
	}

	conn, err := c.cli.ContainerExecAttach(ctx, created.ID, container.ExecAttachOptions{
		Tty:         true,
		ConsoleSize: opts.ConsoleSize,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to attach to exec %s: %w", ShortID(created.ID), err)
	}
	return &ExecSession{
		ID: created.ID, cli: c.cli, containerID: containerID,
		shell: shell, marker: marker, conn: conn,
	}, nil
}

// Read reads terminal output (stdout and stderr are merged by the TTY).
func (s *ExecSession) Read(p []byte) (int, error) { return s.conn.Reader.Read(p) }

// Write sends input to the shell.
func (s *ExecSession) Write(p []byte) (int, error) { return s.conn.Conn.Write(p) }

// Resize changes the TTY size.
func (s *ExecSession) Resize(ctx context.Context, cols, rows uint) error {
	return s.cli.ContainerExecResize(ctx, s.ID, container.ResizeOptions{Width: cols, Height: rows})
}

// Close ends the session and kills the shell (and anything it started) if it is still
// running. Safe to call more than once.
func (s *ExecSession) Close() error {
	var err error
	s.closeOnce.Do(func() {
		s.conn.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err = s.killMarked(ctx)
	})
	return err
}

// killMarkedScript kills every process whose environment holds AKSON_EXEC=$1.
// It uses only tr, grep and kill, which busybox and coreutils images both have.
const killMarkedScript = `for p in /proc/[0-9]*; do
  [ "${p#/proc/}" = "$$" ] && continue
  if tr '\0' '\n' < "$p/environ" 2>/dev/null | grep -qx "` + execMarkerEnv + `=$1"; then
    kill -9 "${p#/proc/}" 2>/dev/null
  fi
done`

func (s *ExecSession) killMarked(ctx context.Context) error {
	// Run even when the shell has already exited: a hangup or EOF can end the shell
	// while processes it started in the background keep running with the marker.
	if _, err := s.cli.ContainerExecInspect(ctx, s.ID); err != nil {
		return nil // the container is gone
	}
	k, err := s.cli.ContainerExecCreate(ctx, s.containerID, container.ExecOptions{
		Cmd:          []string{s.shell, "-c", killMarkedScript, "akson-kill", s.marker},
		AttachStdout: true,
		AttachStderr: true,
	})
	if err != nil {
		return fmt.Errorf("failed to create cleanup exec: %w", err)
	}
	resp, err := s.cli.ContainerExecAttach(ctx, k.ID, container.ExecAttachOptions{})
	if err != nil {
		return fmt.Errorf("failed to run cleanup exec: %w", err)
	}
	defer resp.Close()
	_, _ = io.Copy(io.Discard, resp.Reader) // wait for it to finish
	return nil
}

// ExecRunning reports whether the exec process is still alive (used by tests and cleanup checks).
func (c *Client) ExecRunning(ctx context.Context, execID string) (bool, error) {
	info, err := c.cli.ContainerExecInspect(ctx, execID)
	if err != nil {
		return false, err
	}
	return info.Running, nil
}
