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
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

const (
	clickOutput = `{"status":"valid","time":"2026-12-28T10:00:01Z","event_id":"e1","app_id":"web","schema":"iglu:com.acme/click/jsonschema/1-0-0","data":{"label":"a<b"},"entities":[{"schema":"iglu:com.acme/user/jsonschema/1-0-0","data":{"id":1}}],"event_specifications":["Click buy"]}`
	viewOutput  = `{"status":"valid","time":"2026-12-28T10:00:03.5Z","event_id":"e2","app_id":"shop","schema":"iglu:com.snowplowanalytics.snowplow/page_view/jsonschema/1-0-0","data":{"page_url":"http://shop.example/cart"}}`
	badOutput   = `{"status":"failed","time":"2026-12-28T10:00:02Z","event_id":"e3","app_id":"web","schema":"iglu:com.acme/click/jsonschema/1-0-0","data":{"label":1},"errors":["iglu:com.acme/click/jsonschema/1-0-0: $.label: integer found, string expected"]}`
)

func goodEvents() string {
	view := `{"event":{"event":"page_view","event_id":"e2","app_id":"shop","collector_tstamp":"2026-12-28T10:00:03.500Z",
		"event_vendor":"com.snowplowanalytics.snowplow","event_name":"page_view","event_format":"jsonschema","event_version":"1-0-0",
		"page_url":"http://shop.example/cart","page_title":null,"contexts":{},"derived_contexts":{},"unstruct_event":{}}}`
	click := `{"event":{"event":"unstruct","event_id":"e1","app_id":"web","collector_tstamp":"2026-12-28T10:00:01Z","user_id":null,"platform":"web",
		"event_vendor":"com.acme","event_name":"click","event_format":"jsonschema","event_version":"1-0-0",
		"unstruct_event":{"schema":"iglu:u","data":{"schema":"iglu:com.acme/click/jsonschema/1-0-0","data":{"label":"a<b"}}},
		"contexts":{"schema":"iglu:c","data":[{"schema":"iglu:com.acme/user/jsonschema/1-0-0","data":{"id":1}}]},
		"derived_contexts":{"schema":"iglu:c","data":[{"schema":"iglu:com.snowplowanalytics.snowplow/event_specification/jsonschema/1-0-4","data":{"id":"s1","name":"Click buy"}}]}}}`
	return "[" + view + "," + click + "]"
}

func badRowJSON(t *testing.T, report string) string {
	t.Helper()
	encoded, err := json.Marshal([]string{"Error while validating the event.", report})
	if err != nil {
		t.Fatal(err)
	}
	return `{"collectorPayload":{"context":{"timestamp":"2026-12-28T10:00:02.000Z"}},"errors":` + string(encoded) + `}`
}

func enrichedReport(t *testing.T, extra string, derived string) string {
	t.Helper()
	encoded, err := json.Marshal(`{"schema":"iglu:c","data":[` + derived + `]}`)
	if err != nil {
		t.Fatal(err)
	}
	return `{"data":{"failure":{"messages":[{"enrichment":"x"}]},"payload":{"enriched":{"event_id":"e3","app_id":"web",` + extra + `"derived_contexts":` + string(encoded) + `}}}}`
}

const (
	clickFields    = `"event":"unstruct","event_vendor":"com.acme","event_name":"click","event_format":"jsonschema","event_version":"1-0-0",`
	invalidClick   = `{"schema":"iglu:com.snowplowanalytics.snowplow/failure/jsonschema/1-0-0","data":{"errors":[{"message":"$.label: integer found, string expected","source":"unstruct","path":"$.label"}],"schema":"iglu:com.acme/click/jsonschema/1-0-0","data":{"label":1}}}`
	emptyEventList = `[]`
)

type fakeMicro struct {
	port   int
	resets int
}

func newFakeMicro(t *testing.T, good string, bad string) *fakeMicro {
	t.Helper()
	fake := &fakeMicro{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /micro/good", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, []byte(good)) })
	mux.HandleFunc("GET /micro/bad", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, []byte(bad)) })
	mux.HandleFunc("GET /micro/reset", func(http.ResponseWriter, *http.Request) { fake.resets++ })
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	address, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	fake.port, err = strconv.Atoi(address.Port())
	if err != nil {
		t.Fatal(err)
	}
	return fake
}

func dumpLines(t *testing.T, opts DumpOptions) []string {
	t.Helper()
	out := new(bytes.Buffer)
	err := Dump(t.Context(), opts, out)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
}

func TestDump_PrintsEventsOldestFirst(t *testing.T) {
	fake := newFakeMicro(t, goodEvents(), "["+badRowJSON(t, enrichedReport(t, clickFields, invalidClick))+"]")

	cases := map[string]struct {
		opts DumpOptions
		want []string
	}{
		"all":              {want: []string{clickOutput, badOutput, viewOutput}},
		"schema":           {opts: DumpOptions{Schema: "com.acme/click"}, want: []string{clickOutput, badOutput}},
		"app id":           {opts: DumpOptions{AppID: "shop"}, want: []string{viewOutput}},
		"both filters":     {opts: DumpOptions{AppID: "shop", Schema: "com.acme"}, want: []string{""}},
		"partial app id":   {opts: DumpOptions{AppID: "sho"}, want: []string{""}},
		"schema not known": {opts: DumpOptions{Schema: "com.acme/other"}, want: []string{""}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			c.opts.Port = fake.port
			if diff := cmp.Diff(c.want, dumpLines(t, c.opts)); diff != "" {
				t.Fatal(diff)
			}
		})
	}
	if fake.resets != 0 {
		t.Fatal("Micro was reset without asking")
	}
}

func TestDump_KeepsOrderOfEventsReceivedTogether(t *testing.T) {
	event := func(id string) string {
		return `{"event":{"event_id":"` + id + `","collector_tstamp":"2026-12-28T10:00:01Z"}}`
	}
	fake := newFakeMicro(t, "["+event("second")+","+event("first")+"]", emptyEventList)

	want := []string{
		`{"status":"valid","time":"2026-12-28T10:00:01Z","event_id":"first"}`,
		`{"status":"valid","time":"2026-12-28T10:00:01Z","event_id":"second"}`,
	}
	if diff := cmp.Diff(want, dumpLines(t, DumpOptions{Port: fake.port})); diff != "" {
		t.Fatal(diff)
	}
}

func TestDump_FullAddsFieldsThatHaveAValue(t *testing.T) {
	fake := newFakeMicro(t, goodEvents(), emptyEventList)

	got := dumpLines(t, DumpOptions{Port: fake.port, AppID: "web", Full: true})

	want := strings.TrimSuffix(clickOutput, "}") + `,"fields":{"app_id":"web","collector_tstamp":"2026-12-28T10:00:01Z","event":"unstruct","event_format":"jsonschema","event_id":"e1","event_name":"click","event_vendor":"com.acme","event_version":"1-0-0","platform":"web"}}`
	if diff := cmp.Diff([]string{want}, got); diff != "" {
		t.Fatal(diff)
	}
}

func TestDump_ReportsEventSpecificationMismatch(t *testing.T) {
	event := `{"event":{"event_id":"e1","collector_tstamp":"2026-12-28T10:00:01Z","derived_contexts":{"data":[
		{"schema":"iglu:com.snowplowanalytics.snowplow/event_specification_validation/jsonschema/1-0-0","data":{"isValid":true}},
		{"schema":"iglu:com.snowplowanalytics.snowplow/event_specification_validation/jsonschema/1-0-0","data":{"isValid":false,"errors":[{"message":"$.label: wrong"}]}}]}}}`
	fake := newFakeMicro(t, "["+event+"]", emptyEventList)

	want := []string{`{"status":"spec_mismatch","time":"2026-12-28T10:00:01Z","event_id":"e1","errors":["$.label: wrong"]}`}
	if diff := cmp.Diff(want, dumpLines(t, DumpOptions{Port: fake.port})); diff != "" {
		t.Fatal(diff)
	}
}

func TestDump_ExplainsFailures(t *testing.T) {
	failure := func(data string) string {
		return `{"schema":"iglu:com.snowplowanalytics.snowplow/failure/jsonschema/1-0-0","data":` + data + `}`
	}
	click := `"schema":"iglu:com.acme/click/jsonschema/1-0-0"`
	start := `{"status":"failed","time":"2026-12-28T10:00:02Z"`
	event := start + `,"event_id":"e3","app_id":"web"`

	cases := map[string]struct {
		report string
		full   bool
		want   string
	}{
		"schema not found": {
			report: enrichedReport(t, `"event":"unstruct",`, failure(`{"errors":[{"message":"Resolution error: schema iglu:com.acme/click/jsonschema/1-0-0 not found","source":"unstruct"}],`+click+`,"data":{"a":1}}`)),
			want:   event + `,` + click + `,"data":{"a":1},"errors":["Resolution error: schema iglu:com.acme/click/jsonschema/1-0-0 not found"]}`,
		},
		"invalid entity": {
			report: enrichedReport(t, clickFields+`"unstruct_event":"{\"data\":{\"data\":{\"label\":\"x\"}}}",`, failure(`{"errors":[{"message":"$.id: is missing","source":"contexts","path":"$"}],"schema":"iglu:com.acme/user/jsonschema/1-0-0","data":{"nope":1}}`)),
			want:   event + `,` + click + `,"data":{"label":"x"},"entities":[{"schema":"iglu:com.acme/user/jsonschema/1-0-0","data":{"nope":1}}],"errors":["iglu:com.acme/user/jsonschema/1-0-0: $.id: is missing"]}`,
		},
		"invalid field": {
			report: enrichedReport(t, `"event":"struct",`, failure(`{"errors":[{"message":"Not a valid\n   platform","source":"atomic_field","path":"p"}],"schema":"iglu:atomic","data":{"p":"bogus"}}`)),
			want:   event + `,"errors":["iglu:atomic: p: Not a valid platform"]}`,
		},
		"no failure entity": {
			report: enrichedReport(t, "", ""),
			want:   event + `,"errors":["{\"enrichment\":\"x\"}"]}`,
		},
		"request with invalid payload": {
			report: `{"data":{"failure":{"messages":[{"schemaKey":"iglu:payload","error":{"dataReports":[{"message":"$[0].tv: is missing"},{"message":"$[0].p: is missing"}]}}]},"payload":{"body":"[]"}}}`,
			want:   start + `,"errors":["iglu:payload: $[0].tv: is missing","iglu:payload: $[0].p: is missing"]}`,
		},
		"request that is not json": {
			report: `{"data":{"failure":{"messages":[{"field":"body","error":"invalid json"}]},"payload":{"body":"nope"}}}`,
			full:   true,
			want:   start + `,"errors":["{\"field\":\"body\",\"error\":\"invalid json\"}"],"request":{"body":"nope"}}`,
		},
		"request with several kinds of errors": {
			report: `{"data":{"failure":{"messages":[{"field":"body"},{"schemaKey":"iglu:payload","error":{"dataReports":[{"message":"$[0].tv: is missing"}]}}]},"payload":{"body":"[]"}}}`,
			want:   start + `,"errors":["{\"field\":\"body\"}","iglu:payload: $[0].tv: is missing"]}`,
		},
		"failure without messages": {
			report: `{"data":{"failure":{"type":"NotTSV"},"payload":"line"}}`,
			want:   start + `,"errors":["{\"type\":\"NotTSV\"}"]}`,
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			fake := newFakeMicro(t, emptyEventList, "["+badRowJSON(t, c.report)+"]")
			got := dumpLines(t, DumpOptions{Port: fake.port, Full: c.full})
			if diff := cmp.Diff([]string{c.want}, got); diff != "" {
				t.Fatal(diff)
			}
		})
	}
}

func TestDump_KeepsAllReportsOfOneEvent(t *testing.T) {
	encoded, err := json.Marshal([]string{
		"Error while validating the event.",
		enrichedReport(t, clickFields, invalidClick),
		`{"data":{"failure":{"type":"NotTSV"},"payload":"line"}}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	fake := newFakeMicro(t, emptyEventList, `[{"collectorPayload":{"context":{"timestamp":"2026-12-28T10:00:02Z"}},"errors":`+string(encoded)+`}]`)

	want := strings.TrimSuffix(badOutput, "]}") + `,"{\"type\":\"NotTSV\"}"]}`
	if diff := cmp.Diff([]string{want}, dumpLines(t, DumpOptions{Port: fake.port})); diff != "" {
		t.Fatal(diff)
	}
}

func TestDump_ShowsFieldsOfBuiltInEvents(t *testing.T) {
	cases := map[string]string{
		"page_ping":        `{"page_url":"http://a.example","pp_yoffset_max":10}`,
		"struct":           `{"se_action":"add","se_value":2}`,
		"transaction":      `{"tr_orderid":"o1","tr_total":12.5}`,
		"transaction_item": `{"ti_quantity":3,"ti_sku":"s1"}`,
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			event := `{"event":{"event":"` + name + `","collector_tstamp":"2026-12-28T10:00:01Z","user_id":"u1",` + strings.TrimPrefix(data, "{") + `}`
			fake := newFakeMicro(t, "["+event+"]", emptyEventList)

			want := []string{`{"status":"valid","time":"2026-12-28T10:00:01Z","data":` + data + `}`}
			if diff := cmp.Diff(want, dumpLines(t, DumpOptions{Port: fake.port})); diff != "" {
				t.Fatal(diff)
			}
		})
	}
}

func TestDump_KeepsFailureWithoutReport(t *testing.T) {
	fake := newFakeMicro(t, emptyEventList, `[{"collectorPayload":null,"errors":["Something broke"]}]`)

	want := []string{`{"status":"failed","errors":["Something broke"]}`}
	if diff := cmp.Diff(want, dumpLines(t, DumpOptions{Port: fake.port})); diff != "" {
		t.Fatal(diff)
	}
}

func TestDump_WritesFileThenResets(t *testing.T) {
	fake := newFakeMicro(t, goodEvents(), emptyEventList)
	file := filepath.Join(t.TempDir(), "events.jsonl")
	writeFile(t, file, "old content")
	out := new(bytes.Buffer)

	err := Dump(t.Context(), DumpOptions{Port: fake.port, Output: file, Reset: true}, out)
	if err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(clickOutput+"\n"+viewOutput+"\n", string(got)); diff != "" {
		t.Fatal(diff)
	}
	if out.Len() != 0 || fake.resets != 1 {
		t.Fatalf("printed %q and reset %d times", out, fake.resets)
	}
}

func TestDump_KeepsEventsInMicroWhenTheFileCannotBeWritten(t *testing.T) {
	fake := newFakeMicro(t, goodEvents(), emptyEventList)

	err := Dump(t.Context(), DumpOptions{Port: fake.port, Output: filepath.Join(t.TempDir(), "missing", "events.jsonl"), Reset: true}, new(bytes.Buffer))

	if err == nil || fake.resets != 0 {
		t.Fatalf("err=%v resets=%d", err, fake.resets)
	}
}

func TestDump_FailsWhenMicroCannotBeRead(t *testing.T) {
	notMicro := httptest.NewServer(http.NotFoundHandler())
	defer notMicro.Close()
	address, err := url.Parse(notMicro.URL)
	if err != nil {
		t.Fatal(err)
	}
	notMicroPort, err := strconv.Atoi(address.Port())
	if err != nil {
		t.Fatal(err)
	}

	cases := map[string]struct {
		port int
		want string
	}{
		"invalid port":     {0, "port must be between 1 and 65535, got 0"},
		"nothing running":  {freePort(t), "start it with 'snowplow-cli events sandbox start'"},
		"another server":   {notMicroPort, "is it Snowplow Micro?"},
		"unexpected body":  {newFakeMicro(t, `{"a":1}`, emptyEventList).port, "could not read the good events"},
		"unreadable time":  {newFakeMicro(t, `[{"event":{"collector_tstamp":"soon"}}]`, emptyEventList).port, "soon"},
		"unreadable event": {newFakeMicro(t, `[{"event":{"event_id":"e9","collector_tstamp":"2026-12-28T10:00:01Z","contexts":"nope"}}]`, emptyEventList).port, "field contexts of event e9"},
		"unreadable data":  {newFakeMicro(t, `[{"event":{"event_id":"e9","collector_tstamp":"2026-12-28T10:00:01Z","unstruct_event":"nope"}}]`, emptyEventList).port, "field unstruct_event of event e9"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			err := Dump(t.Context(), DumpOptions{Port: c.port}, new(bytes.Buffer))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want %q", err, c.want)
			}
		})
	}
}

func TestRun_FailsBeforeStartWhenTheDumpCannotBeWritten(t *testing.T) {
	err := Run(t.Context(), Options{Port: 9090, Dump: filepath.Join(t.TempDir(), "missing", "events.jsonl")})
	if err == nil || !strings.Contains(err.Error(), "events.jsonl") {
		t.Fatalf("got %v", err)
	}
}

func TestRun_KeepsThePreviousDumpWhenItCannotStart(t *testing.T) {
	file := filepath.Join(t.TempDir(), "events.jsonl")
	writeFile(t, file, "previous")
	t.Setenv("PATH", "")

	err := Run(t.Context(), Options{Port: 9090, Dump: file})
	if err == nil || !strings.Contains(err.Error(), "docker is needed") {
		t.Fatalf("got %v", err)
	}

	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "previous" {
		t.Fatalf("the previous dump was changed to %q", got)
	}
}

func TestSaveEvents(t *testing.T) {
	fake := newFakeMicro(t, goodEvents(), emptyEventList)
	stopped, stop := context.WithCancel(t.Context())
	stop()
	errLogs := errors.New("docker logs broke")
	written := clickOutput + "\n" + viewOutput + "\n"

	cases := map[string]struct {
		port     int
		started  bool
		stopErr  error
		noDump   bool
		wantFile string
		wantKeep bool
		wantErrs []string
	}{
		"stopped by the user":         {port: fake.port, started: true, wantFile: written},
		"stopped before it was ready": {port: fake.port, wantFile: "previous"},
		"no dump asked":               {port: fake.port, started: true, stopErr: errLogs, noDump: true, wantFile: "previous", wantErrs: []string{"docker logs broke"}},
		"lost the logs":               {port: fake.port, started: true, stopErr: errLogs, wantFile: written, wantErrs: []string{"docker logs broke"}},
		"failed before it was ready":  {port: fake.port, stopErr: errLogs, wantFile: "previous", wantErrs: []string{"docker logs broke"}},
		"dump failed":                 {port: freePort(t), started: true, wantFile: "previous", wantKeep: true, wantErrs: []string{"events sandbox dump --port"}},
		"lost the logs, dump failed":  {port: freePort(t), started: true, stopErr: errLogs, wantFile: "previous", wantKeep: true, wantErrs: []string{"docker logs broke", "events sandbox dump --port"}},
		"Micro died":                  {port: freePort(t), started: true, stopErr: errMicroStopped, wantFile: "previous", wantErrs: []string{errMicroStopped.Error()}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "events.jsonl")
			writeFile(t, file, "previous")
			opts := Options{Port: c.port, Dump: file}
			if c.noDump {
				opts.Dump = ""
			}

			keep, err := saveEvents(stopped, opts, c.started, c.stopErr)

			if keep != c.wantKeep || (err == nil) != (len(c.wantErrs) == 0) {
				t.Fatalf("keep=%v err=%v", keep, err)
			}
			for _, want := range c.wantErrs {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("got %v, want %q", err, want)
				}
			}
			got, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(c.wantFile, string(got)); diff != "" {
				t.Fatal(diff)
			}
		})
	}
}
