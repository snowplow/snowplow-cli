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
	"archive/tar"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"testing"

	"github.com/google/go-cmp/cmp"
)

type archived struct {
	Dir  bool
	Mode int64
	Body string
}

func readArchive(t *testing.T, archive []byte) (map[string]archived, []string) {
	t.Helper()
	entries := map[string]archived{}
	var order []string
	reader := tar.NewReader(bytes.NewReader(archive))
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return entries, order
		}
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}
		entries[header.Name] = archived{Dir: header.Typeflag == tar.TypeDir, Mode: header.Mode, Body: string(body)}
		order = append(order, header.Name)
	}
}

func decode(t *testing.T, body string) map[string]any {
	t.Helper()
	var value map[string]any
	err := json.Unmarshal([]byte(body), &value)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func TestConfigArchive(t *testing.T) {
	archive, err := configArchive("http://host.docker.internal:4000")
	if err != nil {
		t.Fatal(err)
	}
	entries, order := readArchive(t, archive)

	wantOrder := []string{"config/", "config/enrichments/", "config/iglu.json", "config/micro.conf", "config/enrichments/event_spec.json"}
	if diff := cmp.Diff(wantOrder, order); diff != "" {
		t.Fatal(diff)
	}
	for _, dir := range []string{"config/", "config/enrichments/"} {
		if diff := cmp.Diff(archived{Dir: true, Mode: 0755}, entries[dir]); diff != "" {
			t.Fatalf("%s: %s", dir, diff)
		}
	}
	for _, file := range []string{"config/iglu.json", "config/micro.conf", "config/enrichments/event_spec.json"} {
		if entries[file].Dir || entries[file].Mode != 0644 {
			t.Fatalf("%s: %+v", file, entries[file])
		}
	}

	wantIglu := map[string]any{
		"schema": "iglu:com.snowplowanalytics.iglu/resolver-config/jsonschema/1-0-1",
		"data": map[string]any{
			"cacheSize": float64(0),
			"repositories": []any{map[string]any{
				"name":           "snowplow-cli",
				"priority":       float64(0),
				"vendorPrefixes": []any{},
				"connection":     map[string]any{"http": map[string]any{"uri": "http://host.docker.internal:4000"}},
			}},
		},
	}
	if diff := cmp.Diff(wantIglu, decode(t, entries["config/iglu.json"].Body)); diff != "" {
		t.Fatal(diff)
	}

	wantEventSpec := map[string]any{
		"schema": "iglu:com.snowplowanalytics.snowplow.enrichments/event_spec_enrichment_config/jsonschema/1-0-0",
		"data": map[string]any{
			"name":       "event_spec_enrichment_config",
			"vendor":     "com.snowplowanalytics.snowplow.enrichments",
			"enabled":    true,
			"parameters": map[string]any{"uri": "http://host.docker.internal:4000", "database": "event-specs.json"},
		},
	}
	if diff := cmp.Diff(wantEventSpec, decode(t, entries["config/enrichments/event_spec.json"].Body)); diff != "" {
		t.Fatal(diff)
	}

	if entries["config/micro.conf"].Body != "enrich {\n  assetsUpdatePeriod = \"1 second\"\n}\n" {
		t.Fatalf("micro.conf: %q", entries["config/micro.conf"].Body)
	}
}
