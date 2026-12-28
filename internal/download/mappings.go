/*
Copyright (c) 2013-present Snowplow Analytics Ltd.
All rights reserved.
This software is made available by Snowplow Analytics, Ltd.,
under the terms of the Snowplow Limited Use License Agreement, Version 1.0
located at https://docs.snowplow.io/limited-use-license-1.0
BY INSTALLING, DOWNLOADING, ACCESSING, USING OR DISTRIBUTING ANY PORTION
OF THE SOFTWARE, YOU AGREE TO THE TERMS OF SUCH LICENSE AGREEMENT.
*/

package download

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/snowplow/snowplow-cli/internal/console"
	"github.com/snowplow/snowplow-cli/internal/model"
	"github.com/snowplow/snowplow-cli/internal/util"
)

type localRef struct {
	ref        string
	schemaType string
}

type localRefs map[string]localRef

func (refs localRefs) sourceFile(uri string, schemaType string) string {
	local, isLocal := refs[uri]
	if !isLocal || local.schemaType != schemaType {
		return ""
	}
	return local.ref
}

func refsRelativeTo(dir string, written map[string]model.DataStructure) (localRefs, error) {
	refs := localRefs{}
	from, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	for _, file := range slices.Sorted(maps.Keys(written)) {
		ds := written[file]
		data, err := ds.ParseData()
		if err != nil {
			return nil, err
		}
		uri := fmt.Sprintf("iglu:%s/%s/%s/%s", data.Self.Vendor, data.Self.Name, data.Self.Format, data.Self.Version)
		if _, seen := refs[uri]; seen {
			continue
		}
		to, err := filepath.Abs(file)
		if err != nil {
			return nil, err
		}
		ref, err := filepath.Rel(from, to)
		if err != nil {
			return nil, err
		}
		if !strings.HasPrefix(ref, "..") {
			ref = "./" + ref
		}
		refs[uri] = localRef{ref: filepath.ToSlash(ref), schemaType: ds.Meta.SchemaType}
	}
	return refs, nil
}

func isInside(path string, dir string) (bool, error) {
	realPathOfPath, err := realPath(path)
	if err != nil {
		return false, err
	}
	realPathOfDir, err := realPath(dir)
	if err != nil {
		return false, err
	}
	rel, err := filepath.Rel(realPathOfDir, realPathOfPath)
	if err != nil {
		return false, err
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)), nil
}

func realPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return realPathOfWhatExists(abs)
}

func realPathOfWhatExists(abs string) (string, error) {
	resolved, err := filepath.EvalSymlinks(abs)
	if !errors.Is(err, fs.ErrNotExist) {
		return resolved, err
	}
	parent := filepath.Dir(abs)
	if parent == abs {
		return abs, nil
	}
	resolvedParent, err := realPathOfWhatExists(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(resolvedParent, filepath.Base(abs)), nil
}

func remoteSaToLocal(remoteSa console.RemoteSourceApplication, refs localRefs) model.SourceAppData {
	var trackedEntites []model.SchemaRef
	for _, te := range remoteSa.Entities.Tracked {
		trackedEntites = append(trackedEntites,
			model.SchemaRef{
				Source:         te.Source,
				SourceFile:     refs.sourceFile(te.Source, "entity"),
				MinCardinality: te.MinCardinality,
				MaxCardinality: te.MaxCardinality,
				Schema:         te.Schema,
			},
		)
	}

	var enrichedEntities []model.SchemaRef
	for _, ee := range remoteSa.Entities.Enriched {
		enrichedEntities = append(enrichedEntities,
			model.SchemaRef{
				Source:         ee.Source,
				SourceFile:     refs.sourceFile(ee.Source, "entity"),
				MinCardinality: ee.MinCardinality,
				MaxCardinality: ee.MaxCardinality,
				Schema:         ee.Schema,
			},
		)
	}

	entities := model.EntitiesDef{Tracked: trackedEntites, Enriched: enrichedEntities}

	return model.SourceAppData{
		ResourceName: remoteSa.Id,
		Name:         remoteSa.Name,
		Description:  remoteSa.Description,
		Owner:        remoteSa.Owner,
		AppIds:       remoteSa.AppIds,
		Entities:     &entities,
	}
}

func remoteSasToLocalResources(remoteSas []console.RemoteSourceApplication, refs localRefs) []model.CliResource[model.SourceAppData] {
	var res []model.CliResource[model.SourceAppData]
	for _, sa := range remoteSas {
		model := model.CliResource[model.SourceAppData]{
			ResourceType: "source-application",
			ApiVersion:   "v1",
			ResourceName: sa.Id,
			Data:         remoteSaToLocal(sa, refs),
		}
		res = append(res, model)
	}
	return res
}

func remoteEsToLocal(remoteEs console.RemoteEventSpec, saIdToRef map[string]model.Ref, dataProductSourceAppIds []string, triggerIdsToImagePath map[string]string, refs localRefs) model.EventSpecCanonical {
	var excludedSourceApps []model.Ref

	excludedIds := util.SetMinus(dataProductSourceAppIds, remoteEs.SourceApplicationIds)
	sort.Strings(excludedIds)

	for _, saId := range excludedIds {
		ref := saIdToRef[saId]
		excludedSourceApps = append(excludedSourceApps, ref)
	}

	var event model.SchemaRef
	if remoteEs.Event != nil {
		event = model.SchemaRef{Source: remoteEs.Event.Source, SourceFile: refs.sourceFile(remoteEs.Event.Source, "event"), Schema: remoteEs.Event.Schema}
	} else {
		event = model.SchemaRef{}
	}

	var trackedEntities []model.SchemaRef
	for _, te := range remoteEs.Entities.Tracked {
		trackedEntities = append(trackedEntities, model.SchemaRef{Source: te.Source, SourceFile: refs.sourceFile(te.Source, "entity"), MinCardinality: te.MinCardinality, MaxCardinality: te.MaxCardinality, Schema: te.Schema})
	}
	var enrichedEntities []model.SchemaRef
	for _, ee := range remoteEs.Entities.Enriched {
		enrichedEntities = append(enrichedEntities, model.SchemaRef{Source: ee.Source, SourceFile: refs.sourceFile(ee.Source, "entity"), MinCardinality: ee.MinCardinality, MaxCardinality: ee.MaxCardinality, Schema: ee.Schema})
	}

	var triggers []model.Trigger
	for _, t := range remoteEs.Triggers {
		imageRef, imageExists := triggerIdsToImagePath[t.Id]
		var image *model.Ref
		if imageExists {
			image = &model.Ref{Ref: imageRef}
		} else {
			image = nil
		}
		triggers = append(triggers, model.Trigger{
			Id:          t.Id,
			Description: t.Description,
			AppIds:      t.AppIds,
			Url:         t.Url,
			Image:       image,
		})
	}

	entities := model.EntitiesDef{Tracked: trackedEntities, Enriched: enrichedEntities}
	return model.EventSpecCanonical{
		ResourceName:               remoteEs.Id,
		ExcludedSourceApplications: excludedSourceApps,
		Name:                       remoteEs.Name,
		Description:                remoteEs.Description,
		Event:                      &event,
		Entities:                   entities,
		Triggers:                   triggers,
	}
}

func remoteDpToLocal(remoteDp console.RemoteDataProduct, saIdToRef map[string]model.Ref, eventSpecIdToRes map[string]console.RemoteEventSpec, triggerIdsToImagePath map[string]string, refs localRefs) model.DataProductCanonicalData {
	var sourceApps []model.Ref

	sortedSaIds := make([]string, len(remoteDp.SourceApplicationIds))
	copy(sortedSaIds, remoteDp.SourceApplicationIds)
	sort.Strings(sortedSaIds)

	for _, saId := range sortedSaIds {
		ref := saIdToRef[saId]
		sourceApps = append(sourceApps, ref)
	}

	var eventSpecs []model.EventSpecCanonical
	for _, esId := range remoteDp.EventSpecs {
		es := eventSpecIdToRes[esId.Id]
		eventSpecs = append(eventSpecs, remoteEsToLocal(es, saIdToRef, sortedSaIds, triggerIdsToImagePath, refs))
	}
	return model.DataProductCanonicalData{
		ResourceName:        remoteDp.Id,
		Name:                remoteDp.Name,
		SourceApplications:  sourceApps,
		Domain:              remoteDp.Domain,
		Owner:               remoteDp.Owner,
		Description:         remoteDp.Description,
		EventSpecifications: eventSpecs,
	}
}

func localSasToRefs(fileNameToLocalSa map[string]model.CliResource[model.SourceAppData], dataProductsLocation string) (map[string]model.Ref, error) {
	var saIdToRef = make(map[string]model.Ref)
	for path, sa := range fileNameToLocalSa {
		rel, err := filepath.Rel(dataProductsLocation, path)
		if err != nil {
			return nil, err
		}
		saIdToRef[sa.ResourceName] = model.Ref{Ref: "./" + rel}
	}
	return saIdToRef, nil
}

func groupRemoteEsById(remoteEss []console.RemoteEventSpec) map[string]console.RemoteEventSpec {
	var esIdToRes = make(map[string]console.RemoteEventSpec)
	for _, sa := range remoteEss {
		esIdToRes[sa.Id] = sa
	}
	return esIdToRes
}

func remoteDpsToLocalResources(remoteDps []console.RemoteDataProduct, saIdToRef map[string]model.Ref, esIdToRes map[string]console.RemoteEventSpec, triggerIdsToImagePath map[string]string, versionedDpIds map[string]bool, refs localRefs) []model.CliResource[model.DataProductCanonicalData] {
	var dps []model.CliResource[model.DataProductCanonicalData]
	for _, dp := range remoteDps {
		model := model.CliResource[model.DataProductCanonicalData]{
			ResourceType: "data-product",
			ApiVersion:   "v1",
			ResourceName: dp.Id,
			Data:         remoteDpToLocal(dp, saIdToRef, esIdToRes, triggerIdsToImagePath, refs),
		}
		if versionedDpIds[dp.Id] {
			for i, es := range model.Data.EventSpecifications {
				remoteEs, ok := esIdToRes[es.ResourceName]
				if !ok {
					continue
				}
				version := remoteEs.Version
				model.Data.EventSpecifications[i].Version = &version
			}
		}
		dps = append(dps, model)
	}
	return dps
}

func dataProductsDeclaringVersions(files map[string]map[string]any) map[string]bool {
	versionedDpIds := map[string]bool{}
	for _, maybeDp := range files {
		if resourceType, ok := maybeDp["resourceType"]; !ok || resourceType != "data-product" {
			continue
		}
		resourceName, _ := maybeDp["resourceName"].(string)
		data, _ := maybeDp["data"].(map[string]any)
		specs, _ := data["eventSpecifications"].([]any)
		for _, spec := range specs {
			if specMap, ok := spec.(map[string]any); ok {
				if _, hasVersion := specMap["version"]; hasVersion {
					versionedDpIds[resourceName] = true
				}
			}
		}
	}
	return versionedDpIds
}

type imgUrlFile struct {
	url      string
	filename string
}

func remoteEsToTriggerIdToUrlAndFilename(remoteEss []console.RemoteEventSpec) map[string]imgUrlFile {
	esNameToTriggerId := make(map[string][]string)
	for _, es := range remoteEss {
		for _, t := range es.Triggers {
			name := util.ResourceNameToFileName(es.Name)
			esNameToTriggerId[name] = append(esNameToTriggerId[name], t.Id)
		}
	}
	filenameById := make(map[string]string)
	for esName, tIds := range esNameToTriggerId {
		sort.Strings(tIds)
		for i, tId := range tIds {
			if len(tIds) > 1 {
				filenameById[tId] = fmt.Sprintf("%s_%d", esName, i+1)
			} else {
				filenameById[tId] = esName
			}
		}
	}

	triggerIdToUrl := make(map[string]imgUrlFile)
	for _, es := range remoteEss {
		for _, t := range es.Triggers {
			for variant, url := range t.VariantUrls {
				if variant == "original" {
					filename := filenameById[t.Id]
					triggerIdToUrl[t.Id] = imgUrlFile{url: url, filename: filename}
				}
			}
		}
	}
	return triggerIdToUrl
}
