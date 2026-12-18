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
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/snowplow/snowplow-cli/internal/console"
)

func TestLoadPublished_GivesUpOnAConsoleThatDoesNotAnswer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)
	client := &console.ApiClient{Http: server.Client(), Jwt: "token", BaseUrl: server.URL, OrgId: "org"}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()

	started := time.Now()
	got := loadPublished(ctx, client)

	if got != nil || time.Since(started) > 10*time.Second {
		t.Fatalf("got=%v after %s", got, time.Since(started))
	}
}

func TestLoadSources_LoadsEventSpecsWhenTheSchemaRequestHangs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/event-specs/v1/deployments/enrich-payload" {
			_, _ = w.Write([]byte(`{"eventSpecs":[{"id":"only-in-console","version":1}]}`))
			return
		}
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)
	client := &console.ApiClient{Http: server.Client(), Jwt: "token", BaseUrl: server.URL, OrgId: "org"}
	consoleLoadTimeout = 200 * time.Millisecond
	t.Cleanup(func() { consoleLoadTimeout = ConsoleTimeout })
	f := newFeed(newIgluCentral("http://unused.invalid"))
	missing := t.TempDir() + "/missing"

	src, err := loadSources(t.Context(), Options{DataStructures: []string{missing}, DataProducts: []string{missing}, Console: client}, f)
	if err != nil {
		t.Fatal(err)
	}

	if len(f.published) != 0 || len(src.published) != 1 || src.published[0].ID != "only-in-console" {
		t.Fatalf("schemas=%v event specs=%+v", f.published, src.published)
	}
}
