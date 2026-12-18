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
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

var clickKey = schemaKey{vendor: "com.acme", name: "click", format: "jsonschema", version: "1-0-2"}

func loadedSources(t *testing.T) (sources, *feed, string) {
	t.Helper()
	dsDir := filepath.Join(t.TempDir(), "data-structures")
	dsFile := filepath.Join(dsDir, "com.acme", "click.yaml")
	writeFile(t, dsFile, clickDataStructure)

	src := sources{schemas: newWatched([]string{dsDir}, parseDataStructure)}
	return src, newFeed(newIgluCentral("http://unused.invalid")), dsFile
}

func TestRefresh_PublishesFilesToTheFeed(t *testing.T) {
	src, f, _ := loadedSources(t)

	got := src.refresh(f)

	if diff := cmp.Diff([]schemaKey{clickKey}, got.updated, cmp.AllowUnexported(schemaKey{})); diff != "" {
		t.Fatal(diff)
	}
	if len(got.removed) != 0 || len(got.problems) != 0 {
		t.Fatalf("first load: %+v", got)
	}
	code, body, _ := get(t, f.handler(), "/schemas/com.acme/click/jsonschema/1-0-2")
	if code != http.StatusOK || !strings.Contains(body, `"maxLength":10`) {
		t.Fatalf("code=%d body=%s", code, body)
	}

	got = src.refresh(f)
	if diff := cmp.Diff(changes{}, got, cmp.AllowUnexported(changes{})); diff != "" {
		t.Fatalf("nothing changed on disk: %s", diff)
	}
}

func TestRefresh_PublishesEditsToTheFeed(t *testing.T) {
	src, f, dsFile := loadedSources(t)
	src.refresh(f)

	writeFile(t, dsFile, strings.Replace(clickDataStructure, "maxLength: 10", "maxLength: 255", 1))
	got := src.refresh(f)

	if diff := cmp.Diff([]schemaKey{clickKey}, got.updated, cmp.AllowUnexported(schemaKey{})); diff != "" {
		t.Fatal(diff)
	}
	_, body, _ := get(t, f.handler(), "/schemas/com.acme/click/jsonschema/1-0-2")
	if !strings.Contains(body, `"maxLength":255`) {
		t.Fatalf("body=%s", body)
	}
}

func TestRefresh_KeepsServingLastValidVersions(t *testing.T) {
	src, f, dsFile := loadedSources(t)
	src.refresh(f)

	writeFile(t, dsFile, clickDataStructure+"  : : broken")
	got := src.refresh(f)

	if len(got.problems) != 1 || len(got.updated) != 0 || len(got.removed) != 0 {
		t.Fatalf("broken file: %+v", got)
	}
	code, _, _ := get(t, f.handler(), "/schemas/com.acme/click/jsonschema/1-0-2")
	if code != http.StatusOK {
		t.Fatalf("code=%d", code)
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
	src := sources{schemas: newWatched([]string{dir}, parseDataStructure)}
	f := newFeed(newIgluCentral(central.URL))

	got := src.refresh(f)
	if len(got.problems) != 1 || !strings.Contains(got.problems[0].Error(), "is already defined in") {
		t.Fatalf("problems=%v", got.problems)
	}

	for _, file := range []string{first, second} {
		err := os.Remove(file)
		if err != nil {
			t.Fatal(err)
		}
	}
	got = src.refresh(f)
	if diff := cmp.Diff([]schemaKey{clickKey}, got.removed, cmp.AllowUnexported(schemaKey{})); diff != "" {
		t.Fatal(diff)
	}
	code, _, _ := get(t, f.handler(), "/schemas/com.acme/click/jsonschema/1-0-2")
	if code != http.StatusNotFound {
		t.Fatalf("a removed data structure is still served: code=%d", code)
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
