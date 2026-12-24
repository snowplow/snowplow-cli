/*
Copyright (c) 2013-present Snowplow Analytics Ltd.
All rights reserved.
This software is made available by Snowplow Analytics, Ltd.,
under the terms of the Snowplow Limited Use License Agreement, Version 1.0
located at https://docs.snowplow.io/limited-use-license-1.0
BY INSTALLING, DOWNLOADING, ACCESSING, USING OR DISTRIBUTING ANY PORTION
OF THE SOFTWARE, YOU AGREE TO THE TERMS OF SUCH LICENSE AGREEMENT.
*/

package micro

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os/exec"
	"strings"
	"time"
)

const (
	microVersion   = "4.7.1"
	DefaultImage   = "snowplow/snowplow-micro:" + microVersion
	containerPort  = 9090
	ownerLabel     = "snowplow-cli.owner"
	cleanupTimeout = 20 * time.Second
)

var errMicroStopped = errors.New("micro stopped unexpectedly")

var withoutProxy = &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 2 * time.Second}

type container struct {
	image string
	port  int
	owner string
}

func (c container) name() string {
	return fmt.Sprintf("snowplow-cli-micro-%d", c.port)
}

func (c container) createArgs() []string {
	return []string{
		"create", "--rm",
		"--name", c.name(),
		"--label", ownerLabel + "=" + c.owner,
		"--publish", fmt.Sprintf("127.0.0.1:%d:%d", c.port, containerPort),
		c.image,
		"--output-json",
	}
}

func (c container) start(ctx context.Context) error {
	_, err := docker(ctx, c.createArgs()...)
	if err != nil {
		return err
	}

	_, err = docker(ctx, "start", c.name())
	return err
}

func (c container) follow(ctx context.Context, stdout io.Writer, stderr io.Writer) error {
	cmd := exec.CommandContext(ctx, "docker", "logs", "--follow", c.name())
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("docker logs: %w", err)
	}
	return errMicroStopped
}

func (c container) remove(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()

	id, err := docker(ctx, "ps", "--all", "--quiet", "--filter", "label="+ownerLabel+"="+c.owner)
	if err != nil || id == "" {
		return err
	}
	out, err := docker(ctx, "rm", "--force", id)
	if err != nil && !isAlreadyGone(out) {
		return err
	}
	return nil
}

func isAlreadyGone(dockerOutput string) bool {
	return strings.Contains(dockerOutput, "No such container") || strings.Contains(dockerOutput, "is already in progress")
}

func (c container) ensureImage(ctx context.Context) error {
	_, err := docker(ctx, "image", "inspect", c.image)
	if err == nil {
		return nil
	}

	slog.Info("pulling the Micro image, the first run can take a few minutes", "image", c.image)
	_, err = docker(ctx, "pull", c.image)
	return err
}

func docker(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", args...)
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		return text, fmt.Errorf("docker %s: %w: %s", args[0], err, text)
	}
	return text, nil
}

func waitHealthy(ctx context.Context, address string) error {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()

	for {
		if healthy(ctx, address) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func healthy(ctx context.Context, address string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return false
	}
	resp, err := withoutProxy.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}
