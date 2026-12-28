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
	"context"
	"fmt"

	"github.com/snowplow/snowplow-cli/internal/console"
	"github.com/snowplow/snowplow-cli/internal/logging"
	"github.com/snowplow/snowplow-cli/internal/model"
	"github.com/snowplow/snowplow-cli/internal/util"
)

func Validate(ctx context.Context, c *console.ApiClient, files map[string]map[string]any, localByFile map[string]util.LocalDataStructures, searchPaths []string, basePath string, ghOut bool, validateAll bool, changedIdToFile map[string]string, versionMismatches []model.EventSpecVersionMismatch, concurrency int) error {
	logger := logging.LoggerFromContext(ctx)

	possibleFiles := []string{}
	for n := range files {
		possibleFiles = append(possibleFiles, n)
	}

	schemaResolver, err := console.NewSchemaDeployChecker(ctx, c)
	if err != nil {
		return err
	}

	checkers := func(file string) (console.CompatChecker, console.SchemaDeployChecker) {
		local := localByFile[file]
		compatChecker := func(event console.CompatCheckable, entities []console.CompatCheckable) (*console.CompatResult, error) {
			return console.CompatCheck(ctx, c, event, entities, localSourceSchemas(local, event, entities))
		}
		return compatChecker, localFirstDeployChecker{local: local, console: schemaResolver}
	}

	lookup, err := newDPLookup(checkers, files, changedIdToFile, validateAll, concurrency)
	if err != nil {
		return err
	}

	lookup.AddVersionMismatches(versionMismatches, "snowplow-cli dp validate --fix")

	logger.Debug("validation", "msg", "from", "paths", searchPaths, "files", possibleFiles)

	err = lookup.report(ctx, basePath, ghOut)
	if err != nil {
		return err
	}

	logger.Info("validation", "msg", "success", "data products found", len(lookup.DataProducts), "source applications found", len(lookup.SourceApps))

	return nil
}

func ValidateLocal(ctx context.Context, files map[string]map[string]any, searchPaths []string, basePath string, ghOut bool, baseRef string, versionMismatches []model.EventSpecVersionMismatch) error {
	logger := logging.LoggerFromContext(ctx)

	possibleFiles := []string{}
	for n := range files {
		possibleFiles = append(possibleFiles, n)
	}

	lookup, err := NewDPLookup(nil, nil, files, map[string]string{}, false, 1)
	if err != nil {
		return err
	}

	lookup.AddVersionMismatches(versionMismatches, fmt.Sprintf("snowplow-cli dp validate offline --base-ref %s --fix", baseRef))

	logger.Debug("validation", "msg", "from", "paths", searchPaths, "files", possibleFiles)

	err = lookup.report(ctx, basePath, ghOut)
	if err != nil {
		return err
	}

	logger.Info("validation", "msg", "success", "data products found", len(lookup.DataProducts), "source applications found", len(lookup.SourceApps))

	return nil
}

func (lookup *DPLookup) report(ctx context.Context, basePath string, ghOut bool) error {
	err := lookup.SlogValidations(ctx, basePath)
	if err != nil {
		return err
	}

	if ghOut {
		err := lookup.GhAnnotateValidations(basePath)
		if err != nil {
			logging.LogFatal(err)
		}
	}

	numErrors := lookup.ValidationErrorCount()
	if numErrors > 0 {
		return fmt.Errorf("validation failed %d errors", numErrors)
	}

	return nil
}

type localFirstDeployChecker struct {
	local   util.LocalDataStructures
	console console.SchemaDeployChecker
}

func (c localFirstDeployChecker) IsDSDeployed(uri string) (bool, []string, error) {
	if _, isLocal := c.local[uri]; isLocal {
		return true, nil, nil
	}
	return c.console.IsDSDeployed(uri)
}

func localSourceSchemas(local util.LocalDataStructures, event console.CompatCheckable, entities []console.CompatCheckable) []map[string]any {
	var schemas []map[string]any
	for _, checkable := range append([]console.CompatCheckable{event}, entities...) {
		if referenced, isLocal := local[checkable.Source]; isLocal {
			schemas = append(schemas, referenced.DataStructure.Data)
		}
	}
	return schemas
}

func ReadResourcesResolvingDataStructureRefs(ctx context.Context, paths []string, basePath string, ghOut bool) (map[string]map[string]any, map[string]util.LocalDataStructures, error) {
	files, err := util.MaybeResourcesfromPaths(paths)
	if err != nil {
		return nil, nil, err
	}

	localByFile, problems := util.ResolveDataStructureRefs(files, util.ReadDataStructureFile)
	if len(problems) == 0 {
		return files, localByFile, nil
	}

	lookup := &DPLookup{Validations: map[string]DPValidations{}}
	for _, p := range problems {
		v := lookup.Validations[p.File]
		v.concat(DPValidations{ErrorsWithPaths: map[string][]string{p.Path: {p.Message}}})
		lookup.Validations[p.File] = v
	}

	err = lookup.report(ctx, basePath, ghOut)
	if err != nil {
		return nil, nil, err
	}

	return nil, nil, problems.Err()
}
