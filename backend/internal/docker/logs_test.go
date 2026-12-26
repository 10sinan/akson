package docker

import (
	"testing"
	"time"

	"github.com/docker/docker/api/types/container"
)

func TestParseLogLine(t *testing.T) {
	// 1. With RFC3339Nano timestamp
	raw := "2026-10-16T18:30:00.123456789Z [INFO] Server listening on :8080"
	entry := parseLogLine(raw, "stdout")

	expectedTime, _ := time.Parse(time.RFC3339Nano, "2026-10-16T18:30:00.123456789Z")
	if !entry.Timestamp.Equal(expectedTime) {
		t.Errorf("Expected timestamp %v, got: %v", expectedTime, entry.Timestamp)
	}
	if entry.Message != "[INFO] Server listening on :8080" {
		t.Errorf("Unexpected message: %s", entry.Message)
	}
	if entry.Stream != "stdout" {
		t.Errorf("Unexpected stream: %s", entry.Stream)
	}

	// 2. Without timestamp prefix
	plain := "Just a raw log line"
	entry2 := parseLogLine(plain, "stderr")
	if entry2.Message != "Just a raw log line" {
		t.Errorf("Unexpected plain message: %s", entry2.Message)
	}
	if entry2.Stream != "stderr" {
		t.Errorf("Unexpected stream: %s", entry2.Stream)
	}
}

func TestLiveContainerLogs(t *testing.T) {
	c, ctx := liveClient(t)
	app := "akson-test-logs"
	cleanApp(t, c, app)

	// Its own container: other packages' tests remove theirs while this one runs.
	created, err := c.cli.ContainerCreate(ctx, &container.Config{
		Image:      liveImage,
		Entrypoint: []string{"sh", "-c", "echo bir; echo iki; echo uc"},
	}, nil, nil, nil, app)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	exited, waitErr := c.cli.ContainerWait(ctx, created.ID, container.WaitConditionNextExit)
	if err := c.cli.ContainerStart(ctx, created.ID, container.StartOptions{}); err != nil {
		t.Fatalf("start: %v", err)
	}
	select {
	case <-exited:
	case err := <-waitErr:
		t.Fatalf("wait: %v", err)
	}

	entries, err := c.GetContainerLogs(ctx, created.ID, "2")
	if err != nil {
		t.Fatalf("GetContainerLogs: %v", err)
	}
	if len(entries) != 2 || entries[0].Message != "iki" || entries[1].Message != "uc" {
		t.Fatalf("got %+v, want the last two lines: iki, uc", entries)
	}
	for _, e := range entries {
		if e.Stream != "stdout" {
			t.Errorf("line %q came from %q, want stdout", e.Message, e.Stream)
		}
	}
}
