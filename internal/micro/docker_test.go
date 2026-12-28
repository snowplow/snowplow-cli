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
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

func freePort(t *testing.T) int {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	address, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("unexpected address %v", listener.Addr())
	}
	return address.Port
}

func sendClick(t *testing.T, collector string, data string) {
	t.Helper()
	event := `{"schema":"iglu:com.snowplowanalytics.snowplow/unstruct_event/jsonschema/1-0-0","data":{"schema":"iglu:com.acme/click/jsonschema/1-0-2","data":` + data + `}}`
	query := url.Values{"e": {"ue"}, "ue_pr": {event}, "p": {"web"}, "tv": {"test"}, "aid": {"test"}}
	fetch(t, collector+"/i?"+query.Encode())
}

func fetch(t *testing.T, location string) []byte {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, location, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

type receivedCounts struct {
	Good int `json:"good"`
	Bad  int `json:"bad"`
}

func waitForCounts(t *testing.T, collector string, want receivedCounts) {
	t.Helper()
	var got receivedCounts
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		body := fetch(t, collector+"/micro/all")
		err := json.Unmarshal(body, &got)
		if err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		if got == want {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("Micro has %+v, want %+v", got, want)
}

func startMicro(t *testing.T, dataStructures string, dataProducts string) string {
	t.Helper()
	collector, stop := startMicroWithDump(t, dataStructures, dataProducts, "")
	t.Cleanup(func() {
		err := stop()
		if err != nil {
			t.Errorf("Run failed: %v", err)
		}
	})
	return collector
}

func startMicroWithDump(t *testing.T, dataStructures string, dataProducts string, dump string) (string, func() error) {
	t.Helper()
	if os.Getenv("SNOWPLOW_CLI_DOCKER_TESTS") == "" {
		t.Skip("set SNOWPLOW_CLI_DOCKER_TESTS=1 to run the tests that start Snowplow Micro in Docker")
	}
	port := freePort(t)
	collector := fmt.Sprintf("http://127.0.0.1:%d", port)

	ctx, stop := context.WithCancel(t.Context())
	stopped := make(chan error, 1)
	go func() {
		stopped <- Run(ctx, Options{Image: DefaultImage, Port: port, DataStructures: []string{dataStructures}, DataProducts: []string{dataProducts}, Dump: dump})
	}()
	stopAndWait := sync.OnceValue(func() error {
		stop()
		return <-stopped
	})
	t.Cleanup(func() { _ = stopAndWait() })

	starting, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	err := waitHealthy(starting, collector+"/health")
	if err != nil {
		t.Fatal(err)
	}
	return collector, stopAndWait
}

func TestRun_WritesReceivedEventsOnExit(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "click.yaml"), clickDataStructure)
	dump := filepath.Join(dir, "events.jsonl")
	collector, stop := startMicroWithDump(t, dir, filepath.Join(dir, "no-tracking-plans"), dump)

	sendClick(t, collector, `{"label":"buy"}`)
	waitForCounts(t, collector, receivedCounts{Good: 1, Bad: 0})
	err := stop()
	if err != nil {
		t.Fatal(err)
	}

	written, err := os.ReadFile(dump)
	if err != nil {
		t.Fatal(err)
	}
	var record eventRecord
	err = json.Unmarshal(written, &record)
	if err != nil {
		t.Fatalf("%s: %v", written, err)
	}
	if diff := cmp.Diff(`{"label":"buy"}`, string(record.Data)); diff != "" {
		t.Fatal(diff)
	}
}

func TestRun_KeepsMicroWhenTheEventsCannotBeWritten(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "click.yaml"), clickDataStructure)
	output := filepath.Join(dir, "output")
	err := os.Mkdir(output, 0755)
	if err != nil {
		t.Fatal(err)
	}
	collector, stop := startMicroWithDump(t, dir, filepath.Join(dir, "no-tracking-plans"), filepath.Join(output, "events.jsonl"))
	address, err := url.Parse(collector)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = forceRemove(context.WithoutCancel(t.Context()), "snowplow-cli-micro-"+address.Port()) })
	sendClick(t, collector, `{"label":"buy"}`)
	waitForCounts(t, collector, receivedCounts{Good: 1, Bad: 0})
	err = os.RemoveAll(output)
	if err != nil {
		t.Fatal(err)
	}

	err = stop()

	if err == nil || !strings.Contains(err.Error(), "events sandbox dump --port "+address.Port()) {
		t.Fatalf("got %v", err)
	}
	waitForCounts(t, collector, receivedCounts{Good: 1, Bad: 0})
}

func TestDump_ReadsEventsFromMicro(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "click.yaml"), clickDataStructure)
	collector := startMicro(t, dir, filepath.Join(dir, "no-tracking-plans"))
	address, err := url.Parse(collector)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(address.Port())
	if err != nil {
		t.Fatal(err)
	}

	sendClick(t, collector, `{"label":"buy"}`)
	waitForCounts(t, collector, receivedCounts{Good: 1, Bad: 0})
	sendClick(t, collector, `{"label":"a label that is too long"}`)
	waitForCounts(t, collector, receivedCounts{Good: 1, Bad: 1})

	var got []string
	for _, line := range dumpLines(t, DumpOptions{Port: port, Reset: true}) {
		var record eventRecord
		err := json.Unmarshal([]byte(line), &record)
		if err != nil {
			t.Fatalf("%s: %v", line, err)
		}
		got = append(got, string(record.Status)+" "+record.Schema+" "+string(record.Data)+" "+strings.Join(record.Errors, "; "))
	}
	want := []string{
		`valid iglu:com.acme/click/jsonschema/1-0-2 {"label":"buy"} `,
		`failed iglu:com.acme/click/jsonschema/1-0-2 {"label":"a label that is too long"} iglu:com.acme/click/jsonschema/1-0-2: $.label: may only be 10 characters long`,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatal(diff)
	}
	waitForCounts(t, collector, receivedCounts{Good: 0, Bad: 0})
}

func TestRun_AppliesSchemaEditsInMicro(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "click.yaml")
	writeFile(t, file, clickDataStructure)
	collector := startMicro(t, dir, filepath.Join(dir, "no-tracking-plans"))

	sendClick(t, collector, `{"label":"a label that is too long"}`)
	waitForCounts(t, collector, receivedCounts{Good: 0, Bad: 1})

	writeFile(t, file, strings.Replace(clickDataStructure, "maxLength: 10", "maxLength: 255", 1))
	time.Sleep(4 * pollInterval)
	sendClick(t, collector, `{"label":"a label that is too long"}`)
	waitForCounts(t, collector, receivedCounts{Good: 1, Bad: 1})
}

func clickPlan(name string, label string) string {
	return `apiVersion: v1
resourceType: data-product
resourceName: 7465b303-a303-41b1-94f0-0093bc7e8c7e
data:
  name: Shop
  sourceApplications: []
  eventSpecifications:
    - resourceName: 5ff9aa72-0f6f-4fa7-8b6e-760fd9eb4d58
      name: ` + name + `
      event:
        source: iglu:com.acme/click/jsonschema/1-0-2
        schema:
          type: object
          properties:
            label:
              type: string
              enum:
                - ` + label + `
          additionalProperties: false
      entities:
        tracked: []
        enriched: []
`
}

type goodEvent struct {
	Event struct {
		Sent struct {
			Data struct {
				Data map[string]any `json:"data"`
			} `json:"data"`
		} `json:"unstruct_event"`
		Derived struct {
			Data []struct {
				Schema string         `json:"schema"`
				Data   map[string]any `json:"data"`
			} `json:"data"`
		} `json:"derived_contexts"`
	} `json:"event"`
}

func matchedSpecs(t *testing.T, collector string, attempt string) []string {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		var events []goodEvent
		body := fetch(t, collector+"/micro/good")
		err := json.Unmarshal(body, &events)
		if err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		for _, event := range events {
			if event.Event.Sent.Data.Data["attempt"] != attempt {
				continue
			}
			names := []string{}
			for _, entity := range event.Event.Derived.Data {
				if strings.HasPrefix(entity.Schema, "iglu:com.snowplowanalytics.snowplow/event_specification/") {
					names = append(names, fmt.Sprint(entity.Data["name"]))
				}
			}
			return names
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("Micro never received the event of attempt %s", attempt)
	return nil
}

func TestRun_AppliesEventSpecEditsInMicro(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "data-structures", "click.yaml"), clickDataStructure)
	plan := filepath.Join(dir, "data-products", "shop.yaml")
	writeFile(t, plan, clickPlan("Click buy", "buy"))
	collector := startMicro(t, filepath.Join(dir, "data-structures"), filepath.Join(dir, "data-products"))

	sendClick(t, collector, `{"label":"buy","attempt":"matching"}`)
	if diff := cmp.Diff([]string{"Click buy"}, matchedSpecs(t, collector, "matching")); diff != "" {
		t.Fatal(diff)
	}
	sendClick(t, collector, `{"label":"sell","attempt":"mismatching"}`)
	if diff := cmp.Diff([]string{}, matchedSpecs(t, collector, "mismatching")); diff != "" {
		t.Fatal(diff)
	}

	writeFile(t, plan, clickPlan("Click sell", "sell"))
	for attempt := range 30 {
		id := fmt.Sprintf("after-edit-%d", attempt)
		sendClick(t, collector, `{"label":"sell","attempt":"`+id+`"}`)
		if slices.Equal(matchedSpecs(t, collector, id), []string{"Click sell"}) {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatal("Micro never used the edited event specification")
}
