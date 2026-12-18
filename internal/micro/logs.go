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
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"regexp"
	"strings"
)

const (
	eventLogger     = "EventLog"
	failedEventMark = "BAD "
	quietLinesKept  = 10
)

var logLinePattern = regexp.MustCompile(`^\[(TRACE|DEBUG|INFO|WARN|ERROR)\] (\S+) - (.*)$`)

type lineWriter struct {
	buffer []byte
	line   func(string)
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.buffer = append(w.buffer, p...)
	for {
		end := bytes.IndexByte(w.buffer, '\n')
		if end < 0 {
			return len(p), nil
		}
		w.line(strings.TrimRight(string(w.buffer[:end]), "\r"))
		w.buffer = w.buffer[end+1:]
	}
}

type logForwarder struct {
	emit    func(level slog.Level, message string)
	pending []string
	quiet   []string
}

func (f *logForwarder) line(line string) {
	match := logLinePattern.FindStringSubmatch(line)

	if len(f.pending) > 0 {
		if match == nil {
			f.pending = append(f.pending, line)
			f.emitFailedEvent(false)
			return
		}
		f.emitFailedEvent(true)
	}

	if match == nil {
		f.emitQuietly(line)
		return
	}
	level, logger, message := match[1], match[2], match[3]

	switch {
	case logger == eventLogger && strings.HasPrefix(message, failedEventMark):
		f.pending = []string{strings.TrimPrefix(message, failedEventMark)}
		f.emitFailedEvent(false)
	case logger == eventLogger:
		f.emitQuietly(message)
	case level == "ERROR":
		f.emit(slog.LevelError, message)
	case level == "WARN":
		f.emit(slog.LevelWarn, message)
	default:
		f.emitQuietly(message)
	}
}

func (f *logForwarder) emitQuietly(message string) {
	f.quiet = append(f.quiet, message)
	if len(f.quiet) > quietLinesKept {
		f.quiet = f.quiet[1:]
	}
	f.emit(slog.LevelDebug, message)
}

func (f *logForwarder) replayQuiet() {
	for _, message := range f.quiet {
		f.emit(slog.LevelWarn, "Micro output: "+message)
	}
}

func (f *logForwarder) emitFailedEvent(force bool) {
	report := strings.Join(f.pending, "\n")
	compact, complete := compactReport(report)
	if !complete && !force {
		return
	}
	if !complete {
		compact = report
	}
	f.pending = nil
	f.emit(slog.LevelWarn, "event failed validation: "+compact)
}

func compactReport(report string) (string, bool) {
	if !strings.HasPrefix(report, "{") {
		return report, true
	}

	decoder := json.NewDecoder(strings.NewReader(report))
	var parts []string
	for {
		var value json.RawMessage
		err := decoder.Decode(&value)
		if errors.Is(err, io.EOF) {
			return strings.Join(parts, " "), true
		}
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return "", false
		}
		if err != nil {
			return report, true
		}
		compacted := new(bytes.Buffer)
		err = json.Compact(compacted, value)
		if err != nil {
			return report, true
		}
		parts = append(parts, compacted.String())
	}
}
