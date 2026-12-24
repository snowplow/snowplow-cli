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
	"log/slog"
	"os/exec"

	"github.com/google/uuid"
)

type Options struct {
	Image string
	Port  int
}

func Run(ctx context.Context, opts Options) error {
	if opts.Port < 1 || opts.Port > 65535 {
		return fmt.Errorf("port must be between 1 and 65535, got %d", opts.Port)
	}
	_, err := exec.LookPath("docker")
	if err != nil {
		return fmt.Errorf("docker is needed to run Snowplow Micro: %w", err)
	}

	micro := container{image: opts.Image, port: opts.Port, owner: uuid.NewString()}
	err = micro.ensureImage(ctx)
	if err != nil {
		return unlessStopped(ctx, err)
	}
	defer func() {
		err := micro.remove(ctx)
		if err != nil {
			slog.Warn("could not remove the Micro container", "error", err)
		}
	}()

	err = micro.start(ctx)
	if err != nil {
		return unlessStopped(ctx, err)
	}
	return unlessStopped(ctx, supervise(ctx, micro))
}

func unlessStopped(ctx context.Context, err error) error {
	select {
	case <-ctx.Done():
		return nil
	default:
		return err
	}
}

func supervise(ctx context.Context, micro container) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	logs := &logForwarder{emit: func(level slog.Level, message string) { slog.Log(ctx, level, message) }}
	events := &lineWriter{line: func(line string) {
		report, ok := describeEvent(line)
		if ok {
			slog.Log(ctx, report.level, report.message, report.attrs...)
		}
	}}
	exited := make(chan error, 1)
	go func() { exited <- micro.follow(ctx, events, &lineWriter{line: logs.line}) }()

	ready := make(chan error, 1)
	go func() { ready <- waitHealthy(ctx, fmt.Sprintf("http://127.0.0.1:%d/health", micro.port)) }()

	for {
		select {
		case err := <-exited:
			if errors.Is(err, errMicroStopped) {
				logs.replayQuiet()
			}
			return err
		case err := <-ready:
			ready = nil
			if err == nil {
				address := fmt.Sprintf("http://localhost:%d", micro.port)
				slog.Info("Micro is ready", "collector", address, "ui", address+"/micro/ui")
			}
		}
	}
}
