/*
Copyright (c) 2013-present Snowplow Analytics Ltd.
All rights reserved.
This software is made available by Snowplow Analytics, Ltd.,
under the terms of the Snowplow Limited Use License Agreement, Version 1.0
located at https://docs.snowplow.io/limited-use-license-1.0
BY INSTALLING, DOWNLOADING, ACCESSING, USING OR DISTRIBUTING ANY PORTION
OF THE SOFTWARE, YOU AGREE TO THE TERMS OF SUCH LICENSE AGREEMENT.
*/

package cmd

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func Test_EventsSandboxDump_PrintsOnlyEventsAndResetsOnlyWhenAsked(t *testing.T) {
	isolateCommandInTest(t, "events", "sandbox", "dump")
	t.Setenv("SNOWPLOW_CONSOLE_RESET", "true")
	reset := false
	micro := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/micro/good":
			_, _ = w.Write([]byte(`[{"event":{"event_id":"e1","collector_tstamp":"2026-12-28T10:00:01Z"}}]`))
		case "/micro/bad":
			_, _ = w.Write([]byte(`[]`))
		case "/micro/reset":
			reset = true
		}
	}))
	defer micro.Close()
	address, err := url.Parse(micro.URL)
	if err != nil {
		t.Fatal(err)
	}

	captured, err := os.Create(filepath.Join(t.TempDir(), "stdout"))
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = captured
	t.Cleanup(func() { os.Stdout = stdout })

	RootCmd.SetArgs([]string{"events", "sandbox", "dump", "--debug", "--port", address.Port()})
	err = RootCmd.Execute()
	if err != nil {
		t.Fatal(err)
	}

	printed, err := os.ReadFile(captured.Name())
	if err != nil {
		t.Fatal(err)
	}
	want := `{"status":"valid","time":"2026-12-28T10:00:01Z","event_id":"e1"}` + "\n"
	if string(printed) != want {
		t.Fatalf("printed %q, want %q", printed, want)
	}
	if reset {
		t.Fatal("Micro was reset without --reset")
	}
}

func Test_EventsSandboxStart_ChoosesTheDumpFile(t *testing.T) {
	cases := map[string]struct {
		flags []string
		want  string
	}{
		"default file":       {[]string{"--dump"}, "open sandbox-events.jsonl"},
		"chosen file":        {[]string{"--dump=my-run.jsonl"}, "open my-run.jsonl"},
		"file after a space": {[]string{"--dump", "my-run.jsonl"}, "use --dump=my-run.jsonl"},
		"other argument":     {[]string{"now"}, `unknown command "now"`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			isolateCommandInTest(t, "events", "sandbox", "start")
			dir := t.TempDir()
			t.Chdir(dir)
			for _, file := range []string{"sandbox-events.jsonl", "my-run.jsonl"} {
				err := os.Mkdir(file, 0755)
				if err != nil {
					t.Fatal(err)
				}
			}

			RootCmd.SetArgs(append([]string{"events", "sandbox", "start"}, c.flags...))
			err := RootCmd.Execute()
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want %q", err, c.want)
			}
		})
	}
}
