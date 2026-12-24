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
	"net/http"
	"net/http/httptest"
	"slices"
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

func TestContainerCreateArgs(t *testing.T) {
	c := container{image: "snowplow/snowplow-micro:1.2.3", port: 9191, owner: "run-1"}

	args := c.createArgs()

	want := []string{
		"create", "--rm",
		"--name", "snowplow-cli-micro-9191",
		"--label", "snowplow-cli.owner=run-1",
		"--publish", "127.0.0.1:9191:9090",
		"snowplow/snowplow-micro:1.2.3",
		"--output-json",
	}
	if diff := cmp.Diff(want, args); diff != "" {
		t.Fatal(diff)
	}
	if slices.Index(args, c.image) < slices.Index(args, "--publish") {
		t.Fatal("docker options must come before the image")
	}
}
