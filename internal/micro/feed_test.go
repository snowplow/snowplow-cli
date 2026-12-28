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
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

type centralStub struct {
	server *httptest.Server
	hits   atomic.Int32
	status atomic.Int32
}

func newCentralStub(t *testing.T) *centralStub {
	t.Helper()
	stub := &centralStub{}
	stub.status.Store(http.StatusOK)
	stub.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stub.hits.Add(1)
		w.WriteHeader(int(stub.status.Load()))
		_, _ = w.Write([]byte("central:" + r.URL.Path))
	}))
	t.Cleanup(stub.server.Close)
	return stub
}

func get(t *testing.T, handler http.Handler, path string, headers map[string]string) (int, string, http.Header) {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	body, err := io.ReadAll(rec.Result().Body)
	if err != nil {
		t.Fatal(err)
	}
	return rec.Code, string(body), rec.Result().Header
}

func TestFeed_ServesLocalSchemaBeforeIgluCentral(t *testing.T) {
	central := newCentralStub(t)
	f := newFeed(newIgluCentral(central.server.URL))
	if f.reached.Load() {
		t.Fatal("a new feed is already marked as reached")
	}
	f.schemas.Store(&catalog{{vendor: "com.acme", name: "click", format: "jsonschema", version: "1-0-0"}: []byte(`{"local":true}`)})

	code, body, header := get(t, f.handler(), "/schemas/com.acme/click/jsonschema/1-0-0", nil)

	if code != http.StatusOK || body != `{"local":true}` || header.Get("Content-Type") != "application/json" {
		t.Fatalf("code=%d body=%s header=%v", code, body, header)
	}
	if central.hits.Load() != 0 {
		t.Fatal("Iglu Central was asked for a schema that is on disk")
	}
	if !f.reached.Load() {
		t.Fatal("the feed was not marked as reached")
	}
}

func TestFeed_FetchesMissingSchemaFromIgluCentralOnce(t *testing.T) {
	central := newCentralStub(t)
	f := newFeed(newIgluCentral(central.server.URL))

	for range 2 {
		code, body, _ := get(t, f.handler(), "/schemas/com.vendor/page_view/jsonschema/1-0-0", nil)
		if code != http.StatusOK || body != "central:/schemas/com.vendor/page_view/jsonschema/1-0-0" {
			t.Fatalf("code=%d body=%s", code, body)
		}
	}
	if central.hits.Load() != 1 {
		t.Fatalf("Iglu Central was asked %d times", central.hits.Load())
	}
}

func TestFeed_RemembersSchemasMissingFromIgluCentral(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusForbidden} {
		central := newCentralStub(t)
		central.status.Store(int32(status))
		f := newFeed(newIgluCentral(central.server.URL))

		for range 2 {
			code, _, _ := get(t, f.handler(), "/schemas/com.acme/unknown/jsonschema/1-0-0", nil)
			if code != http.StatusNotFound {
				t.Fatalf("code=%d", code)
			}
		}
		if central.hits.Load() != 1 {
			t.Fatalf("Iglu Central was asked %d times", central.hits.Load())
		}
	}
}

func TestFeed_RetriesIgluCentralAfterAnError(t *testing.T) {
	central := newCentralStub(t)
	central.status.Store(http.StatusInternalServerError)
	f := newFeed(newIgluCentral(central.server.URL))

	code, _, _ := get(t, f.handler(), "/schemas/com.vendor/page_view/jsonschema/1-0-0", nil)
	if code != http.StatusBadGateway {
		t.Fatalf("code=%d", code)
	}

	central.status.Store(http.StatusOK)
	code, _, _ = get(t, f.handler(), "/schemas/com.vendor/page_view/jsonschema/1-0-0", nil)
	if code != http.StatusOK || central.hits.Load() != 2 {
		t.Fatalf("code=%d hits=%d", code, central.hits.Load())
	}
}

func TestFeed_ReportsUnreachableIgluCentral(t *testing.T) {
	central := newCentralStub(t)
	central.server.Close()
	f := newFeed(newIgluCentral(central.server.URL))

	code, _, _ := get(t, f.handler(), "/schemas/com.vendor/page_view/jsonschema/1-0-0", nil)
	if code != http.StatusBadGateway {
		t.Fatalf("code=%d", code)
	}
}

func TestFeed_ServesEventSpecsWithEtag(t *testing.T) {
	f := newFeed(newIgluCentral("http://unused.invalid"))

	code, body, header := get(t, f.handler(), "/event-specs.json", nil)
	etag := header.Get("ETag")
	if code != http.StatusOK || body != `{"eventSpecs":[]}` || etag == "" {
		t.Fatalf("code=%d body=%s etag=%q", code, body, etag)
	}
	if !f.reached.Load() {
		t.Fatal("the feed was not marked as reached")
	}

	code, body, _ = get(t, f.handler(), "/event-specs.json", map[string]string{"If-None-Match": etag})
	if code != http.StatusNotModified || body != "" {
		t.Fatalf("unchanged asset: code=%d body=%s", code, body)
	}

	f.eventSpecs.Store(newAsset([]byte(`{"eventSpecs":[{"id":"1"}]}`)))
	code, body, header = get(t, f.handler(), "/event-specs.json", map[string]string{"If-None-Match": etag})
	if code != http.StatusOK || body != `{"eventSpecs":[{"id":"1"}]}` || header.Get("ETag") == etag {
		t.Fatalf("changed asset: code=%d body=%s etag=%q", code, body, header.Get("ETag"))
	}
}

func TestFeed_UnknownPathIsNotFound(t *testing.T) {
	f := newFeed(newIgluCentral("http://unused.invalid"))

	code, _, _ := get(t, f.handler(), "/other", nil)
	if code != http.StatusNotFound {
		t.Fatalf("code=%d", code)
	}
}

func TestFeed_IsExposedOnlyUnderItsSession(t *testing.T) {
	f := newFeed(newIgluCentral("http://unused.invalid"))
	key := schemaKey{vendor: "com.acme", name: "click", format: "jsonschema", version: "1-0-0"}
	f.schemas.Store(&catalog{key: []byte(`{"local":true}`)})

	code, body, _ := get(t, f.exposed(), "/"+f.session+"/schemas/com.acme/click/jsonschema/1-0-0", nil)
	if code != http.StatusOK || body != `{"local":true}` {
		t.Fatalf("with the session: code=%d body=%s", code, body)
	}
	code, _, _ = get(t, f.exposed(), "/"+f.session+"/alive", nil)
	if code != http.StatusNoContent {
		t.Fatalf("alive check: code=%d", code)
	}

	for _, path := range []string{"/schemas/com.acme/click/jsonschema/1-0-0", "/another-session/schemas/com.acme/click/jsonschema/1-0-0", "/alive", "/another-session/alive"} {
		code, _, _ = get(t, f.exposed(), path, nil)
		if code != http.StatusNotFound {
			t.Fatalf("%s is reachable without the session: code=%d", path, code)
		}
	}

	other := newFeed(newIgluCentral("http://unused.invalid"))
	if other.session == f.session || len(f.session) < 32 {
		t.Fatalf("sessions are not unique secrets: %q and %q", f.session, other.session)
	}
}

func TestIsSingleAddress(t *testing.T) {
	cases := map[string]bool{
		"172.17.0.1":           true,
		"fd00::1":              true,
		"":                     false,
		"0.0.0.0":              false,
		"::":                   false,
		"<no value>":           false,
		"172.17.0.1\n10.0.0.1": false,
	}
	for host, want := range cases {
		if got := isSingleAddress(host); got != want {
			t.Fatalf("%q: got %v", host, got)
		}
	}
}

func TestFeed_AsksIgluCentralAgainOnceAMissIsOld(t *testing.T) {
	central := newCentralStub(t)
	central.status.Store(http.StatusNotFound)
	registry := newIgluCentral(central.server.URL)
	registry.missTTL = 0
	f := newFeed(registry)

	code, _, _ := get(t, f.handler(), "/schemas/com.vendor/new/jsonschema/1-0-0", nil)
	if code != http.StatusNotFound {
		t.Fatalf("code=%d", code)
	}

	central.status.Store(http.StatusOK)
	code, body, _ := get(t, f.handler(), "/schemas/com.vendor/new/jsonschema/1-0-0", nil)
	if code != http.StatusOK || body != "central:/schemas/com.vendor/new/jsonschema/1-0-0" || central.hits.Load() != 2 {
		t.Fatalf("code=%d body=%s hits=%d", code, body, central.hits.Load())
	}
}

func TestFeed_LooksOnDiskThenInConsoleThenInIgluCentral(t *testing.T) {
	central := newCentralStub(t)
	f := newFeed(newIgluCentral(central.server.URL))
	old := schemaKey{vendor: "com.acme", name: "click", format: "jsonschema", version: "1-0-0"}
	current := schemaKey{vendor: "com.acme", name: "click", format: "jsonschema", version: "1-0-1"}
	f.published = catalog{old: []byte(`{"from":"console 1-0-0"}`), current: []byte(`{"from":"console 1-0-1"}`)}
	f.schemas.Store(&catalog{current: []byte(`{"from":"disk 1-0-1"}`)})

	_, body, _ := get(t, f.handler(), "/schemas/com.acme/click/jsonschema/1-0-1", nil)
	if body != `{"from":"disk 1-0-1"}` {
		t.Fatalf("a version on disk was not preferred: %s", body)
	}

	code, body, _ := get(t, f.handler(), "/schemas/com.acme/click/jsonschema/1-0-0", nil)
	if code != http.StatusOK || body != `{"from":"console 1-0-0"}` {
		t.Fatalf("a version that is only in Console: code=%d body=%s", code, body)
	}
	if central.hits.Load() != 0 {
		t.Fatal("Iglu Central was asked for a schema that Console has")
	}

	_, body, _ = get(t, f.handler(), "/schemas/com.acme/click/jsonschema/2-0-0", nil)
	if body != "central:/schemas/com.acme/click/jsonschema/2-0-0" {
		t.Fatalf("a version that is nowhere else did not come from Iglu Central: %s", body)
	}
}
