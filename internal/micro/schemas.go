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
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v5"
	"github.com/snowplow/snowplow-cli/internal/model"
	"github.com/snowplow/snowplow-cli/internal/util"
	"github.com/snowplow/snowplow-cli/internal/validation"
)

var igluKeyPattern = regexp.MustCompile(`^iglu:[a-zA-Z0-9-_.]+/[a-zA-Z0-9-_]+/[a-zA-Z0-9-_]+/[1-9][0-9]*(-(0|[1-9][0-9]*)){2}$`)
var draft4Schema = jsonschema.MustCompile("http://json-schema.org/draft-04/schema#")

type schemaKey struct {
	vendor  string
	name    string
	format  string
	version string
}

func (k schemaKey) uri() string {
	return fmt.Sprintf("iglu:%s/%s/%s/%s", k.vendor, k.name, k.format, k.version)
}

type schema struct {
	key           schemaKey
	body          []byte
	realPath      string
	dataStructure model.DataStructure
}

type catalog map[schemaKey][]byte

func parseDataStructure(file string) (schema, bool, error) {
	dss, err := util.DataStructuresFromPaths([]string{file})
	if err != nil {
		return schema{}, false, err
	}
	ds, found := dss[file]
	if !found || ds.ResourceType != util.DataStructureResourceType {
		return schema{}, false, nil
	}
	errs := validation.ValidateLocalDs(dss)
	if len(errs) > 0 {
		return schema{}, false, errors.Join(errs...)
	}

	data, err := ds.ParseData()
	if err != nil {
		return schema{}, false, fmt.Errorf("%s: %w", file, err)
	}
	body, err := json.Marshal(ds.Data)
	if err != nil {
		return schema{}, false, fmt.Errorf("%s: %w", file, err)
	}

	key := schemaKey{vendor: data.Self.Vendor, name: data.Self.Name, format: data.Self.Format, version: data.Self.Version}
	if !igluKeyPattern.MatchString(key.uri()) {
		return schema{}, false, fmt.Errorf("%s: %s is not a valid schema reference", file, key.uri())
	}
	err = draft4Schema.Validate(ds.Data)
	if err != nil {
		return schema{}, false, fmt.Errorf("%s: %w", file, err)
	}
	realPath, err := realPathOf(file)
	if err != nil {
		return schema{}, false, fmt.Errorf("%s: %w", file, err)
	}
	return schema{key: key, body: body, realPath: realPath, dataStructure: ds}, true, nil
}

func realPathOf(file string) (string, error) {
	abs, err := filepath.Abs(file)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

func servedDataStructures(schemas *watched[schema]) util.DataStructureReader {
	return func(file string) (*model.DataStructure, error) {
		realPath, err := realPathOf(file)
		if err != nil {
			return nil, err
		}
		for _, served := range schemas.good {
			if served.realPath == realPath {
				return &served.dataStructure, nil
			}
		}
		return nil, errors.New("it is not one of the data structures served to Micro")
	}
}

func buildCatalog(w *watched[schema]) (catalog, []error) {
	result := catalog{}
	owners := map[schemaKey]string{}
	var problems []error
	for _, file := range w.files() {
		s := w.good[file]
		if owner, taken := owners[s.key]; taken {
			problems = append(problems, fmt.Errorf("%s: %s is already defined in %s", file, s.key.uri(), owner))
			continue
		}
		owners[s.key] = file
		result[s.key] = s.body
	}
	return result, problems
}

func (c catalog) changesSince(previous catalog) ([]schemaKey, []schemaKey) {
	var updated []schemaKey
	var removed []schemaKey
	for key, body := range c {
		if !bytes.Equal(previous[key], body) {
			updated = append(updated, key)
		}
	}
	for key := range previous {
		if _, kept := c[key]; !kept {
			removed = append(removed, key)
		}
	}
	byURI := func(a schemaKey, b schemaKey) int { return strings.Compare(a.uri(), b.uri()) }
	slices.SortFunc(updated, byURI)
	slices.SortFunc(removed, byURI)
	return updated, removed
}
