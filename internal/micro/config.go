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
)

const (
	igluConfigPath      = "config/iglu.json"
	microConfigPath     = "config/micro.conf"
	eventSpecConfigPath = "config/enrichments/event_spec.json"
	eventSpecsFile      = "event-specs.json"

	microConfig = `enrich {
  assetsUpdatePeriod = "1 second"
}
`
)

func igluConfig(feedURL string) ([]byte, error) {
	return json.MarshalIndent(map[string]any{
		"schema": "iglu:com.snowplowanalytics.iglu/resolver-config/jsonschema/1-0-1",
		"data": map[string]any{
			"cacheSize": 0,
			"repositories": []any{
				map[string]any{
					"name":           "snowplow-cli",
					"priority":       0,
					"vendorPrefixes": []string{},
					"connection":     map[string]any{"http": map[string]any{"uri": feedURL}},
				},
			},
		},
	}, "", "  ")
}

func eventSpecConfig(feedURL string) ([]byte, error) {
	return json.MarshalIndent(map[string]any{
		"schema": "iglu:com.snowplowanalytics.snowplow.enrichments/event_spec_enrichment_config/jsonschema/1-0-0",
		"data": map[string]any{
			"name":    "event_spec_enrichment_config",
			"vendor":  "com.snowplowanalytics.snowplow.enrichments",
			"enabled": true,
			"parameters": map[string]any{
				"uri":      feedURL,
				"database": eventSpecsFile,
			},
		},
	}, "", "  ")
}

func configArchive(feedURL string) ([]byte, error) {
	iglu, err := igluConfig(feedURL)
	if err != nil {
		return nil, err
	}
	eventSpec, err := eventSpecConfig(feedURL)
	if err != nil {
		return nil, err
	}

	entries := []struct {
		name string
		body []byte
	}{
		{"config/", nil},
		{"config/enrichments/", nil},
		{igluConfigPath, iglu},
		{microConfigPath, []byte(microConfig)},
		{eventSpecConfigPath, eventSpec},
	}

	buf := new(bytes.Buffer)
	tw := tar.NewWriter(buf)
	for _, e := range entries {
		header := &tar.Header{Name: e.name, Mode: 0644, Size: int64(len(e.body)), Typeflag: tar.TypeReg}
		if e.body == nil {
			header.Mode = 0755
			header.Typeflag = tar.TypeDir
		}
		err = tw.WriteHeader(header)
		if err != nil {
			return nil, err
		}
		_, err = tw.Write(e.body)
		if err != nil {
			return nil, err
		}
	}
	err = tw.Close()
	if err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}
