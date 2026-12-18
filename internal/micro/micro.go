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
	"strings"
	"time"
)

const pollInterval = 250 * time.Millisecond

type Options struct {
	Image          string
	Port           int
	DataStructures []string
}

type sources struct {
	schemas *watched[schema]
}

type changes struct {
	updated  []schemaKey
	removed  []schemaKey
	problems []error
}

func (s sources) refresh(f *feed) changes {
	result := changes{}

	changed, problems := s.schemas.poll()
	result.problems = append(result.problems, problems...)
	if changed {
		next, duplicates := buildCatalog(s.schemas)
		result.problems = append(result.problems, duplicates...)
		result.updated, result.removed = next.changesSince(*f.schemas.Load())
		f.schemas.Store(&next)
	}

	return result
}

func logProblems(problems []error) {
	for _, problem := range problems {
		slog.Warn("could not use a file or folder, Micro keeps what it had", "error", strings.ReplaceAll(problem.Error(), "\n", "; "))
	}
}

func logChanges(c changes) {
	logProblems(c.problems)
	for _, key := range c.updated {
		slog.Info("data structure updated", "schema", key.uri())
	}
	for _, key := range c.removed {
		slog.Info("data structure removed", "schema", key.uri())
	}
}

func loadSources(opts Options, f *feed) sources {
	src := sources{schemas: newWatched(opts.DataStructures, parseDataStructure)}
	initial := src.refresh(f)
	logProblems(initial.problems)
	slog.Info("watching data structures", "paths", opts.DataStructures, "count", len(*f.schemas.Load()))
	return src
}

func Run(ctx context.Context, opts Options) error {
	if opts.Port < 1 || opts.Port > 65535 {
		return fmt.Errorf("port must be between 1 and 65535, got %d", opts.Port)
	}
	_, err := exec.LookPath("docker")
	if err != nil {
		return fmt.Errorf("docker is needed to run Snowplow Micro: %w", err)
	}

	f := newFeed(newIgluCentral(igluCentralURL))
	src := loadSources(opts, f)

	server, err := serveFeed(ctx, f)
	if err != nil {
		return err
	}
	defer func() { _ = server.close() }()

	config, err := configArchive(server.url)
	if err != nil {
		return err
	}

	micro := container{
		image: opts.Image,
		port:  opts.Port,
		owner: owner{feedHost: server.host, feedPort: server.port, session: f.session},
	}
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

	err = micro.start(ctx, config)
	if err != nil {
		return unlessStopped(ctx, err)
	}
	return unlessStopped(ctx, supervise(ctx, micro, src, f, server))
}

func unlessStopped(ctx context.Context, err error) error {
	select {
	case <-ctx.Done():
		return nil
	default:
		return err
	}
}

func supervise(ctx context.Context, micro container, src sources, f *feed, server feedServer) error {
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

	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		select {
		case err := <-exited:
			if errors.Is(err, errMicroStopped) {
				logs.replayQuiet()
			}
			return err
		case err := <-server.failed:
			return err
		case err := <-ready:
			ready = nil
			if err == nil {
				address := fmt.Sprintf("http://localhost:%d", micro.port)
				slog.Info("Micro is ready", "collector", address, "ui", address+"/micro/ui")
			}
		case <-ticker.C:
			logChanges(src.refresh(f))
		}
	}
}
