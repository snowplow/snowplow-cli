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
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

func TestWaitHealthy_ReturnsOnceMicroAnswersOk(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	t.Cleanup(server.Close)

	err := waitHealthy(t.Context(), server.URL)

	if err != nil || calls.Load() != 3 {
		t.Fatalf("err=%v calls=%d", err, calls.Load())
	}
}

func TestWaitHealthy_StopsWhenCancelled(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()

	err := waitHealthy(ctx, server.URL)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err=%v", err)
	}
}

func TestIsAlreadyGone(t *testing.T) {
	cases := map[string]bool{
		"Error response from daemon: No such container: snowplow-cli-micro-9090":                          true,
		"Error response from daemon: removal of container snowplow-cli-micro-9090 is already in progress": true,
		"Error response from daemon: permission denied":                                                   false,
		"": false,
	}
	for output, want := range cases {
		if got := isAlreadyGone(output); got != want {
			t.Fatalf("%q: got %v", output, got)
		}
	}
}

func TestOwner_IsFoundAliveThroughItsLabel(t *testing.T) {
	f := newFeed(newIgluCentral("http://unused.invalid"))
	server := httptest.NewServer(f.exposed())
	t.Cleanup(server.Close)
	host, port, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	running := owner{feedHost: host, feedPort: port, session: f.session}
	newcomer := owner{feedHost: host, feedPort: "1", session: "other"}

	probe, found := newcomer.probeOf(running.label())
	if !found || !responds(t.Context(), probe, http.StatusNoContent) {
		t.Fatalf("a live owner was not recognised: probe=%s found=%v", probe, found)
	}

	gone := owner{feedHost: host, feedPort: port, session: "session of a killed run"}
	probe, found = newcomer.probeOf(gone.label())
	if !found || responds(t.Context(), probe, http.StatusNoContent) {
		t.Fatalf("a dead owner was taken for a live one: probe=%s found=%v", probe, found)
	}

	server.Close()
	probe, _ = newcomer.probeOf(running.label())
	if responds(t.Context(), probe, http.StatusNoContent) {
		t.Fatal("an owner whose feed is closed was taken for a live one")
	}
}

func TestOwner_IgnoresLabelsItDidNotWrite(t *testing.T) {
	for _, label := range []string{"", "no-separator"} {
		probe, found := owner{feedHost: "127.0.0.1"}.probeOf(label)
		if found {
			t.Fatalf("%q gave a probe: %s", label, probe)
		}
	}
}

func TestContainerCreateArgs(t *testing.T) {
	c := container{image: "snowplow/snowplow-micro:1.2.3", port: 9191, owner: owner{feedHost: "127.0.0.1", feedPort: "4000", session: "abc"}}

	args := c.createArgs()

	want := []string{
		"create", "--rm",
		"--name", "snowplow-cli-micro-9191",
		"--label", "snowplow-cli.owner=4000/abc",
		"--add-host", "host.docker.internal:host-gateway",
		"--publish", "127.0.0.1:9191:9090",
		"snowplow/snowplow-micro:1.2.3",
		"--iglu", "/config/iglu.json",
		"--config", "/config/micro.conf",
		"--output-json",
	}
	if diff := cmp.Diff(want, args); diff != "" {
		t.Fatal(diff)
	}
	if slices.Index(args, c.image) < slices.Index(args, "--publish") {
		t.Fatal("docker options must come before the image")
	}
}

func TestParseLeftover(t *testing.T) {
	cases := map[string]leftover{
		"4e023b8dbc60 57776/3f8cb7e0": {id: "4e023b8dbc60", label: "57776/3f8cb7e0"},
		"4e023b8dbc60":                {id: "4e023b8dbc60"},
	}
	for inspected, want := range cases {
		if diff := cmp.Diff(want, parseLeftover(inspected), cmp.AllowUnexported(leftover{})); diff != "" {
			t.Fatalf("%q: %s", inspected, diff)
		}
	}
}

func TestClear_RefusesContainersItMustNotRemove(t *testing.T) {
	f := newFeed(newIgluCentral("http://unused.invalid"))
	server := httptest.NewServer(f.exposed())
	t.Cleanup(server.Close)
	host, port, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	running := owner{feedHost: host, feedPort: port, session: f.session}
	newcomer := container{port: 9191, owner: owner{feedHost: host, feedPort: "1", session: "other"}}

	err = newcomer.clear(t.Context(), leftover{id: "abc", label: running.label()})
	if err == nil || err.Error() != "another events sandbox is already running on port 9191" {
		t.Fatalf("live owner: err=%v", err)
	}

	for _, label := range []string{"", "a-label-without-a-port"} {
		err = newcomer.clear(t.Context(), leftover{id: "abc", label: label})
		if err == nil || !strings.Contains(err.Error(), "snowplow-cli-micro-9191 exists and was not started by events sandbox start") {
			t.Fatalf("label %q: err=%v", label, err)
		}
	}
}
