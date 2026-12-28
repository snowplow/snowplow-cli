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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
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

	return newSources([]string{dsDir}, []string{dpDir}), newFeed(newIgluCentral("http://unused.invalid")), dsFile, dpFile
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

func TestRefresh_FollowsTheVersionOfAReferencedDataStructure(t *testing.T) {
	src, f, dsFile, dpFile := loadedSources(t)
	writeFile(t, dpFile, strings.Replace(shopDataProduct, "source: iglu:com.acme/click/jsonschema/1-0-0", "source: {$ref: ../data-structures/com.acme/click.yaml}", 1))
	_, err := src.refresh(f)
	if err != nil {
		t.Fatal(err)
	}
	_, specs, _ := get(t, f.handler(), "/event-specs.json", nil)
	if !strings.Contains(specs, `"schemaKey":"iglu:com.acme/click/jsonschema/1-0-2"`) {
		t.Fatalf("event specs: %s", specs)
	}

	writeFile(t, dsFile, strings.Replace(clickDataStructure, "version: 1-0-2", "version: 1-0-10", 1))
	got, err := src.refresh(f)
	if err != nil {
		t.Fatal(err)
	}

	if got.eventSpecs == nil || *got.eventSpecs != 2 || len(got.problems) != 0 {
		t.Fatalf("expected the event specifications to follow the data structure, got %+v", got)
	}
	_, specs, _ = get(t, f.handler(), "/event-specs.json", nil)
	if !strings.Contains(specs, `"schemaKey":"iglu:com.acme/click/jsonschema/1-0-10"`) {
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

func TestRefresh_ResolvesRefsOnlyToDataStructuresItServes(t *testing.T) {
	src, f, dsFile, dpFile := loadedSources(t)
	withRef := strings.Replace(shopDataProduct, "source: iglu:com.acme/click/jsonschema/1-0-0", "source: {$ref: ../data-structures/com.acme/click.yaml}", 1)
	writeFile(t, dpFile, withRef)
	_, err := src.refresh(f)
	if err != nil {
		t.Fatal(err)
	}

	writeFile(t, dsFile, strings.Replace(clickDataStructure, "version: 1-0-2", "version: 1-0-10\n  type: nonsense", 1))
	writeFile(t, dpFile, strings.Replace(withRef, "name: Click buy", "name: Click to buy", 1))
	got, err := src.refresh(f)
	if err != nil {
		t.Fatal(err)
	}

	if got.eventSpecs == nil || len(got.problems) != 1 || !strings.Contains(got.problems[0].Error(), "click.yaml") {
		t.Fatalf("expected the tracking plan edit to load and the data structure to be refused, got %+v", got)
	}
	_, specs, _ := get(t, f.handler(), "/event-specs.json", nil)
	if !strings.Contains(specs, `"name":"Click to buy"`) || !strings.Contains(specs, `"schemaKey":"iglu:com.acme/click/jsonschema/1-0-2"`) {
		t.Fatalf("expected the event specification to stay on the version that is served, got %s", specs)
	}

	outside := filepath.Join(filepath.Dir(filepath.Dir(dpFile)), "elsewhere", "click.yaml")
	writeFile(t, outside, clickDataStructure)
	writeFile(t, dpFile, strings.Replace(withRef, "../data-structures/com.acme/click.yaml", "../elsewhere/click.yaml", 1))
	got, err = src.refresh(f)
	if err != nil {
		t.Fatal(err)
	}

	want := "/data/eventSpecifications/0/event/source: could not read data structure file ../elsewhere/click.yaml: it is not one of the data structures served to Micro"
	if len(got.problems) != 1 || !strings.Contains(got.problems[0].Error(), want) {
		t.Fatalf("expected a ref outside the served folders to be refused, got %+v", got.problems)
	}
}

func TestRefresh_KeepsServingLastValidVersions(t *testing.T) {
	dir := t.TempDir()
	dsFile := filepath.Join(dir, "ds", "click.yaml")
	dpFile := filepath.Join(dir, "dp", "shop.yaml")
	writeFile(t, dsFile, clickDataStructure)
	writeFile(t, dpFile, shopDataProduct)
	src := newSources([]string{filepath.Join(dir, "ds")}, []string{filepath.Join(dir, "dp")})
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
	src := newSources([]string{dir}, nil)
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

func TestRun_RejectsPortsDockerCannotPublish(t *testing.T) {
	for _, port := range []int{-1, 0, 65536} {
		err := Run(t.Context(), Options{Image: DefaultImage, Port: port})
		if err == nil || !strings.Contains(err.Error(), "port must be between 1 and 65535") {
			t.Fatalf("port %d: err=%v", port, err)
		}
	}
}
