/*
Copyright (c) 2013-present Snowplow Analytics Ltd.
All rights reserved.
This software is made available by Snowplow Analytics, Ltd.,
under the terms of the Snowplow Limited Use License Agreement, Version 1.0
located at https://docs.snowplow.io/limited-use-license-1.0
BY INSTALLING, DOWNLOADING, ACCESSING, USING OR DISTRIBUTING ANY PORTION
OF THE SOFTWARE, YOU AGREE TO THE TERMS OF SUCH LICENSE AGREEMENT.
*/

package util

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/snowplow/snowplow-cli/internal/model"
)

func dataStructureInTest(schemaType string, name string, version string) string {
	return fmt.Sprintf(`apiVersion: v1
resourceType: data-structure
meta:
  hidden: false
  schemaType: %s
  customData: {}
data:
  $schema: http://iglucentral.com/schemas/com.snowplowanalytics.self-desc/schema/jsonschema/1-0-0#
  self:
    vendor: com.acme
    name: %s
    format: jsonschema
    version: %s
  type: object
  properties: {}
`, schemaType, name, version)
}

const dataProductWithRefsInTest = `apiVersion: v1
resourceType: data-product
resourceName: dbc68917-3bcb-4640-a165-483de5fc033c
data:
  name: checkout
  eventSpecifications:
    - resourceName: b57f712e-ee43-4e10-8b36-48a0f6f2e628
      name: Click
      event:
        source:
          $ref: ../data-structures/com.acme/click.yaml
        schema:
          type: object
      entities:
        tracked:
          - source:
              $ref: ../data-structures/com.acme/product.json
            minCardinality: 1
          - source: iglu:com.acme/other/jsonschema/1-0-0
        enriched:
          - source:
              $ref: ../data-structures/com.acme/user.yaml
    - resourceName: 0d5aa4a0-92e2-499d-98ff-848ea2d81cd8
      name: View
      event:
        source: iglu:com.acme/view/jsonschema/3-0-0
`

const sourceAppWithRefsInTest = `{
  "apiVersion": "v1",
  "resourceType": "source-application",
  "resourceName": "c7d94a99-16d0-4402-8b4f-4ba2262e5656",
  "data": {
    "name": "web",
    "appIds": ["web"],
    "entities": {
      "tracked": [{ "source": { "$ref": "../../data-structures/com.acme/user.yaml" }, "minCardinality": 1 }],
      "enriched": [{ "source": { "$ref": "../../data-structures/com.acme/product.json" } }]
    }
  }
}`

const productDataStructureJsonInTest = `{
  "apiVersion": "v1",
  "resourceType": "data-structure",
  "meta": { "hidden": false, "schemaType": "entity", "customData": {} },
  "data": {
    "$schema": "http://iglucentral.com/schemas/com.snowplowanalytics.self-desc/schema/jsonschema/1-0-0#",
    "self": { "vendor": "com.acme", "name": "product", "format": "jsonschema", "version": "2-0-0" },
    "type": "object"
  }
}`

func sourceAtInTest(t *testing.T, resource map[string]any, keys ...any) any {
	t.Helper()
	return holderAtInTest(t, resource, keys...)["source"]
}

func holderAtInTest(t *testing.T, resource map[string]any, keys ...any) map[string]any {
	t.Helper()
	var current any = resource
	for _, key := range keys {
		switch k := key.(type) {
		case string:
			object, ok := current.(map[string]any)
			if !ok {
				t.Fatalf("expected an object before %q, got %v", k, current)
			}
			current = object[k]
		case int:
			list, ok := current.([]any)
			if !ok || k >= len(list) {
				t.Fatalf("expected a list with item %d, got %v", k, current)
			}
			current = list[k]
		}
	}
	holder, ok := current.(map[string]any)
	if !ok {
		t.Fatalf("expected an object at %v, got %v", keys, current)
	}
	return holder
}

func Test_ResolveDataStructureRefs_ReplacesRefsWithIgluUris(t *testing.T) {
	dir := t.TempDir()
	writeInTest(t, filepath.Join(dir, "data-structures", "com.acme", "click.yaml"), dataStructureInTest("event", "click", "1-0-2"))
	writeInTest(t, filepath.Join(dir, "data-structures", "com.acme", "user.yaml"), dataStructureInTest("entity", "user", "1-1-0"))
	writeInTest(t, filepath.Join(dir, "data-structures", "com.acme", "product.json"), productDataStructureJsonInTest)
	dpFile := filepath.Join(dir, "data-products", "checkout.yaml")
	saFile := filepath.Join(dir, "data-products", "source-apps", "web.json")
	writeInTest(t, dpFile, dataProductWithRefsInTest)
	writeInTest(t, saFile, sourceAppWithRefsInTest)

	files, err := MaybeResourcesfromPaths([]string{filepath.Join(dir, "data-products")})
	if err != nil {
		t.Fatal(err)
	}
	localByFile, problems := ResolveDataStructureRefs(files, ReadDataStructureFile)
	if len(problems) != 0 {
		t.Fatalf("expected no problems, got %v", problems)
	}

	clickFile := filepath.Join(dir, "data-structures", "com.acme", "click.yaml")
	userFile := filepath.Join(dir, "data-structures", "com.acme", "user.yaml")
	productFile := filepath.Join(dir, "data-structures", "com.acme", "product.json")
	click := "iglu:com.acme/click/jsonschema/1-0-2 " + clickFile
	user := "iglu:com.acme/user/jsonschema/1-1-0 " + userFile
	product := "iglu:com.acme/product/jsonschema/2-0-0 " + productFile
	wantLocal := map[string]map[string]string{
		dpFile: {
			"/data/eventSpecifications/0/event/source":               click,
			"/data/eventSpecifications/0/entities/tracked/0/source":  product,
			"/data/eventSpecifications/0/entities/enriched/0/source": user,
		},
		saFile: {
			"/data/entities/tracked/0/source":  user,
			"/data/entities/enriched/0/source": product,
		},
	}
	gotLocal := map[string]map[string]string{}
	for file, local := range localByFile {
		gotLocal[file] = map[string]string{}
		for path, referenced := range local {
			gotLocal[file][path] = referenced.Uri + " " + referenced.File
			if referenced.DataStructure.Data["type"] != "object" || referenced.DataStructure.Data["$schema"] == nil || referenced.DataStructure.Meta.SchemaType == "" {
				t.Errorf("expected the whole data structure of the file for %s, got %v", path, referenced.DataStructure)
			}
		}
	}
	if !reflect.DeepEqual(gotLocal, wantLocal) {
		t.Errorf("unexpected local data structures\nwant: %v\ngot:  %v", wantLocal, gotLocal)
	}

	dp := files[dpFile]
	sa := files[saFile]
	got := []any{
		sourceAtInTest(t, dp, "data", "eventSpecifications", 0, "event"),
		sourceAtInTest(t, dp, "data", "eventSpecifications", 0, "entities", "tracked", 0),
		sourceAtInTest(t, dp, "data", "eventSpecifications", 0, "entities", "tracked", 1),
		sourceAtInTest(t, dp, "data", "eventSpecifications", 0, "entities", "enriched", 0),
		sourceAtInTest(t, dp, "data", "eventSpecifications", 1, "event"),
		sourceAtInTest(t, sa, "data", "entities", "tracked", 0),
		sourceAtInTest(t, sa, "data", "entities", "enriched", 0),
	}
	want := []any{
		"iglu:com.acme/click/jsonschema/1-0-2",
		"iglu:com.acme/product/jsonschema/2-0-0",
		"iglu:com.acme/other/jsonschema/1-0-0",
		"iglu:com.acme/user/jsonschema/1-1-0",
		"iglu:com.acme/view/jsonschema/3-0-0",
		"iglu:com.acme/user/jsonschema/1-1-0",
		"iglu:com.acme/product/jsonschema/2-0-0",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("unexpected sources\nwant: %v\ngot:  %v", want, got)
	}

	event := holderAtInTest(t, dp, "data", "eventSpecifications", 0, "event")
	if _, kept := event["schema"]; !kept {
		t.Errorf("expected the rules next to a resolved source to be kept, got %v", event)
	}
}

func Test_ResolveDataStructureRefs_ReportsProblems(t *testing.T) {
	eventSpec := `apiVersion: v1
resourceType: data-product
data:
  eventSpecifications:
    - name: Click
      event:
        source: %s
`
	entitySpec := `apiVersion: v1
resourceType: data-product
data:
  eventSpecifications:
    - name: Click
      entities:
        tracked:
          - source: iglu:com.acme/other/jsonschema/1-0-0
          - source: %s
`
	sourceApp := `apiVersion: v1
resourceType: source-application
data:
  entities:
    enriched:
      - source: %s
`
	eventPath := "/data/eventSpecifications/0/event/source"
	singleRef := "a source is an iglu uri or a single `$ref` to a data structure file"

	cases := []struct {
		name     string
		template string
		source   string
		path     string
		message  string
	}{
		{"missing file", eventSpec, "{$ref: ../ds/missing.yaml}", eventPath, "data structure file ../ds/missing.yaml not found"},
		{"not a data structure", eventSpec, "{$ref: ./dp.yaml}", eventPath, "./dp.yaml is not a data structure file"},
		{"other extension", eventSpec, "{$ref: ../ds/notes.txt}", eventPath, "../ds/notes.txt is not a data structure file"},
		{"entity used as event", eventSpec, "{$ref: ../ds/user.yaml}", eventPath, `../ds/user.yaml has schemaType "entity", but it is used as an event`},
		{"event used as entity", entitySpec, "{$ref: ../ds/click.yaml}", "/data/eventSpecifications/0/entities/tracked/1/source", `../ds/click.yaml has schemaType "event", but it is used as an entity`},
		{"event used as source app entity", sourceApp, "{$ref: ../ds/click.yaml}", "/data/entities/enriched/0/source", `../ds/click.yaml has schemaType "event", but it is used as an entity`},
		{"no version", eventSpec, "{$ref: ../ds/no-version.yaml}", eventPath, "../ds/no-version.yaml has no valid vendor, name, format or version in `self`"},
		{"no vendor", eventSpec, "{$ref: ../ds/no-vendor.yaml}", eventPath, "../ds/no-vendor.yaml has no valid vendor, name, format or version in `self`"},
		{"no name", eventSpec, "{$ref: ../ds/no-name.yaml}", eventPath, "../ds/no-name.yaml has no valid vendor, name, format or version in `self`"},
		{"no format", eventSpec, "{$ref: ../ds/no-format.yaml}", eventPath, "../ds/no-format.yaml has no valid vendor, name, format or version in `self`"},
		{"version that is not an iglu version", eventSpec, "{$ref: ../ds/bad-version.yaml}", eventPath, "../ds/bad-version.yaml has no valid vendor, name, format or version in `self`"},
		{"vendor with a slash", eventSpec, "{$ref: ../ds/bad-vendor.yaml}", eventPath, "../ds/bad-vendor.yaml has no valid vendor, name, format or version in `self`"},
		{"absolute path", eventSpec, "{$ref: ABSOLUTE}", eventPath, "ABSOLUTE is an absolute path, a `$ref` is relative to the file it is in"},
		{"extra key", eventSpec, "{$ref: ../ds/click.yaml, version: 1-0-0}", eventPath, singleRef},
		{"ref is not a string", eventSpec, "{$ref: 5}", eventPath, singleRef},
		{"empty ref", eventSpec, `{$ref: ""}`, eventPath, singleRef},
		{"no ref", eventSpec, "{file: ../ds/click.yaml}", eventPath, singleRef},
		{"a folder", eventSpec, "{$ref: ../ds}", eventPath, "could not read data structure file ../ds: "},
		{"broken yaml", eventSpec, "{$ref: ../ds/broken.yaml}", eventPath, "could not read data structure file ../ds/broken.yaml: "},
		{"self is not an object", eventSpec, "{$ref: ../ds/bad-self.yaml}", eventPath, "could not read data structure file ../ds/bad-self.yaml: "},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			click := dataStructureInTest("event", "click", "1-0-0")
			writeInTest(t, filepath.Join(dir, "ds", "click.yaml"), click)
			writeInTest(t, filepath.Join(dir, "ds", "user.yaml"), dataStructureInTest("entity", "user", "1-0-0"))
			writeInTest(t, filepath.Join(dir, "ds", "notes.txt"), click)
			writeInTest(t, filepath.Join(dir, "ds", "no-version.yaml"), strings.Replace(click, "    version: 1-0-0\n", "", 1))
			writeInTest(t, filepath.Join(dir, "ds", "no-vendor.yaml"), strings.Replace(click, "    vendor: com.acme\n", "", 1))
			writeInTest(t, filepath.Join(dir, "ds", "no-name.yaml"), strings.Replace(click, "    name: click\n", "", 1))
			writeInTest(t, filepath.Join(dir, "ds", "no-format.yaml"), strings.Replace(click, "    format: jsonschema\n", "", 1))
			writeInTest(t, filepath.Join(dir, "ds", "bad-version.yaml"), strings.Replace(click, "version: 1-0-0", "version: latest", 1))
			writeInTest(t, filepath.Join(dir, "ds", "bad-vendor.yaml"), strings.Replace(click, "vendor: com.acme", "vendor: com/acme", 1))
			writeInTest(t, filepath.Join(dir, "ds", "broken.yaml"), "resourceType: [data-structure\n")
			writeInTest(t, filepath.Join(dir, "ds", "bad-self.yaml"), "resourceType: data-structure\ndata:\n  self: nope\n")
			dpFile := filepath.Join(dir, "tracking", "dp.yaml")
			absolute := filepath.Join(dir, "ds", "click.yaml")
			c.source = strings.ReplaceAll(c.source, "ABSOLUTE", absolute)
			c.message = strings.ReplaceAll(c.message, "ABSOLUTE", absolute)
			writeInTest(t, dpFile, fmt.Sprintf(c.template, c.source))

			files, err := MaybeResourcesfromPaths([]string{filepath.Join(dir, "tracking")})
			if err != nil {
				t.Fatal(err)
			}
			_, problems := ResolveDataStructureRefs(files, ReadDataStructureFile)

			if len(problems) != 1 {
				t.Fatalf("expected one problem, got %v", problems)
			}
			got := problems[0]
			if got.File != dpFile || got.Path != c.path || !strings.HasPrefix(got.Message, c.message) {
				t.Errorf("unexpected problem\nwant: %s %s %s\ngot:  %s %s %s", dpFile, c.path, c.message, got.File, got.Path, got.Message)
			}
			if strings.HasSuffix(c.message, ": ") && len(got.Message) == len(c.message) {
				t.Errorf("expected the cause after %q, got %q", c.message, got.Message)
			}
		})
	}
}

func Test_ResolveDataStructureRefs_KeepsAnUnresolvedRefAndGoesOn(t *testing.T) {
	dir := t.TempDir()
	writeInTest(t, filepath.Join(dir, "ds", "click.yaml"), dataStructureInTest("event", "click", "1-0-0"))
	first := filepath.Join(dir, "tracking", "a.yaml")
	second := filepath.Join(dir, "tracking", "b.yaml")
	writeInTest(t, first, `resourceType: data-product
data:
  eventSpecifications:
    - event:
        source: {$ref: ../ds/missing-one.yaml}
    - event:
        source: {$ref: ../ds/click.yaml}
    - event:
        source: {$ref: ../ds/missing-two.yaml}
`)
	writeInTest(t, second, `resourceType: data-product
data:
  eventSpecifications:
    - event:
        source: {$ref: ../ds/missing-three.yaml}
`)

	files, err := MaybeResourcesfromPaths([]string{filepath.Join(dir, "tracking")})
	if err != nil {
		t.Fatal(err)
	}
	localByFile, problems := ResolveDataStructureRefs(files, ReadDataStructureFile)

	resolved := localByFile[first]["/data/eventSpecifications/1/event/source"]
	if len(localByFile) != 1 || len(localByFile[first]) != 1 || resolved.Uri != "iglu:com.acme/click/jsonschema/1-0-0" {
		t.Errorf("expected only the resolved data structure to be local, and only to the file that references it, got %v", localByFile)
	}
	want := DataStructureRefProblems{
		{File: first, Path: "/data/eventSpecifications/0/event/source", Message: "data structure file ../ds/missing-one.yaml not found"},
		{File: first, Path: "/data/eventSpecifications/2/event/source", Message: "data structure file ../ds/missing-two.yaml not found"},
		{File: second, Path: "/data/eventSpecifications/0/event/source", Message: "data structure file ../ds/missing-three.yaml not found"},
	}
	if !reflect.DeepEqual(problems, want) {
		t.Errorf("unexpected problems\nwant: %v\ngot:  %v", want, problems)
	}
	if got := sourceAtInTest(t, files[first], "data", "eventSpecifications", 1, "event"); got != "iglu:com.acme/click/jsonschema/1-0-0" {
		t.Errorf("expected the valid ref to be resolved, got %v", got)
	}
	unresolved := sourceAtInTest(t, files[first], "data", "eventSpecifications", 0, "event")
	if !reflect.DeepEqual(unresolved, map[string]any{"$ref": "../ds/missing-one.yaml"}) {
		t.Errorf("expected the unresolved ref to be left as it was, got %v", unresolved)
	}
}

func Test_ResolveDataStructureRefs_ReadsEachFileOnce(t *testing.T) {
	dir := t.TempDir()
	writeInTest(t, filepath.Join(dir, "ds", "click.yaml"), dataStructureInTest("event", "click", "1-0-0"))
	spec := "resourceType: data-product\ndata:\n  eventSpecifications:\n    - event:\n        source: {$ref: %s}\n    - event:\n        source: {$ref: %s}\n"
	writeInTest(t, filepath.Join(dir, "tracking", "a.yaml"), fmt.Sprintf(spec, "../ds/click.yaml", "../ds/./click.yaml"))
	writeInTest(t, filepath.Join(dir, "tracking", "nested", "b.yaml"), fmt.Sprintf(spec, "../../ds/click.yaml", "../../ds/missing.yaml"))
	writeInTest(t, filepath.Join(dir, "tracking", "nested", "c.yaml"), fmt.Sprintf(spec, "../../ds/missing.yaml", "../../ds/click.yaml"))

	files, err := MaybeResourcesfromPaths([]string{filepath.Join(dir, "tracking")})
	if err != nil {
		t.Fatal(err)
	}
	reads := map[string]int{}
	_, problems := ResolveDataStructureRefs(files, func(file string) (*model.DataStructure, error) {
		reads[file]++
		return ReadDataStructureFile(file)
	})

	want := map[string]int{filepath.Join(dir, "ds", "click.yaml"): 1, filepath.Join(dir, "ds", "missing.yaml"): 1}
	if !reflect.DeepEqual(reads, want) {
		t.Errorf("expected each file to be read once\nwant: %v\ngot:  %v", want, reads)
	}
	if len(problems) != 2 || problems[0].Message != problems[1].Message || problems[0].Message != "data structure file ../../ds/missing.yaml not found" {
		t.Errorf("expected the missing file to be reported for both refs, got %v", problems)
	}
}

func Test_ResolveDataStructureRefs_ReportsFilesWithTheSameSchemaKeyThatDiffer(t *testing.T) {
	dir := t.TempDir()
	click := dataStructureInTest("event", "click", "1-0-0")
	writeInTest(t, filepath.Join(dir, "ds", "click.yaml"), click)
	writeInTest(t, filepath.Join(dir, "ds", "copy.yaml"), click)
	limited := strings.Replace(click, "properties: {}", "properties: {count: {type: number, maximum: 5}}", 1)
	writeInTest(t, filepath.Join(dir, "ds", "limited.yaml"), strings.Replace(limited, "name: click", "name: limited", 1))
	writeInTest(t, filepath.Join(dir, "ds", "limited-copy.yaml"), strings.Replace(strings.Replace(limited, "maximum: 5", "maximum: 5.0", 1), "name: click", "name: limited", 1))
	writeInTest(t, filepath.Join(dir, "ds", "other.yaml"), strings.Replace(click, "properties: {}", "properties: {label: {type: string}}", 1))
	writeInTest(t, filepath.Join(dir, "ds", "hidden.yaml"), strings.Replace(click, "hidden: false", "hidden: true", 1))
	if err := os.Symlink("click.yaml", filepath.Join(dir, "ds", "link.yaml")); err != nil {
		t.Fatal(err)
	}
	var spec strings.Builder
	spec.WriteString("resourceType: data-product\ndata:\n  eventSpecifications:\n")
	for _, ref := range []string{"../ds/click.yaml", "../ds/./click.yaml", "../ds/link.yaml", "../ds/copy.yaml", "../ds/other.yaml", "../ds/hidden.yaml", "../ds/limited.yaml", "../ds/limited-copy.yaml"} {
		fmt.Fprintf(&spec, "    - event:\n        source: {$ref: %s}\n", ref)
	}
	all := filepath.Join(dir, "tracking", "all.yaml")
	writeInTest(t, all, spec.String())
	onlyOther := filepath.Join(dir, "tracking", "only-other.yaml")
	writeInTest(t, onlyOther, "resourceType: data-product\ndata:\n  eventSpecifications:\n    - event:\n        source: {$ref: ../ds/other.yaml}\n")

	files, err := MaybeResourcesfromPaths([]string{filepath.Join(dir, "tracking")})
	if err != nil {
		t.Fatal(err)
	}
	localByFile, problems := ResolveDataStructureRefs(files, ReadDataStructureFile)

	want := DataStructureRefProblems{
		{File: all, Path: "/data/eventSpecifications/4/event/source", Message: "other.yaml is iglu:com.acme/click/jsonschema/1-0-0, the same as ../ds/click.yaml, but they differ"},
		{File: all, Path: "/data/eventSpecifications/5/event/source", Message: "hidden.yaml is iglu:com.acme/click/jsonschema/1-0-0, the same as ../ds/click.yaml, but they differ"},
	}
	if !reflect.DeepEqual(problems, want) {
		t.Errorf("unexpected problems\nwant: %v\ngot:  %v", want, problems)
	}
	if len(localByFile[all]) != 6 {
		t.Errorf("expected the same file, a link to it, an identical copy and a copy with the same numbers written differently to be accepted, got %v", localByFile[all])
	}
	if localByFile[onlyOther]["/data/eventSpecifications/0/event/source"].File != filepath.Join(dir, "ds", "other.yaml") {
		t.Errorf("expected another file to keep its own reference, got %v", localByFile[onlyOther])
	}
}

func Test_ResolveDataStructureRefs_LeavesOtherShapesAlone(t *testing.T) {
	ref := func() map[string]any { return map[string]any{"$ref": "../ds/missing.yaml"} }
	files := map[string]map[string]any{
		"/t/no-data.yaml":       {"resourceType": DataProductResourceType},
		"/t/data-is-text.yaml":  {"resourceType": DataProductResourceType, "data": "nope"},
		"/t/specs-is-text.yaml": {"resourceType": DataProductResourceType, "data": map[string]any{"eventSpecifications": "nope"}},
		"/t/spec-is-text.yaml":  {"resourceType": DataProductResourceType, "data": map[string]any{"eventSpecifications": []any{"nope"}}},
		"/t/odd-parts.yaml": {"resourceType": DataProductResourceType, "data": map[string]any{"eventSpecifications": []any{
			map[string]any{"event": "nope", "entities": "nope"},
			map[string]any{"event": map[string]any{"source": 5}, "entities": map[string]any{"tracked": "nope", "enriched": []any{"nope"}}},
		}}},
		"/t/sa-no-entities.yaml": {"resourceType": SourceApplicationResourceType, "data": map[string]any{}},
		"/t/other-type.yaml":     {"resourceType": "something-else", "data": map[string]any{"eventSpecifications": []any{map[string]any{"event": map[string]any{"source": ref()}}}}},
		"/t/no-type.yaml":        {"data": map[string]any{"entities": map[string]any{"tracked": []any{map[string]any{"source": ref()}}}}},
	}

	_, problems := ResolveDataStructureRefs(files, func(file string) (*model.DataStructure, error) {
		t.Errorf("did not expect %s to be read", file)
		return nil, os.ErrNotExist
	})

	if len(problems) != 0 {
		t.Errorf("expected no problems, got %v", problems)
	}
	kept := sourceAtInTest(t, files["/t/other-type.yaml"], "data", "eventSpecifications", 0, "event")
	if !reflect.DeepEqual(kept, ref()) {
		t.Errorf("expected a ref in an unknown resource to be left as it was, got %v", kept)
	}
}

func Test_DataStructureRefProblems_Err(t *testing.T) {
	if err := (DataStructureRefProblems{}).Err(); err != nil {
		t.Errorf("expected no error without problems, got %v", err)
	}

	err := DataStructureRefProblems{
		{File: "/t/a.yaml", Path: "/data/eventSpecifications/0/event/source", Message: "first"},
		{File: "/t/b.yaml", Path: "/data/entities/tracked/1/source", Message: "second"},
	}.Err()
	want := "/t/a.yaml: /data/eventSpecifications/0/event/source: first\n/t/b.yaml: /data/entities/tracked/1/source: second"
	if err == nil || err.Error() != want {
		t.Errorf("unexpected error\nwant: %s\ngot:  %v", want, err)
	}
}

func Test_IsIgluUri(t *testing.T) {
	cases := map[string]bool{
		"iglu:com.acme/click/jsonschema/1-0-0":        true,
		"iglu:com.acme-inc/click_2/jsonschema/10-2-3": true,
		"com.acme/click/jsonschema/1-0-0":             false,
		"iglu:com.acme/click/jsonschema/latest":       false,
		"iglu:com.acme/click/jsonschema/1-0":          false,
		"iglu:com.acme/click/1-0-0":                   false,
		"iglu:com/acme/click/jsonschema/1-0-0":        false,
		"iglu:com.acme/click/jsonschema/1-0-0-rc1":    false,
		"see iglu:com.acme/click/jsonschema/1-0-0":    false,
		"": false,
	}
	for uri, want := range cases {
		if got := IsIgluUri(uri); got != want {
			t.Errorf("IsIgluUri(%q) = %v, want %v", uri, got, want)
		}
	}
}
