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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/snowplow/snowplow-cli/internal/console"
)

const clickDataStructure = `apiVersion: v1
resourceType: data-structure
meta:
  hidden: false
  schemaType: event
  customData: {}
data:
  $schema: http://iglucentral.com/schemas/com.snowplowanalytics.self-desc/schema/jsonschema/1-0-0#
  self:
    vendor: com.acme
    name: click
    format: jsonschema
    version: 1-0-2
  type: object
  properties:
    label:
      type: string
      maxLength: 10
`

func TestParseDataStructure(t *testing.T) {
	file := filepath.Join(t.TempDir(), "click.yaml")
	writeFile(t, file, clickDataStructure)

	got, found, err := parseDataStructure(file)
	if err != nil || !found {
		t.Fatalf("found=%v err=%v", found, err)
	}
	if got.key.uri() != "iglu:com.acme/click/jsonschema/1-0-2" {
		t.Fatalf("key=%v", got.key)
	}

	var body map[string]any
	err = json.Unmarshal(got.body, &body)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"$schema": "http://iglucentral.com/schemas/com.snowplowanalytics.self-desc/schema/jsonschema/1-0-0#",
		"self":    map[string]any{"vendor": "com.acme", "name": "click", "format": "jsonschema", "version": "1-0-2"},
		"type":    "object",
		"properties": map[string]any{
			"label": map[string]any{"type": "string", "maxLength": float64(10)},
		},
	}
	if diff := cmp.Diff(want, body); diff != "" {
		t.Fatal(diff)
	}
}

func TestParseDataStructure_Json(t *testing.T) {
	file := filepath.Join(t.TempDir(), "click.json")
	writeFile(t, file, `{"apiVersion":"v1","resourceType":"data-structure","meta":{"hidden":false,"schemaType":"entity","customData":{}},
		"data":{"$schema":"http://iglucentral.com/schemas/com.snowplowanalytics.self-desc/schema/jsonschema/1-0-0#","self":{"vendor":"com.acme","name":"user","format":"jsonschema","version":"2-0-0"},"type":"object"}}`)

	got, found, err := parseDataStructure(file)
	if err != nil || !found || got.key.uri() != "iglu:com.acme/user/jsonschema/2-0-0" {
		t.Fatalf("got=%v found=%v err=%v", got.key, found, err)
	}
}

func TestParseDataStructure_SkipsOtherResources(t *testing.T) {
	file := filepath.Join(t.TempDir(), "plan.yaml")
	writeFile(t, file, "apiVersion: v1\nresourceType: data-product\nresourceName: x\ndata:\n  name: Plan\n")

	_, found, err := parseDataStructure(file)
	if found || err != nil {
		t.Fatalf("found=%v err=%v", found, err)
	}
}

func TestParseDataStructure_RejectsInvalidFiles(t *testing.T) {
	cases := map[string]string{
		"broken yaml":     "apiVersion: v1\n  : : broken",
		"missing version": strings.Replace(clickDataStructure, "    version: 1-0-2\n", "", 1),
		"missing meta":    strings.Replace(clickDataStructure, "meta:\n  hidden: false\n  schemaType: event\n  customData: {}\n", "", 1),
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "click.yaml")
			writeFile(t, file, content)

			_, found, err := parseDataStructure(file)
			if found || err == nil {
				t.Fatalf("found=%v err=%v", found, err)
			}
			if !strings.Contains(err.Error(), "click.yaml") {
				t.Fatalf("the error does not name the file: %v", err)
			}
		})
	}
}

func TestDataStructureEditsKeepLastValidSchema(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "click.yaml")
	w := newWatched([]string{dir}, parseDataStructure)
	writeFile(t, file, clickDataStructure)
	if changed, problems := w.poll(); !changed || len(problems) != 0 {
		t.Fatalf("initial load: changed=%v problems=%v", changed, problems)
	}
	original := w.good[file]
	for _, edit := range []string{
		strings.Replace(clickDataStructure, "version: 1-0-2", "version: 1-0-", 1),
		strings.Replace(clickDataStructure, "resourceType: data-structure\n", "", 1),
		strings.Replace(clickDataStructure, "maxLength: 10", "maxLength: nope", 1),
		strings.Replace(clickDataStructure, "resourceType: data-structure", "resourceType: data-structur", 1),
	} {
		writeFile(t, file, edit)
		changed, problems := w.poll()
		if changed || len(problems) != 1 || !strings.Contains(problems[0].Error(), file) {
			t.Fatalf("invalid edit: changed=%v problems=%v", changed, problems)
		}
		if diff := cmp.Diff(original, w.good[file], cmp.AllowUnexported(schema{}, schemaKey{})); diff != "" {
			t.Fatal(diff)
		}
	}
}

func TestBuildCatalog_FirstFileWinsOnDuplicates(t *testing.T) {
	key := schemaKey{vendor: "com.acme", name: "click", format: "jsonschema", version: "1-0-0"}
	otherKey := schemaKey{vendor: "com.acme", name: "view", format: "jsonschema", version: "1-0-0"}
	w := newWatched[schema](nil, nil)
	w.good["a.yaml"] = schema{key: key, body: []byte("first")}
	w.good["b.yaml"] = schema{key: key, body: []byte("second")}
	w.good["c.yaml"] = schema{key: otherKey, body: []byte("third")}

	got, problems := buildCatalog(w)

	want := catalog{key: []byte("first"), otherKey: []byte("third")}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatal(diff)
	}
	if len(problems) != 1 || problems[0].Error() != "b.yaml: iglu:com.acme/click/jsonschema/1-0-0 is already defined in a.yaml" {
		t.Fatalf("problems=%v", problems)
	}
}

func TestChangesSince(t *testing.T) {
	key := func(name string) schemaKey {
		return schemaKey{vendor: "com.acme", name: name, format: "jsonschema", version: "1-0-0"}
	}
	previous := catalog{key("same"): []byte("a"), key("edited"): []byte("b"), key("gone_b"): []byte("c"), key("gone_a"): []byte("d")}
	current := catalog{key("same"): []byte("a"), key("edited"): []byte("b2"), key("new"): []byte("e")}

	updated, removed := current.changesSince(previous)

	if diff := cmp.Diff([]schemaKey{key("edited"), key("new")}, updated, cmp.AllowUnexported(schemaKey{})); diff != "" {
		t.Fatal(diff)
	}
	if diff := cmp.Diff([]schemaKey{key("gone_a"), key("gone_b")}, removed, cmp.AllowUnexported(schemaKey{})); diff != "" {
		t.Fatal(diff)
	}
}

func consoleStub(t *testing.T, path string, status int, body string) *console.ApiClient {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != path {
			t.Errorf("unexpected Console path %s", r.URL.Path)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return &console.ApiClient{Http: server.Client(), Jwt: "token", BaseUrl: server.URL, OrgId: "org"}
}

func TestPublishedCatalog(t *testing.T) {
	client := consoleStub(t, "/data-structures/v1/schemas/versions", http.StatusOK, `[
		{"$schema":"s","self":{"vendor":"com.acme","name":"click","format":"jsonschema","version":"1-0-0"},"type":"object"},
		{"$schema":"s","self":{"vendor":"com.acme","name":"click","format":"jsonschema","version":"1-0-1"},"type":"object","properties":{"label":{"type":"string"}}}
	]`)

	got, err := publishedCatalog(t.Context(), client)
	if err != nil {
		t.Fatal(err)
	}

	old := schemaKey{vendor: "com.acme", name: "click", format: "jsonschema", version: "1-0-0"}
	current := schemaKey{vendor: "com.acme", name: "click", format: "jsonschema", version: "1-0-1"}
	if len(got) != 2 || !strings.Contains(string(got[current]), `"label"`) || strings.Contains(string(got[old]), `"label"`) {
		t.Fatalf("catalog: %s", got)
	}
	var body map[string]any
	err = json.Unmarshal(got[old], &body)
	if err != nil || body["type"] != "object" {
		t.Fatalf("body=%v err=%v", body, err)
	}
}

func TestPublishedCatalog_FailsWhenConsoleDoes(t *testing.T) {
	client := consoleStub(t, "/data-structures/v1/schemas/versions", http.StatusForbidden, `{"message":"no"}`)

	got, err := publishedCatalog(t.Context(), client)
	if err == nil || got != nil {
		t.Fatalf("got=%v err=%v", got, err)
	}
}
