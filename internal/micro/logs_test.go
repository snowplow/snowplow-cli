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
	"log/slog"
	"testing"

	"github.com/google/go-cmp/cmp"
)

type emitted struct {
	Level   slog.Level
	Message string
}

func forward(lines ...string) []emitted {
	var got []emitted
	f := &logForwarder{emit: func(level slog.Level, message string) {
		got = append(got, emitted{Level: level, Message: message})
	}}
	for _, line := range lines {
		f.line(line)
	}
	return got
}

func TestLineWriter_SplitsChunksIntoLines(t *testing.T) {
	var got []string
	w := &lineWriter{line: func(line string) { got = append(got, line) }}

	for _, chunk := range []string{"first li", "ne\nsecond\r\n\nthi", "rd\nunfinished"} {
		n, err := w.Write([]byte(chunk))
		if err != nil || n != len(chunk) {
			t.Fatalf("n=%d err=%v", n, err)
		}
	}

	if diff := cmp.Diff([]string{"first line", "second", "", "third"}, got); diff != "" {
		t.Fatal(diff)
	}
}

func TestLogForwarder_MapsMicroLogLevels(t *testing.T) {
	got := forward(
		"[INFO] com.snowplowanalytics.snowplow.micro.Run - No enrichments enabled",
		"[WARN] com.snowplowanalytics.snowplow.micro.blob.AssetRefresher - Failed to download an asset",
		"[ERROR] com.snowplowanalytics.snowplow.micro.Run - Exiting",
		"\tat main$ @ com.monovore.decline.effect.CommandIOApp.main(CommandIOApp.scala:12)",
		"[INFO] EventLog - GOOD id:1 app_id:web type:unstruct (iglu:com.acme/click/jsonschema/1-0-0)",
		"[DEBUG] some.Logger - details",
	)

	want := []emitted{
		{slog.LevelDebug, "No enrichments enabled"},
		{slog.LevelWarn, "Failed to download an asset"},
		{slog.LevelError, "Exiting"},
		{slog.LevelDebug, "\tat main$ @ com.monovore.decline.effect.CommandIOApp.main(CommandIOApp.scala:12)"},
		{slog.LevelDebug, "GOOD id:1 app_id:web type:unstruct (iglu:com.acme/click/jsonschema/1-0-0)"},
		{slog.LevelDebug, "details"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatal(diff)
	}
}

func TestLogForwarder_ReportsFailedEventOnOneLine(t *testing.T) {
	got := forward(
		"[WARN] EventLog - BAD {",
		`  "schemaKey" : "iglu:com.acme/click/jsonschema/1-0-0",`,
		`  "error" : {`,
		`    "error" : "ValidationError"`,
		"  }",
		"}",
		"[INFO] EventLog - GOOD id:2",
	)

	want := []emitted{
		{slog.LevelWarn, `event failed validation: {"schemaKey":"iglu:com.acme/click/jsonschema/1-0-0","error":{"error":"ValidationError"}}`},
		{slog.LevelDebug, "GOOD id:2"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatal(diff)
	}
}

func TestLogForwarder_JoinsSeveralFailureReports(t *testing.T) {
	got := forward(
		"[WARN] EventLog - BAD {",
		`  "field" : "a"`,
		"}{",
		`  "field" : "b"`,
		"}",
	)

	want := []emitted{{slog.LevelWarn, `event failed validation: {"field":"a"} {"field":"b"}`}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatal(diff)
	}
}

func TestLogForwarder_ReportsPlainTextFailureAtOnce(t *testing.T) {
	got := forward("[WARN] EventLog - BAD Error while extracting event(s) from collector payload and validating it/them.")

	want := []emitted{{slog.LevelWarn, "event failed validation: Error while extracting event(s) from collector payload and validating it/them."}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatal(diff)
	}
}

func TestLogForwarder_ReportsBrokenJsonFailureAtOnce(t *testing.T) {
	got := forward("[WARN] EventLog - BAD {not json}", "[INFO] some.Logger - next")

	want := []emitted{
		{slog.LevelWarn, "event failed validation: {not json}"},
		{slog.LevelDebug, "next"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatal(diff)
	}
}

func TestLogForwarder_FlushesUnfinishedFailureOnNextLogLine(t *testing.T) {
	got := forward(
		"[WARN] EventLog - BAD {",
		`  "field" : "a"`,
		"[ERROR] some.Logger - boom",
		"trailing text",
	)

	want := []emitted{
		{slog.LevelWarn, "event failed validation: {\n  \"field\" : \"a\""},
		{slog.LevelError, "boom"},
		{slog.LevelDebug, "trailing text"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatal(diff)
	}
}

func TestLogForwarder_ReplaysLastQuietLines(t *testing.T) {
	var got []emitted
	f := &logForwarder{emit: func(level slog.Level, message string) {
		got = append(got, emitted{Level: level, Message: message})
	}}
	f.line("[INFO] some.Logger - too old to keep")
	f.line("[WARN] some.Logger - shown already")
	for _, line := range []string{"1", "2", "3", "4", "5", "6", "7", "8"} {
		f.line("unknown flag " + line)
	}
	f.line("[INFO] some.Logger - starting")
	f.line("[INFO] EventLog - GOOD id:1")
	got = nil

	f.replayQuiet()

	want := []string{
		"unknown flag 1", "unknown flag 2", "unknown flag 3", "unknown flag 4", "unknown flag 5",
		"unknown flag 6", "unknown flag 7", "unknown flag 8", "starting", "GOOD id:1",
	}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i, message := range want {
		if diff := cmp.Diff(emitted{slog.LevelWarn, "Micro output: " + message}, got[i]); diff != "" {
			t.Fatal(diff)
		}
	}
}
