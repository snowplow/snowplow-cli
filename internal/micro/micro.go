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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/snowplow/snowplow-cli/internal/console"
)

const (
	ConsoleTimeout = 30 * time.Second
	pollInterval   = 250 * time.Millisecond
)

var consoleLoadTimeout = ConsoleTimeout

type Options struct {
	Image          string
	Port           int
	DataStructures []string
	DataProducts   []string
	Console        *console.ApiClient
	Dump           string
}

type sources struct {
	schemas    *watched[schema]
	eventSpecs *watched[[]eventSpec]
	published  []publishedSpec
}

type changes struct {
	updated    []schemaKey
	removed    []schemaKey
	eventSpecs *int
	problems   []error
}

func (s sources) refresh(f *feed) (changes, error) {
	result := changes{}

	changed, problems := s.schemas.poll()
	result.problems = append(result.problems, problems...)
	if changed {
		next, duplicates := buildCatalog(s.schemas)
		result.problems = append(result.problems, duplicates...)
		result.updated, result.removed = next.changesSince(*f.schemas.Load())
		f.schemas.Store(&next)
	}

	changed, problems = s.eventSpecs.poll()
	result.problems = append(result.problems, problems...)
	if changed {
		specs, duplicates := collectEventSpecs(s.eventSpecs)
		result.problems = append(result.problems, duplicates...)
		count, err := s.publishEventSpecs(f, specs)
		if err != nil {
			return result, err
		}
		result.eventSpecs = count
	}

	return result, nil
}

func (s sources) publishEventSpecs(f *feed, specs []eventSpec) (*int, error) {
	body, err := json.Marshal(eventSpecsAsset{EventSpecs: mergeEventSpecs(specs, s.published)})
	if err != nil {
		return nil, err
	}
	if bytes.Equal(body, f.eventSpecs.Load().body) {
		return nil, nil
	}
	f.eventSpecs.Store(newAsset(body))
	return new(len(specs)), nil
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
	if c.eventSpecs != nil {
		slog.Info("event specifications updated", "count", *c.eventSpecs)
	}
}

func loadPublishedEventSpecs(ctx context.Context, client *console.ApiClient) []publishedSpec {
	ctx, cancel := context.WithTimeout(ctx, consoleLoadTimeout)
	defer cancel()
	published, err := publishedEventSpecs(ctx, client)
	if err != nil {
		slog.Warn("could not load event specifications from Console, only the ones on disk are used", "error", err)
		return nil
	}
	slog.Info("using event specifications from Console for versions that are not on disk", "versions", len(published))
	return published
}

func loadSources(ctx context.Context, opts Options, f *feed) (sources, error) {
	src := sources{
		schemas:    newWatched(opts.DataStructures, parseDataStructure),
		eventSpecs: newWatched(opts.DataProducts, parseDataProduct),
	}
	if opts.Console != nil {
		f.published = loadPublished(ctx, opts.Console)
		src.published = loadPublishedEventSpecs(ctx, opts.Console)
	}

	initial, err := src.refresh(f)
	if err != nil {
		return src, err
	}
	specs, _ := collectEventSpecs(src.eventSpecs)
	_, err = src.publishEventSpecs(f, specs)
	if err != nil {
		return src, err
	}
	logProblems(initial.problems)
	slog.Info("watching data structures", "paths", opts.DataStructures, "count", len(*f.schemas.Load()))
	slog.Info("watching tracking plans", "paths", opts.DataProducts, "event_specifications", len(specs))
	return src, nil
}

func loadPublished(ctx context.Context, client *console.ApiClient) catalog {
	ctx, cancel := context.WithTimeout(ctx, consoleLoadTimeout)
	defer cancel()
	published, err := publishedCatalog(ctx, client)
	if err != nil {
		slog.Warn("could not load data structures from Console, schemas that are not on disk come from Iglu Central only", "error", err)
		return nil
	}
	slog.Info("using data structures from Console for schemas that are not on disk", "versions", len(published))
	return published
}

func checkPort(port int) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("port must be between 1 and 65535, got %d", port)
	}
	return nil
}

func checkWritable(path string) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE, 0644)
	if err != nil {
		return err
	}
	return file.Close()
}

func checkCanStart(opts Options) error {
	err := checkPort(opts.Port)
	if err != nil {
		return err
	}
	if opts.Dump != "" {
		err = checkWritable(opts.Dump)
		if err != nil {
			return err
		}
	}
	_, err = exec.LookPath("docker")
	if err != nil {
		return fmt.Errorf("docker is needed to run Snowplow Micro: %w", err)
	}
	return nil
}

func Run(ctx context.Context, opts Options) error {
	err := checkCanStart(opts)
	if err != nil {
		return err
	}

	f := newFeed(newIgluCentral(igluCentralURL))
	src, err := loadSources(ctx, opts, f)
	if err != nil {
		return err
	}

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
	keepEvents := false
	defer func() {
		if keepEvents {
			return
		}
		err := micro.remove(ctx)
		if err != nil {
			slog.Warn("could not remove the Micro container", "error", err)
		}
	}()

	err = micro.start(ctx, config)
	if err != nil {
		return unlessStopped(ctx, err)
	}
	started, err := supervise(ctx, micro, src, f, server)
	keepEvents, err = saveEvents(ctx, opts, started, unlessStopped(ctx, err))
	return err
}

func saveEvents(ctx context.Context, opts Options, started bool, stopErr error) (bool, error) {
	if opts.Dump == "" {
		return false, stopErr
	}
	if !started {
		slog.Warn("stopped before Micro was ready, no events were written", "file", opts.Dump)
		return false, stopErr
	}

	err := Dump(context.WithoutCancel(ctx), DumpOptions{Port: opts.Port, Output: opts.Dump}, io.Discard)
	if err == nil || errors.Is(stopErr, errMicroStopped) {
		return false, stopErr
	}
	return true, errors.Join(stopErr, fmt.Errorf("could not write the events, Micro keeps running with them until the next start on this port, retry with 'snowplow-cli events sandbox dump --port %d --output FILE': %w", opts.Port, err))
}

func unlessStopped(ctx context.Context, err error) error {
	select {
	case <-ctx.Done():
		return nil
	default:
		return err
	}
}

func supervise(ctx context.Context, micro container, src sources, f *feed, server feedServer) (bool, error) {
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

	started := false
	for {
		select {
		case err := <-exited:
			if errors.Is(err, errMicroStopped) {
				logs.replayQuiet()
			}
			return started, describeExit(err, f.reached.Load(), server.url)
		case err := <-server.failed:
			return started, err
		case err := <-ready:
			ready = nil
			if err == nil {
				started = true
				address := fmt.Sprintf("http://localhost:%d", micro.port)
				slog.Info("Micro is ready", "collector", address, "ui", address+"/micro/ui")
			}
		case <-ticker.C:
			changed, err := src.refresh(f)
			if err != nil {
				return started, err
			}
			logChanges(changed)
		}
	}
}

func describeExit(err error, reached bool, feedURL string) error {
	if reached || errors.Is(err, context.Canceled) {
		return err
	}
	return fmt.Errorf("%w (Micro did not reach this CLI at %s before it stopped)", err, feedURL)
}
