package api

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"akson/internal/db"
	"akson/internal/docker"
	"akson/internal/proxy"
)

// Two deployments of the same app started at the same moment: one must run, the other
// must be refused at once instead of fighting over the same container and image.
func TestConcurrentDeploySameName_SecondIsRefused_Live(t *testing.T) {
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

	database, err := db.New(filepath.Join(t.TempDir(), "akson.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	server := NewServer(database, cli, proxy.NewNetworkManager(cli.RawClient()))

	name := fmt.Sprintf("akson-lock-test-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer ccancel()
		_ = cli.RemoveContainer(cctx, name, true)
		deps, _ := database.ListDeployments(name, 50)
		for _, d := range deps {
			if d.Image != "" {
				_ = cli.RemoveImage(cctx, d.Image)
			}
		}
	})

	var wg sync.WaitGroup
	start := make(chan struct{})
	results := make([]DeployEvent, 2)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, events := postStream(t, server, "/api/v1/deployments/stream", map[string]any{"name": name, "image": "nginx:alpine"})
			results[i] = lastEvent(events)
		}(i)
	}
	close(start)
	wg.Wait()

	ok, refused := 0, 0
	for _, ev := range results {
		switch {
		case ev.Type == "result":
			ok++
		case ev.Type == "error" && strings.Contains(ev.Message, "already in progress"):
			refused++
		}
	}
	if ok != 1 || refused != 1 {
		t.Fatalf("want one deploy to run and one to be refused, got %+v and %+v", results[0], results[1])
	}
}
