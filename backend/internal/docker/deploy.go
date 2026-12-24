package docker

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/go-connections/nat"
)

// DeployConfig defines all parameters needed to pull, configure, create, and start a container.
type DeployConfig struct {
	Name          string            `json:"name"`
	Image         string            `json:"image"`
	Ports         []PortMapping     `json:"ports"`
	Env           map[string]string `json:"env"`
	Labels        map[string]string `json:"labels"`
	MemoryLimitMB int64             `json:"memory_limit_mb"`
	CPULimit      float64           `json:"cpu_limit"`
	NetworkName   string            `json:"network_name"`
	RestartPolicy string            `json:"restart_policy"`
	// PersistPaths are container folders whose files must outlive the container. Folders
	// saved earlier for the same app stay attached even when they are not listed here.
	PersistPaths []string `json:"persist_paths,omitempty"`
	// CarryUnproven are volumes of a failed deployment that this one still uses: the app has
	// not come up with them yet. DetachVolumes are left out but keep their files (rollback).
	CarryUnproven []string `json:"-"`
	DetachVolumes []string `json:"-"`
	// LocalImage skips pulling: the image was built or kept by Akson and only exists
	// locally. Pulling it could fetch an unrelated image of the same name from a registry.
	LocalImage bool `json:"-"`
}

// DeployResult represents the created container and deployment logs.
type DeployResult struct {
	Container ContainerInfo `json:"container"`
	Logs      []string      `json:"logs"`
}

// DeployContainer pulls the requested image (or uses cached local image), creates the container
// with specified ports, cgroups limits, network and environment variables, and starts it.
func (c *Client) DeployContainer(ctx context.Context, cfg DeployConfig) (*DeployResult, error) {
	if cfg.Image == "" {
		return nil, fmt.Errorf("image is required")
	}
	if cfg.Name == "" {
		return nil, fmt.Errorf("container name is required")
	}

	var deployLogs []string

	// Ensure tag
	imageRef := cfg.Image
	if !strings.Contains(imageRef, ":") {
		imageRef += ":latest"
	}

	// 1. Pull Image (with graceful fallback if image is already present locally)
	if cfg.LocalImage {
		if _, _, err := c.cli.ImageInspectWithRaw(ctx, imageRef); err != nil {
			return nil, fmt.Errorf("local image %s not found: %w", imageRef, err)
		}
		deployLogs = append(deployLogs, fmt.Sprintf("Using local image %s", imageRef))
	} else {
		deployLogs = append(deployLogs, fmt.Sprintf("Pulling image %s...", imageRef))
		pullReader, err := c.cli.ImagePull(ctx, imageRef, image.PullOptions{})
		if err != nil {
			// Check if image exists locally before failing
			if _, _, inspectErr := c.cli.ImageInspectWithRaw(ctx, imageRef); inspectErr == nil {
				deployLogs = append(deployLogs, fmt.Sprintf("Using cached local image %s (pull fallback: %v)", imageRef, err))
			} else {
				return nil, fmt.Errorf("failed to pull image %s: %w", imageRef, err)
			}
		} else {
			defer pullReader.Close()
			_, _ = io.Copy(io.Discard, pullReader)
			deployLogs = append(deployLogs, fmt.Sprintf("Image %s ready", imageRef))
		}
	}

	// 2. Prepare Port Mappings
	exposedPorts := nat.PortSet{}
	portBindings := nat.PortMap{}
	for _, p := range cfg.Ports {
		proto := strings.ToLower(p.Type)
		if proto == "" {
			proto = "tcp"
		}
		cPort := nat.Port(fmt.Sprintf("%d/%s", p.PrivatePort, proto))
		exposedPorts[cPort] = struct{}{}

		// PublicPort 0 means "any free host port": Docker picks one and reports it on inspect.
		hostPort := ""
		if p.PublicPort > 0 {
			hostPort = fmt.Sprintf("%d", p.PublicPort)
		}
		portBindings[cPort] = append(portBindings[cPort], nat.PortBinding{
			HostIP:   p.IP,
			HostPort: hostPort,
		})
	}

	// 3. Prepare Environment Variables
	var envList []string
	for k, v := range cfg.Env {
		envList = append(envList, fmt.Sprintf("%s=%s", k, v))
	}

	// 4. Prepare Labels (standard Akson labels)
	labels := make(map[string]string)
	for k, v := range cfg.Labels {
		labels[k] = v
	}
	labels["akson.managed"] = "true"
	labels["akson.service"] = cfg.Name

	// 5. Container Config
	containerConfig := &container.Config{
		Image:        imageRef,
		Env:          envList,
		ExposedPorts: exposedPorts,
		Labels:       labels,
	}

	// 6. Host Config (cgroups limits, port bindings, restart policy)
	resources := container.Resources{}
	if cfg.MemoryLimitMB > 0 {
		resources.Memory = cfg.MemoryLimitMB * 1024 * 1024
		deployLogs = append(deployLogs, fmt.Sprintf("Memory limit set to %d MB", cfg.MemoryLimitMB))
	}
	if cfg.CPULimit > 0 {
		resources.NanoCPUs = int64(cfg.CPULimit * 1e9)
		deployLogs = append(deployLogs, fmt.Sprintf("CPU limit set to %.2f cores", cfg.CPULimit))
	}

	restartMode := container.RestartPolicyMode(cfg.RestartPolicy)
	if restartMode == "" {
		restartMode = container.RestartPolicyUnlessStopped
	}

	hostConfig := &container.HostConfig{
		PortBindings:  portBindings,
		Resources:     resources,
		RestartPolicy: container.RestartPolicy{Name: restartMode},
	}

	// 7. Network Config
	var netConfig *network.NetworkingConfig
	if cfg.NetworkName != "" {
		netConfig = &network.NetworkingConfig{
			EndpointsConfig: map[string]*network.EndpointSettings{
				cfg.NetworkName: {},
			},
		}
		deployLogs = append(deployLogs, fmt.Sprintf("Assigned to network %s", cfg.NetworkName))
	}

	// 8. Replace an existing container with the same name (redeploy).
	// Only containers Akson created (akson.managed=true) are replaced; anything else is left alone.
	existing, inspectErr := c.cli.ContainerInspect(ctx, cfg.Name)
	replace := inspectErr == nil
	if replace && (existing.Config == nil || existing.Config.Labels["akson.managed"] != "true") {
		return nil, fmt.Errorf("container name %q is already used by a container not managed by Akson", cfg.Name)
	}

	// Saved folders are checked and prepared before the old container is touched, so a bad
	// folder leaves the running app alone.
	detach := slices.Clone(cfg.DetachVolumes)
	if replace {
		detach = append(detach, volumesInLabel(existing.Config.Labels, labelDetached)...)
	}
	pm, err := c.prepareMounts(ctx, cfg.Name, imageRef, cfg.PersistPaths, detach)
	if err != nil {
		return nil, err
	}
	hostConfig.Mounts = pm.mounts
	for _, m := range pm.mounts {
		deployLogs = append(deployLogs, fmt.Sprintf("Saved folder %s attached (volume %s)", m.Target, m.Source))
	}
	for _, v := range pm.detached {
		deployLogs = append(deployLogs, fmt.Sprintf("Saved folder volume %s is not attached; its files are kept", v))
	}
	labels[labelUnproven] = strings.Join(append(slices.Clone(cfg.CarryUnproven), pm.attached...), ",")
	labels[labelDetached] = strings.Join(pm.detached, ",")

	// From here on the old container is replaced. Finish even if the client goes away:
	// stopping halfway would leave the app down.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()

	started := false
	defer func() {
		if !started {
			c.removeNewVolumes(pm.created)
		}
	}()

	if replace {
		if hasSavedFolders(existing) {
			// Let the app finish writing: a killed database can leave its saved files broken.
			if err := c.StopContainer(ctx, existing.ID, nil); err != nil {
				if existing.State != nil && existing.State.Running {
					_ = c.StartContainer(ctx, existing.ID)
				}
				return nil, err
			}
		}
		deployLogs = append(deployLogs, fmt.Sprintf("Removing previous container %s (%s) for redeploy...", cfg.Name, shortID(existing.ID)))
		if err := c.cli.ContainerRemove(ctx, existing.ID, container.RemoveOptions{Force: true}); err != nil {
			return nil, fmt.Errorf("failed to remove previous container %s: %w", cfg.Name, err)
		}
	}

	// 9. Create Container
	deployLogs = append(deployLogs, fmt.Sprintf("Creating container %s...", cfg.Name))
	createResp, err := c.cli.ContainerCreate(ctx, containerConfig, hostConfig, netConfig, nil, cfg.Name)
	if err != nil {
		return nil, fmt.Errorf("failed to create container %s: %w", cfg.Name, err)
	}
	deployLogs = append(deployLogs, fmt.Sprintf("Container created with ID %s", shortID(createResp.ID)))

	// 10. Start Container
	deployLogs = append(deployLogs, fmt.Sprintf("Starting container %s...", cfg.Name))
	if err := c.cli.ContainerStart(ctx, createResp.ID, container.StartOptions{}); err != nil {
		// Remove the created-but-never-started container so a retry with the same name works.
		// Use a fresh context: the request context may already be cancelled.
		rmCtx, cancel := cleanupContext()
		defer cancel()
		if rmErr := c.cli.ContainerRemove(rmCtx, createResp.ID, container.RemoveOptions{Force: true}); rmErr != nil {
			return nil, fmt.Errorf("failed to start container %s: %w (cleanup also failed: %v)", cfg.Name, err, rmErr)
		}
		return nil, fmt.Errorf("failed to start container %s: %w", cfg.Name, err)
	}
	started = true
	deployLogs = append(deployLogs, fmt.Sprintf("Container %s is running", cfg.Name))

	// 11. Inspect final container state
	inspect, err := c.InspectContainer(ctx, createResp.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to inspect deployed container: %w", err)
	}

	// Build standardized ContainerInfo
	cPorts := make([]PortMapping, 0)
	if inspect.NetworkSettings != nil {
		for port, bindings := range inspect.NetworkSettings.Ports {
			for _, b := range bindings {
				hPort, _ := strconv.Atoi(b.HostPort)
				cPorts = append(cPorts, PortMapping{
					IP:          b.HostIP,
					PrivatePort: uint16(port.Int()),
					PublicPort:  uint16(hPort),
					Type:        port.Proto(),
				})
			}
		}
	}

	var createdUnix int64
	if t, err := time.Parse(time.RFC3339Nano, inspect.Created); err == nil {
		createdUnix = t.Unix()
	} else if t, err := time.Parse(time.RFC3339, inspect.Created); err == nil {
		createdUnix = t.Unix()
	}

	statusStr := inspect.State.Status
	if inspect.State.Running {
		statusStr = fmt.Sprintf("Up (started at %s)", inspect.State.StartedAt)
	}

	result := &DeployResult{
		Container: ContainerInfo{
			ID:      inspect.ID,
			Name:    cfg.Name,
			Image:   imageRef,
			State:   inspect.State.Status,
			Status:  statusStr,
			Created: createdUnix,
			Ports:   cPorts,
			Labels:  inspect.Config.Labels,
		},
		Logs: deployLogs,
	}

	return result, nil
}

// cleanupContext is for undoing a failed deploy: the request context may already be cancelled.
func cleanupContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 15*time.Second)
}
