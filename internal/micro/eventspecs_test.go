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
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/snowplow/snowplow-cli/internal/util"
)

const shopDataProduct = `apiVersion: v1
resourceType: data-product
resourceName: 7465b303-a303-41b1-94f0-0093bc7e8c7e
data:
  name: Shop
  sourceApplications: []
  eventSpecifications:
    - resourceName: 5ff9aa72-0f6f-4fa7-8b6e-760fd9eb4d58
      name: Click buy
      version: 3
      event:
        source: iglu:com.acme/click/jsonschema/1-0-0
        schema:
          $schema: http://json-schema.org/draft-04/schema#
          type: object
          properties:
            label:
              type: string
              enum:
                - buy
          additionalProperties: false
      entities:
        tracked:
          - source: iglu:com.acme/product/jsonschema/1-0-0
            minCardinality: 1
            maxCardinality: 5
            schema:
              type: object
              properties:
                sku:
                  type: string
              required:
                - sku
              additionalProperties: false
          - source: iglu:com.acme/user/jsonschema/1-0-0
        enriched:
          - source: iglu:com.acme/geo/jsonschema/1-0-0
    - resourceName: 11111111-0f6f-4fa7-8b6e-760fd9eb4d58
      name: Not designed yet
      entities:
        tracked: []
        enriched: []
    - resourceName: 22222222-0f6f-4fa7-8b6e-760fd9eb4d58
      name: View
      event:
        source: iglu:com.acme/view/jsonschema/1-0-0
      entities:
        tracked: []
        enriched: []
`

func TestParseDataProduct(t *testing.T) {
	file := filepath.Join(t.TempDir(), "shop.yaml")
	writeFile(t, file, shopDataProduct)

	got, found, err := parseDataProduct(file, util.ReadDataStructureFile)
	if err != nil || !found {
		t.Fatalf("found=%v err=%v", found, err)
	}

	want := []eventSpec{
		{
			ID:        "5ff9aa72-0f6f-4fa7-8b6e-760fd9eb4d58",
			Name:      "Click buy",
			Version:   new(3),
			SchemaKey: "iglu:com.acme/click/jsonschema/1-0-0",
			Constraint: map[string]any{
				"$schema":              "http://json-schema.org/draft-04/schema#",
				"type":                 "object",
				"properties":           map[string]any{"label": map[string]any{"type": "string", "enum": []any{"buy"}}},
				"additionalProperties": true,
			},
			Entities: []eventSpecEntity{
				{
					SchemaKey:      "iglu:com.acme/product/jsonschema/1-0-0",
					MinCardinality: new(1),
					MaxCardinality: new(5),
					Constraint: map[string]any{
						"type":                 "object",
						"properties":           map[string]any{"sku": map[string]any{"type": "string"}},
						"required":             []any{"sku"},
						"additionalProperties": true,
					},
				},
				{SchemaKey: "iglu:com.acme/user/jsonschema/1-0-0"},
			},
		},
		{
			ID:        "22222222-0f6f-4fa7-8b6e-760fd9eb4d58",
			Name:      "View",
			SchemaKey: "iglu:com.acme/view/jsonschema/1-0-0",
			Entities:  []eventSpecEntity{},
		},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatal(diff)
	}
}

func TestParseDataProduct_ResolvesDataStructureRefs(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "data-structures", "click.yaml"), clickDataStructure)
	file := filepath.Join(dir, "data-products", "shop.yaml")
	writeFile(t, file, strings.Replace(shopDataProduct, "source: iglu:com.acme/click/jsonschema/1-0-0", "source: {$ref: ../data-structures/click.yaml}", 1))

	got, found, err := parseDataProduct(file, util.ReadDataStructureFile)
	if err != nil || !found {
		t.Fatalf("found=%v err=%v", found, err)
	}

	if len(got) != 2 || got[0].SchemaKey != "iglu:com.acme/click/jsonschema/1-0-2" || got[0].Constraint == nil {
		t.Fatalf("expected the version of the referenced file and the rules kept, got %+v", got)
	}
}

func TestParseDataProduct_SkipsOtherResourcesWithRefs(t *testing.T) {
	file := filepath.Join(t.TempDir(), "app.yaml")
	writeFile(t, file, "apiVersion: v1\nresourceType: source-application\nresourceName: x\ndata:\n  name: Web\n  appIds: []\n  entities:\n    tracked:\n      - source: {$ref: ../missing.yaml}\n    enriched: []\n")

	got, found, err := parseDataProduct(file, util.ReadDataStructureFile)
	if found || err != nil || got != nil {
		t.Fatalf("got=%v found=%v err=%v", got, found, err)
	}
}

func TestParseDataProduct_SkipsOtherResources(t *testing.T) {
	file := filepath.Join(t.TempDir(), "app.yaml")
	writeFile(t, file, "apiVersion: v1\nresourceType: source-application\nresourceName: x\ndata:\n  name: Web\n  appIds: []\n")

	got, found, err := parseDataProduct(file, util.ReadDataStructureFile)
	if found || err != nil || got != nil {
		t.Fatalf("got=%v found=%v err=%v", got, found, err)
	}
}

func TestParseDataProduct_RejectsInvalidFiles(t *testing.T) {
	cases := map[string]struct {
		content string
		mention string
	}{
		"broken yaml": {
			content: "apiVersion: v1\n  : : broken",
			mention: "shop.yaml",
		},
		"fractional minimum": {
			content: strings.Replace(shopDataProduct, "minCardinality: 1", "minCardinality: 0.5", 1),
			mention: "/data/eventSpecifications/0/entities/tracked/0/minCardinality",
		},
		"fractional maximum": {
			content: strings.Replace(shopDataProduct, "maxCardinality: 5", "maxCardinality: 1.5", 1),
			mention: "/data/eventSpecifications/0/entities/tracked/0/maxCardinality",
		},
		"wrong shape": {
			content: strings.Replace(shopDataProduct, "  name: Shop\n", "", 1),
			mention: "name",
		},
		"rules that are not a schema": {
			content: strings.Replace(shopDataProduct, "            label:\n              type: string\n", "            label:\n              type: nonsense\n", 1),
			mention: "/data/eventSpecifications/0/event/schema",
		},
		"event rules that do not compile": {
			content: strings.Replace(shopDataProduct, "            label:\n              type: string\n", "            label:\n              $ref: '#/definitions/missing'\n", 1),
			mention: `event specification "Click buy": event rules`,
		},
		"entity rules that do not compile": {
			content: strings.Replace(shopDataProduct, "                sku:\n                  type: string\n", "                sku:\n                  $ref: '#/definitions/missing'\n", 1),
			mention: `event specification "Click buy": rules of entity iglu:com.acme/product/jsonschema/1-0-0`,
		},
		"event source with a version Iglu rejects": {
			content: strings.Replace(shopDataProduct, "iglu:com.acme/view/jsonschema/1-0-0", "iglu:com.acme/view/jsonschema/0-0-1", 1),
			mention: `event specification "View": iglu:com.acme/view/jsonschema/0-0-1 is not a valid schema reference`,
		},
		"entity source with a version Iglu rejects": {
			content: strings.Replace(shopDataProduct, "iglu:com.acme/user/jsonschema/1-0-0", "iglu:com.acme/user/jsonschema/1-00-0", 1),
			mention: `event specification "Click buy": iglu:com.acme/user/jsonschema/1-00-0 is not a valid schema reference`,
		},
		"ref to a data structure file that is not there": {
			content: strings.Replace(shopDataProduct, "source: iglu:com.acme/view/jsonschema/1-0-0", "source: {$ref: ../missing.yaml}", 1),
			mention: "/data/eventSpecifications/2/event/source: data structure file ../missing.yaml not found",
		},
		"rules with an invalid regex": {
			content: strings.Replace(shopDataProduct, "            label:\n              type: string\n", "            label:\n              type: string\n              pattern: '(['\n", 1),
			mention: "shop.yaml",
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "shop.yaml")
			writeFile(t, file, c.content)

			got, found, err := parseDataProduct(file, util.ReadDataStructureFile)
			if found || err == nil || got != nil {
				t.Fatalf("got=%v found=%v err=%v", got, found, err)
			}
			if !strings.Contains(err.Error(), "shop.yaml") || !strings.Contains(err.Error(), c.mention) {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestCollectEventSpecs_InFileOrder(t *testing.T) {
	w := newWatched[[]eventSpec](nil, nil)
	if got, problems := collectEventSpecs(w); got == nil || len(got) != 0 || len(problems) != 0 {
		t.Fatalf("want an empty list, got %#v and %v", got, problems)
	}

	w.good["b.yaml"] = []eventSpec{{ID: "3"}}
	w.good["a.yaml"] = []eventSpec{{ID: "1"}, {ID: "2"}}

	got, problems := collectEventSpecs(w)
	if diff := cmp.Diff([]eventSpec{{ID: "1"}, {ID: "2"}, {ID: "3"}}, got); diff != "" {
		t.Fatal(diff)
	}
	if len(problems) != 0 {
		t.Fatalf("problems=%v", problems)
	}
}

func TestCollectEventSpecs_FirstFileWinsOnDuplicateIds(t *testing.T) {
	w := newWatched[[]eventSpec](nil, nil)
	w.good["a.yaml"] = []eventSpec{{ID: "1", Name: "Original", Version: new(3)}, {ID: "2"}}
	w.good["b.yaml"] = []eventSpec{{ID: "1", Name: "Copy", Version: new(5)}, {ID: "3"}, {ID: "3", Name: "Twice"}}

	got, problems := collectEventSpecs(w)

	want := []eventSpec{{ID: "1", Name: "Original", Version: new(3)}, {ID: "2"}, {ID: "3"}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatal(diff)
	}
	if len(problems) != 2 ||
		problems[0].Error() != `b.yaml: event specification "Copy" (1) is already defined in a.yaml` ||
		problems[1].Error() != `b.yaml: event specification "Twice" (3) is already defined in b.yaml` {
		t.Fatalf("problems=%v", problems)
	}
}

func TestToConstraint_RejectsRulesMicroCannotCompile(t *testing.T) {
	rules := map[string]any{"type": "object", "properties": map[string]any{"label": map[string]any{"type": "string", "pattern": "(["}}}

	got, err := toConstraint(rules)
	if err == nil || got != nil {
		t.Fatalf("got=%v err=%v", got, err)
	}

	rules["properties"] = map[string]any{"label": map[string]any{"type": "string", "pattern": "^[a-z]+$"}}
	got, err = toConstraint(rules)
	if err != nil || got["additionalProperties"] != true {
		t.Fatalf("got=%v err=%v", got, err)
	}
	if _, changed := rules["additionalProperties"]; changed {
		t.Fatal("the rules read from the file were changed")
	}
}
