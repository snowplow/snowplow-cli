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
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/snowplow/snowplow-cli/internal/model"
)

var igluUriPattern = regexp.MustCompile("^iglu:[a-zA-Z0-9-_.]+/[a-zA-Z0-9-_]+/[a-zA-Z0-9-_]+/[0-9]+-[0-9]+-[0-9]+$")

func IsIgluUri(uri string) bool {
	return igluUriPattern.MatchString(uri)
}

type DataStructureReader func(file string) (*model.DataStructure, error)

type DataStructureRefProblem struct {
	File    string
	Path    string
	Message string
}

type DataStructureRefProblems []DataStructureRefProblem

func (problems DataStructureRefProblems) Err() error {
	errs := make([]error, 0, len(problems))
	for _, p := range problems {
		errs = append(errs, fmt.Errorf("%s: %s: %s", p.File, p.Path, p.Message))
	}
	return errors.Join(errs...)
}

type schemaUse string

const (
	usedAsEvent  schemaUse = "event"
	usedAsEntity schemaUse = "entity"
)

type sourceHolder struct {
	holder map[string]any
	path   string
	use    schemaUse
}

type LocalDataStructure struct {
	Uri           string
	File          string
	DataStructure model.DataStructure
}

type LocalDataStructures map[string]LocalDataStructure

func ResolveDataStructureRefs(files map[string]map[string]any, read DataStructureReader) (map[string]LocalDataStructures, DataStructureRefProblems) {
	read = readingEachFileOnce(read)
	localByFile := map[string]LocalDataStructures{}
	var problems DataStructureRefProblems
	for _, file := range slices.Sorted(maps.Keys(files)) {
		local := LocalDataStructures{}
		byUri := map[string]LocalDataStructure{}
		for _, s := range sourceHolders(files[file]) {
			ref, isRef := s.holder["source"].(map[string]any)
			if !isRef {
				continue
			}
			resolved, err := resolveDataStructureRef(file, ref, s.use, read)
			if err == nil {
				err = sameAsFirst(file, byUri, resolved)
			}
			if err != nil {
				problems = append(problems, DataStructureRefProblem{File: file, Path: s.path, Message: err.Error()})
				continue
			}
			s.holder["source"] = resolved.Uri
			local[s.path] = resolved
		}
		if len(local) > 0 {
			localByFile[file] = local
		}
	}
	return localByFile, problems
}

func sameAsFirst(file string, byUri map[string]LocalDataStructure, resolved LocalDataStructure) error {
	first, seen := byUri[resolved.Uri]
	if !seen {
		byUri[resolved.Uri] = resolved
		return nil
	}
	same, err := SameDataStructure(first.DataStructure, resolved.DataStructure)
	if err != nil {
		return err
	}
	if same {
		return nil
	}
	other, err := filepath.Rel(filepath.Dir(file), first.File)
	if err != nil {
		other = first.File
	}
	return fmt.Errorf("%s is %s, the same as %s, but they differ", filepath.Base(resolved.File), resolved.Uri, other)
}

func SameDataStructure(one model.DataStructure, other model.DataStructure) (bool, error) {
	oneJson, err := json.Marshal(one)
	if err != nil {
		return false, err
	}
	otherJson, err := json.Marshal(other)
	if err != nil {
		return false, err
	}
	return bytes.Equal(oneJson, otherJson), nil
}

type dataStructureRead struct {
	ds  *model.DataStructure
	err error
}

func readingEachFileOnce(read DataStructureReader) DataStructureReader {
	reads := map[string]dataStructureRead{}
	return func(file string) (*model.DataStructure, error) {
		done, ok := reads[file]
		if !ok {
			ds, err := read(file)
			done = dataStructureRead{ds: ds, err: err}
			reads[file] = done
		}
		return done.ds, done.err
	}
}

func sourceHolders(resource map[string]any) []sourceHolder {
	data, _ := resource["data"].(map[string]any)
	switch resource["resourceType"] {
	case DataProductResourceType:
		var holders []sourceHolder
		specs, _ := data["eventSpecifications"].([]any)
		for i, spec := range specs {
			specMap, _ := spec.(map[string]any)
			path := fmt.Sprintf("/data/eventSpecifications/%d", i)
			if event, ok := specMap["event"].(map[string]any); ok {
				holders = append(holders, sourceHolder{holder: event, path: path + "/event/source", use: usedAsEvent})
			}
			holders = append(holders, entitySourceHolders(specMap["entities"], path+"/entities")...)
		}
		return holders
	case SourceApplicationResourceType:
		return entitySourceHolders(data["entities"], "/data/entities")
	}
	return nil
}

func entitySourceHolders(entities any, path string) []sourceHolder {
	entitiesMap, _ := entities.(map[string]any)
	var holders []sourceHolder
	for _, kind := range []string{"tracked", "enriched"} {
		list, _ := entitiesMap[kind].([]any)
		for i, entity := range list {
			if entityMap, ok := entity.(map[string]any); ok {
				holders = append(holders, sourceHolder{holder: entityMap, path: fmt.Sprintf("%s/%s/%d/source", path, kind, i), use: usedAsEntity})
			}
		}
	}
	return holders
}

func resolveDataStructureRef(file string, ref map[string]any, use schemaUse, read DataStructureReader) (LocalDataStructure, error) {
	target, ok := ref["$ref"].(string)
	if !ok || target == "" || len(ref) != 1 {
		return LocalDataStructure{}, errors.New("a source is an iglu uri or a single `$ref` to a data structure file")
	}
	if filepath.IsAbs(target) {
		return LocalDataStructure{}, fmt.Errorf("%s is an absolute path, a `$ref` is relative to the file it is in", target)
	}

	path := filepath.Join(filepath.Dir(file), target)
	ds, err := read(path)
	if errors.Is(err, fs.ErrNotExist) {
		return LocalDataStructure{}, fmt.Errorf("data structure file %s not found", target)
	}
	if err != nil {
		return LocalDataStructure{}, fmt.Errorf("could not read data structure file %s: %w", target, err)
	}
	if ds.ResourceType != DataStructureResourceType {
		return LocalDataStructure{}, fmt.Errorf("%s is not a data structure file", target)
	}

	data, err := ds.ParseData()
	if err != nil {
		return LocalDataStructure{}, fmt.Errorf("could not read data structure file %s: %w", target, err)
	}
	self := data.Self
	uri := fmt.Sprintf("iglu:%s/%s/%s/%s", self.Vendor, self.Name, self.Format, self.Version)
	if !IsIgluUri(uri) {
		return LocalDataStructure{}, fmt.Errorf("%s has no valid vendor, name, format or version in `self`", target)
	}
	if ds.Meta.SchemaType != string(use) {
		return LocalDataStructure{}, fmt.Errorf("%s has schemaType %q, but it is used as an %s", target, ds.Meta.SchemaType, use)
	}

	return LocalDataStructure{Uri: uri, File: path, DataStructure: *ds}, nil
}
