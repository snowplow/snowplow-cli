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
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/go-viper/mapstructure/v2"
	"github.com/santhosh-tekuri/jsonschema/v5"
	"github.com/snowplow/snowplow-cli/internal/console"
	"github.com/snowplow/snowplow-cli/internal/model"
	"github.com/snowplow/snowplow-cli/internal/util"
	"github.com/snowplow/snowplow-cli/internal/validation"
)

var igluKeyPattern = regexp.MustCompile(`^iglu:[a-zA-Z0-9-_.]+/[a-zA-Z0-9-_]+/[a-zA-Z0-9-_]+/[1-9][0-9]*(-(0|[1-9][0-9]*)){2}$`)

type eventSpec struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Version    *int              `json:"version,omitempty"`
	SchemaKey  string            `json:"schemaKey"`
	Constraint map[string]any    `json:"constraint,omitempty"`
	Entities   []eventSpecEntity `json:"entities"`
}

type eventSpecEntity struct {
	SchemaKey      string         `json:"schemaKey"`
	MinCardinality *int           `json:"minCardinality,omitempty"`
	MaxCardinality *int           `json:"maxCardinality,omitempty"`
	Constraint     map[string]any `json:"constraint,omitempty"`
}

type eventSpecsAsset struct {
	EventSpecs []any `json:"eventSpecs"`
}

type publishedSpec struct {
	ID      string `json:"id"`
	Version *int   `json:"version"`
	raw     json.RawMessage
}

func publishedEventSpecs(ctx context.Context, client *console.ApiClient) ([]publishedSpec, error) {
	payload, err := console.GetEventSpecEnrichPayload(ctx, client)
	if err != nil {
		return nil, err
	}

	specs := make([]publishedSpec, 0, len(payload))
	for _, raw := range payload {
		spec := publishedSpec{raw: raw}
		err = json.Unmarshal(raw, &spec)
		if err != nil {
			return nil, err
		}
		specs = append(specs, spec)
	}
	return specs, nil
}

func mergeEventSpecs(local []eventSpec, published []publishedSpec) []any {
	newestPublished := map[string]int{}
	for _, spec := range published {
		newest, known := newestPublished[spec.ID]
		if spec.Version != nil && (!known || *spec.Version > newest) {
			newestPublished[spec.ID] = *spec.Version
		}
	}

	merged := []any{}
	onDisk := map[string]*int{}
	for _, spec := range local {
		newest, known := newestPublished[spec.ID]
		if spec.Version == nil && known {
			spec.Version = new(newest + 1)
		}
		onDisk[spec.ID] = spec.Version
		merged = append(merged, spec)
	}
	for _, spec := range published {
		diskVersion, found := onDisk[spec.ID]
		if found && (spec.Version == nil || diskVersion == nil || *spec.Version >= *diskVersion) {
			continue
		}
		merged = append(merged, spec.raw)
	}
	return merged
}

func parseDataProduct(file string) ([]eventSpec, bool, error) {
	resources, err := util.MaybeResourcesfromPaths([]string{file})
	if err != nil {
		return nil, false, fmt.Errorf("%s: %w", file, err)
	}

	for _, resource := range resources {
		if resource["resourceType"] != util.DataProductResourceType {
			return nil, false, nil
		}
		shape, ok := validation.ValidateDPShape(resource)
		if !ok {
			return nil, false, fmt.Errorf("%s: %s", file, describeShapeErrors(shape))
		}
		var dp model.DataProduct
		err = mapstructure.Decode(resource, &dp)
		if err != nil {
			return nil, false, fmt.Errorf("%s: %w", file, err)
		}
		specs, err := toEventSpecs(dp)
		if err != nil {
			return nil, false, fmt.Errorf("%s: %w", file, err)
		}
		return specs, true, nil
	}

	return nil, false, nil
}

func describeShapeErrors(shape validation.DPValidations) string {
	var parts []string
	for _, path := range slices.Sorted(maps.Keys(shape.ErrorsWithPaths)) {
		parts = append(parts, fmt.Sprintf("%s: %s", path, strings.Join(shape.ErrorsWithPaths[path], ", ")))
	}
	return strings.Join(parts, "; ")
}

func toEventSpecs(dp model.DataProduct) ([]eventSpec, error) {
	specs := []eventSpec{}
	for _, es := range dp.Data.EventSpecifications {
		if es.Event.Source == "" {
			continue
		}
		if !igluKeyPattern.MatchString(es.Event.Source) {
			return nil, fmt.Errorf("event specification %q: %s is not a valid schema reference", es.Name, es.Event.Source)
		}
		constraint, err := toConstraint(es.Event.Schema)
		if err != nil {
			return nil, fmt.Errorf("event specification %q: event rules: %w", es.Name, err)
		}
		entities := []eventSpecEntity{}
		for _, entity := range es.Entities.Tracked {
			if !igluKeyPattern.MatchString(entity.Source) {
				return nil, fmt.Errorf("event specification %q: %s is not a valid schema reference", es.Name, entity.Source)
			}
			entityConstraint, err := toConstraint(entity.Schema)
			if err != nil {
				return nil, fmt.Errorf("event specification %q: rules of entity %s: %w", es.Name, entity.Source, err)
			}
			entities = append(entities, eventSpecEntity{
				SchemaKey:      entity.Source,
				MinCardinality: entity.MinCardinality,
				MaxCardinality: entity.MaxCardinality,
				Constraint:     entityConstraint,
			})
		}
		specs = append(specs, eventSpec{
			ID:         es.ResourceName,
			Name:       es.Name,
			Version:    es.Version,
			SchemaKey:  es.Event.Source,
			Constraint: constraint,
			Entities:   entities,
		})
	}
	return specs, nil
}

func toConstraint(rules map[string]any) (map[string]any, error) {
	if len(rules) == 0 {
		return nil, nil
	}
	constraint := maps.Clone(rules)
	constraint["additionalProperties"] = true

	body, err := json.Marshal(constraint)
	if err != nil {
		return nil, err
	}
	compiler := jsonschema.NewCompiler()
	compiler.Draft = jsonschema.Draft4
	err = compiler.AddResource("rules.json", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	_, err = compiler.Compile("rules.json")
	if err != nil {
		return nil, err
	}

	return constraint, nil
}

func collectEventSpecs(w *watched[[]eventSpec]) ([]eventSpec, []error) {
	specs := []eventSpec{}
	owners := map[string]string{}
	var problems []error
	for _, file := range w.files() {
		for _, spec := range w.good[file] {
			if owner, taken := owners[spec.ID]; taken {
				problems = append(problems, fmt.Errorf("%s: event specification %q (%s) is already defined in %s", file, spec.Name, spec.ID, owner))
				continue
			}
			owners[spec.ID] = file
			specs = append(specs, spec)
		}
	}
	return specs, problems
}
