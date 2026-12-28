/*
Copyright (c) 2013-present Snowplow Analytics Ltd.
All rights reserved.
This software is made available by Snowplow Analytics, Ltd.,
under the terms of the Snowplow Limited Use License Agreement, Version 1.0
located at https://docs.snowplow.io/limited-use-license-1.0
BY INSTALLING, DOWNLOADING, ACCESSING, USING OR DISTRIBUTING ANY PORTION
OF THE SOFTWARE, YOU AGREE TO THE TERMS OF SUCH LICENSE AGREEMENT.
*/

package validation

import (
	_ "embed"
	"fmt"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v5"
	"github.com/snowplow/snowplow-cli/internal/console"
	"github.com/snowplow/snowplow-cli/internal/model"
	"github.com/snowplow/snowplow-cli/internal/util"
)

//go:embed schema/source-application.json
var saSchema string

func ValidateSAShape(sa map[string]any) (DPValidations, bool) {
	sch := jsonschema.MustCompileString("data://source-application.json", saSchema)
	return validateWithSchema(sch, sa)
}

func cardinalityCheck(key string, i int, s model.SchemaRef) DPValidations {
	errors := map[string][]string{}
	if s.MinCardinality == nil {
		if s.MaxCardinality != nil {
			path := fmt.Sprintf("/data/entities/%s/%d/maxCardinality", key, i)
			errors[path] = append(errors[path], "without minCardinality")
		}
		return DPValidations{ErrorsWithPaths: errors}
	}
	if *s.MinCardinality < 0 {
		path := fmt.Sprintf("/data/entities/%s/%d/minCardinality", key, i)
		errors[path] = append(errors[path], "must be > 0")
	}
	if s.MaxCardinality != nil && *s.MaxCardinality < *s.MinCardinality {
		path := fmt.Sprintf("/data/entities/%s/%d/maxCardinality", key, i)
		errors[path] = append(errors[path], fmt.Sprintf("must be > minCardinality: %d", *s.MinCardinality))
	}
	return DPValidations{ErrorsWithPaths: errors}
}

func ValidateSAEntitiesCardinalities(sa model.SourceApp) DPValidations {
	result := DPValidations{}

	if sa.Data.Entities == nil {
		return result
	}

	for i, e := range sa.Data.Entities.Tracked {
		result.concat(cardinalityCheck("tracked", i, e))
	}

	for i, e := range sa.Data.Entities.Enriched {
		result.concat(cardinalityCheck("enriched", i, e))
	}

	return result
}

func checkSchemaDeployed(sdc console.SchemaDeployChecker, i int, key string, uri string) (string, []string) {
	result := []string{}
	errorPath := fmt.Sprintf("/data/entities/%s/%d/source", key, i)

	if !util.IsIgluUri(uri) {
		return errorPath, append(
			result,
			"invalid iglu uri should follow the format iglu:vendor/name/format/version, eg: iglu:io.snowplow/login/jsonschema/1-0-0",
		)
	}

	found, alternatives, err := sdc.IsDSDeployed(uri)
	if err != nil {
		result = append(
			result,
			"error while resolving "+err.Error(),
		)
	}
	if found {
		return errorPath, result
	}
	if len(alternatives) == 0 {
		return errorPath, append(
			result,
			"could not find deployment of "+uri,
		)
	}

	var available string
	if len(alternatives) > 5 {
		available = fmt.Sprintf("%s, ...%d more", strings.Join(alternatives[0:5], ", "), len(alternatives)-5)
	} else {
		available = strings.Join(alternatives, ", ")
	}
	return errorPath, append(
		result,
		fmt.Sprintf("could not find deployment of %s, available versions (%s)", uri, available),
	)
}

func ValidateSAEntitiesSchemaDeployed(sdc console.SchemaDeployChecker, sa model.SourceApp, local util.LocalDataStructures) DPValidations {
	errors := map[string][]string{}

	if sa.Data.Entities == nil {
		return DPValidations{}
	}

	entities := map[string][]model.SchemaRef{"tracked": sa.Data.Entities.Tracked, "enriched": sa.Data.Entities.Enriched}
	for key, list := range entities {
		for i, e := range list {
			if _, isLocal := local[fmt.Sprintf("/data/entities/%s/%d/source", key, i)]; isLocal {
				continue
			}
			path, err := checkSchemaDeployed(sdc, i, key, e.Source)
			if len(err) > 0 {
				errors[path] = err
			}
		}
	}

	return DPValidations{ErrorsWithPaths: errors}
}
