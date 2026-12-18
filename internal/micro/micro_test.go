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
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/snowplow/snowplow-cli/internal/console"
)

var clickKey = schemaKey{vendor: "com.acme", name: "click", format: "jsonschema", version: "1-0-2"}

func loadedSources(t *testing.T) (sources, *feed, string, string) {
	t.Helper()
	dir := t.TempDir()
	dsDir := filepath.Join(dir, "data-structures")
	dpDir := filepath.Join(dir, "data-products")
	dsFile := filepath.Join(dsDir, "com.acme", "click.yaml")
	dpFile := filepath.Join(dpDir, "shop.yaml")
	writeFile(t, dsFile, clickDataStructure)
	writeFile(t, dpFile, shopDataProduct)

	src := sources{
		schemas:    newWatched([]string{dsDir}, parseDataStructure),
		eventSpecs: newWatched([]string{dpDir}, parseDataProduct),
	}
	return src, newFeed(newIgluCentral("http://unused.invalid")), dsFile, dpFile
}

func TestRefresh_PublishesFilesToTheFeed(t *testing.T) {
	src, f, _, _ := loadedSources(t)

	got, err := src.refresh(f)
	if err != nil {
		t.Fatal(err)
	}

	if diff := cmp.Diff([]schemaKey{clickKey}, got.updated, cmp.AllowUnexported(schemaKey{})); diff != "" {
		t.Fatal(diff)
	}
	if got.eventSpecs == nil || *got.eventSpecs != 2 || len(got.removed) != 0 || len(got.problems) != 0 {
		t.Fatalf("first load: %+v", got)
	}
	code, body, _ := get(t, f.handler(), "/schemas/com.acme/click/jsonschema/1-0-2", nil)
	if code != http.StatusOK || !strings.Contains(body, `"maxLength":10`) {
		t.Fatalf("code=%d body=%s", code, body)
	}
	_, specs, _ := get(t, f.handler(), "/event-specs.json", nil)
	if !strings.Contains(specs, `"name":"Click buy"`) || !strings.Contains(specs, `"name":"View"`) {
		t.Fatalf("event specs: %s", specs)
	}

	got, err = src.refresh(f)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(changes{}, got, cmp.AllowUnexported(changes{})); diff != "" {
		t.Fatalf("nothing changed on disk: %s", diff)
	}
}

func TestRefresh_PublishesEditsToTheFeed(t *testing.T) {
	src, f, dsFile, dpFile := loadedSources(t)
	_, err := src.refresh(f)
	if err != nil {
		t.Fatal(err)
	}
	_, _, header := get(t, f.handler(), "/event-specs.json", nil)
	etag := header.Get("ETag")

	writeFile(t, dsFile, strings.Replace(clickDataStructure, "maxLength: 10", "maxLength: 255", 1))
	writeFile(t, dpFile, strings.Replace(shopDataProduct, "name: Click buy", "name: Click to buy", 1))
	got, err := src.refresh(f)
	if err != nil {
		t.Fatal(err)
	}

	if diff := cmp.Diff([]schemaKey{clickKey}, got.updated, cmp.AllowUnexported(schemaKey{})); diff != "" {
		t.Fatal(diff)
	}
	if got.eventSpecs == nil || *got.eventSpecs != 2 {
		t.Fatalf("edit: %+v", got)
	}
	_, body, _ := get(t, f.handler(), "/schemas/com.acme/click/jsonschema/1-0-2", nil)
	if !strings.Contains(body, `"maxLength":255`) {
		t.Fatalf("body=%s", body)
	}
	code, specs, _ := get(t, f.handler(), "/event-specs.json", map[string]string{"If-None-Match": etag})
	if code != http.StatusOK || !strings.Contains(specs, `"name":"Click to buy"`) {
		t.Fatalf("code=%d event specs: %s", code, specs)
	}
}

func TestRefresh_KeepsServingLastValidVersions(t *testing.T) {
	dir := t.TempDir()
	dsFile := filepath.Join(dir, "ds", "click.yaml")
	dpFile := filepath.Join(dir, "dp", "shop.yaml")
	writeFile(t, dsFile, clickDataStructure)
	writeFile(t, dpFile, shopDataProduct)
	src := sources{
		schemas:    newWatched([]string{filepath.Join(dir, "ds")}, parseDataStructure),
		eventSpecs: newWatched([]string{filepath.Join(dir, "dp")}, parseDataProduct),
	}
	f := newFeed(newIgluCentral("http://unused.invalid"))
	_, err := src.refresh(f)
	if err != nil {
		t.Fatal(err)
	}

	writeFile(t, dsFile, clickDataStructure+"  : : broken")
	writeFile(t, dpFile, shopDataProduct+"  : : broken")
	got, err := src.refresh(f)
	if err != nil {
		t.Fatal(err)
	}

	if len(got.problems) != 2 || len(got.updated) != 0 || len(got.removed) != 0 || got.eventSpecs != nil {
		t.Fatalf("broken files: %+v", got)
	}
	code, _, _ := get(t, f.handler(), "/schemas/com.acme/click/jsonschema/1-0-2", nil)
	_, specs, _ := get(t, f.handler(), "/event-specs.json", nil)
	if code != http.StatusOK || !strings.Contains(specs, `"name":"Click buy"`) {
		t.Fatalf("code=%d event specs: %s", code, specs)
	}
}

func TestRefresh_ReportsRemovedAndDuplicateDataStructures(t *testing.T) {
	central := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(central.Close)
	dir := t.TempDir()
	first := filepath.Join(dir, "a.yaml")
	second := filepath.Join(dir, "b.yaml")
	writeFile(t, first, clickDataStructure)
	writeFile(t, second, clickDataStructure)
	src := sources{
		schemas:    newWatched([]string{dir}, parseDataStructure),
		eventSpecs: newWatched[[]eventSpec](nil, parseDataProduct),
	}
	f := newFeed(newIgluCentral(central.URL))

	got, err := src.refresh(f)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.problems) != 1 || !strings.Contains(got.problems[0].Error(), "is already defined in") {
		t.Fatalf("problems=%v", got.problems)
	}

	for _, file := range []string{first, second} {
		err = os.Remove(file)
		if err != nil {
			t.Fatal(err)
		}
	}
	got, err = src.refresh(f)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]schemaKey{clickKey}, got.removed, cmp.AllowUnexported(schemaKey{})); diff != "" {
		t.Fatal(diff)
	}
	code, _, _ := get(t, f.handler(), "/schemas/com.acme/click/jsonschema/1-0-2", nil)
	if code != http.StatusNotFound {
		t.Fatalf("a removed data structure is still served: code=%d", code)
	}
}

func TestDescribeExit(t *testing.T) {
	stopped := errors.New("micro stopped with exit code 1")

	if got := describeExit(stopped, true, "http://host.docker.internal:4000"); !errors.Is(got, stopped) || got.Error() != stopped.Error() {
		t.Fatalf("reached feed: %v", got)
	}

	got := describeExit(stopped, false, "http://host.docker.internal:4000")
	if !errors.Is(got, stopped) || !strings.Contains(got.Error(), "did not reach this CLI at http://host.docker.internal:4000") {
		t.Fatalf("unreached feed: %v", got)
	}

	if got := describeExit(context.Canceled, false, "http://host.docker.internal:4000"); got.Error() != context.Canceled.Error() {
		t.Fatalf("requested stop: %v", got)
	}
}

func TestRefresh_ReportsDuplicateEventSpecifications(t *testing.T) {
	src, f, _, dpFile := loadedSources(t)
	writeFile(t, filepath.Join(filepath.Dir(dpFile), "shop-copy.yaml"), shopDataProduct)

	got, err := src.refresh(f)
	if err != nil {
		t.Fatal(err)
	}

	if got.eventSpecs == nil || *got.eventSpecs != 2 {
		t.Fatalf("the copies were counted: %+v", got)
	}
	if len(got.problems) != 2 || !strings.Contains(got.problems[0].Error(), `event specification "Click buy"`) || !strings.Contains(got.problems[1].Error(), "is already defined in") {
		t.Fatalf("problems=%v", got.problems)
	}
	_, specs, _ := get(t, f.handler(), "/event-specs.json", nil)
	if strings.Count(specs, `"name":"Click buy"`) != 1 {
		t.Fatalf("event specs: %s", specs)
	}
}

func servedEventSpecs(t *testing.T, f *feed) []string {
	t.Helper()
	_, body, _ := get(t, f.handler(), "/event-specs.json", nil)
	var asset struct {
		EventSpecs []any `json:"eventSpecs"`
	}
	err := json.Unmarshal([]byte(body), &asset)
	if err != nil {
		t.Fatal(err)
	}
	return versionsOf(t, asset.EventSpecs)
}

func TestPublishEventSpecs_AddsOlderVersionsFromConsole(t *testing.T) {
	src, f, _, dpFile := loadedSources(t)
	src.published = published(t,
		`{"id":"5ff9aa72-0f6f-4fa7-8b6e-760fd9eb4d58","version":2,"name":"Click buy, as published"}`,
		`{"id":"5ff9aa72-0f6f-4fa7-8b6e-760fd9eb4d58","version":3,"name":"Click buy, same version as on disk"}`,
		`{"id":"only-in-console","version":1,"name":"Other plan"}`,
	)

	count, err := src.publishEventSpecs(f, nil)
	if err != nil {
		t.Fatal(err)
	}
	if count == nil || *count != 0 {
		t.Fatalf("no file was read yet, count=%v", count)
	}
	if diff := cmp.Diff([]string{"5ff9aa72-0f6f-4fa7-8b6e-760fd9eb4d58@2", "5ff9aa72-0f6f-4fa7-8b6e-760fd9eb4d58@3", "only-in-console@1"}, servedEventSpecs(t, f)); diff != "" {
		t.Fatalf("before any file is read: %s", diff)
	}

	got, err := src.refresh(f)
	if err != nil {
		t.Fatal(err)
	}
	if got.eventSpecs == nil || *got.eventSpecs != 2 {
		t.Fatalf("files on disk: %+v", got)
	}
	want := []string{
		"5ff9aa72-0f6f-4fa7-8b6e-760fd9eb4d58@3", "22222222-0f6f-4fa7-8b6e-760fd9eb4d58@none",
		"5ff9aa72-0f6f-4fa7-8b6e-760fd9eb4d58@2", "only-in-console@1",
	}
	if diff := cmp.Diff(want, servedEventSpecs(t, f)); diff != "" {
		t.Fatal(diff)
	}
	_, body, _ := get(t, f.handler(), "/event-specs.json", nil)
	if strings.Contains(body, "same version as on disk") || !strings.Contains(body, "as published") {
		t.Fatalf("the version on disk did not replace the same version from Console: %s", body)
	}

	onDisk, _ := collectEventSpecs(src.eventSpecs)
	again, err := src.publishEventSpecs(f, onDisk)
	if err != nil || again != nil {
		t.Fatalf("nothing changed, but the asset was replaced: count=%v err=%v", again, err)
	}

	err = os.Remove(dpFile)
	if err != nil {
		t.Fatal(err)
	}
	_, err = src.refresh(f)
	if err != nil {
		t.Fatal(err)
	}
	if len(servedEventSpecs(t, f)) != 3 {
		t.Fatalf("after the file is removed Console versions should be back: %v", servedEventSpecs(t, f))
	}
}

func consoleWith(t *testing.T, schemas string, eventSpecs string) *console.ApiClient {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/data-structures/v1/schemas/versions":
			_, _ = w.Write([]byte(schemas))
		case "/event-specs/v1/deployments/enrich-payload":
			_, _ = w.Write([]byte(eventSpecs))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return &console.ApiClient{Http: server.Client(), Jwt: "token", BaseUrl: server.URL, OrgId: "org"}
}

func TestLoadSources_ServesWhatConsoleHasWhenNothingIsOnDisk(t *testing.T) {
	client := consoleWith(t,
		`[{"$schema":"s","self":{"vendor":"com.acme","name":"click","format":"jsonschema","version":"1-0-0"},"type":"object"}]`,
		`{"eventSpecs":[{"id":"only-in-console","version":1,"name":"Other plan"}]}`,
	)
	f := newFeed(newIgluCentral("http://unused.invalid"))
	missing := filepath.Join(t.TempDir(), "missing")

	src, err := loadSources(t.Context(), Options{DataStructures: []string{missing}, DataProducts: []string{missing}, Console: client}, f)
	if err != nil {
		t.Fatal(err)
	}

	if diff := cmp.Diff([]string{"only-in-console@1"}, servedEventSpecs(t, f)); diff != "" {
		t.Fatal(diff)
	}
	code, _, _ := get(t, f.handler(), "/schemas/com.acme/click/jsonschema/1-0-0", nil)
	if code != http.StatusOK || len(src.published) != 1 {
		t.Fatalf("code=%d published=%v", code, src.published)
	}
}

func TestLoadSources_ContinuesWhenConsoleFails(t *testing.T) {
	client := consoleWith(t, `not json`, `not json`)
	f := newFeed(newIgluCentral("http://unused.invalid"))
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "shop.yaml"), shopDataProduct)

	src, err := loadSources(t.Context(), Options{DataStructures: []string{dir}, DataProducts: []string{dir}, Console: client}, f)
	if err != nil {
		t.Fatal(err)
	}

	if len(src.published) != 0 || len(f.published) != 0 {
		t.Fatalf("published=%v and %v", src.published, f.published)
	}
	if len(servedEventSpecs(t, f)) != 2 {
		t.Fatalf("the specs on disk are not served: %v", servedEventSpecs(t, f))
	}
}

func TestRun_RejectsPortsDockerCannotPublish(t *testing.T) {
	for _, port := range []int{-1, 0, 65536} {
		err := Run(t.Context(), Options{Image: DefaultImage, Port: port})
		if err == nil || !strings.Contains(err.Error(), "port must be between 1 and 65535") {
			t.Fatalf("port %d: err=%v", port, err)
		}
	}
}
