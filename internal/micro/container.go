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
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"time"
)

const (
	microVersion  = "4.7.1"
	DefaultImage  = "snowplow/snowplow-micro:" + microVersion
	containerPort = 9090
	hostAlias     = "host.docker.internal"
	ownerLabel    = "snowplow-cli.owner"

	cleanupTimeout = 20 * time.Second
)

var errMicroStopped = errors.New("micro stopped unexpectedly")

var withoutProxy = &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 2 * time.Second}

type owner struct {
	feedHost string
	feedPort string
	session  string
}

func (o owner) label() string {
	return o.feedPort + "/" + o.session
}

func (o owner) probeOf(label string) (string, bool) {
	feedPort, session, found := strings.Cut(label, "/")
	if !found {
		return "", false
	}
	return "http://" + net.JoinHostPort(o.feedHost, feedPort) + "/" + url.PathEscape(session) + "/alive", true
}

type container struct {
	image string
	port  int
	owner owner
}

func (c container) name() string {
	return fmt.Sprintf("snowplow-cli-micro-%d", c.port)
}

func (c container) createArgs() []string {
	return []string{
		"create", "--rm",
		"--name", c.name(),
		"--label", ownerLabel + "=" + c.owner.label(),
		"--add-host", hostAlias + ":host-gateway",
		"--publish", fmt.Sprintf("127.0.0.1:%d:%d", c.port, containerPort),
		c.image,
		"--iglu", "/" + igluConfigPath,
		"--config", "/" + microConfigPath,
		"--output-json",
	}
}

func (c container) start(ctx context.Context, config []byte) error {
	found, exists := c.leftover(ctx)
	if exists {
		err := c.clear(ctx, found)
		if err != nil {
			return err
		}
	}

	_, err := docker(ctx, nil, c.createArgs()...)
	if err == nil {
		_, err = docker(ctx, bytes.NewReader(config), "cp", "-", c.name()+":/")
	}
	if err == nil {
		_, err = docker(ctx, nil, "start", c.name())
	}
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

type leftover struct {
	id    string
	label string
}

func parseLeftover(inspected string) leftover {
	id, label, _ := strings.Cut(inspected, " ")
	return leftover{id: id, label: label}
}

func (c container) leftover(ctx context.Context) (leftover, bool) {
	inspected, err := docker(ctx, nil, "container", "inspect", "--format", `{{.Id}} {{index .Config.Labels "`+ownerLabel+`"}}`, c.name())
	if err != nil {
		return leftover{}, false
	}
	return parseLeftover(inspected), true
}

func (c container) clear(ctx context.Context, found leftover) error {
	probe, ours := c.owner.probeOf(found.label)
	if !ours {
		return fmt.Errorf("a container named %s exists and was not started by events sandbox start, remove it or use another port", c.name())
	}

	ctx, cancel := context.WithTimeout(ctx, cleanupTimeout)
	defer cancel()
	if responds(ctx, probe, http.StatusNoContent) {
		return fmt.Errorf("another events sandbox is already running on port %d", c.port)
	}
	slog.Debug("removing the Micro container left by an earlier run", "container", c.name())
	return forceRemove(ctx, found.id)
}

func (c container) remove(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()

	id, err := docker(ctx, nil, "ps", "--all", "--quiet", "--filter", "label="+ownerLabel+"="+c.owner.label())
	if err != nil || id == "" {
		return err
	}
	return forceRemove(ctx, id)
}

func forceRemove(ctx context.Context, target string) error {
	out, err := docker(ctx, nil, "rm", "--force", target)
	if err != nil && !isAlreadyGone(out) {
		return err
	}
	return nil
}

func isAlreadyGone(dockerOutput string) bool {
	return strings.Contains(dockerOutput, "No such container") || strings.Contains(dockerOutput, "is already in progress")
}

func (c container) ensureImage(ctx context.Context) error {
	_, err := docker(ctx, nil, "image", "inspect", c.image)
	if err == nil {
		return nil
	}

	slog.Info("pulling the Micro image, the first run can take a few minutes", "image", c.image)
	_, err = docker(ctx, nil, "pull", c.image)
	return err
}

func docker(ctx context.Context, stdin io.Reader, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stdin = stdin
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
		if responds(ctx, address, http.StatusOK) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func responds(ctx context.Context, address string, status int) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return false
	}
	resp, err := withoutProxy.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == status
}
