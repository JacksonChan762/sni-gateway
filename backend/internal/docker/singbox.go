package docker

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

const SingBoxImage = "ghcr.io/sagernet/sing-box:v1.14.1"

// CreateSingBoxContainer starts a per-exit VPN and SOCKS listener on vpn-net.
func (c *Client) CreateSingBoxContainer(ctx context.Context, name string, config []byte, networkMode ...string) (retErr error) {
	containerName := "singbox-" + name
	mode := VPNNetwork
	if len(networkMode) != 0 {
		mode = networkMode[0]
	}
	if err := c.ensureImage(ctx, SingBoxImage); err != nil {
		return fmt.Errorf("sing-box image: %w", err)
	}
	if err := c.RemoveContainer(ctx, containerName, true); err != nil {
		return err
	}
	resp, err := c.cli.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config:           &container.Config{Image: SingBoxImage, Cmd: []string{"run", "-c", "/tmp/sing-box.json"}},
		HostConfig:       &container.HostConfig{NetworkMode: container.NetworkMode(mode), RestartPolicy: container.RestartPolicy{Name: "unless-stopped"}},
		NetworkingConfig: &network.NetworkingConfig{},
		Name:             containerName,
	})
	if err != nil {
		return err
	}
	defer func() {
		if retErr != nil {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
			defer cancel()
			retErr = errors.Join(retErr, c.RemoveContainer(cleanup, resp.ID, true))
		}
	}()
	var archive bytes.Buffer
	writer := tar.NewWriter(&archive)
	if err := writer.WriteHeader(&tar.Header{Name: "sing-box.json", Mode: 0600, Size: int64(len(config)), ModTime: time.Now()}); err != nil {
		return err
	}
	if _, err := writer.Write(config); err != nil {
		return err
	}
	if err := writer.Close(); err != nil {
		return err
	}
	if _, err := c.cli.CopyToContainer(ctx, resp.ID, client.CopyToContainerOptions{DestinationPath: "/tmp", Content: &archive}); err != nil {
		return fmt.Errorf("install sing-box configuration: %w", err)
	}
	if _, err := c.cli.ContainerStart(ctx, resp.ID, client.ContainerStartOptions{}); err != nil {
		return err
	}
	if err := c.WaitForContainerRunning(ctx, containerName); err != nil {
		failure := c.errorWithContainerLogs(ctx, containerName, err)
		return failure
	}
	return nil
}
